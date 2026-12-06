package consensus

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"dex/assetid"
	"dex/config"
	"dex/db"
	"dex/keys"
	"dex/liveness"
	"dex/logs"
	"dex/pb"
	"dex/txpool"
	"dex/txverify"
	"dex/types"
	"dex/utils"

	"github.com/cockroachdb/pebble"
	"google.golang.org/protobuf/proto"
)

const (
	formalArchiveChildDirEnv  = "DEX_FORMAL_ARCHIVE_CRASH_DIR"
	formalArchiveChildModeEnv = "DEX_FORMAL_ARCHIVE_CRASH_MODE"
	formalArchiveWitnessPfx   = "FORMAL_ARCHIVE_WITNESS="
	formalArchiveExitCode     = 43
)

type formalArchiveWitness struct {
	TipHeight   uint64            `json:"tip_height"`
	Root        []byte            `json:"root"`
	BlockIDs    map[uint64]string `json:"block_ids"`
	OrphanID    string            `json:"orphan_id,omitempty"`
	AliceNonce  uint64            `json:"alice_nonce"`
	AliceBal    string            `json:"alice_bal"`
	BobBal      string            `json:"bob_bal"`
}

type formalArchiveIdentities struct {
	km     *utils.KeyManager
	blsKey []byte
	alice  *utils.TestIdentity
	bob    *utils.TestIdentity
}

func newFormalArchiveIdentities(t *testing.T) formalArchiveIdentities {
	t.Helper()
	minerID := utils.GenerateTestIdentity(901)
	km := utils.NewKeyManager()
	if err := km.InitKey(minerID.PrivateKeyHex); err != nil {
		t.Fatal(err)
	}
	return formalArchiveIdentities{
		km:     km,
		blsKey: proposalValidationBLSKey(t, km),
		alice:  utils.GenerateTestIdentity(902),
		bob:    utils.GenerateTestIdentity(903),
	}
}

func formalArchiveConfig() *config.Config {
	cfg := config.DefaultConfig()
	cfg.Window = config.WindowConfig{Enabled: true, Stages: []config.WindowStage{{Probability: 1, ExpectedProposers: 0}}}
	cfg.Database.FinalizationForceFlushEveryN = 100
	cfg.Database.FinalizationForceFlushInterval = time.Hour
	return cfg
}

func openFormalArchiveManager(t *testing.T, dir string, cfg *config.Config) *db.Manager {
	t.Helper()
	mgr, err := db.NewManagerWithConfig(dir, logs.NewNodeLogger("formal-archive", 0), cfg)
	if err != nil {
		t.Fatal(err)
	}
	mgr.InitWriteQueue(10000, time.Hour)
	return mgr
}

func seedFormalArchiveGenesis(t *testing.T, mgr *db.Manager, ids formalArchiveIdentities) {
	t.Helper()
	state := proposalValidationStateForMiner(t, ids.km.GetAddress(), ids.blsKey, liveness.StateActive)
	for k, v := range state {
		mgr.EnqueueSet(k, string(v))
	}
	putProto := func(k string, msg proto.Message) {
		raw, err := proto.Marshal(msg)
		if err != nil {
			t.Fatal(err)
		}
		mgr.EnqueueSet(k, string(raw))
	}
	putProto(keys.KeyAccount(ids.alice.Address), &pb.Account{Address: ids.alice.Address})
	putProto(keys.KeyBalance(ids.alice.Address, assetid.FB), &pb.TokenBalanceRecord{
		Balance: &pb.TokenBalance{Balance: "10000000000", MinerLockedBalance: "0"},
	})
	putProto(keys.KeyAccount(ids.bob.Address), &pb.Account{Address: ids.bob.Address})
	putProto(keys.KeyBalance(ids.bob.Address, assetid.FB), &pb.TokenBalanceRecord{
		Balance: &pb.TokenBalance{Balance: "10000000000", MinerLockedBalance: "0"},
	})
	putProto(keys.KeyToken(assetid.FB), &pb.Token{Address: assetid.FB, TotalSupply: "20000000000"})
	if err := mgr.ForceFlush(); err != nil {
		t.Fatal(err)
	}
}

func buildSignedFormalArchiveBlock(
	t *testing.T,
	mgr *db.Manager,
	ids formalArchiveIdentities,
	height uint64,
	parentID string,
	nonce uint64,
	amount string,
	tsOffset int64,
) *pb.Block {
	t.Helper()
	tx := &pb.AnyTx{Content: &pb.AnyTx_Transaction{Transaction: &pb.Transaction{
		Base: &pb.BaseMessage{
			FromAddress: ids.alice.Address,
			Fee:         "1000",
			Nonce:       nonce,
			ChainId:     pb.GetDefaultChainID(),
		},
		To:           ids.bob.Address,
		Amount:       amount,
		TokenAddress: assetid.FB,
	}}}
	if _, err := txverify.SignWithPrivateKey(tx, ids.alice.PrivateKeyHex); err != nil {
		t.Fatalf("sign tx nonce=%d: %v", nonce, err)
	}
	body := []*pb.AnyTx{tx}
	vrfOut, vrfProof, err := ids.km.GenerateVRF(height, 0, parentID, types.NodeID(ids.km.GetAddress()))
	if err != nil {
		t.Fatal(err)
	}
	blk := &pb.Block{
		Header: &pb.BlockHeader{
			Height:        height,
			PrevBlockHash: parentID,
			Timestamp:     1700000000 + int64(height) + tsOffset,
			Miner:         keys.KeyNode() + ids.km.GetAddress(),
			PublicKey:     append([]byte(nil), ids.blsKey...),
			VrfProof:      vrfProof,
			VrfOutput:     vrfOut,
			StateRoot:     mgr.GetStateFingerprint(),
			TxsHash:       txpool.ComputeTxsHash(body),
		},
		Body: body,
	}
	converted, err := (&ConsensusAdapter{}).DBBlockToConsensus(blk)
	if err != nil {
		t.Fatal(err)
	}
	blk.BlockHash = converted.Header.ComputeIDForChain(pb.GetDefaultChainID())
	blk.MinerSignature, err = signBlockProposal(ids.km, blk.BlockHash)
	if err != nil {
		t.Fatal(err)
	}
	return blk
}

func commitFormalArchiveBlock(t *testing.T, store *RealBlockStore, blk *pb.Block) {
	t.Helper()
	candidate, err := (&ConsensusAdapter{}).DBBlockToConsensusWithPayload(blk)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Add(candidate); err != nil {
		t.Fatalf("store.Add height=%d: %v", blk.Header.Height, err)
	}
	if err := store.SetFinalized(blk.Header.Height, blk.BlockHash); err != nil {
		t.Fatalf("store.SetFinalized height=%d: %v", blk.Header.Height, err)
	}
}

func readFormalArchiveAccountState(t *testing.T, mgr *db.Manager, addr string) (uint64, string) {
	t.Helper()
	accRaw, err := mgr.Get(keys.KeyAccount(addr))
	if err != nil {
		t.Fatalf("read account %s: %v", addr, err)
	}
	var acc pb.Account
	if err := proto.Unmarshal(accRaw, &acc); err != nil {
		t.Fatal(err)
	}
	balRaw, err := mgr.Get(keys.KeyBalance(addr, assetid.FB))
	if err != nil {
		t.Fatalf("read balance %s: %v", addr, err)
	}
	var bal pb.TokenBalanceRecord
	if err := proto.Unmarshal(balRaw, &bal); err != nil {
		t.Fatal(err)
	}
	return acc.Nonce, bal.GetBalance().GetBalance()
}

func readPhysicalPebbleKey(t *testing.T, dbPath string, key string) ([]byte, bool) {
	t.Helper()
	p, err := pebble.Open(dbPath, &pebble.Options{ReadOnly: true})
	if err != nil {
		t.Fatalf("open readonly pebble %s: %v", dbPath, err)
	}
	defer p.Close()
	raw, closer, err := p.Get([]byte(key))
	if errors.Is(err, pebble.ErrNotFound) {
		return nil, false
	}
	if err != nil {
		t.Fatalf("read physical key %s from %s: %v", key, dbPath, err)
	}
	out := append([]byte(nil), raw...)
	_ = closer.Close()
	return out, true
}

func mutatePhysicalPebble(t *testing.T, dbPath string, fn func(*pebble.DB) error) {
	t.Helper()
	p, err := pebble.Open(dbPath, &pebble.Options{})
	if err != nil {
		t.Fatalf("open pebble %s: %v", dbPath, err)
	}
	defer p.Close()
	if err := fn(p); err != nil {
		t.Fatal(err)
	}
}

                                                                                  
                                                                               
                                        
func TestFormalFinalizedArchiveCrashChild(t *testing.T) {
	dir := os.Getenv(formalArchiveChildDirEnv)
	if dir == "" {
		t.Skip("only invoked by the isolated archive durability crash regression")
	}
	mode := os.Getenv(formalArchiveChildModeEnv)
	if mode != "lagging-tail" && mode != "orphan-payload" {
		t.Fatalf("unexpected crash child mode %q", mode)
	}
	prevChain := pb.GetDefaultChainID()
	pb.SetDefaultChainID(0)
	defer pb.SetDefaultChainID(prevChain)

	ids := newFormalArchiveIdentities(t)
	cfg := formalArchiveConfig()

	                                                                                 
	mgr := openFormalArchiveManager(t, dir, cfg)
	seedFormalArchiveGenesis(t, mgr, ids)
	store := NewRealBlockStore(types.NodeID(ids.km.GetAddress()), mgr, nil, cfg).(*RealBlockStore)
	if err := store.RecoveryError(); err != nil {
		t.Fatal(err)
	}
	b1 := buildSignedFormalArchiveBlock(t, mgr, ids, 1, "genesis", 0, "100", 0)
	commitFormalArchiveBlock(t, store, b1)
	if err := mgr.ForceFlush(); err != nil {
		t.Fatal(err)
	}
	if err := mgr.CommitBlockArchiveCoverage(); err != nil {
		t.Fatal(err)
	}
	mgr.Close()

	                                                                                
	                                                                               
	mgr = openFormalArchiveManager(t, dir, cfg)
	store = NewRealBlockStore(types.NodeID(ids.km.GetAddress()), mgr, nil, cfg).(*RealBlockStore)
	if err := store.RecoveryError(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(25 * time.Millisecond)

	blockIDs := map[uint64]string{1: b1.BlockHash}
	witness := formalArchiveWitness{TipHeight: 1, BlockIDs: blockIDs}

	switch mode {
	case "lagging-tail":
		parentID := b1.BlockHash
		for h := uint64(2); h <= 4; h++ {
			blk := buildSignedFormalArchiveBlock(t, mgr, ids, h, parentID, h-1, "100", 0)
			commitFormalArchiveBlock(t, store, blk)
			blockIDs[h] = blk.BlockHash
			parentID = blk.BlockHash
		}
		witness.TipHeight = 4
	case "orphan-payload":
		                                                                                    
		b2Orphan := buildSignedFormalArchiveBlock(t, mgr, ids, 2, b1.BlockHash, 1, "777", 10)
		if _, err := mgr.PersistFinalizedBlockPayload(b2Orphan); err != nil {
			t.Fatalf("PersistFinalizedBlockPayload orphan failed: %v", err)
		}
		witness.OrphanID = b2Orphan.BlockHash
	}

	witness.Root = mgr.GetStateFingerprint()
	witness.AliceNonce, witness.AliceBal = readFormalArchiveAccountState(t, mgr, ids.alice.Address)
	_, witness.BobBal = readFormalArchiveAccountState(t, mgr, ids.bob.Address)
	raw, err := json.Marshal(witness)
	if err != nil {
		t.Fatal(err)
	}
	fmt.Printf("%s%s\n", formalArchiveWitnessPfx, raw)
	os.Exit(formalArchiveExitCode)
}

func runFormalArchiveCrashChild(t *testing.T, dir string, mode string) formalArchiveWitness {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestFormalFinalizedArchiveCrashChild$", "-test.count=1")
	cmd.Env = append(os.Environ(), formalArchiveChildDirEnv+"="+dir, formalArchiveChildModeEnv+"="+mode)
	output, runErr := cmd.CombinedOutput()
	var exitErr *exec.ExitError
	if !errors.As(runErr, &exitErr) || exitErr.ExitCode() != formalArchiveExitCode {
		t.Fatalf("crash child (%s) did not reach os.Exit(%d): err=%v output=%s", mode, formalArchiveExitCode, runErr, output)
	}
	for _, line := range strings.Split(string(output), "\n") {
		if strings.HasPrefix(line, formalArchiveWitnessPfx) {
			var w formalArchiveWitness
			if err := json.Unmarshal([]byte(strings.TrimSpace(strings.TrimPrefix(line, formalArchiveWitnessPfx))), &w); err != nil {
				t.Fatalf("decode crash witness: %v", err)
			}
			return w
		}
	}
	t.Fatalf("missing crash witness line in output:\n%s", output)
	return formalArchiveWitness{}
}

func TestFormalFinalizedArchiveDurabilitySurvivesProcessExit(t *testing.T) {
	prevChain := pb.GetDefaultChainID()
	pb.SetDefaultChainID(0)
	t.Cleanup(func() { pb.SetDefaultChainID(prevChain) })

	t.Run("lagging-tail", func(t *testing.T) {
		dir := t.TempDir()
		ids := newFormalArchiveIdentities(t)
		before := runFormalArchiveCrashChild(t, dir, "lagging-tail")
		if before.TipHeight != 4 || before.AliceNonce != 4 {
			t.Fatalf("unexpected pre-crash witness: %+v", before)
		}

		                                                                              
		                                                                             
		archivePath := filepath.Join(dir, "archive")
		for h := uint64(2); h <= 4; h++ {
			id := before.BlockIDs[h]
			if _, ok := readPhysicalPebbleKey(t, archivePath, keys.KeyBlockData(id)); !ok {
				t.Fatalf("payloadDurableBeforeStateDurable violated: write-ahead KeyBlockData(%d/%s) lost on process crash", h, id)
			}
			if _, ok := readPhysicalPebbleKey(t, archivePath, keys.KeyHeightBlocks(h)); ok {
				t.Fatalf("test fixture did not keep cold queue lagging: height %d index already flushed", h)
			}
			if _, ok := readPhysicalPebbleKey(t, archivePath, keys.KeyBlockIDToHeight(id)); ok {
				t.Fatalf("test fixture did not keep cold queue lagging: blockid %s index already flushed", id)
			}
		}
		if latestRaw, ok := readPhysicalPebbleKey(t, archivePath, keys.KeyLatestHeight()); !ok || string(latestRaw) != "1" {
			t.Fatalf("expected physical archive latest height 1 before recovery, got (%q,%t)", string(latestRaw), ok)
		}

		                                                                              
		cfg := formalArchiveConfig()
		mgr := openFormalArchiveManager(t, dir, cfg)
		defer mgr.Close()
		store := NewRealBlockStore(types.NodeID(ids.km.GetAddress()), mgr, nil, cfg).(*RealBlockStore)
		if err := store.RecoveryError(); err != nil {
			t.Fatalf("recoveryRestoresIndexToDurable violated: restart recovery failed: %v", err)
		}
		if gotID, gotH := store.GetLastAccepted(); gotH != 4 || gotID != before.BlockIDs[4] {
			t.Fatalf("recoveryRestoresIndexToDurable violated: accepted=%s/%d want %s/4", gotID, gotH, before.BlockIDs[4])
		}
		if root := mgr.GetStateFingerprint(); !bytes.Equal(root, before.Root) {
			t.Fatalf("state root drifted across restart: got=%x want=%x", root, before.Root)
		}
		if from, through, err := mgr.GetBlockArchiveRange(); err != nil || from != 1 || through != 4 {
			t.Fatalf("repaired archive coverage=(%d..%d, err=%v), want 1..4", from, through, err)
		}
		if latest, err := mgr.GetLatestBlockHeight(); err != nil || latest != 4 || !mgr.HasArchiveLatestBlockHeight() {
			t.Fatalf("archive latest height after repair=(%d, has=%t, err=%v), want 4", latest, mgr.HasArchiveLatestBlockHeight(), err)
		}
		for h := uint64(2); h <= 4; h++ {
			id := before.BlockIDs[h]
			blk, err := mgr.GetBlock(h)
			if err != nil || blk == nil || blk.BlockHash != id {
				t.Fatalf("repaired height index %d mismatch: blk=%v err=%v", h, blk, err)
			}
			if len(blk.Body) != 1 || blk.Body[0].GetBase().GetStatus() != pb.Status_SUCCEED || blk.Body[0].GetBase().GetExecutedHeight() != h {
				t.Fatalf("repaired block %d missing receipt backfill: %+v", h, blk.Body)
			}
			if rawIDH, err := mgr.GetKV(keys.KeyBlockIDToHeight(id)); err != nil || string(rawIDH) != fmt.Sprint(h) {
				t.Fatalf("repaired blockid index %s=(%q,%v) want %d", id, string(rawIDH), err, h)
			}
		}

		                                                                              
		b5 := buildSignedFormalArchiveBlock(t, mgr, ids, 5, before.BlockIDs[4], 4, "100", 0)
		commitFormalArchiveBlock(t, store, b5)
		if gotID, gotH := store.GetLastAccepted(); gotH != 5 || gotID != b5.BlockHash {
			t.Fatalf("post-recovery height 5 accepted=%s/%d want %s/5", gotID, gotH, b5.BlockHash)
		}
		nonce, aliceBal := readFormalArchiveAccountState(t, mgr, ids.alice.Address)
		_, bobBal := readFormalArchiveAccountState(t, mgr, ids.bob.Address)
		if nonce != 5 || aliceBal != "9999994500" || bobBal != "10000000500" {
			t.Fatalf("post-recovery accounting mismatch: nonce=%d alice=%s bob=%s", nonce, aliceBal, bobBal)
		}
	})

	t.Run("orphan-payload", func(t *testing.T) {
		dir := t.TempDir()
		ids := newFormalArchiveIdentities(t)
		before := runFormalArchiveCrashChild(t, dir, "orphan-payload")
		if before.TipHeight != 1 || before.OrphanID == "" {
			t.Fatalf("unexpected orphan witness: %+v", before)
		}

		archivePath := filepath.Join(dir, "archive")
		if _, ok := readPhysicalPebbleKey(t, archivePath, keys.KeyBlockData(before.OrphanID)); !ok {
			t.Fatalf("write-ahead orphan KeyBlockData(%s) did not survive crash", before.OrphanID)
		}

		cfg := formalArchiveConfig()
		mgr := openFormalArchiveManager(t, dir, cfg)
		defer mgr.Close()
		store := NewRealBlockStore(types.NodeID(ids.km.GetAddress()), mgr, nil, cfg).(*RealBlockStore)
		if err := store.RecoveryError(); err != nil {
			t.Fatalf("orphan payload broke restart recovery: %v", err)
		}
		if gotID, gotH := store.GetLastAccepted(); gotH != 1 || gotID != before.BlockIDs[1] {
			t.Fatalf("orphanPayloadNeverAccepted violated: accepted=%s/%d want %s/1", gotID, gotH, before.BlockIDs[1])
		}
		if _, err := mgr.GetKV(keys.KeyHeightBlocks(2)); !errors.Is(err, pebble.ErrNotFound) {
			t.Fatalf("orphanPayloadNeverAccepted violated: height 2 index written: err=%v", err)
		}
		if _, err := mgr.GetKV(keys.KeyBlockIDToHeight(before.OrphanID)); !errors.Is(err, pebble.ErrNotFound) {
			t.Fatalf("orphanPayloadNeverAccepted violated: orphan blockid index written: err=%v", err)
		}
		if latest, err := mgr.GetLatestBlockHeight(); err != nil || latest != 1 {
			t.Fatalf("orphan payload moved latest height to %d (err=%v)", latest, err)
		}

		                                                                                           
		b2Real := buildSignedFormalArchiveBlock(t, mgr, ids, 2, before.BlockIDs[1], 1, "222", 20)
		if b2Real.BlockHash == before.OrphanID {
			t.Fatal("replacement block hash unexpectedly collided with orphan")
		}
		commitFormalArchiveBlock(t, store, b2Real)
		if gotID, gotH := store.GetLastAccepted(); gotH != 2 || gotID != b2Real.BlockHash {
			t.Fatalf("post-orphan height 2 accepted=%s/%d want %s/2", gotID, gotH, b2Real.BlockHash)
		}
		nonce, aliceBal := readFormalArchiveAccountState(t, mgr, ids.alice.Address)
		_, bobBal := readFormalArchiveAccountState(t, mgr, ids.bob.Address)
		if nonce != 2 || aliceBal != "9999997678" || bobBal != "10000000322" {
			t.Fatalf("post-orphan accounting reflected wrong block: nonce=%d alice=%s bob=%s", nonce, aliceBal, bobBal)
		}
	})
}

                                                                                   
                                                                                      
                                                                                        
func prepareLaggingArchiveFixture(t *testing.T) (string, formalArchiveIdentities, map[uint64]*pb.Block) {
	t.Helper()
	dir := t.TempDir()
	ids := newFormalArchiveIdentities(t)
	cfg := formalArchiveConfig()
	mgr := openFormalArchiveManager(t, dir, cfg)
	seedFormalArchiveGenesis(t, mgr, ids)
	store := NewRealBlockStore(types.NodeID(ids.km.GetAddress()), mgr, nil, cfg).(*RealBlockStore)
	if err := store.RecoveryError(); err != nil {
		t.Fatal(err)
	}
	blocks := make(map[uint64]*pb.Block, 3)
	parentID := "genesis"
	for h := uint64(1); h <= 3; h++ {
		blk := buildSignedFormalArchiveBlock(t, mgr, ids, h, parentID, h-1, "100", 0)
		commitFormalArchiveBlock(t, store, blk)
		blocks[h] = blk
		parentID = blk.BlockHash
	}
	if err := mgr.ForceFlush(); err != nil {
		t.Fatal(err)
	}
	if err := mgr.CommitBlockArchiveCoverage(); err != nil {
		t.Fatal(err)
	}
	mgr.Close()

	                                                                               
	                                                                                
	mutatePhysicalPebble(t, filepath.Join(dir, "archive"), func(p *pebble.DB) error {
		for h := uint64(2); h <= 3; h++ {
			if err := p.Delete([]byte(keys.KeyHeightBlocks(h)), pebble.Sync); err != nil {
				return err
			}
			if err := p.Delete([]byte(keys.KeyBlockIDToHeight(blocks[h].BlockHash)), pebble.Sync); err != nil {
				return err
			}
		}
		return p.Set([]byte(keys.KeyLatestHeight()), []byte("1"), pebble.Sync)
	})
	return dir, ids, blocks
}

func TestFormalFinalizedArchiveLegacyRuntimeLatestHeightDoesNotMaskLag(t *testing.T) {
	prevChain := pb.GetDefaultChainID()
	pb.SetDefaultChainID(0)
	t.Cleanup(func() { pb.SetDefaultChainID(prevChain) })

	t.Run("lagging-archive-masked-by-runtime-latest", func(t *testing.T) {
		dir, ids, blocks := prepareLaggingArchiveFixture(t)
		                                                                                         
		mutatePhysicalPebble(t, filepath.Join(dir, "archive"), func(p *pebble.DB) error {
			return p.Delete([]byte(keys.KeyLatestHeight()), pebble.Sync)
		})
		mutatePhysicalPebble(t, filepath.Join(dir, "runtime"), func(p *pebble.DB) error {
			return p.Set([]byte(keys.KeyLatestHeight()), []byte("5"), pebble.Sync)
		})

		cfg := formalArchiveConfig()
		mgr := openFormalArchiveManager(t, dir, cfg)
		defer mgr.Close()
		store := NewRealBlockStore(types.NodeID(ids.km.GetAddress()), mgr, nil, cfg).(*RealBlockStore)
		if err := store.RecoveryError(); err != nil {
			t.Fatalf("legacy runtime latest height broke repair: %v", err)
		}
		if gotID, gotH := store.GetLastAccepted(); gotH != 3 || gotID != blocks[3].BlockHash {
			t.Fatalf("accepted=%s/%d want %s/3", gotID, gotH, blocks[3].BlockHash)
		}
		if !mgr.HasArchiveLatestBlockHeight() {
			t.Fatal("KeyLatestHeight was not migrated into archiveDB")
		}
		mgr.Close()

		archivePath := filepath.Join(dir, "archive")
		for h := uint64(2); h <= 3; h++ {
			if _, ok := readPhysicalPebbleKey(t, archivePath, keys.KeyHeightBlocks(h)); !ok {
				t.Fatalf("runtimeDB latest_block_height masked lagging archive height %d index", h)
			}
			if _, ok := readPhysicalPebbleKey(t, archivePath, keys.KeyBlockIDToHeight(blocks[h].BlockHash)); !ok {
				t.Fatalf("runtimeDB latest_block_height masked lagging archive blockid %d index", h)
			}
		}
		if raw, ok := readPhysicalPebbleKey(t, archivePath, keys.KeyLatestHeight()); !ok || string(raw) != "3" {
			t.Fatalf("archive KeyLatestHeight=(%q,%t), want 3", string(raw), ok)
		}
	})

	t.Run("aligned-archive-migrates-latest-height", func(t *testing.T) {
		dir, ids, blocks := prepareLaggingArchiveFixture(t)
		                                                                             
		                                                     
		mutatePhysicalPebble(t, filepath.Join(dir, "archive"), func(p *pebble.DB) error {
			for h := uint64(2); h <= 3; h++ {
				if err := p.Set([]byte(keys.KeyHeightBlocks(h)), []byte(fmt.Sprintf(`["%s"]`, blocks[h].BlockHash)), pebble.Sync); err != nil {
					return err
				}
				if err := p.Set([]byte(keys.KeyBlockIDToHeight(blocks[h].BlockHash)), []byte(fmt.Sprint(h)), pebble.Sync); err != nil {
					return err
				}
			}
			return p.Delete([]byte(keys.KeyLatestHeight()), pebble.Sync)
		})
		mutatePhysicalPebble(t, filepath.Join(dir, "runtime"), func(p *pebble.DB) error {
			return p.Set([]byte(keys.KeyLatestHeight()), []byte("3"), pebble.Sync)
		})

		cfg := formalArchiveConfig()
		mgr := openFormalArchiveManager(t, dir, cfg)
		store := NewRealBlockStore(types.NodeID(ids.km.GetAddress()), mgr, nil, cfg).(*RealBlockStore)
		if err := store.RecoveryError(); err != nil {
			mgr.Close()
			t.Fatalf("aligned legacy migration failed: %v", err)
		}
		if !mgr.HasArchiveLatestBlockHeight() {
			mgr.Close()
			t.Fatal("aligned startup did not migrate KeyLatestHeight to archiveDB")
		}
		mgr.Close()
		if raw, ok := readPhysicalPebbleKey(t, filepath.Join(dir, "archive"), keys.KeyLatestHeight()); !ok || string(raw) != "3" {
			t.Fatalf("migrated archive KeyLatestHeight=(%q,%t), want 3", string(raw), ok)
		}
	})
}

func assertArchiveLaggingIndexesUnwritten(t *testing.T, dir string, blocks map[uint64]*pb.Block) {
	t.Helper()
	archivePath := filepath.Join(dir, "archive")
	for h := uint64(2); h <= 3; h++ {
		if _, ok := readPhysicalPebbleKey(t, archivePath, keys.KeyHeightBlocks(h)); ok {
			t.Fatalf("fail-closed violation: archive height %d index was written", h)
		}
		if _, ok := readPhysicalPebbleKey(t, archivePath, keys.KeyBlockIDToHeight(blocks[h].BlockHash)); ok {
			t.Fatalf("fail-closed violation: archive blockid %d index was written", h)
		}
	}
	if raw, ok := readPhysicalPebbleKey(t, archivePath, keys.KeyLatestHeight()); !ok || string(raw) != "1" {
		t.Fatalf("fail-closed violation: archive KeyLatestHeight moved to (%q,%t)", string(raw), ok)
	}
}

func TestFormalFinalizedArchiveTailRepairFailClosed(t *testing.T) {
	prevChain := pb.GetDefaultChainID()
	pb.SetDefaultChainID(0)
	t.Cleanup(func() { pb.SetDefaultChainID(prevChain) })

	t.Run("missing-block-data-tip", func(t *testing.T) {
		dir, ids, blocks := prepareLaggingArchiveFixture(t)
		mutatePhysicalPebble(t, filepath.Join(dir, "archive"), func(p *pebble.DB) error {
			return p.Delete([]byte(keys.KeyBlockData(blocks[3].BlockHash)), pebble.Sync)
		})
		cfg := formalArchiveConfig()
		mgr := openFormalArchiveManager(t, dir, cfg)
		store := NewRealBlockStore(types.NodeID(ids.km.GetAddress()), mgr, nil, cfg).(*RealBlockStore)
		err := store.RecoveryError()
		mgr.Close()
		if err == nil || !strings.Contains(err.Error(), "missing write-ahead block payload") {
			t.Fatalf("expected missing tip payload fail-closed error, got %v", err)
		}
		assertArchiveLaggingIndexesUnwritten(t, dir, blocks)
	})

	t.Run("missing-block-data-middle", func(t *testing.T) {
		dir, ids, blocks := prepareLaggingArchiveFixture(t)
		mutatePhysicalPebble(t, filepath.Join(dir, "archive"), func(p *pebble.DB) error {
			return p.Delete([]byte(keys.KeyBlockData(blocks[2].BlockHash)), pebble.Sync)
		})
		cfg := formalArchiveConfig()
		mgr := openFormalArchiveManager(t, dir, cfg)
		store := NewRealBlockStore(types.NodeID(ids.km.GetAddress()), mgr, nil, cfg).(*RealBlockStore)
		err := store.RecoveryError()
		mgr.Close()
		if err == nil || !strings.Contains(err.Error(), "load write-ahead block payload") {
			t.Fatalf("expected missing middle payload fail-closed error, got %v", err)
		}
		assertArchiveLaggingIndexesUnwritten(t, dir, blocks)
	})

	t.Run("corrupt-commitment", func(t *testing.T) {
		dir, ids, blocks := prepareLaggingArchiveFixture(t)
		                                                                                              
		                                              
		mutatePhysicalPebble(t, filepath.Join(dir, "archive"), func(p *pebble.DB) error {
			raw, closer, err := p.Get([]byte(keys.KeyBlockData(blocks[2].BlockHash)))
			if err != nil {
				return err
			}
			var blk pb.Block
			unmarshalErr := proto.Unmarshal(raw, &blk)
			_ = closer.Close()
			if unmarshalErr != nil {
				return unmarshalErr
			}
			blk.Header.Timestamp += 999
			tampered, err := proto.Marshal(&blk)
			if err != nil {
				return err
			}
			return p.Set([]byte(keys.KeyBlockData(blocks[2].BlockHash)), tampered, pebble.Sync)
		})
		cfg := formalArchiveConfig()
		mgr := openFormalArchiveManager(t, dir, cfg)
		store := NewRealBlockStore(types.NodeID(ids.km.GetAddress()), mgr, nil, cfg).(*RealBlockStore)
		err := store.RecoveryError()
		mgr.Close()
		if err == nil || !strings.Contains(err.Error(), "commitment") {
			t.Fatalf("expected commitment fail-closed error, got %v", err)
		}
		assertArchiveLaggingIndexesUnwritten(t, dir, blocks)
	})

	t.Run("broken-parent-chain", func(t *testing.T) {
		dir, ids, blocks := prepareLaggingArchiveFixture(t)
		                                                                              
		                                                                                
		                                                                                    
		cfg := formalArchiveConfig()
		mgr := openFormalArchiveManager(t, dir, cfg)
		badParentBlk := buildSignedFormalArchiveBlock(t, mgr, ids, 4, "broken-parent-hash", 3, "100", 50)
		if err := ValidateBlockCommitment(badParentBlk); err != nil {
			mgr.Close()
			t.Fatalf("fixture broken-parent block must have valid commitment: %v", err)
		}
		if _, err := mgr.PersistFinalizedBlockPayload(badParentBlk); err != nil {
			mgr.Close()
			t.Fatal(err)
		}
		if _, err := mgr.SyncFinalizedStateUpdatesForBlock(4, badParentBlk.BlockHash, nil, false); err != nil {
			mgr.Close()
			t.Fatal(err)
		}
		mgr.Close()
		mutatePhysicalPebble(t, filepath.Join(dir, "runtime"), func(p *pebble.DB) error {
			return p.Set([]byte(keys.KeyVMCommitHeight(4)), []byte(badParentBlk.BlockHash), pebble.Sync)
		})

		mgr = openFormalArchiveManager(t, dir, cfg)
		store := NewRealBlockStore(types.NodeID(ids.km.GetAddress()), mgr, nil, cfg).(*RealBlockStore)
		err := store.RecoveryError()
		mgr.Close()
		if err == nil || !strings.Contains(err.Error(), "parent mismatch") {
			t.Fatalf("expected parent mismatch fail-closed error, got %v", err)
		}
		assertArchiveLaggingIndexesUnwritten(t, dir, blocks)
		if _, ok := readPhysicalPebbleKey(t, filepath.Join(dir, "archive"), keys.KeyHeightBlocks(4)); ok {
			t.Fatal("fail-closed violation: archive height 4 index was written")
		}
	})

	t.Run("runtime-identity-conflict", func(t *testing.T) {
		dir, ids, blocks := prepareLaggingArchiveFixture(t)
		mutatePhysicalPebble(t, filepath.Join(dir, "runtime"), func(p *pebble.DB) error {
			return p.Set([]byte(keys.KeyVMCommitHeight(2)), []byte("conflicting-runtime-block-id"), pebble.Sync)
		})
		cfg := formalArchiveConfig()
		mgr := openFormalArchiveManager(t, dir, cfg)
		store := NewRealBlockStore(types.NodeID(ids.km.GetAddress()), mgr, nil, cfg).(*RealBlockStore)
		err := store.RecoveryError()
		mgr.Close()
		if err == nil || !strings.Contains(err.Error(), "identity conflict") {
			t.Fatalf("expected runtime identity conflict fail-closed error, got %v", err)
		}
		assertArchiveLaggingIndexesUnwritten(t, dir, blocks)
	})

	t.Run("missing-runtime-marker-allowed", func(t *testing.T) {
		                                                                                         
		                                                                                   
		dir, ids, blocks := prepareLaggingArchiveFixture(t)
		mutatePhysicalPebble(t, filepath.Join(dir, "runtime"), func(p *pebble.DB) error {
			return p.Delete([]byte(keys.KeyVMCommitHeight(3)), pebble.Sync)
		})
		cfg := formalArchiveConfig()
		mgr := openFormalArchiveManager(t, dir, cfg)
		defer mgr.Close()
		store := NewRealBlockStore(types.NodeID(ids.km.GetAddress()), mgr, nil, cfg).(*RealBlockStore)
		if err := store.RecoveryError(); err != nil {
			t.Fatalf("missing runtime marker at StateDB tip should still repair: %v", err)
		}
		if gotID, gotH := store.GetLastAccepted(); gotH != 3 || gotID != blocks[3].BlockHash {
			t.Fatalf("accepted=%s/%d want %s/3", gotID, gotH, blocks[3].BlockHash)
		}
	})
}
