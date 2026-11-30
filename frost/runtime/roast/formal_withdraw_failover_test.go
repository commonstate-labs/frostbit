package roast

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"dex/frost/chain"
	"dex/frost/runtime/session"
	"dex/logs"
	"dex/pb"
)

func TestFormalWithdrawFailoverExpiredSignRequestNeverResendsShare(t *testing.T) {
	for _, state := range []ParticipantSessionState{ParticipantStateNonceGenerated, ParticipantStateShareGenerated, ParticipantStateComplete} {
		messenger := &recordingMessenger{}
		p := NewParticipant("node-a", messenger, &fixedCommitteeVaultProvider{committee: []SignerInfo{{ID: "node-a", Index: 0, Weight: 1}}}, &mockCryptoFactory{}, nil, nil, logs.NewNodeLogger("formal-withdraw-expired", 0))
		id, _ := chain.WithdrawSigningSessionID(strings.Repeat("a", 64), 0)
		p.sessions[id] = &ParticipantSession{JobID: id, VaultID: 1, Chain: "btc", KeyEpoch: 1, SignAlgo: pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_BIP340, Messages: [][]byte{{1}}, AggregatedNonces: []byte{2}, State: state, GeneratedShares: [][]byte{bytes.Repeat([]byte{0x42}, 32)}}
		expired := errors.New("finalized height moved to next coordinator attempt")
		calls := 0
		p.SetSigningRequestValidator(func(*Envelope, [][]byte) error { calls++; return expired })
		env := &Envelope{SessionID: id, Kind: "SignRequest", From: "node-a", Chain: "btc", VaultID: 1, Epoch: 1, SignAlgo: pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_BIP340, Payload: encodeRoastRequestPayload([][]byte{{1}}, []byte{2})}
		if e := p.HandleRoastSignRequest(env); !errors.Is(e, expired) {
			t.Fatalf("state=%v err=%v", state, e)
		}
		if calls != 1 || messenger.sendCount("SigShare") != 0 {
			t.Fatalf("state=%v validator=%d shares=%d", state, calls, messenger.sendCount("SigShare"))
		}
	}
}

func TestFormalWithdrawFailoverAttemptNonceBurnSurvivesRestart(t *testing.T) {
	backing := session.NewMemoryNonceStore()
	provider := &fixedCommitteeVaultProvider{committee: []SignerInfo{{ID: "node-a", Index: 0, Weight: 1}}}
	p := newDeterministicParticipant(t, session.NewSessionStore(backing), provider, 11, 22)
	p.SetSigningRequestValidator(func(*Envelope, [][]byte) error { return nil })
	firstID, _ := chain.WithdrawSigningSessionID(strings.Repeat("a", 64), 0)
	secondID, _ := chain.WithdrawSigningSessionID(strings.Repeat("a", 64), 1)
	first := nonceRequest(firstID, []byte("canonical-withdrawal-message"))
	if e := p.HandleRoastNonceRequest(first); e != nil {
		t.Fatal(e)
	}
	p.CloseSession(firstID)
	messenger := &recordingMessenger{}
	restarted := newDeterministicParticipantWithMessenger(t, session.NewSessionStore(backing), provider, messenger, 11, 33)
	restarted.SetSigningRequestValidator(func(*Envelope, [][]byte) error { return nil })
	if e := restarted.HandleRoastNonceRequest(nonceRequest(secondID, []byte("canonical-withdrawal-message"))); !errors.Is(e, session.ErrNonceAlreadyBound) {
		t.Fatalf("reused scalar across attempt/restart: %v", e)
	}
	if messenger.sendCount("NonceCommit") != 0 {
		t.Fatal("burned scalar emitted commitment in new attempt")
	}
}

func TestFormalWithdrawFailoverNonceBindingRetainsAttemptIdentity(t *testing.T) {
	first, _ := chain.WithdrawSigningSessionID(strings.Repeat("a", 64), 0)
	second, _ := chain.WithdrawSigningSessionID(strings.Repeat("a", 64), 1)
	message := []byte("same canonical authorized withdrawal")
	a := nonceBindingContext(first, 0, nonceRoleHiding, message)
	b := nonceBindingContext(second, 0, nonceRoleHiding, message)
	if bytes.Equal(a, b) {
		t.Fatal("different coordinator attempts share nonce binding domain")
	}
}
