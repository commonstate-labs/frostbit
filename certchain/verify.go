package certchain

import (
	"bytes"
	"fmt"

	"dex/logs"
	"dex/pb"
	"dex/protocol"
	"dex/utils"

	bls12381 "github.com/consensys/gnark-crypto/ecc/bls12-381"
	"go.dedis.ch/kyber/v3"
)

                                                                          
                                                                       
                                                                
func VerifyCertChain(genesisMinerSet map[uint32]*MinerSnapshot, certs []*pb.CheckpointCertificate, quorum float64, interval uint64) (lastVerifiedHeight uint64, lastStateRoot []byte, err error) {
	if len(genesisMinerSet) == 0 {
		return 0, nil, fmt.Errorf("empty genesis miner set")
	}
	if len(certs) == 0 {
		return 0, nil, fmt.Errorf("empty certificate chain")
	}
	chainID := pb.GetDefaultChainID()
	if err := protocol.ValidateBLS12381Schedule(chainID, interval); err != nil {
		return 0, nil, err
	}
	genesisAlgo := protocol.CertGenesisSignAlgo(chainID)
	bls12381Cache := make(map[string]bls12381.G2Affine, len(genesisMinerSet))
	if err := validateMinerSetWithCache(genesisMinerSet, genesisAlgo, bls12381Cache); err != nil {
		return 0, nil, fmt.Errorf("invalid genesis miner set: %w", err)
	}
	currentMiners, _ := cloneMinerSet(genesisMinerSet)
	var prevHeight uint64

	for i, cert := range certs {
		if cert == nil {
			return 0, nil, fmt.Errorf("cert %d: nil certificate", i)
		}
		if cert.Height == 0 {
			return 0, nil, fmt.Errorf("cert %d: zero height", i)
		}
		if interval > 0 && cert.Height%interval != 0 {
			return 0, nil, fmt.Errorf("cert %d (height %d): not aligned to interval %d", i, cert.Height, interval)
		}
		if i == 0 {
			if cert.PrevCheckpoint != 0 {
				return 0, nil, fmt.Errorf("cert %d (height %d): first prev_checkpoint %d != 0", i, cert.Height, cert.PrevCheckpoint)
			}
			if interval > 0 && cert.Height != interval {
				return 0, nil, fmt.Errorf("cert %d (height %d): first height must equal interval %d", i, cert.Height, interval)
			}
		} else {
			if cert.Height <= prevHeight {
				return 0, nil, fmt.Errorf("cert %d (height %d): not strictly increasing after %d", i, cert.Height, prevHeight)
			}
			if interval > 0 && cert.Height-prevHeight != interval {
				return 0, nil, fmt.Errorf("cert %d (height %d): gap after %d", i, cert.Height, prevHeight)
			}
			if cert.PrevCheckpoint != prevHeight {
				return 0, nil, fmt.Errorf("cert %d (height %d): prev_checkpoint %d != %d", i, cert.Height, cert.PrevCheckpoint, prevHeight)
			}
		}

		if cert.ChainId != chainID {
			return 0, nil, fmt.Errorf("cert %d (height %d): chain_id %d != %d", i, cert.Height, cert.ChainId, chainID)
		}
		expectedVersion := protocol.CertExpectedCommitteeVersion(chainID, cert.Height)
		if cert.CommitteeVersion != expectedVersion {
			return 0, nil, fmt.Errorf("cert %d (height %d): unsupported committee version %d (require V%d)", i, cert.Height, cert.CommitteeVersion, expectedVersion)
		}
		signerAlgo := protocol.CertSignerSignAlgo(chainID, cert.Height)
		nextAlgo := protocol.CertNextSetSignAlgo(chainID, cert.Height)
		if cert.MinerCount != uint32(len(currentMiners)) {
			return 0, nil, fmt.Errorf("cert %d (height %d): miner_count %d != Active set size %d", i, cert.Height, cert.MinerCount, len(currentMiners))
		}
		committee, _, selectErr := selectTopStakeCommitteeInternal(currentMiners, signerAlgo, bls12381Cache)
		if selectErr != nil {
			return 0, nil, fmt.Errorf("cert %d (height %d): derive committee: %w", i, cert.Height, selectErr)
		}
		if len(committee) == 0 {
			return 0, nil, fmt.Errorf("cert %d (height %d): derived empty committee", i, cert.Height)
		}
		if cert.CommitteeSize != uint32(len(committee)) {
			return 0, nil, fmt.Errorf("cert %d (height %d): committee_size %d != derived %d", i, cert.Height, cert.CommitteeSize, len(committee))
		}
		totalWeight := committeeTotalWeight(committee)
		threshold := WeightedQuorumThreshold(totalWeight)
		signerIndexes := bitmapToIndexes(cert.Bitmap)
		if int(cert.SignerCount) != len(signerIndexes) {
			return 0, nil, fmt.Errorf("cert %d (height %d): signer_count %d != bitmap count %d", i, cert.Height, cert.SignerCount, len(signerIndexes))
		}

		diffs, parseErr := minerDiffsFromPB(cert.Diffs)
		if parseErr != nil {
			return 0, nil, fmt.Errorf("cert %d (height %d): %w", i, cert.Height, parseErr)
		}
		digest, digestErr := certDigestFromCertStrict(cert)
		if digestErr != nil {
			return 0, nil, fmt.Errorf("cert %d (height %d): %w", i, cert.Height, digestErr)
		}

		var signedWeight uint64
		switch signerAlgo {
		case pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2:
			pubKeys := make([]kyber.Point, 0, len(signerIndexes))
			for _, idx := range signerIndexes {
				miner := committee[idx]
				if miner == nil {
					return 0, nil, fmt.Errorf("cert %d (height %d): signer %d is not in derived committee", i, cert.Height, idx)
				}
				signedWeight += miner.EffectiveWeight
				pk, keyErr := utils.DeserializePublicKey(miner.PubKey)
				if keyErr != nil {
					return 0, nil, fmt.Errorf("cert %d (height %d): bad pubkey for signer %d: %w", i, cert.Height, idx, keyErr)
				}
				pubKeys = append(pubKeys, pk)
			}
			if signedWeight < threshold {
				return 0, nil, fmt.Errorf("cert %d (height %d): signed weight %d < threshold %d (total=%d)", i, cert.Height, signedWeight, threshold, totalWeight)
			}
			if err := utils.BLSAggregateVerify(pubKeys, digest, cert.AggSig); err != nil {
				return 0, nil, fmt.Errorf("cert %d (height %d): BLS verify failed: %w", i, cert.Height, err)
			}
		case pb.SignAlgo_SIGN_ALGO_BLS12381_G2:
			points := make([]bls12381.G2Affine, 0, len(signerIndexes))
			for _, idx := range signerIndexes {
				miner := committee[idx]
				if miner == nil {
					return 0, nil, fmt.Errorf("cert %d (height %d): signer %d is not in derived committee", i, cert.Height, idx)
				}
				signedWeight += miner.EffectiveWeight
				key := string(miner.PubKey)
				pt, cached := bls12381Cache[key]
				if !cached {
					var keyErr error
					pt, keyErr = utils.DecodeCanonicalBLS12381PublicKey(miner.PubKey)
					if keyErr != nil {
						return 0, nil, fmt.Errorf("cert %d (height %d): bad BLS12-381 pubkey for signer %d: %w", i, cert.Height, idx, keyErr)
					}
					bls12381Cache[key] = pt
				}
				points = append(points, pt)
			}
			if signedWeight < threshold {
				return 0, nil, fmt.Errorf("cert %d (height %d): signed weight %d < threshold %d (total=%d)", i, cert.Height, signedWeight, threshold, totalWeight)
			}
			if err := utils.BLS12381AggregateVerifyPoints(points, digest, cert.AggSig, utils.DSTBLS12381CertChain); err != nil {
				return 0, nil, fmt.Errorf("cert %d (height %d): BLS12-381 verify failed: %w", i, cert.Height, err)
			}
		default:
			return 0, nil, fmt.Errorf("cert %d (height %d): unsupported signer algorithm %v", i, cert.Height, signerAlgo)
		}

		nextMiners, _ := cloneMinerSet(currentMiners)
		if err := applyMinerDiffsWithCache(nextMiners, diffs, nextAlgo, bls12381Cache); err != nil {
			return 0, nil, fmt.Errorf("cert %d (height %d): invalid Active-set diff: %w", i, cert.Height, err)
		}
		if len(nextMiners) == 0 {
			return 0, nil, fmt.Errorf("cert %d (height %d): diff produces empty Active set", i, cert.Height)
		}
		                                                                                                                         
		if signerAlgo != nextAlgo {
			if err := validateMinerSetWithCache(nextMiners, nextAlgo, bls12381Cache); err != nil {
				return 0, nil, fmt.Errorf("cert %d (height %d): cutover Active set invalid for %v: %w", i, cert.Height, nextAlgo, err)
			}
		}
		nextRoot, rootErr := ValidatorSetRootForVersion(chainID, cert.CommitteeVersion, nextMiners)
		if rootErr != nil {
			return 0, nil, fmt.Errorf("cert %d (height %d): compute next Active-set root: %w", i, cert.Height, rootErr)
		}
		if len(cert.NextValidatorSetRoot) != len(nextRoot) || !bytes.Equal(cert.NextValidatorSetRoot, nextRoot) {
			return 0, nil, fmt.Errorf("cert %d (height %d): next_validator_set_root mismatch", i, cert.Height)
		}

		currentMiners = nextMiners
		prevHeight = cert.Height
		lastVerifiedHeight = cert.Height
		lastStateRoot = append([]byte(nil), cert.StateRoot...)
		logs.Debug("[CertChain] verified cert height=%d ver=%d signers=%d/%d Active=%d", cert.Height, cert.CommitteeVersion, cert.SignerCount, len(committee), len(currentMiners))
	}
	return lastVerifiedHeight, lastStateRoot, nil
}

func bitmapToIndexes(bitmap []byte) []uint32 {
	var indexes []uint32
	for byteIdx, b := range bitmap {
		for bit := uint32(0); bit < 8; bit++ {
			if b&(1<<bit) != 0 {
				indexes = append(indexes, uint32(byteIdx)*8+bit)
			}
		}
	}
	return indexes
}
