package vm

import (
	"errors"

	frostruntime "dex/frost/runtime"
	"dex/pb"
	"google.golang.org/protobuf/proto"
)

                                                                                                
type FrostGuardianSignatureTxHandler struct{}

func (h *FrostGuardianSignatureTxHandler) Kind() string {
	return "frost_guardian_signature"
}

func (h *FrostGuardianSignatureTxHandler) DryRun(tx *pb.AnyTx, sv StateView) ([]WriteOp, *Receipt, error) {
	txID := tx.GetTxId()
	fail := func(err error) ([]WriteOp, *Receipt, error) {
		return nil, &Receipt{TxID: txID, Status: "FAILED", Error: err.Error()}, err
	}
	content, ok := tx.GetContent().(*pb.AnyTx_FrostGuardianSignatureTx)
	if !ok || content.FrostGuardianSignatureTx == nil || content.FrostGuardianSignatureTx.Base == nil {
		return fail(errors.New("invalid frost guardian signature transaction"))
	}
	g := content.FrostGuardianSignatureTx
	chainID := networkChainIDFromView(sv)
	if chainID == 0 {
		chainID = g.Base.ChainId
	}
	stateKey, err := frostruntime.VerifyCanonicalGuardianSignatureTx(vmGuardianStateReader{sv: sv, chainID: chainID}, g)
	if err != nil {
		return fail(err)
	}
	state := &pb.FrostGuardianSignatureState{
		Chain:        g.Chain,
		VaultId:      g.VaultId,
		KeyEpoch:     g.KeyEpoch,
		JobId:        g.JobId,
		TemplateHash: append([]byte(nil), g.TemplateHash...),
		Signatures:   cloneByteSlices(g.Signatures),
		SubmitHeight: g.Base.ExecutedHeight,
		TxId:         txID,
	}
	raw, err := proto.Marshal(state)
	if err != nil {
		return fail(err)
	}
	sv.Set(stateKey, raw)
	return nil, &Receipt{TxID: txID, Status: "SUCCEED", WriteCount: 1}, nil
}

func (h *FrostGuardianSignatureTxHandler) Apply(tx *pb.AnyTx) error { return ErrNotImplemented }

type vmGuardianStateReader struct {
	sv      StateView
	chainID uint64
}

func (r vmGuardianStateReader) NetworkChainID() uint64 { return r.chainID }

func (r vmGuardianStateReader) Get(key string) ([]byte, bool, error) { return r.sv.Get(key) }

func (r vmGuardianStateReader) GetMany(stateKeys []string) (map[string][]byte, error) {
	return getManyFrostState(r.sv, stateKeys)
}

func (r vmGuardianStateReader) Scan(prefix string, fn func(k string, v []byte) bool) error {
	rows, err := r.sv.Scan(prefix)
	if err != nil {
		return err
	}
	for _, k := range sortedBytesMapKeys(rows) {
		if !fn(k, rows[k]) {
			break
		}
	}
	return nil
}
