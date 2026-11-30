package services

import (
	"bytes"
	"context"
	"crypto/sha256"
	"sync"
	"testing"
	"time"

	"dex/frost/chain"
	"dex/frost/runtime/types"
	"dex/keys"
	"dex/pb"
	"github.com/btcsuite/btcd/btcec/v2"
	"github.com/btcsuite/btcd/btcec/v2/schnorr"
	"google.golang.org/protobuf/proto"
)

type syncDualReader struct {
	mu   sync.RWMutex
	data map[string][]byte
}

func (r *syncDualReader) Get(k string) ([]byte, bool, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	v, ok := r.data[k]
	return v, ok, nil
}
func (r *syncDualReader) Set(k string, v []byte) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.data[k] = v
}
func (r *syncDualReader) Scan(string, func(string, []byte) bool) error { return nil }

func TestDualCustodyReadsAndPollsOnChainGuardianWithoutEndpoint(t *testing.T) {
	secret, _ := btcec.PrivKeyFromBytes([]byte{37})
	hash := sha256.Sum256([]byte("on-chain guardian poll test"))
	sig, err := schnorr.Sign(secret, hash[:])
	if err != nil {
		t.Fatal(err)
	}
	encoded := sig.Serialize()
	templateHash := bytes.Repeat([]byte{0x42}, 32)
	canonicalJobID := chain.ComputeWithdrawJobID("btc", "BTC", 0, 1, templateHash, 1)
	sessionID, err := chain.WithdrawSigningSessionID(canonicalJobID, 2)
	if err != nil {
		t.Fatal(err)
	}

	reader := &syncDualReader{data: map[string][]byte{}}
	cfgRaw, _ := proto.Marshal(&pb.FrostVaultConfig{Chain: "btc", GuardianPubkey: schnorr.SerializePubKey(secret.PubKey())})
	jobRaw, _ := proto.Marshal(&pb.FrostWithdrawJobState{JobId: canonicalJobID, TemplateHash: templateHash})
	reader.Set(keys.KeyFrostVaultConfig("btc", 0), cfgRaw)
	reader.Set(keys.KeyFrostWithdrawJob(canonicalJobID), jobRaw)

	inner := &formalDualInner{result: &types.SignedPackage{JobID: sessionID, Signatures: [][]byte{{1}}, TemplateHash: templateHash}}
	svc := NewDualCustodySigningService(inner, reader, nil)
	svc.pollInterval = 20 * time.Millisecond

	params := &types.SigningSessionParams{
		RequireGuardian: true,
		JobID:           sessionID,
		Chain:           "btc",
		VaultID:         0,
		KeyEpoch:        1,
		SignAlgo:        pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_BIP340,
		Messages:        [][]byte{hash[:]},
	}
	id, err := svc.StartSigningSession(context.Background(), params)
	if err != nil {
		t.Fatal(err)
	}

	                                                                                                 
	if res, err := svc.WaitForCompletion(context.Background(), id, 60*time.Millisecond); err == nil || res != nil {
		t.Fatalf("delivered without on-chain guardian signature: res=%+v err=%v", res, err)
	}

	                                                                  
	stateKey := keys.KeyFrostGuardianSignature("btc", 0, 1, canonicalJobID, templateHash)
	stateRaw, _ := proto.Marshal(&pb.FrostGuardianSignatureState{
		Chain:        "btc",
		VaultId:      0,
		KeyEpoch:     1,
		JobId:        canonicalJobID,
		TemplateHash: templateHash,
		Signatures:   [][]byte{encoded},
	})
	go func() {
		time.Sleep(50 * time.Millisecond)
		reader.Set(stateKey, stateRaw)
	}()

	res, err := svc.WaitForCompletion(context.Background(), id, 2*time.Second)
	if err != nil || res == nil || len(res.GuardianSignatures) != 1 || !bytes.Equal(res.GuardianSignatures[0], encoded) {
		t.Fatalf("failed to assemble on-chain guardian signature: res=%+v err=%v", res, err)
	}
}

func TestDualCustodyReadsOnChainMigrationGuardianAcrossRounds(t *testing.T) {
	secret, _ := btcec.PrivKeyFromBytes([]byte{41})
	hash := sha256.Sum256([]byte("on-chain migration intent"))
	sig, err := schnorr.Sign(secret, hash[:])
	if err != nil {
		t.Fatal(err)
	}
	encoded := sig.Serialize()
	templateHash := bytes.Repeat([]byte{0x55}, 32)
	migID := chain.MigrationID("btc", 0, 2)

	reader := &syncDualReader{data: map[string][]byte{}}
	cfgRaw, _ := proto.Marshal(&pb.FrostVaultConfig{Chain: "btc", GuardianPubkey: schnorr.SerializePubKey(secret.PubKey())})
	migRaw, _ := proto.Marshal(&pb.FrostVaultMigrationState{MigrationId: migID, Chain: "btc", VaultId: 0, OldEpoch: 1, NewEpoch: 2, TemplateHash: templateHash})
	sigRaw, _ := proto.Marshal(&pb.FrostGuardianSignatureState{Chain: "btc", VaultId: 0, KeyEpoch: 1, JobId: migID, TemplateHash: templateHash, Signatures: [][]byte{encoded}})
	reader.Set(keys.KeyFrostVaultConfig("btc", 0), cfgRaw)
	reader.Set(keys.KeyFrostVaultMigration("btc", 0, 2), migRaw)
	reader.Set(keys.KeyFrostGuardianSignature("btc", 0, 1, migID, templateHash), sigRaw)

	inner := &formalDualInner{result: &types.SignedPackage{JobID: migID + "_r4", Signatures: [][]byte{{1}}, TemplateHash: templateHash}}
	svc := NewDualCustodySigningService(inner, reader, nil)
	params := &types.SigningSessionParams{
		RequireGuardian: true,
		JobID:           migID + "_r4",
		Chain:           "btc",
		VaultID:         0,
		KeyEpoch:        1,
		SignAlgo:        pb.SignAlgo_SIGN_ALGO_SCHNORR_SECP256K1_BIP340,
		Messages:        [][]byte{hash[:]},
	}
	id, err := svc.StartSigningSession(context.Background(), params)
	if err != nil {
		t.Fatal(err)
	}
	res, err := svc.WaitForCompletion(context.Background(), id, time.Second)
	if err != nil || res == nil || len(res.GuardianSignatures) != 1 || !bytes.Equal(res.GuardianSignatures[0], encoded) {
		t.Fatalf("failed to read canonical migration guardian signature: res=%+v err=%v", res, err)
	}
}
