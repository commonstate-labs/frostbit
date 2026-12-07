package vm

import (
	"bytes"
	iface "dex/interfaces"
	"dex/keys"
	"dex/pb"
	"dex/protocol"
	"dex/utils"
	"fmt"

	"google.golang.org/protobuf/proto"
)

                                                                   
type CertSignTxHandler struct {
	certTracker iface.CertChainTracker
}

func (h *CertSignTxHandler) Kind() string { return "cert_sign" }

func (h *CertSignTxHandler) SetCertChainTracker(tracker iface.CertChainTracker) {
	h.certTracker = tracker
}

func (h *CertSignTxHandler) DryRun(tx *pb.AnyTx, sv StateView) ([]WriteOp, *Receipt, error) {
	csTx := tx.GetCertSignTx()
	if csTx == nil || csTx.Base == nil {
		return nil, nil, fmt.Errorf("invalid cert_sign tx")
	}
	if len(csTx.BlsSignature) == 0 {
		return nil, &Receipt{TxID: csTx.Base.TxId, Status: "FAILED", Error: "empty BLS signature"}, fmt.Errorf("empty BLS signature")
	}
	if len(csTx.CheckpointDigest) == 0 {
		return nil, &Receipt{TxID: csTx.Base.TxId, Status: "FAILED", Error: "empty checkpoint digest"}, fmt.Errorf("empty checkpoint digest")
	}

	chainID := networkChainIDFromView(sv)
	if chainID != 0 {
		if csTx.Base.ChainId != 0 && csTx.Base.ChainId != chainID {
			err := fmt.Errorf("cert_sign chain_id %d does not match executor network %d", csTx.Base.ChainId, chainID)
			return nil, &Receipt{TxID: csTx.Base.TxId, Status: "FAILED", Error: err.Error()}, err
		}
	} else if csTx.Base.ChainId != 0 {
		chainID = csTx.Base.ChainId
	} else {
		chainID = pb.GetDefaultChainID()
	}
	signerAlgo := protocol.CertSignerSignAlgo(chainID, csTx.CheckpointHeight)

	fromAddr := csTx.Base.FromAddress
	pubKeyBytes, signerIndex, err := h.resolveSigner(csTx.CheckpointHeight, fromAddr, csTx.SignerIndex, signerAlgo, sv)
	if err != nil {
		return nil, &Receipt{TxID: csTx.Base.TxId, Status: "FAILED", Error: err.Error()}, err
	}
	if csTx.SignerIndex != signerIndex {
		err := fmt.Errorf("signer index mismatch: tx=%d expected=%d", csTx.SignerIndex, signerIndex)
		return nil, &Receipt{TxID: csTx.Base.TxId, Status: "FAILED", Error: err.Error()}, err
	}
	if h.certTracker != nil {
		expectedDigest, found := h.certTracker.GetPendingCertDigest(csTx.CheckpointHeight)
		if !found || !bytes.Equal(csTx.CheckpointDigest, expectedDigest) {
			err := fmt.Errorf("checkpoint digest mismatch for height %d", csTx.CheckpointHeight)
			return nil, &Receipt{TxID: csTx.Base.TxId, Status: "FAILED", Error: err.Error()}, err
		}
	}

	switch signerAlgo {
	case pb.SignAlgo_SIGN_ALGO_BLS_BN256_G2:
		pubKey, err := utils.DeserializePublicKey(pubKeyBytes)
		if err != nil {
			return nil, &Receipt{TxID: csTx.Base.TxId, Status: "FAILED", Error: "bad BLS pubkey"},
				fmt.Errorf("deserialize BLS pubkey for %s: %w", fromAddr, err)
		}
		if err := utils.BLSVerifySignature(pubKey, string(csTx.CheckpointDigest), csTx.BlsSignature); err != nil {
			return nil, &Receipt{TxID: csTx.Base.TxId, Status: "FAILED", Error: "BLS verify failed"},
				fmt.Errorf("BLS verify failed for %s: %w", fromAddr, err)
		}
	case pb.SignAlgo_SIGN_ALGO_BLS12381_G2:
		if err := utils.BLS12381Verify(pubKeyBytes, csTx.CheckpointDigest, csTx.BlsSignature, utils.DSTBLS12381CertChain); err != nil {
			return nil, &Receipt{TxID: csTx.Base.TxId, Status: "FAILED", Error: "BLS12-381 verify failed"},
				fmt.Errorf("BLS12-381 verify failed for %s: %w", fromAddr, err)
		}
	default:
		err := fmt.Errorf("unsupported checkpoint signer algorithm %v", signerAlgo)
		return nil, &Receipt{TxID: csTx.Base.TxId, Status: "FAILED", Error: err.Error()}, err
	}

	return nil, &Receipt{TxID: csTx.Base.TxId, Status: "SUCCEED"}, nil
}

func (h *CertSignTxHandler) resolveSigner(checkpointHeight uint64, fromAddr string, fallbackIndex uint32, signerAlgo pb.SignAlgo, sv StateView) ([]byte, uint32, error) {
	if h.certTracker != nil {
		pubKeyBytes, signerIndex, found := h.certTracker.GetPendingMinerByAddress(checkpointHeight, fromAddr)
		if !found {
			return nil, 0, fmt.Errorf("signer %s not in checkpoint signer set", fromAddr)
		}
		if len(pubKeyBytes) == 0 {
			return nil, 0, fmt.Errorf("signer %s has no BLS public key in checkpoint signer set", fromAddr)
		}
		return pubKeyBytes, signerIndex, nil
	}

	acctData, exists, _ := sv.Get(keys.KeyAccount(fromAddr))
	if !exists || len(acctData) == 0 {
		return nil, 0, fmt.Errorf("account %s not found", fromAddr)
	}
	var acct pb.Account
	if err := proto.Unmarshal(acctData, &acct); err != nil {
		return nil, 0, fmt.Errorf("unmarshal account %s: %w", fromAddr, err)
	}
	keySlot := int32(signerAlgo)
	if acct.PublicKeys == nil || len(acct.PublicKeys.Keys[keySlot]) == 0 {
		return nil, 0, fmt.Errorf("account %s has no %s public key", fromAddr, signerAlgo.String())
	}
	return acct.PublicKeys.Keys[keySlot], fallbackIndex, nil
}

func (h *CertSignTxHandler) Apply(tx *pb.AnyTx) error { return ErrNotImplemented }
