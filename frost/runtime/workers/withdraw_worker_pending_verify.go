package workers

import (
	"bytes"
	"fmt"
	"sort"

	"dex/frost/chain"
	"dex/frost/chain/btc"
	"dex/frost/chain/evm"
	"dex/frost/runtime/planning"
	"dex/frost/runtime/types"
	"dex/keys"
	"dex/pb"
	"dex/protocol"
	"dex/txverify"
	"google.golang.org/protobuf/proto"
)

type pendingSignatureContext struct {
	btc                        *btc.BTCTemplate
	signAlgo                   pb.SignAlgo
	hashes, operators, scripts [][]byte
	guardian                   []byte
}

                                                                              
                                                                              
                                                                             
func (w *WithdrawWorker) recoverValidPendingWithdrawCandidates(jobs []*planning.Job, candidates map[string][]*pb.FrostWithdrawSignedTx) error {
	networkID := types.NetworkChainID(w.stateReader)
	if networkID == 0 {
		return fmt.Errorf("withdraw network identity unavailable")
	}
	work := make(map[string]*planning.Job)
	verifiedCandidates := make(map[string][]*pb.FrostWithdrawSignedTx)
	contexts := make(map[string]*pendingSignatureContext)
	keySet := make(map[string]bool)
	for _, job := range jobs {
		if job == nil {
			continue
		}
		if _, exists := contexts[job.JobID]; exists {
			continue
		}
		for _, tx := range candidates[job.JobID] {
			if pendingWithdrawMatchesJob(tx, job) && txverify.Verify(&pb.AnyTx{Content: &pb.AnyTx_FrostWithdrawSignedTx{FrostWithdrawSignedTx: tx}}, networkID) == nil {
				work[job.JobID] = job
				verifiedCandidates[job.JobID] = append(verifiedCandidates[job.JobID], tx)
			}
		}
		if work[job.JobID] == nil {
			continue
		}
		ctx := &pendingSignatureContext{}
		if isBTCChain(job.Chain) {
			template, err := w.parseBTCTemplate(job)
			if err != nil {
				return err
			}
			ctx.btc = template
			if !bytes.Equal(template.TemplateHash(), job.TemplateHash) || template.VaultID != job.VaultID || template.KeyEpoch != job.KeyEpoch {
				return fmt.Errorf("pending BTC claim template mismatch")
			}
			for _, input := range template.Inputs {
				keySet[keys.KeyFrostBtcUtxo(job.VaultID, input.TxID, input.Vout)] = true
			}
		}
		contexts[job.JobID] = ctx
		keySet[keys.KeyFrostVaultConfig(chain.NormalizeChain(job.Chain), 0)] = true
		keySet[keys.KeyFrostVaultState(chain.NormalizeChain(job.Chain), job.VaultID)] = true
	}
	if len(work) == 0 {
		return nil
	}
	stateKeys := make([]string, 0, len(keySet))
	for k := range keySet {
		stateKeys = append(stateKeys, k)
	}
	sort.Strings(stateKeys)
	states, err := workerGetMany(w.stateReader, stateKeys)
	if err != nil {
		return err
	}
	ids := make([]string, 0, len(work))
	for id := range work {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	                                                                          
	                                                                            
	for _, id := range ids {
		job, ctx := work[id], contexts[id]
		name := chain.NormalizeChain(job.Chain)
		var cfg pb.FrostVaultConfig
		var vault pb.FrostVaultState
		cfgRaw, vaultRaw := states[keys.KeyFrostVaultConfig(name, 0)], states[keys.KeyFrostVaultState(name, job.VaultID)]
		if len(cfgRaw) == 0 || len(vaultRaw) == 0 || proto.Unmarshal(cfgRaw, &cfg) != nil || proto.Unmarshal(vaultRaw, &vault) != nil || chain.NormalizeChain(cfg.Chain) != name || chain.NormalizeChain(vault.Chain) != name || vault.VaultId != job.VaultID || vault.KeyEpoch != job.KeyEpoch {
			return fmt.Errorf("pending signature finalized context unavailable")
		}
		spec, ok := types.ResolveVaultSpec(&cfg, job.VaultID)
		if !ok {
			return fmt.Errorf("pending signature vault spec unavailable")
		}
		ctx.guardian = spec.GuardianPubkey
		ctx.signAlgo = vault.SignAlgo
		if ctx.btc != nil {
			if vault.SignAlgo != pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_BIP340 || spec.SignAlgo != pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_BIP340 {
				return fmt.Errorf("pending BTC signature algorithm mismatch")
			}
			ctx.scripts = make([][]byte, len(ctx.btc.Inputs))
			tweaks := make([][]byte, len(ctx.btc.Inputs))
			for i, input := range ctx.btc.Inputs {
				var utxo pb.FrostUtxo
				raw := states[keys.KeyFrostBtcUtxo(job.VaultID, input.TxID, input.Vout)]
				if len(raw) == 0 || proto.Unmarshal(raw, &utxo) != nil || len(utxo.ScriptPubkey) == 0 {
					return fmt.Errorf("pending BTC input context unavailable")
				}
				ctx.scripts[i], tweaks[i] = utxo.ScriptPubkey, utxo.Tweak
			}
			ctx.hashes, ctx.operators, err = prepareBTCDualSignatureContext(ctx.btc, vault.GroupPubkey, ctx.guardian, ctx.scripts, tweaks)
			if err != nil {
				return err
			}
		} else {
			if !protocol.IsAccountSignAlgo(spec.SignAlgo) || vault.SignAlgo != spec.SignAlgo {
				return fmt.Errorf("pending account signature algorithm mismatch")
			}
			template, e := evm.FromJSON(job.TemplateData)
			if e != nil {
				return e
			}
			var operator, guardian []byte
			switch spec.SignAlgo {
			case pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128:
				operator, e = evm.CanonicalBN128PublicKey(vault.GroupPubkey)
				if e != nil {
					return e
				}
				guardian, e = evm.CanonicalBN128PublicKey(spec.GuardianPubkey)
				if e != nil {
					return e
				}
			case pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_EVM:
				operator, e = evm.CanonicalEVMSecp256k1PublicKey(vault.GroupPubkey)
				if e != nil {
					return e
				}
				guardian, e = evm.CanonicalEVMSecp256k1PublicKey(spec.GuardianPubkey)
				if e != nil {
					return e
				}
			default:
				return fmt.Errorf("pending account signature algorithm mismatch")
			}
			if spec.AuthorityProtocol != protocol.AuthorityProtocolForAlgo(spec.SignAlgo) || template.AuthorityProtocol != spec.AuthorityProtocol || !bytes.Equal(template.GuardianPubkey, guardian) || bytes.Equal(operator, guardian) || template.VaultID != job.VaultID || template.KeyEpoch != job.KeyEpoch || !bytes.Equal(template.TemplateHash(), job.TemplateHash) {
				return fmt.Errorf("pending account signature context mismatch")
			}
			hash, e := template.SigningHash()
			if e != nil {
				return e
			}
			ctx.hashes = [][]byte{hash}
			ctx.operators = [][]byte{operator}
			ctx.guardian = guardian
		}
	}
	for _, id := range ids {
		job, ctx := work[id], contexts[id]
		list := verifiedCandidates[id]
		sort.Slice(list, func(i, j int) bool { return list[i].GetBase().GetTxId() < list[j].GetBase().GetTxId() })
		for _, tx := range list {
			if !pendingWithdrawMatchesJob(tx, job) {
				continue
			}
			if ctx.btc != nil {
				if len(tx.ScriptPubkeys) != len(ctx.scripts) || len(tx.InputSigs) != len(ctx.scripts) || len(tx.SignedPackageBytes) != 64*len(ctx.scripts) {
					continue
				}
				match := true
				for i, script := range ctx.scripts {
					if len(tx.InputSigs[i]) != 64 || !bytes.Equal(tx.ScriptPubkeys[i], script) || !bytes.Equal(tx.SignedPackageBytes[i*64:(i+1)*64], tx.InputSigs[i]) {
						match = false
						break
					}
				}
				if !match || verifyPreparedBTCDualSignatures(ctx.hashes, ctx.operators, ctx.guardian, tx.InputSigs, tx.GuardianSigs) != nil {
					continue
				}
			} else {
				sigSize := protocol.AccountSignatureSize(ctx.signAlgo)
				if sigSize == 0 || len(tx.SignedPackageBytes) != sigSize || len(tx.GuardianSigs) != 1 || len(tx.GuardianSigs[0]) != sigSize {
					continue
				}
				operatorOK, e, p := verifySignatureWithRecover(ctx.signAlgo, ctx.operators[0], ctx.hashes[0], tx.SignedPackageBytes)
				if !operatorOK || e != nil || p != nil {
					continue
				}
				guardianOK, e, p := verifySignatureWithRecover(ctx.signAlgo, ctx.guardian, ctx.hashes[0], tx.GuardianSigs[0])
				if !guardianOK || e != nil || p != nil {
					continue
				}
			}
			w.rememberWithdrawSignedTx(tx)
			break
		}
	}
	return nil
}
