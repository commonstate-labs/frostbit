package handlers

import (
	"bytes"
	"crypto/ecdsa"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"dex/config"
	"dex/consensus"
	"dex/frost/runtime/roast"
	"dex/frost/security"
	"dex/keys"
	"dex/liveness"
	"dex/pb"
	"dex/protocol"
	"dex/types"
	"dex/utils"
	"github.com/btcsuite/btcd/btcec/v2"
	"google.golang.org/protobuf/proto"
)

type minerCustodyNetworkStore struct{ *peerGateTestDB }

func (s minerCustodyNetworkStore) Set(key string, value []byte) {
	s.values[key] = append([]byte(nil), value...)
}
func (s minerCustodyNetworkStore) Del(key string) { delete(s.values, key) }

                                                                               
                                                                             
                                                                            
func TestMinerCustodyNetworkAcceptanceServingAfterExit(t *testing.T) {
	for _, scenario := range []struct{ chain, status string }{{"btc", "ACTIVE"}, {"btc", "DRAINING"}, {"eth", "ACTIVE"}, {"eth", "DRAINING"}} {
		for _, transport := range []string{"/frostmsg", "/frostmsgbatch"} {
			for _, trusted := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/%s/%s/trusted=%v", scenario.chain, scenario.status, transport, trusted), func(t *testing.T) {
					previous := GetFrostMsgVerifier()
					consensus.ClearNodePublicKeys()
					t.Cleanup(func() { SetFrostMsgVerifier(previous); consensus.ClearNodePublicKeys() })
					private, err := btcec.NewPrivateKey()
					if err != nil {
						t.Fatal(err)
					}
					public := private.PubKey().SerializeCompressed()
					address, err := utils.AddressFromSecp256k1PubKey(public)
					if err != nil {
						t.Fatal(err)
					}
					account := &pb.Account{Address: address, IsMiner: true, Ip: "192.0.2.7:6000", PublicKeys: &pb.PublicKeys{Keys: map[int32][]byte{int32(pb.SignAlgo_SIGN_ALGO_ECDSA_SECP256K1_DEX): public}}}
					store := minerCustodyNetworkStore{&peerGateTestDB{accounts: map[string]*pb.Account{address: account}, values: make(map[string][]byte)}}
					put := func(key string, message proto.Message) {
						t.Helper()
						raw, err := proto.Marshal(message)
						if err != nil {
							t.Fatal(err)
						}
						store.Set(key, raw)
					}
					put(keys.KeyFrostVaultState(scenario.chain, 0), &pb.FrostVaultState{Chain: scenario.chain, VaultId: 0, KeyEpoch: 1, GroupPubkey: public[1:], Status: scenario.status, CommitteeMembers: []string{address, "custodian-b", "custodian-c", "custodian-d"}, CommitteeThreshold: 3, ActiveSinceHeight: 1, NextCommitteeReviewHeight: 1 + protocol.VaultCommitteeTermBlocks})
					put(keys.KeyFrostWithdrawJob("claimed-before-exit"), &pb.FrostWithdrawJobState{JobId: "claimed-before-exit", Chain: scenario.chain, VaultId: 0, KeyEpoch: 1, Status: "CLAIMED", WithdrawIds: []string{"withdraw-before-exit"}})
					store.Set(keys.KeyFrostVaultAvailableBalance(scenario.chain, "asset", 0), []byte("100000"))
					tracker := liveness.NewTracker(liveness.DefaultConfig())
					if _, err := tracker.RegisterMinerAtHeight(store, address, protocol.MinMinerStakeRaw, 0); err != nil {
						t.Fatal(err)
					}
					calls := 0
					hm := newFrostHandlerTestManager(func(msg types.Message) error {
						var env pb.FrostEnvelope
						if err := proto.Unmarshal(msg.FrostPayload, &env); err != nil {
							return err
						}
						decoded, err := roast.EnvelopeFromPB(&env)
						if err != nil || decoded.SessionID != "claimed-before-exit" {
							return fmt.Errorf("invalid wire envelope: %v", err)
						}
						calls++
						return nil
					})
					SetFrostMsgVerifier(&FrostMsgVerifier{EnableSigVerify: true, EnableReplayGuard: true, ReplayGuard: security.NewSeqReplayGuard(1000), GetPublicKey: func(from string) (*ecdsa.PublicKey, error) {
						if from != address {
							return nil, fmt.Errorf("unexpected sender")
						}
						return private.PubKey().ToECDSA(), nil
					}})
					cfg := config.DefaultPeerGateConfig()
					cfg.UnknownRPS, cfg.UnknownBurst = 1000, 1000
					cfg.TrustedRPS, cfg.TrustedBurst = 1000, 1000
					pg := NewPeerGate(cfg, hm.Logger)
					t.Cleanup(pg.Stop)
					pg.SetDeps(tracker, store)
					hm.peerGate = pg
					next := hm.HandleFrostMsg
					if transport == "/frostmsgbatch" {
						next = hm.HandleFrostBatch
					}
					handler := pg.Middleware(transport, next)
					sequence := uint64(0)
					send := func(tamper bool) int {
						t.Helper()
						sequence++
						algo := pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_BIP340
						if scenario.chain == "eth" {
							algo = pb.SignAlgo_SIGN_ALGO_SCHNORR_ALT_BN128
						}
						env, err := roast.PBEnvelopeFromRoast(&roast.Envelope{SessionID: "claimed-before-exit", Kind: "NonceRequest", From: roast.NodeID(address), Chain: scenario.chain, VaultID: 0, Epoch: 1, SignAlgo: algo, Payload: []byte("request")})
						if err != nil {
							t.Fatal(err)
						}
						env.To, env.Seq = hm.address, sequence
						if err := security.SignFrostEnvelope(private.ToECDSA(), env); err != nil {
							t.Fatal(err)
						}
						if !security.VerifyFrostEnvelope(private.PubKey().ToECDSA(), env) {
							t.Fatal("test signature is invalid")
						}
						if tamper {
							env.Sig[0] ^= 1
						}
						body, err := proto.Marshal(env)
						if err != nil {
							t.Fatal(err)
						}
						if transport == "/frostmsgbatch" {
							body, err = proto.Marshal(&pb.FrostEnvelopeBatch{Envelopes: [][]byte{body}})
							if err != nil {
								t.Fatal(err)
							}
						}
						request := httptest.NewRequest(http.MethodPost, transport, bytes.NewReader(body))
						request.RemoteAddr = "192.0.2.7:12345"
						response := httptest.NewRecorder()
						handler(response, request)
						if transport == "/frostmsgbatch" && response.Code == http.StatusOK {
							var reply pb.FrostEnvelopeBatchReply
							if err := proto.Unmarshal(response.Body.Bytes(), &reply); err != nil || len(reply.Statuses) != 1 {
								t.Fatalf("invalid batch reply: %+v %v", &reply, err)
							}
							return int(reply.Statuses[0])
						}
						return response.Code
					}
					if trusted {
						if status := send(false); status != http.StatusOK || calls != 1 || !pg.isTrusted("192.0.2.7") {
							t.Fatalf("active control failed: status=%d calls=%d", status, calls)
						}
					}
					account.IsMiner = false
					if err := tracker.RemoveMiner(store, address, 10); err != nil {
						t.Fatal(err)
					}
					put(keys.KeyMinerExitRecord(address), &pb.MinerExitRecord{MinerAddress: address, RewardAddress: address, ExitHeight: 10})
					if tracker.GetMinerState(address) != int(liveness.StateFrozen) || !tracker.IsRegistered(address) || tracker.IsActiveOrProbation(address) {
						t.Fatal("fixture did not reproduce Frozen membership")
					}
					if pg.isPendingTransitionParticipant(address) {
						t.Fatal("unexpected active transition in ordinary serving term")
					}
					beforeCalls := calls
					if status := send(false); status != http.StatusOK {
						t.Fatalf("Frozen serving custodian with valid signature and CLAIMED withdrawal: HTTP %d, want 200", status)
					}
					if calls != beforeCalls+1 {
						t.Fatal("serving custodian was not dispatched")
					}
					                                                                
					                                                                 
					store.Del(keys.KeyFrostVaultState(scenario.chain, 0))
					transitionKey := keys.KeyFrostVaultTransition(scenario.chain, 0, 2)
					put(transitionKey, &pb.VaultTransitionState{Chain: scenario.chain, VaultId: 0, EpochId: 2, Lifecycle: "DRAINING", DkgStatus: "KEY_READY", OldCommitteeMembers: []string{address}})
					store.Set(keys.KeyFrostVaultTransitionActive(scenario.chain, 0, 2), []byte(transitionKey))
					beforeDraining := calls
					if status := send(false); status != http.StatusOK || calls != beforeDraining+1 {
						t.Fatalf("DRAINING control failed: HTTP %d calls=%d", status, calls)
					}
					if status := send(true); status != http.StatusForbidden {
						t.Fatalf("invalid signature admitted: HTTP %d", status)
					}
					t.Log("Frozen serving member and indexed DRAINING participant admitted; invalid signature rejected")
				})
			}
		}
	}
}
