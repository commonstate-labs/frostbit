package runtime

import (
	"bytes"
	"fmt"
	"strconv"
	"testing"

	"dex/frost/chain"
	"dex/frost/chain/evm"
	"dex/frost/guardian"
	"dex/frost/runtime/planning"
	"dex/frost/runtime/roast"
	"dex/frost/runtime/types"
	"dex/keys"
	"dex/pb"
	"dex/protocol"

	"google.golang.org/protobuf/proto"
)

type formalFailoverSigningFixture struct {
	reader   *formalNetworkSigningReader
	env      *roast.Envelope
	request  guardian.Request
	messages [][]byte
	job      *pb.FrostWithdrawJobState
	vault    *pb.FrostVaultState
	cfg      *pb.FrostVaultConfig
}

type formalNetworkSigningReader struct {
	*signingValidatorCountingReader
	network uint64
}

func (r *formalNetworkSigningReader) NetworkChainID() uint64 { return r.network }

                                                                             
type formalCapabilitylessReader struct{ source ChainStateReader }

func (r formalCapabilitylessReader) Get(k string) ([]byte, bool, error) { return r.source.Get(k) }
func (r formalCapabilitylessReader) Scan(p string, fn func(string, []byte) bool) error {
	return r.source.Scan(p, fn)
}

func formalFailoverSigningForNetwork(t *testing.T, name string, network uint64) formalFailoverSigningFixture {
	depositDomain := network
	if name == "btc" {
		depositDomain = 0
	}
	return formalFailoverSigningWithDomains(t, name, network, depositDomain)
}

func formalFailoverSigningWithDomains(t *testing.T, name string, network, depositDomain uint64) formalFailoverSigningFixture {
	t.Helper()
	var r *signingValidatorCountingReader
	var env *roast.Envelope
	var messages [][]byte
	var oldJobID string
	lockKey := ""
	if name == "btc" {
		f := newBTCSigningValidatorFixture(t)
		r, env, messages, oldJobID, lockKey = f.reader, f.env, f.messages, f.jobID, f.lockKey
	} else {
		f := newEVMSigningValidatorFixture(t)
		r, env, messages, oldJobID = f.reader, f.env, f.messages, f.jobID
	}
	var job pb.FrostWithdrawJobState
	var cfg pb.FrostVaultConfig
	var vault pb.FrostVaultState
	for _, v := range []struct {
		key string
		msg proto.Message
	}{
		{keys.KeyFrostWithdrawJob(oldJobID), &job}, {keys.KeyFrostVaultConfig(name, 0), &cfg}, {keys.KeyFrostVaultState(name, env.VaultID), &vault},
	} {
		if e := proto.Unmarshal(r.data[v.key], v.msg); e != nil {
			t.Fatal(e)
		}
	}
	oldID := job.JobId
	cfg.DepositDexChainId = depositDomain
	cfg.SignAlgo = env.SignAlgo
	cfg.AuthorityProtocol = 3
	cfg.VaultCount = env.VaultID + 1
	vault.SignAlgo = env.SignAlgo
	vault.Status = "ACTIVE"
	vault.CommitteeMembers = []string{"node-a", "node-b", "node-c", "node-d"}
	formalGuardianPut(t, r.data, keys.KeyFrostVaultConfig(name, 0), &cfg)
	formalGuardianPut(t, r.data, keys.KeyFrostVaultState(name, env.VaultID), &vault)
	if name != "btc" {
		params, first, e := planning.BuildAccountTemplateParams(r, name, "", env.VaultID, env.Epoch, job.WithdrawIds, nil)
		if e != nil {
			t.Fatal(e)
		}
		canonical, e := evm.NewEVMAdapter(name, cfg.EvmChainId).BuildWithdrawTemplate(params)
		if e != nil {
			t.Fatal(e)
		}
		job.FirstSeq = first
		job.TemplateHash = canonical.TemplateHash
		job.TemplateData = canonical.TemplateData
		messages = canonical.SigHashes
	}
	job.JobId = chain.ComputeWithdrawJobID(name, job.Asset, job.VaultId, job.FirstSeq, job.TemplateHash, job.KeyEpoch)
	job.ClaimHeight = 100
	delete(r.data, keys.KeyFrostWithdrawJob(oldID))
	formalGuardianPut(t, r.data, keys.KeyFrostWithdrawJob(job.JobId), &job)
	if lockKey != "" {
		r.data[lockKey] = []byte(job.JobId)
	}
	if name != "btc" {
		r.data[keys.KeyFrostWithdrawActiveVaultJob(name, env.VaultID)] = []byte(job.JobId)
		for _, id := range job.WithdrawIds {
			var w pb.FrostWithdrawState
			if e := proto.Unmarshal(r.data[keys.KeyFrostWithdraw(id)], &w); e != nil {
				t.Fatal(e)
			}
			w.JobId = job.JobId
			formalGuardianPut(t, r.data, keys.KeyFrostWithdraw(id), &w)
		}
	}
	r.data[keys.KeyLatestHeight()] = []byte("100")
	env.SessionID, _ = chain.WithdrawSigningSessionID(job.JobId, 0)
	leader, _ := chain.WithdrawCoordinatorAtRound(job.JobId, job.KeyEpoch, vault.CommitteeMembers, 0)
	env.From = roast.NodeID(leader)
	r.getCount, r.batchCount, r.scanCount = 0, 0, 0
	return formalFailoverSigningFixture{reader: &formalNetworkSigningReader{signingValidatorCountingReader: r, network: network}, env: env, messages: messages, job: &job, vault: &vault, cfg: &cfg,
		request: guardian.Request{Chain: name, VaultID: env.VaultID, Epoch: env.Epoch, JobID: env.SessionID, TemplateHash: append([]byte(nil), job.TemplateHash...)}}
}

func TestFormalWithdrawFailoverSigningAndGuardianRoundDifferential(t *testing.T) {
	for _, network := range []uint64{protocol.Local20ChainID, protocol.ProductionChainID} {
		for _, name := range []string{"btc", "eth"} {
			R := chain.WithdrawCoordinatorRoundBlocks
			for _, delta := range []uint64{0, R - 1, R, R + 1, 2*R - 1, 2 * R, 3*R - 1, 3 * R, 4 * R, 10 * R} {
				t.Run(fmt.Sprintf("net=%d/%s/delta=%d", network, name, delta), func(t *testing.T) {
					f := formalFailoverSigningForNetwork(t, name, network)
					f.reader.data[keys.KeyLatestHeight()] = []byte(strconv.FormatUint(100+delta, 10))
					for _, r := range []uint64{0, 1, 2, 3, 4, 10, 11} {
						f.env.SessionID, _ = chain.WithdrawSigningSessionID(f.job.JobId, r)
						leader, _ := chain.WithdrawCoordinatorAtRound(f.job.JobId, f.job.KeyEpoch, f.vault.CommitteeMembers, r)
						f.env.From = roast.NodeID(leader)
						f.request.JobID = f.env.SessionID
						want := r == delta/R
						if e := newSigningRequestValidator(f.reader)(f.env, f.messages); (e == nil) != want {
							t.Fatalf("participant r=%d want=%t err=%v", r, want, e)
						}
						intent, e := ResolveGuardianIntent(f.reader, f.request)
						if (e == nil) != want {
							t.Fatalf("guardian r=%d want=%t err=%v", r, want, e)
						}
						if want && !sameSigningMatrix(intent.Messages, f.messages) {
							t.Fatal("attempt changed canonical messages")
						}
					}
					if f.reader.scanCount != 0 {
						t.Fatal("round lookup scanned state")
					}
				})
			}
		}
	}
}

func TestFormalWithdrawFailoverSigningScopeAndGate(t *testing.T) {
	for _, network := range []uint64{protocol.Local20ChainID, protocol.ProductionChainID} {
		for _, name := range []string{"btc", "eth"} {
			for _, mutation := range []string{"bare", "wrong-leader", "wrong-job", "wrong-chain", "wrong-epoch", "wrong-vault", "wrong-message", "not-claimed", "future-anchor", "missing-height", "height-zero", "other-network", "unknown-network", "malformed-round"} {
				t.Run(fmt.Sprintf("net=%d/%s/%s", network, name, mutation), func(t *testing.T) {
					f := formalFailoverSigningForNetwork(t, name, network)
					switch mutation {
					case "bare":
						f.env.SessionID = f.job.JobId
					case "wrong-leader":
						f.env.From = "outsider"
					case "wrong-job":
						f.env.SessionID, _ = chain.WithdrawSigningSessionID(fmt.Sprintf("%064x", 1), 0)
					case "wrong-chain":
						f.env.Chain = "bnb"
					case "wrong-epoch":
						f.env.Epoch++
					case "wrong-vault":
						f.env.VaultID++
					case "wrong-message":
						f.messages = [][]byte{bytes.Repeat([]byte{1}, 32)}
					case "not-claimed":
						f.job.Status = "QUEUED"
						formalGuardianPut(t, f.reader.data, keys.KeyFrostWithdrawJob(f.job.JobId), f.job)
					case "future-anchor":
						f.job.ClaimHeight = 101
						formalGuardianPut(t, f.reader.data, keys.KeyFrostWithdrawJob(f.job.JobId), f.job)
					case "missing-height":
						delete(f.reader.data, keys.KeyLatestHeight())
					case "height-zero":
						f.reader.data[keys.KeyLatestHeight()] = []byte("0")
					case "other-network":
						f.reader.network = 99999
					case "unknown-network":
						f.reader.network = 0
					case "malformed-round":
						f.env.SessionID = "withdraw_" + f.job.JobId + "_r00"
					}
					if e := newSigningRequestValidator(f.reader)(f.env, f.messages); e == nil {
						t.Fatal("mutated signing authority accepted")
					}
				})
			}
		}
	}
}

func TestFormalWithdrawFailoverTrustedNetworkIsIndependentOfDepositDomain(t *testing.T) {
	for _, name := range []string{"btc", "eth"} {
		deposits := []uint64{0, 50120, 51025, 99999}
		if name == "eth" {
			deposits = deposits[1:]
		}                                                   
		for _, network := range []uint64{0, 50120, 51025, 99999} {
			for _, deposit := range deposits {
				t.Run(fmt.Sprintf("%s/network=%d/deposit=%d", name, network, deposit), func(t *testing.T) {
					f := formalFailoverSigningWithDomains(t, name, network, deposit)
					want := network == protocol.Local20ChainID || network == protocol.ProductionChainID
					if err := newSigningRequestValidator(f.reader)(f.env, f.messages); (err == nil) != want {
						t.Fatalf("participant selected deposit domain: want=%t err=%v", want, err)
					}
					intent, err := ResolveGuardianIntent(f.reader, f.request)
					if (err == nil) != want {
						t.Fatalf("guardian selected deposit domain: want=%t err=%v", want, err)
					}
					if want && !sameSigningMatrix(intent.Messages, f.messages) {
						t.Fatal("network binding changed signed intent")
					}
					prefetched := signingPrefetchReader{ChainStateReader: f.reader, values: map[string][]byte{}}
					if types.NetworkChainID(prefetched) != network {
						t.Fatal("prefetch wrapper lost or invented network identity")
					}
					if err := newSigningRequestValidator(prefetched)(f.env, f.messages); (err == nil) != want {
						t.Fatalf("prefetch changed gate: %v", err)
					}
					withoutCapability := formalCapabilitylessReader{source: f.reader}
					if err := newSigningRequestValidator(withoutCapability)(f.env, f.messages); err == nil {
						t.Fatal("missing identity authorized participant session")
					}
					if _, err := ResolveGuardianIntent(withoutCapability, f.request); err == nil {
						t.Fatal("missing identity authorized Guardian intent")
					}
				})
			}
		}
	}
}
