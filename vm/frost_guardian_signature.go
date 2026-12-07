package vm

import (
	"bytes"
	"errors"
	"fmt"
	"strings"

	chainpkg "dex/frost/chain"
	"dex/frost/chain/evm"
	frostruntime "dex/frost/runtime"
	"dex/keys"
	"dex/pb"
	"dex/protocol"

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

	var stateKey string
	var err error
	if isSupportedAccountSigningChain(g.Chain) {
		stateKey, err = verifyAccountGuardianSignatureTx(sv, chainID, g)
	} else {
		stateKey, err = frostruntime.VerifyCanonicalGuardianSignatureTx(vmGuardianStateReader{sv: sv, chainID: chainID}, g)
	}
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

                                                                                                                    
                                                                                                        
func verifyAccountGuardianSignatureTx(sv StateView, chainID uint64, g *pb.FrostGuardianSignatureTx) (string, error) {
	chainName := chainpkg.NormalizeChain(g.Chain)
	if chainID == 0 {
		return "", fmt.Errorf("guardian finalized network identity unavailable")
	}
	if chainName != g.Chain || g.KeyEpoch == 0 || len(g.TemplateHash) != 32 || g.JobId == "" ||
		strings.HasPrefix(g.JobId, chainpkg.WithdrawSigningSessionPrefix) || len(g.Signatures) != 1 {
		return "", fmt.Errorf("invalid canonical guardian signature identity")
	}
	stateKey := keys.KeyFrostGuardianSignature(chainName, g.VaultId, g.KeyEpoch, g.JobId, g.TemplateHash)
	cfgKey := keys.KeyFrostVaultConfig(chainName, 0)
	vaultKey := keys.KeyFrostVaultState(chainName, g.VaultId)
	batch, err := frostStateGetMany(sv, []string{stateKey, cfgKey, vaultKey})
	if err != nil {
		return "", err
	}
	if len(batch[stateKey]) > 0 {
		return stateKey, frostruntime.ErrGuardianSignatureAlreadyRecorded
	}
	if len(batch[cfgKey]) == 0 || len(batch[vaultKey]) == 0 {
		return "", fmt.Errorf("finalized guardian context unavailable")
	}
	var cfg pb.FrostVaultConfig
	var vault pb.FrostVaultState
	if err := unmarshalProtoCompat(batch[cfgKey], &cfg); err != nil {
		return "", err
	}
	if err := unmarshalProtoCompat(batch[vaultKey], &vault); err != nil {
		return "", err
	}
	spec, ok := resolveAccountVaultSpec(&cfg, g.VaultId)
	if !ok || !protocol.IsAccountSignAlgo(spec.SignAlgo) || strings.TrimSpace(spec.VaultRef) == "" {
		return "", fmt.Errorf("guardian vault spec unavailable")
	}
	sigSize := protocol.AccountSignatureSize(spec.SignAlgo)
	if sigSize == 0 || len(g.Signatures[0]) != sigSize {
		return "", fmt.Errorf("invalid guardian signature length %d, want %d", len(g.Signatures[0]), sigSize)
	}
	if cfg.DepositDexChainId != chainID || vault.KeyEpoch != g.KeyEpoch || vault.VaultId != g.VaultId ||
		chainpkg.NormalizeChain(vault.Chain) != chainName || vault.SignAlgo != spec.SignAlgo {
		return "", fmt.Errorf("guardian vault context mismatch")
	}
	if err := validateAccountVaultGroupPubkey(spec, vault.GroupPubkey); err != nil {
		return "", err
	}

	var msg []byte
	if strings.HasPrefix(g.JobId, "migration_") {
		if g.KeyEpoch == ^uint64(0) || g.JobId != chainpkg.MigrationID(chainName, g.VaultId, g.KeyEpoch+1) {
			return "", fmt.Errorf("invalid canonical guardian migration identity")
		}
		migKey := keys.KeyFrostVaultMigration(chainName, g.VaultId, g.KeyEpoch+1)
		trKey := keys.KeyFrostVaultTransition(chainName, g.VaultId, g.KeyEpoch+1)
		migBatch, readErr := frostStateGetMany(sv, []string{migKey, trKey})
		if readErr != nil || len(migBatch[migKey]) == 0 || len(migBatch[trKey]) == 0 {
			return "", fmt.Errorf("finalized guardian migration unavailable")
		}
		var intent pb.FrostVaultMigrationState
		var transition pb.VaultTransitionState
		if proto.Unmarshal(migBatch[migKey], &intent) != nil || proto.Unmarshal(migBatch[trKey], &transition) != nil {
			return "", fmt.Errorf("invalid guardian migration record")
		}
		if intent.Status != migrationStatusIntentFinalized || intent.MigrationId != g.JobId ||
			transition.DkgStatus != DKGStatusKeyReady || transition.Lifecycle != VaultLifecycleDraining ||
			!bytes.Equal(intent.TemplateHash, g.TemplateHash) || !frostVaultGroupPubkeysEqual(chainName, vault.GroupPubkey, intent.OldGroupPubkey) {
			return "", fmt.Errorf("guardian migration intent conflict")
		}
		canonical, _, tplErr := evm.CanonicalMigrationTemplate(&cfg, &intent)
		if tplErr != nil || !bytes.Equal(canonical.TemplateHash, intent.TemplateHash) || len(canonical.SigHashes) != 1 || !bytes.Equal(canonical.SigHashes[0], intent.IntentHash) {
			return "", fmt.Errorf("noncanonical guardian migration template")
		}
		msg = intent.IntentHash
	} else {
		if vault.Status != VaultStatusActive && vault.Status != VaultStatusDrainingOut {
			return "", fmt.Errorf("guardian vault is not signing withdrawals")
		}
		job, found, readErr := readFrostWithdrawJobState(sv, g.JobId)
		if readErr != nil || !found {
			return "", fmt.Errorf("finalized guardian withdrawal unavailable")
		}
		if job.JobId != g.JobId || job.Status != frostWithdrawJobStatusClaimed ||
			chainpkg.NormalizeChain(job.Chain) != chainName || job.VaultId != g.VaultId ||
			job.KeyEpoch != g.KeyEpoch || !bytes.Equal(job.TemplateHash, g.TemplateHash) {
			return "", fmt.Errorf("guardian withdrawal intent conflict")
		}
		canonical, _, tplErr := buildCanonicalAccountTemplate(sv, chainName, "", g.VaultId, g.KeyEpoch, job.WithdrawIds)
		if tplErr != nil || !bytes.Equal(canonical.TemplateHash, job.TemplateHash) || !bytes.Equal(canonical.TemplateData, job.TemplateData) || len(canonical.SigHashes) != 1 {
			return "", fmt.Errorf("noncanonical guardian withdrawal template")
		}
		msg = canonical.SigHashes[0]
	}

	valid, verifyErr := evm.VerifySignatureForAlgo(spec.SignAlgo, spec.GuardianPubkey, msg, g.Signatures[0])
	if verifyErr != nil || !valid {
		return "", fmt.Errorf("guardian signature failed verification")
	}
	return stateKey, nil
}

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
