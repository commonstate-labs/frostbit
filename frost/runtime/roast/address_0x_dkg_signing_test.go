package roast_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"dex/frost/ceremony"
	"dex/frost/chain"
	"dex/frost/chain/btc"
	"dex/frost/chain/evm"
	"dex/frost/runtime/adapters"
	"dex/frost/runtime/roast"
	"dex/frost/runtime/session"
	"dex/frost/runtime/types"
	"dex/frost/security"
	"dex/logs"
	"dex/pb"
	"dex/utils"

	"github.com/btcsuite/btcd/btcec/v2"
	"github.com/btcsuite/btcd/btcec/v2/ecdsa"
	gethcrypto "github.com/ethereum/go-ethereum/crypto"
)

const addressTestThreshold = 3

type addressTestNode struct {
	identity   *btcec.PrivateKey
	encryption *btcec.PrivateKey
}

                                                                              
                                                                                 
func TestEthereumAddressDKGToROAST(t *testing.T) {
	ids := make([]string, 0, 4)
	nodes := make(map[string]addressTestNode, 4)
	for i := 0; i < 4; i++ {
		identity := newAddressTestKey(t)
		encryption := newAddressTestKey(t)
		id, err := utils.DeriveDexAddress(identity)
		if err != nil || !utils.IsDexAddress(id) {
			t.Fatalf("derive canonical identity: %q, %v", id, err)
		}
		if want := strings.ToLower(gethcrypto.PubkeyToAddress(*identity.PubKey().ToECDSA()).Hex()); id != want {
			t.Fatalf("derive Ethereum identity: got %q, want %q", id, want)
		}
		ids = append(ids, id)
		nodes[id] = addressTestNode{identity: identity, encryption: encryption}
	}
	if len(nodes) != len(ids) {
		t.Fatal("distinct node keys did not yield distinct 0x identities")
	}

	slices.Sort(ids)
	plan, results := runAddressTestCeremony(t, ids, nodes)
	for i, vault := range plan.Vaults {
		t.Run(vault.Chain, func(t *testing.T) {
			verifier := btc.NewBTCAdapter("regtest").VerifySignature
			if vault.Chain == "eth" {
				verifier = evm.NewETHAdapter().VerifySignature
			}
			runAddressTestROAST(t, plan, i, results, nodes, verifier)
		})
	}
}

func newAddressTestKey(t *testing.T) *btcec.PrivateKey {
	t.Helper()
	key, err := btcec.NewPrivateKey()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(key.Zero)
	return key
}

func runAddressTestCeremony(t *testing.T, ids []string, nodes map[string]addressTestNode) (*ceremony.Plan, map[string]*ceremony.Result) {
	t.Helper()
	peerDigest := sha256.Sum256([]byte("test peers:" + strings.Join(ids, ",")))
	configDigest := sha256.Sum256([]byte("test BTC and ETH vaults: 0x"))
	plan := &ceremony.Plan{
		Version: ceremony.Version, ID: "test-0x-address", NetworkChainID: 77702,
		PeerManifestDigest: peerDigest[:], FrostConfigDigest: configDigest[:], Epoch: 1, Threshold: addressTestThreshold,
		Vaults: []ceremony.Vault{
			{Chain: "btc", SignAlgo: chain.SignAlgoBTC, Committee: ids},
			{Chain: "eth", SignAlgo: chain.SignAlgoETH, Committee: ids},
		},
	}
	for i, id := range ids {
		node := nodes[id]
		plan.Participants = append(plan.Participants, ceremony.Participant{
			ID: id, Index: uint64(i), PublicKey: node.identity.PubKey().SerializeCompressed(),
			EncryptionPublicKey: node.encryption.PubKey().SerializeCompressed(),
		})
	}
	registrationContext, err := ceremony.RegistrationContextDigest(plan)
	if err != nil {
		t.Fatal(err)
	}
	for _, participant := range plan.Participants {
		registration := ceremony.Registration{
			Version: ceremony.Version, ContextDigest: registrationContext,
			ParticipantID: participant.ID, EncryptionPublicKey: participant.EncryptionPublicKey,
		}
		digest, err := ceremony.RegistrationDigest(&registration)
		if err != nil {
			t.Fatal(err)
		}
		registration.Signature = ecdsa.SignCompact(nodes[participant.ID].identity, digest, true)[1:]
		plan.Registrations = append(plan.Registrations, registration)
	}
	if err := ceremony.ValidatePlan(plan); err != nil {
		t.Fatal(err)
	}
	packages := make([]*ceremony.Round1Package, 0, len(ids))
	for _, participant := range plan.Participants {
		pkg, err := ceremony.Round1(plan, participant.ID)
		if err != nil {
			t.Fatal(err)
		}
		digest, err := ceremony.Round1PackageDigest(plan, pkg)
		if err != nil {
			t.Fatal(err)
		}
		                                                                            
		pkg.Signature = ecdsa.SignCompact(nodes[participant.ID].identity, digest, true)[1:]
		if !ceremony.IsCanonicalIdentitySignature(pkg.Signature) || !utils.VerifyECDSASignature(participant.PublicKey, digest, pkg.Signature) {
			t.Fatalf("dealer authentication failed for %s", participant.ID)
		}
		packages = append(packages, pkg)
	}
	results := make(map[string]*ceremony.Result, len(ids))
	for _, id := range ids {
		result, err := ceremony.Finalize(plan, id, nodes[id].encryption.Serialize(), packages)
		if err != nil {
			t.Fatalf("finalize DKG for %s: %v", id, err)
		}
		if result.ParticipantID != id || len(result.Vaults) != len(plan.Vaults) {
			t.Fatalf("invalid DKG result for %s", id)
		}
		results[id] = result
	}
	return plan, results
}

type addressTestVault struct {
	committee []roast.SignerInfo
	groupKey  []byte
	epoch     uint64
}

func (v *addressTestVault) VaultCommittee(string, uint32, uint64) ([]roast.SignerInfo, error) {
	return v.committee, nil
}

func (v *addressTestVault) VaultGroupPubkey(string, uint32, uint64) ([]byte, error) {
	return v.groupKey, nil
}

func (v *addressTestVault) VaultCurrentEpoch(string, uint32) uint64 { return v.epoch }
func (v *addressTestVault) CalculateThreshold(string, uint32) (int, error) {
	return addressTestThreshold, nil
}

type addressTestTransport struct {
	nodes map[string]addressTestNode
	wire  chan *pb.FrostEnvelope
}

func (m *addressTestTransport) Send(to roast.NodeID, msg *types.RoastEnvelope) error {
	wire, err := roast.PBEnvelopeFromRoast(&roast.Envelope{
		SessionID: msg.SessionID, Kind: msg.Kind, From: msg.From, Chain: msg.Chain,
		VaultID: msg.VaultID, SignAlgo: pb.SignAlgo(msg.SignAlgo), Epoch: msg.Epoch, Round: msg.Round,
		Payload: msg.Payload, Tweaks: msg.Tweaks,
	})
	if err != nil {
		return err
	}
	wire.To = string(to)
	if err := security.SignFrostEnvelope(m.nodes[wire.From].identity.ToECDSA(), wire); err != nil {
		return err
	}
	select {
	case m.wire <- wire:
		return nil
	default:
		return errors.New("test transport queue full")
	}
}

func (m *addressTestTransport) Broadcast(peers []roast.NodeID, msg *types.RoastEnvelope) error {
	for _, peer := range peers {
		if err := m.Send(peer, msg); err != nil {
			return err
		}
	}
	return nil
}

func runAddressTestROAST(t *testing.T, plan *ceremony.Plan, vaultIndex int, results map[string]*ceremony.Result, nodes map[string]addressTestNode, verify func([]byte, []byte, []byte) (bool, error), offlinePrimary ...bool) {
	t.Helper()
	vault := plan.Vaults[vaultIndex]
	first := results[vault.Committee[0]]
	provider := &addressTestVault{groupKey: first.Vaults[vaultIndex].RawGroupPubkey, epoch: plan.Epoch}
	transport := &addressTestTransport{nodes: nodes, wire: make(chan *pb.FrostEnvelope, 24)}
	factory := adapters.NewDefaultCryptoExecutorFactory()
	logger := logs.NewNodeLogger("address-dkg-test", 32)
	participants := make(map[roast.NodeID]*roast.Participant, len(vault.Committee))
	job := "test-" + plan.ID + "-" + vault.Chain
	absent := ""
	if len(offlinePrimary) > 0 && offlinePrimary[0] {
		canonical := fmt.Sprintf("%x", sha256.Sum256([]byte(job)))
		absent, _ = chain.WithdrawCoordinatorAtRound(canonical, plan.Epoch, vault.Committee, 0)
		var err error
		job, err = chain.WithdrawSigningSessionID(canonical, 1)
		if err != nil {
			t.Fatal(err)
		}
	}
	digest := sha256.Sum256([]byte("FrostBit local DKG signature test only: " + job))

	for i, id := range vault.Committee {
		result := results[id]
		share := result.Vaults[vaultIndex]
		if !bytes.Equal(result.TranscriptDigest, first.TranscriptDigest) || !bytes.Equal(share.RawGroupPubkey, provider.groupKey) ||
			!slices.Equal(share.Committee, vault.Committee) || share.SignerIndex != uint32(i+1) || len(share.LocalShare) != 32 {
			t.Fatalf("inconsistent DKG output for %s", id)
		}
		nodeID := roast.NodeID(id)
		provider.committee = append(provider.committee, roast.SignerInfo{ID: nodeID, Index: share.SignerIndex - 1})
		participant := roast.NewParticipant(nodeID, transport, provider, factory, nil, nil, logger)
		participant.SetShare(vault.Chain, vault.VaultID, plan.Epoch, share.LocalShare)
		if absent != "" {
			participant.SetSigningRequestValidator(func(env *roast.Envelope, messages [][]byte) error {
				if env.SessionID != job || len(messages) != 1 || !bytes.Equal(messages[0], digest[:]) {
					return errors.New("test finalized attempt mismatch")
				}
				return nil
			})
		}

		participants[nodeID] = participant
		t.Cleanup(func() { participant.CloseSession(job) })
	}

	timeout := 8 * time.Second
	if absent != "" {
		timeout = 35 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	var coordinator *roast.Coordinator
	for _, candidate := range provider.committee {
		coord := roast.NewCoordinator(candidate.ID, transport, provider, factory, logger)
		err := coord.StartSession(ctx, &roast.StartSessionParams{
			JobID: job, Chain: vault.Chain, VaultID: vault.VaultID, KeyEpoch: plan.Epoch,
			SignAlgo: vault.SignAlgo, Messages: [][]byte{digest[:]}, Threshold: addressTestThreshold,
		})
		if errors.Is(err, roast.ErrCoordinatorNotLeader) {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		coordinator = coord
		break
	}
	if coordinator == nil {
		t.Fatal("no elected coordinator")
	}
	defer coordinator.CloseSession(job)
	signSession := coordinator.GetSession(job)
	check := time.NewTicker(5 * time.Millisecond)
	defer check.Stop()
	signers := make(map[string]bool)
	for signSession.GetState() != session.SignSessionStateComplete {
		select {
		case <-ctx.Done():
			t.Fatalf("ROAST timed out in state %v with %d signing participants", signSession.GetState(), len(signers))
		case <-check.C:
			if signSession.GetState() == session.SignSessionStateFailed {
				t.Fatal("ROAST failed")
			}
		case wire := <-transport.wire:
			                                                             
			if wire.To == absent || wire.From == absent {
				continue
			}
			if !security.VerifyFrostEnvelope(nodes[wire.From].identity.PubKey().ToECDSA(), wire) {
				t.Fatal("ROAST envelope signature invalid")
			}
			envelope, err := roast.EnvelopeFromPB(wire)
			if err != nil {
				t.Fatal(err)
			}
			participant := participants[roast.NodeID(wire.To)]
			switch envelope.Kind {
			case "NonceRequest":
				err = participant.HandleRoastNonceRequest(envelope)
			case "NonceCommit":
				err = coordinator.HandleRoastNonceCommit(envelope)
			case "SignRequest":
				err = participant.HandleRoastSignRequest(envelope)
			case "SigShare":
				                                                                         
				for signSession.GetState() == session.SignSessionStateCollectingNonces {
					select {
					case <-check.C:
					case <-ctx.Done():
						t.Fatal("coordinator did not start collecting shares")
					}
				}
				err = coordinator.HandleRoastSigShare(envelope)
				signers[wire.From] = true
				if len(signers) < addressTestThreshold && signSession.HasEnoughShares() {
					t.Fatal("coordinator reached threshold with fewer than three signers")
				}
			default:
				err = fmt.Errorf("unexpected ROAST envelope %q", envelope.Kind)
			}
			if err != nil {
				t.Fatalf("deliver %s: %v", envelope.Kind, err)
			}
		}
	}
	signatures, err := coordinator.GetFinalSignatures(job)
	if err != nil || len(signatures) != 1 || len(signers) != addressTestThreshold {
		t.Fatalf("expected one threshold signature from 3 of 4 members, got %d signatures, %d signers: %v", len(signatures), len(signers), err)
	}
	if absent != "" && signers[absent] {
		t.Fatal("offline coordinator supplied a signature")
	}
	signature := signatures[0]
	if valid, err := verify(provider.groupKey, digest[:], signature); err != nil || !valid {
		t.Fatalf("chain adapter rejected DKG group signature: %v", err)
	}
	wrongDigest := digest
	wrongDigest[0] ^= 1
	if valid, _ := verify(provider.groupKey, wrongDigest[:], signature); valid {
		t.Fatal("chain adapter accepted signature for a different digest")
	}
	corrupted := bytes.Clone(signature)
	corrupted[len(corrupted)-1] ^= 1
	if valid, _ := verify(provider.groupKey, digest[:], corrupted); valid {
		t.Fatal("chain adapter accepted a corrupted signature")
	}
	t.Logf("%s: authenticated DKG, 3-of-4 ROAST, chain adapter verification, wrong digest and signature mutation controls passed", vault.Chain)
}

                                                                           
                                                                          
func TestWithdrawFailoverROASTThreeOnlineWithoutOriginalCoordinator(t *testing.T) {
	ids := make([]string, 0, 4)
	nodes := make(map[string]addressTestNode, 4)
	for i := 0; i < 4; i++ {
		identity, encryption := newAddressTestKey(t), newAddressTestKey(t)
		id, err := utils.DeriveDexAddress(identity)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
		nodes[id] = addressTestNode{identity: identity, encryption: encryption}
	}
	slices.Sort(ids)
	plan, results := runAddressTestCeremony(t, ids, nodes)
	for i, vault := range plan.Vaults {
		t.Run(vault.Chain, func(t *testing.T) {
			verifier := btc.NewBTCAdapter("regtest").VerifySignature
			if vault.Chain == "eth" {
				verifier = evm.NewETHAdapter().VerifySignature
			}
			runAddressTestROAST(t, plan, i, results, nodes, verifier, true)
		})
	}
}
