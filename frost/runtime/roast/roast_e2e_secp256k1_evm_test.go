package roast_test

import (
	"context"
	"crypto/sha256"
	"fmt"
	"math/big"
	"sync"
	"testing"
	"time"

	"dex/frost/chain/evm"
	"dex/frost/core/curve"
	"dex/frost/core/dkg"
	"dex/frost/core/frost"
	"dex/frost/runtime/adapters"
	"dex/frost/runtime/roast"
	"dex/frost/runtime/session"
	"dex/frost/runtime/types"
	"dex/logs"
	"dex/pb"

	"github.com/btcsuite/btcd/btcec/v2"
	ethcrypto "github.com/ethereum/go-ethereum/crypto"
)

type evmRoastVaultProvider struct {
	committee   []types.SignerInfo
	groupPubkey []byte
	threshold   int
}

func (p *evmRoastVaultProvider) VaultCommittee(string, uint32, uint64) ([]types.SignerInfo, error) {
	return p.committee, nil
}
func (p *evmRoastVaultProvider) VaultCurrentEpoch(string, uint32) uint64 { return 1 }
func (p *evmRoastVaultProvider) VaultGroupPubkey(string, uint32, uint64) ([]byte, error) {
	return append([]byte(nil), p.groupPubkey...), nil
}
func (p *evmRoastVaultProvider) CalculateThreshold(string, uint32) (int, error) {
	return p.threshold, nil
}

type evmRoastInMemoryBus struct {
	mu           sync.RWMutex
	coordinators map[types.NodeID]*roast.Coordinator
	participants map[types.NodeID]*roast.Participant
}

func (b *evmRoastInMemoryBus) Send(to types.NodeID, msg *types.RoastEnvelope) error {
	env := &roast.Envelope{
		SessionID: msg.SessionID,
		Kind:      msg.Kind,
		From:      msg.From,
		Chain:     msg.Chain,
		VaultID:   msg.VaultID,
		SignAlgo:  pb.SignAlgo(msg.SignAlgo),
		Epoch:     msg.Epoch,
		Round:     msg.Round,
		Payload:   append([]byte(nil), msg.Payload...),
		Tweaks:    msg.Tweaks,
	}
	b.mu.RLock()
	coord := b.coordinators[to]
	part := b.participants[to]
	b.mu.RUnlock()
	go func() {
		switch env.Kind {
		case "NonceRequest":
			if part != nil {
				_ = part.HandleRoastNonceRequest(env)
			}
		case "SignRequest":
			if part != nil {
				_ = part.HandleRoastSignRequest(env)
			}
		case "NonceCommit":
			if coord != nil {
				_ = coord.HandleRoastNonceCommit(env)
			}
		case "SigShare":
			if coord != nil {
				_ = coord.HandleRoastSigShare(env)
			}
		}
	}()
	return nil
}

func (b *evmRoastInMemoryBus) Broadcast(peers []types.NodeID, msg *types.RoastEnvelope) error {
	for _, peer := range peers {
		_ = b.Send(peer, msg)
	}
	return nil
}

                                                                                               
func independentEcrecoverVerify(px32, digest32, sig64 []byte) (bool, curve.Point, error) {
	params := btcec.S256().Params()
	n := params.N
	px := new(big.Int).SetBytes(px32)
	e := new(big.Int).SetBytes(sig64[:32])
	s := new(big.Int).SetBytes(sig64[32:64])
	if px.Sign() <= 0 || px.Cmp(n) >= 0 || px.Cmp(params.Gx) == 0 {
		return false, curve.Point{}, fmt.Errorf("invalid px")
	}
	if e.Sign() <= 0 || e.Cmp(n) >= 0 || s.Sign() <= 0 || s.Cmp(n) >= 0 {
		return false, curve.Point{}, fmt.Errorf("invalid e/s")
	}

	ep := new(big.Int).Mod(new(big.Int).Mul(e, px), n)
	sp := new(big.Int).Mod(new(big.Int).Mul(s, px), n)
	h := new(big.Int).Sub(n, sp)
	if h.Cmp(n) == 0 {
		h.SetInt64(0)
	}
	hBytes := make([]byte, 32)
	h.FillBytes(hBytes)
	sig65 := make([]byte, 65)
	px.FillBytes(sig65[:32])
	ep.FillBytes(sig65[32:64])
	sig65[64] = 1          

	uncompressed, err := ethcrypto.Ecrecover(hBytes, sig65)
	if err != nil {
		return false, curve.Point{}, err
	}
	pub, err := ethcrypto.UnmarshalPubkey(uncompressed)
	if err != nil {
		return false, curve.Point{}, err
	}
	rAddr := ethcrypto.PubkeyToAddress(*pub)
	packed := make([]byte, 0, 84)
	packed = append(packed, rAddr.Bytes()...)
	packed = append(packed, px32...)
	packed = append(packed, digest32...)
	gotE := new(big.Int).Mod(new(big.Int).SetBytes(ethcrypto.Keccak256(packed)), n)
	return gotE.Cmp(e) == 0, curve.Point{X: pub.X, Y: pub.Y}, nil
}

func TestROAST_EndToEnd_3Of4_Secp256k1EVM_AllParityCombinations(t *testing.T) {
	grp := curve.NewSecp256k1Group()
	factory := adapters.NewDefaultCryptoExecutorFactory()

	                                                                               
	var evenSecret, oddSecret *big.Int
	for d := int64(2); d < 200 && (evenSecret == nil || oddSecret == nil); d++ {
		pt := grp.ScalarBaseMult(big.NewInt(d))
		px := make([]byte, 32)
		pt.X.FillBytes(px)
		if _, err := curve.ValidateEVMSecp256k1XOnlyPubKey(px); err != nil {
			continue
		}
		if pt.Y.Bit(0) == 0 && evenSecret == nil {
			evenSecret = big.NewInt(d)
		} else if pt.Y.Bit(0) == 1 && oddSecret == nil {
			oddSecret = big.NewInt(d)
		}
	}
	if evenSecret == nil || oddSecret == nil {
		t.Fatal("failed to locate even-Y and odd-Y secp256k1 secrets")
	}

	const (
		numSigners = 4
		threshold  = 3
	)
	nodeIDs := []types.NodeID{"node-1", "node-2", "node-3", "node-4"}
	committee := make([]types.SignerInfo, numSigners)
	for i, id := range nodeIDs {
		committee[i] = types.SignerInfo{ID: id, Index: uint32(i + 1)}
	}

	for _, tc := range []struct {
		name     string
		secret   *big.Int
		wantOddP bool
	}{
		{"even-Py", evenSecret, false},
		{"odd-Py", oddSecret, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			groupPt := grp.ScalarBaseMult(tc.secret)
			if (groupPt.Y.Bit(0) == 1) != tc.wantOddP {
				t.Fatalf("unexpected P.y parity")
			}
			groupPub33 := grp.SerializePoint(groupPt)
			canonicalPx, err := evm.CanonicalEVMSecp256k1PublicKey(groupPub33)
			if err != nil {
				t.Fatalf("CanonicalEVMSecp256k1PublicKey: %v", err)
			}

			                                                        
			poly := &dkg.Polynomial{
				Coefficients: []*big.Int{
					new(big.Int).Set(tc.secret),
					big.NewInt(17),
					big.NewInt(29),
				},
			}
			vaultProvider := &evmRoastVaultProvider{
				committee:   committee,
				groupPubkey: groupPub33,
				threshold:   threshold,
			}

			bus := &evmRoastInMemoryBus{
				coordinators: make(map[types.NodeID]*roast.Coordinator),
				participants: make(map[types.NodeID]*roast.Participant),
			}
			logger := logs.NewNodeLogger("test-evm-roast", 0)
			                                                                                   
			for i := 0; i < numSigners; i++ {
				id := nodeIDs[i]
				coord := roast.NewCoordinator(id, bus, vaultProvider, factory, logger)
				bus.coordinators[id] = coord
				if i == numSigners-1 {
					continue                       
				}
				store := session.NewSessionStore(nil)
				part := roast.NewParticipant(id, bus, vaultProvider, factory, store, nil, logger)
				shareVal := poly.Evaluate(big.NewInt(int64(i+1)), grp)
				shareBytes := make([]byte, 32)
				shareVal.FillBytes(shareBytes)
				part.SetShare("eth", 1, 1, shareBytes)
				bus.participants[id] = part
			}

			seenEvenR, seenOddR := false, false
			                                                                                                                                          
			for attempt := 0; attempt < 32 && !(seenEvenR && seenOddR); attempt++ {
				jobID := fmt.Sprintf("evm-v4-%s-%d", tc.name, attempt)
				msgHash := sha256.Sum256([]byte(jobID))

				                                                                                                          
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				var coord *roast.Coordinator
				for _, id := range nodeIDs[:3] {
					candidate := bus.coordinators[id]
					err := candidate.StartSession(ctx, &roast.StartSessionParams{
						JobID:     jobID,
						VaultID:   1,
						Chain:     "eth",
						KeyEpoch:  1,
						SignAlgo:  pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM,
						Messages:  [][]byte{msgHash[:]},
						Threshold: threshold,
					})
					if err == nil {
						coord = candidate
						break
					}
					if err != roast.ErrCoordinatorNotLeader {
						cancel()
						t.Fatalf("StartSession failed unexpectedly: %v", err)
					}
				}
				if coord == nil {
					cancel()
					continue                                                               
				}

				deadline := time.Now().Add(4 * time.Second)
				var sig []byte
				for time.Now().Before(deadline) {
					sess := coord.GetSession(jobID)
					if sess != nil && sess.GetState() == session.SignSessionStateComplete {
						sigs := sess.GetFinalSignatures()
						if len(sigs) == 1 {
							sig = sigs[0]
							break
						}
					}
					time.Sleep(10 * time.Millisecond)
				}
				cancel()
				if len(sig) != 64 {
					t.Fatalf("attempt %d did not complete with 64-byte signature, got len=%d", attempt, len(sig))
				}

				                         
				valid, err := frost.Verify(pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM, canonicalPx, msgHash[:], sig)
				if err != nil || !valid {
					t.Fatalf("frost.Verify failed: valid=%v err=%v", valid, err)
				}
				                                                
				ok, recoveredR, err := independentEcrecoverVerify(canonicalPx, msgHash[:], sig)
				if err != nil || !ok {
					t.Fatalf("independent Ecrecover failed: ok=%v err=%v", ok, err)
				}
				if recoveredR.Y.Bit(0) == 0 {
					seenEvenR = true
				} else {
					seenOddR = true
				}
			}
			if !seenEvenR || !seenOddR {
				t.Fatalf("%s did not cover both R.y parities: evenR=%v oddR=%v", tc.name, seenEvenR, seenOddR)
			}
		})
	}
}
