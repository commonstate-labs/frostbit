package runtime

import (
	"bytes"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strings"

	"dex/frost/chain"
	"dex/frost/chain/btc"
	"dex/frost/chain/evm"
	frostcrypto "dex/frost/core/frost"
	"dex/frost/guardian"
	"dex/frost/runtime/roast"
	"dex/frost/runtime/types"
	"dex/keys"
	"dex/pb"
	"google.golang.org/protobuf/proto"
)

var ErrGuardianSignatureAlreadyRecorded = errors.New("guardian signature already recorded")

const maxPendingGuardianRequests = 256

                                                                                
                                                                                  
func ResolveGuardianIntent(reader ChainStateReader, request guardian.Request) (*guardian.Intent, error) {
	name := chain.NormalizeChain(request.Chain)
	if name != request.Chain || !chain.IsValidChain(name) || request.Epoch == 0 || len(request.TemplateHash) != 32 {
		return nil, fmt.Errorf("invalid guardian intent identity")
	}
	var cfg pb.FrostVaultConfig
	var vault pb.FrostVaultState
	contextValues := make(map[string][]byte)
	for _, record := range []struct {
		key   string
		value proto.Message
	}{{keys.KeyFrostVaultConfig(name, 0), &cfg}, {keys.KeyFrostVaultState(name, request.VaultID), &vault}} {
		raw, found, err := reader.Get(record.key)
		if err != nil || !found {
			return nil, fmt.Errorf("finalized guardian context unavailable")
		}
		contextValues[record.key] = raw
		if err := proto.Unmarshal(raw, record.value); err != nil {
			return nil, err
		}
	}
	spec, ok := types.ResolveVaultSpec(&cfg, request.VaultID)
	if !ok || vault.KeyEpoch != request.Epoch || vault.VaultId != request.VaultID || chain.NormalizeChain(vault.Chain) != name || len(spec.GuardianPubkey) == 0 || vault.SignAlgo != spec.SignAlgo {
		return nil, fmt.Errorf("guardian vault context mismatch")
	}
	env := &roast.Envelope{SessionID: request.JobID, Chain: name, VaultID: request.VaultID, Epoch: request.Epoch, SignAlgo: vault.SignAlgo}
	var messages [][]byte
	if strings.HasPrefix(request.JobID, "migration_") {
		var intent pb.FrostVaultMigrationState
		var transition pb.VaultTransitionState
		for _, record := range []struct {
			key   string
			value proto.Message
		}{{keys.KeyFrostVaultMigration(name, request.VaultID, request.Epoch+1), &intent}, {keys.KeyFrostVaultTransition(name, request.VaultID, request.Epoch+1), &transition}} {
			raw, found, err := reader.Get(record.key)
			if err != nil || !found {
				return nil, fmt.Errorf("finalized guardian migration unavailable")
			}
			if err := proto.Unmarshal(raw, record.value); err != nil {
				return nil, err
			}
		}
		parentIntentHash := append([]byte(nil), intent.IntentHash...)
		if strings.HasPrefix(request.JobID, "migration_part_") {
			childID, e := migrationChildSessionBase(request.JobID)
			if e != nil {
				return nil, e
			}
			raw, found, e := reader.Get(keys.KeyFrostBtcMigrationChildState(childID))
			if e != nil || !found || proto.Unmarshal(raw, &intent) != nil {
				return nil, fmt.Errorf("finalized guardian migration child unavailable")
			}
		}
		if !bytes.Equal(request.TemplateHash, intent.TemplateHash) {
			return nil, fmt.Errorf("guardian migration template conflict")
		}
		if name == chain.ChainBTC && !intent.NoFunds {
			template, err := btc.FromJSON(intent.TemplateData)
			if err != nil {
				return nil, err
			}
			messages, env.Tweaks, err = guardianBTCMessages(reader, request.VaultID, template)
			if err != nil {
				return nil, err
			}
		}
		messages = append(messages, parentIntentHash)
		if name == chain.ChainBTC {
			env.Tweaks = append(env.Tweaks, nil)
		}
		coordinator, err := chain.WithdrawCoordinator(request.JobID, request.Epoch, transition.OldCommitteeMembers)
		if err != nil {
			return nil, err
		}
		env.From = roast.NodeID(coordinator)
		if err := validateFinalizedMigrationSigningRequest(reader, env, messages); err != nil {
			return nil, err
		}
	} else {
		var job pb.FrostWithdrawJobState
		jobID, err := canonicalWithdrawSessionJob(request.JobID)
		if err != nil {
			return nil, err
		}
		raw, found, err := reader.Get(keys.KeyFrostWithdrawJob(jobID))
		if err != nil || !found {
			return nil, fmt.Errorf("finalized guardian withdrawal unavailable")
		}
		if err := proto.Unmarshal(raw, &job); err != nil {
			return nil, err
		}
		height, _, heightErr := reader.Get(keys.KeyLatestHeight())
		if heightErr != nil {
			return nil, heightErr
		}
		if strings.HasPrefix(request.JobID, chain.WithdrawSigningSessionPrefix) {
			_, round, parseErr := chain.ParseWithdrawSigningSessionID(request.JobID)
			if parseErr != nil {
				return nil, parseErr
			}
			coordinator, selectErr := chain.WithdrawCoordinatorAtRound(jobID, request.Epoch, vault.CommitteeMembers, round)
			if selectErr != nil {
				return nil, selectErr
			}
			env.From = roast.NodeID(coordinator)
		}
		if err := validateWithdrawSigningRound(types.NetworkChainID(reader), env, &job, &cfg, &vault, height); err != nil {
			return nil, err
		}
		env.SessionID = jobID
		reader := signingPrefetchReader{ChainStateReader: reader, values: contextValues}
		if !bytes.Equal(job.TemplateHash, request.TemplateHash) {
			return nil, fmt.Errorf("guardian withdrawal template conflict")
		}
		if name == chain.ChainBTC {
			template, err := btc.FromJSON(job.TemplateData)
			if err != nil {
				return nil, err
			}
			messages, env.Tweaks, err = guardianBTCMessages(reader, request.VaultID, template)
			if err != nil {
				return nil, err
			}
			if err := validateBTCWithdrawSigningRequest(reader, env, messages, &job); err != nil {
				return nil, err
			}
		} else {
			template, err := evm.FromJSON(job.TemplateData)
			if err != nil {
				return nil, err
			}
			m, err := template.SigningHash()
			if err != nil {
				return nil, err
			}
			messages = [][]byte{m}
			if err := validateEVMWithdrawSigningRequest(reader, env, messages, &job); err != nil {
				return nil, err
			}
		}
	}
	return &guardian.Intent{Request: request, SignAlgo: int32(spec.SignAlgo), PublicKey: append([]byte(nil), spec.GuardianPubkey...), Messages: messages}, nil
}

func guardianBTCMessages(reader ChainStateReader, vaultID uint32, t *btc.BTCTemplate) ([][]byte, [][]byte, error) {
	stateKeys := make([]string, len(t.Inputs))
	for i, in := range t.Inputs {
		stateKeys[i] = keys.KeyFrostBtcUtxo(vaultID, in.TxID, in.Vout)
	}
	values, err := readSigningState(reader, stateKeys)
	if err != nil {
		return nil, nil, err
	}
	scripts, tweaks := make([][]byte, len(t.Inputs)), make([][]byte, len(t.Inputs))
	for i, key := range stateKeys {
		var u pb.FrostUtxo
		if len(values[key]) == 0 || proto.Unmarshal(values[key], &u) != nil {
			return nil, nil, fmt.Errorf("guardian input unavailable")
		}
		scripts[i] = u.ScriptPubkey
		tweaks[i] = u.Tweak
	}
	messages, err := t.ComputeTaprootSighash(scripts, btc.SighashDefault)
	return messages, tweaks, err
}

                                                                               
                                                                                  
func IsCanonicalGuardianRequest(request guardian.Request) bool {
	name := chain.NormalizeChain(request.Chain)
	if name != request.Chain || !chain.IsValidChain(name) || request.Epoch == 0 || len(request.TemplateHash) != 32 || request.JobID == "" {
		return false
	}
	if strings.HasPrefix(request.JobID, chain.WithdrawSigningSessionPrefix) {
		return false
	}
	if strings.HasPrefix(request.JobID, "migration_") {
		if strings.HasPrefix(request.JobID, "migration_part_") {
			h := strings.TrimPrefix(request.JobID, "migration_part_")
			decoded, err := hex.DecodeString(h)
			return err == nil && len(decoded) == 32 && hex.EncodeToString(decoded) == h
		}
		return request.Epoch != ^uint64(0) && request.JobID == chain.MigrationID(name, request.VaultID, request.Epoch+1)
	}
	return true
}

                                                                           
                                                                      
                                                                                
                                                                             
func ResolveCanonicalGuardianIntent(reader ChainStateReader, request guardian.Request) (*guardian.Intent, error) {
	if reader == nil || types.NetworkChainID(reader) == 0 {
		return nil, fmt.Errorf("guardian finalized network identity unavailable")
	}
	if !IsCanonicalGuardianRequest(request) {
		return nil, fmt.Errorf("invalid canonical guardian intent identity")
	}
	name := request.Chain
	var cfg pb.FrostVaultConfig
	var vault pb.FrostVaultState
	contextValues := make(map[string][]byte)
	for _, record := range []struct {
		key   string
		value proto.Message
	}{{keys.KeyFrostVaultConfig(name, 0), &cfg}, {keys.KeyFrostVaultState(name, request.VaultID), &vault}} {
		raw, found, err := reader.Get(record.key)
		if err != nil || !found {
			return nil, fmt.Errorf("finalized guardian context unavailable")
		}
		contextValues[record.key] = raw
		if err := proto.Unmarshal(raw, record.value); err != nil {
			return nil, err
		}
	}
	spec, ok := types.ResolveVaultSpec(&cfg, request.VaultID)
	if !ok || vault.KeyEpoch != request.Epoch || vault.VaultId != request.VaultID || chain.NormalizeChain(vault.Chain) != name || chain.NormalizeChain(cfg.Chain) != name || len(spec.GuardianPubkey) == 0 || vault.SignAlgo != spec.SignAlgo {
		return nil, fmt.Errorf("guardian vault context mismatch")
	}
	var messages [][]byte
	if strings.HasPrefix(request.JobID, "migration_") {
		var intent pb.FrostVaultMigrationState
		var transition pb.VaultTransitionState
		for _, record := range []struct {
			key   string
			value proto.Message
		}{{keys.KeyFrostVaultMigration(name, request.VaultID, request.Epoch+1), &intent}, {keys.KeyFrostVaultTransition(name, request.VaultID, request.Epoch+1), &transition}} {
			raw, found, err := reader.Get(record.key)
			if err != nil || !found {
				return nil, fmt.Errorf("finalized guardian migration unavailable")
			}
			if err := proto.Unmarshal(raw, record.value); err != nil {
				return nil, err
			}
		}
		parentIntentHash := append([]byte(nil), intent.IntentHash...)
		if strings.HasPrefix(request.JobID, "migration_part_") {
			raw, found, err := reader.Get(keys.KeyFrostBtcMigrationChildState(request.JobID))
			if err != nil || !found || proto.Unmarshal(raw, &intent) != nil {
				return nil, fmt.Errorf("finalized guardian migration child unavailable")
			}
		}
		if !bytes.Equal(request.TemplateHash, intent.TemplateHash) {
			return nil, fmt.Errorf("guardian migration template conflict")
		}
		sessionID := request.JobID + "_r0"
		env := &roast.Envelope{SessionID: sessionID, Chain: name, VaultID: request.VaultID, Epoch: request.Epoch, SignAlgo: vault.SignAlgo}
		if name == chain.ChainBTC && !intent.NoFunds {
			template, err := btc.FromJSON(intent.TemplateData)
			if err != nil {
				return nil, err
			}
			messages, env.Tweaks, err = guardianBTCMessages(reader, request.VaultID, template)
			if err != nil {
				return nil, err
			}
		}
		messages = append(messages, parentIntentHash)
		if name == chain.ChainBTC {
			env.Tweaks = append(env.Tweaks, nil)
		}
		coordinator, err := chain.WithdrawCoordinator(sessionID, request.Epoch, transition.OldCommitteeMembers)
		if err != nil {
			return nil, err
		}
		env.From = roast.NodeID(coordinator)
		if err := validateFinalizedMigrationSigningRequest(reader, env, messages); err != nil {
			return nil, err
		}
	} else {
		var job pb.FrostWithdrawJobState
		raw, found, err := reader.Get(keys.KeyFrostWithdrawJob(request.JobID))
		if err != nil || !found {
			return nil, fmt.Errorf("finalized guardian withdrawal unavailable")
		}
		if err := proto.Unmarshal(raw, &job); err != nil {
			return nil, err
		}
		if job.JobId != request.JobID || job.Status != "CLAIMED" || !bytes.Equal(job.TemplateHash, request.TemplateHash) {
			return nil, fmt.Errorf("guardian withdrawal intent conflict")
		}
		env := &roast.Envelope{SessionID: request.JobID, Chain: name, VaultID: request.VaultID, Epoch: request.Epoch, SignAlgo: vault.SignAlgo}
		prefetched := signingPrefetchReader{ChainStateReader: reader, values: contextValues}
		if name == chain.ChainBTC {
			template, err := btc.FromJSON(job.TemplateData)
			if err != nil {
				return nil, err
			}
			messages, env.Tweaks, err = guardianBTCMessages(prefetched, request.VaultID, template)
			if err != nil {
				return nil, err
			}
			if err := validateBTCWithdrawSigningRequest(prefetched, env, messages, &job); err != nil {
				return nil, err
			}
		} else {
			template, err := evm.FromJSON(job.TemplateData)
			if err != nil {
				return nil, err
			}
			m, err := template.SigningHash()
			if err != nil {
				return nil, err
			}
			messages = [][]byte{m}
			if err := validateEVMWithdrawSigningRequest(prefetched, env, messages, &job); err != nil {
				return nil, err
			}
		}
	}
	return &guardian.Intent{Request: request, SignAlgo: int32(spec.SignAlgo), PublicKey: append([]byte(nil), spec.GuardianPubkey...), Messages: messages}, nil
}

                                                                               
                                                                              
                                                              
func VerifyCanonicalGuardianSignatureTx(reader ChainStateReader, tx *pb.FrostGuardianSignatureTx) (string, error) {
	if tx == nil || len(tx.Signatures) == 0 {
		return "", fmt.Errorf("invalid guardian signature transaction")
	}
	req := guardian.Request{Chain: tx.Chain, VaultID: tx.VaultId, Epoch: tx.KeyEpoch, JobID: tx.JobId, TemplateHash: tx.TemplateHash}
	if !IsCanonicalGuardianRequest(req) {
		return "", fmt.Errorf("invalid canonical guardian signature identity")
	}
	stateKey := keys.KeyFrostGuardianSignature(req.Chain, req.VaultID, req.Epoch, req.JobID, req.TemplateHash)
	if existing, found, err := reader.Get(stateKey); err != nil {
		return "", err
	} else if found && len(existing) > 0 {
		return stateKey, ErrGuardianSignatureAlreadyRecorded
	}
	intent, err := ResolveCanonicalGuardianIntent(reader, req)
	if err != nil {
		return "", err
	}
	if len(tx.Signatures) != len(intent.Messages) {
		return "", fmt.Errorf("guardian signature count mismatch: got %d, want %d", len(tx.Signatures), len(intent.Messages))
	}
	algo := pb.SignAlgo(intent.SignAlgo)
	for i, msg := range intent.Messages {
		valid, err := frostcrypto.Verify(algo, intent.PublicKey, msg, tx.Signatures[i])
		if err != nil || !valid {
			return "", fmt.Errorf("guardian signature %d failed verification", i)
		}
	}
	return stateKey, nil
}

                                                                      
                                                                                
                                                   
func ListPendingGuardianRequests(reader ChainStateReader) ([]guardian.Request, error) {
	if reader == nil || types.NetworkChainID(reader) == 0 {
		return nil, fmt.Errorf("guardian finalized network identity unavailable")
	}
	out := make([]guardian.Request, 0)
	add := func(req guardian.Request) bool {
		if len(out) >= maxPendingGuardianRequests {
			return false
		}
		if !IsCanonicalGuardianRequest(req) {
			return true
		}
		if existing, found, err := reader.Get(keys.KeyFrostGuardianSignature(req.Chain, req.VaultID, req.Epoch, req.JobID, req.TemplateHash)); err != nil || (found && len(existing) > 0) {
			return true
		}
		if _, err := ResolveCanonicalGuardianIntent(reader, req); err != nil {
			return true
		}
		out = append(out, req)
		return len(out) < maxPendingGuardianRequests
	}
	if err := reader.Scan(keys.KeyFrostWithdrawJobPrefix(), func(_ string, raw []byte) bool {
		var job pb.FrostWithdrawJobState
		if proto.Unmarshal(raw, &job) != nil || job.Status != "CLAIMED" || job.KeyEpoch == 0 || len(job.TemplateHash) != 32 {
			return true
		}
		return add(guardian.Request{
			Chain:        chain.NormalizeChain(job.Chain),
			VaultID:      job.VaultId,
			Epoch:        job.KeyEpoch,
			JobID:        job.JobId,
			TemplateHash: append([]byte(nil), job.TemplateHash...),
		})
	}); err != nil {
		return nil, err
	}
	if len(out) < maxPendingGuardianRequests {
		if err := reader.Scan(keys.KeyFrostVaultMigrationPrefix(), func(_ string, raw []byte) bool {
			var m pb.FrostVaultMigrationState
			if proto.Unmarshal(raw, &m) != nil || m.Status != "INTENT_FINALIZED" || m.OldEpoch == 0 {
				return true
			}
			if m.BtcProtocolVersion == 3 && !m.NoFunds {
				_ = reader.Scan(keys.KeyFrostBtcMigrationActiveChildPrefix(m.MigrationId), func(_ string, childRef []byte) bool {
					childID := string(childRef)
					childRaw, found, err := reader.Get(keys.KeyFrostBtcMigrationChildState(childID))
					if err != nil || !found {
						return true
					}
					var child pb.FrostVaultMigrationState
					if proto.Unmarshal(childRaw, &child) != nil || child.Status != "INTENT_FINALIZED" || len(child.TemplateHash) != 32 {
						return true
					}
					return add(guardian.Request{
						Chain:        chain.ChainBTC,
						VaultID:      child.VaultId,
						Epoch:        child.OldEpoch,
						JobID:        child.MigrationId,
						TemplateHash: append([]byte(nil), child.TemplateHash...),
					})
				})
				return len(out) < maxPendingGuardianRequests
			}
			if len(m.TemplateHash) != 32 {
				return true
			}
			return add(guardian.Request{
				Chain:        chain.NormalizeChain(m.Chain),
				VaultID:      m.VaultId,
				Epoch:        m.OldEpoch,
				JobID:        m.MigrationId,
				TemplateHash: append([]byte(nil), m.TemplateHash...),
			})
		}); err != nil {
			return nil, err
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Chain != out[j].Chain {
			return out[i].Chain < out[j].Chain
		}
		if out[i].VaultID != out[j].VaultID {
			return out[i].VaultID < out[j].VaultID
		}
		if out[i].Epoch != out[j].Epoch {
			return out[i].Epoch < out[j].Epoch
		}
		return out[i].JobID < out[j].JobID
	})
	return out, nil
}
