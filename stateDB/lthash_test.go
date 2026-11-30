package statedb

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestLtHashOrderIndependence(t *testing.T) {
	pairs := []struct {
		k string
		v []byte
	}{
		{"v1_account_a", []byte("alice-100")},
		{"v1_account_b", []byte("bob-200")},
		{"v1_balance_a_FB", []byte{}},
		{"v1_balance_b_FB", []byte("999999999999999999")},
		{"v1_rent_state_c", []byte{0, 1, 2, 3, 4, 5}},
	}
	var forward, reverse StateRootAccumulator
	for _, p := range pairs {
		forward.Add(p.k, p.v)
	}
	for i := len(pairs) - 1; i >= 0; i-- {
		reverse.Add(pairs[i].k, pairs[i].v)
	}
	if forward.Digest != reverse.Digest || !bytes.Equal(forward.RootBytes(), reverse.RootBytes()) {
		t.Fatalf("order independence violated: fwd=%x rev=%x", forward.RootBytes(), reverse.RootBytes())
	}
}

func TestLtHashInjectiveNonXORAndDomainSeparation(t *testing.T) {
	                                                               
	h1 := HashStateKVLeaf("ab", []byte("c"))
	h2 := HashStateKVLeaf("a", []byte("bc"))
	if h1 == h2 {
		t.Fatal("encoding collision between (ab,c) and (a,bc)")
	}
	                                                                                      
	emptyNil := HashStateKVLeaf("v1_account_empty", nil)
	emptySlice := HashStateKVLeaf("v1_account_empty", []byte{})
	if emptyNil != emptySlice {
		t.Fatal("nil and empty slice must hash identically")
	}
	if emptyNil.IsZero() {
		t.Fatal("empty-value leaf must not be zero")
	}
	                                           
	sum := h1
	sum.Add(&h1)
	if sum.IsZero() {
		t.Fatal("LtHash must not self-cancel under addition like XOR")
	}
	                                                        
	var zeroAcc StateRootAccumulator
	root := zeroAcc.RootBytes()
	if len(root) != StateRootSize || IsZeroFingerprintBytes(root) {
		t.Fatalf("invalid empty root: len=%d root=%x", len(root), root)
	}
}

func TestLtHashIncrementalEqualsRebuild_EdgeCases(t *testing.T) {
	db, err := New(testPebbleConfig(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	                                                                                                           
	err = db.ApplyAccountUpdateWithOptions(1, ApplyOptions{BlockID: "b1"},
		KVUpdate{Key: "v1_account_e1", Value: []byte("v1"), HasOldValue: true, OldExists: false, OldValueAuthoritative: true},
		KVUpdate{Key: "v1_account_empty", Value: []byte{}, HasOldValue: true, OldExists: false, OldValueAuthoritative: true},
		KVUpdate{Key: "v1_account_nil", Value: nil},                     
		KVUpdate{Key: "v1_account_dup", Value: []byte("first"), HasOldValue: true, OldExists: false, OldValueAuthoritative: true},
		KVUpdate{Key: "v1_account_dup", Value: []byte("second"), HasOldValue: true, OldExists: true, OldValue: []byte("first")},
		KVUpdate{Key: "v1_txraw_ignored", Value: []byte("kv-only")},
	)
	if err != nil {
		t.Fatal(err)
	}
	requireLiveMatchesStore(t, db)
	rootAfterB1 := db.GetLiveFingerprintBytes()

	                                                             
	err = db.ApplyAccountUpdate(2, KVUpdate{Key: "unknown_prefix_key", Value: []byte("bad")})
	if err == nil {
		t.Fatal("expected unregistered key prefix to fail closed")
	}
	if !bytes.Equal(db.GetLiveFingerprintBytes(), rootAfterB1) {
		t.Fatal("failed unknown-prefix apply mutated live root")
	}

	                                                                                                                  
	err = db.ApplyAccountUpdateWithOptions(2, ApplyOptions{BlockID: "b2"},
		KVUpdate{Key: "v1_account_e1", Value: []byte{}, HasOldValue: true, OldExists: true, OldValue: []byte("v1")},
		KVUpdate{Key: "v1_account_empty", Value: []byte("now-non-empty")},                                                      
		KVUpdate{Key: "v1_account_nil", Deleted: true},                                                                      
		KVUpdate{Key: "v1_account_dup", Value: []byte("second"), HasOldValue: true, OldExists: true, OldValue: []byte("second")},
		KVUpdate{Key: "v1_account_missing_del", Deleted: true, HasOldValue: true, OldExists: false, OldValueAuthoritative: true},
		KVUpdate{Key: "v1_account_missing_del2", Deleted: true},                                          
	)
	if err != nil {
		t.Fatal(err)
	}
	requireLiveMatchesStore(t, db)

	                                                                                                                               
	err = db.ApplyAccountUpdateWithOptions(3, ApplyOptions{BlockID: "b3"},
		KVUpdate{Key: "v1_account_e1", Deleted: true, HasOldValue: true, OldExists: true, OldValue: []byte{}},
		KVUpdate{Key: "v1_account_empty", Value: []byte("fallback-updated"), HasOldValue: true, OldExists: false, OldValueAuthoritative: false},
	)
	if err != nil {
		t.Fatal(err)
	}
	requireLiveMatchesStore(t, db)

	                                                                                               
	rootBeforeFail := db.GetLiveFingerprintBytes()
	err = db.ApplyAccountUpdateWithOptions(3, ApplyOptions{BlockID: "b3-conflict"},
		KVUpdate{Key: "v1_account_should_not_commit", Value: []byte("boom"), HasOldValue: true, OldExists: false, OldValueAuthoritative: true},
	)
	if err == nil {
		t.Fatal("expected conflicting BlockID at same height to fail")
	}
	if !bytes.Equal(db.GetLiveFingerprintBytes(), rootBeforeFail) {
		t.Fatal("failed transaction polluted live fingerprints")
	}
	requireLiveMatchesStore(t, db)
}

func TestLtHashShardLayoutIndependence_16vs256(t *testing.T) {
	cfg16 := testPebbleConfig(t.TempDir())
	cfg16.ShardHexWidth = 1
	db16, err := New(cfg16)
	if err != nil {
		t.Fatal(err)
	}
	defer db16.Close()

	cfg256 := testPebbleConfig(t.TempDir())
	cfg256.ShardHexWidth = 2
	db256, err := New(cfg256)
	if err != nil {
		t.Fatal(err)
	}
	defer db256.Close()

	updates := make([]KVUpdate, 0, 512)
	for i := 0; i < 512; i++ {
		updates = append(updates, KVUpdate{
			Key:                   fmt.Sprintf("v1_account_layout_%04d", i),
			Value:                 []byte(fmt.Sprintf("val-%d", i)),
			HasOldValue:           true,
			OldExists:             false,
			OldValueAuthoritative: true,
		})
	}
	if err := db16.ApplyAccountUpdate(1, updates...); err != nil {
		t.Fatal(err)
	}
	if err := db256.ApplyAccountUpdate(1, updates...); err != nil {
		t.Fatal(err)
	}
	r16 := db16.GetLiveFingerprintBytes()
	r256 := db256.GetLiveFingerprintBytes()
	if !bytes.Equal(r16, r256) {
		t.Fatalf("state root differs across shard layouts: 16=%x 256=%x", r16, r256)
	}
	requireLiveMatchesStore(t, db16)
	requireLiveMatchesStore(t, db256)
}

func TestLtHashCompareFingerprintBytesStrict32(t *testing.T) {
	var acc StateRootAccumulator
	acc.Add("v1_account_strict", []byte("ok"))
	root := acc.RootBytes()

	                  
	if _, _, ok := CompareFingerprintBytes(root, append([]byte(nil), root...)); !ok {
		t.Fatal("expected exact 32B match")
	}
	                                                                                  
	forged := append([]byte(nil), root...)
	forged[31] ^= 0x01
	lfp, rfp, ok := CompareFingerprintBytes(root, forged)
	if ok || lfp != rfp {
		t.Fatalf("expected diag64 collision rejection: ok=%v lfp=%x rfp=%x", ok, lfp, rfp)
	}
	                                                                      
	for _, tc := range [][2][]byte{
		{root[:8], root[:8]},
		{root, root[:8]},
		{nil, nil},
		{append(append([]byte(nil), root...), 0), append(append([]byte(nil), root...), 0)},
	} {
		if _, _, matched := CompareFingerprintBytes(tc[0], tc[1]); matched {
			t.Fatalf("expected non-32B compare to fail: lenL=%d lenR=%d", len(tc[0]), len(tc[1]))
		}
	}
}

func TestLtHashManifestV2FailClosed(t *testing.T) {
	dir := t.TempDir()
	db, err := New(testPebbleConfig(dir))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	if err := db.ApplyAccountUpdateWithOptions(10, ApplyOptions{BlockID: "b10"},
		KVUpdate{Key: "v1_account_cp", Value: []byte("data"), HasOldValue: true, OldExists: false, OldValueAuthoritative: true},
	); err != nil {
		t.Fatal(err)
	}
	valid, err := db.readCheckpointManifest(10)
	if err != nil {
		t.Fatal(err)
	}
	if valid.Version != 2 {
		t.Fatalf("expected manifest version 2, got %d", valid.Version)
	}

	cases := []struct {
		name   string
		mutate func(m *checkpointManifest)
	}{
		{"legacy_v1", func(m *checkpointManifest) { m.Version = 1 }},
		{"wrong_height", func(m *checkpointManifest) { m.Height = 11 }},
		{"short_root_8B", func(m *checkpointManifest) { m.StateRoot = m.StateRoot[:8] }},
		{"zero_root_32B", func(m *checkpointManifest) { m.StateRoot = make([]byte, StateRootSize) }},
		{"missing_shard", func(m *checkpointManifest) { m.Shards = m.Shards[:len(m.Shards)-1] }},
		{"empty_shard_name", func(m *checkpointManifest) { m.Shards[0].Shard = "" }},
		{"duplicate_shard", func(m *checkpointManifest) { m.Shards[1].Shard = m.Shards[0].Shard }},
		{"unknown_shard", func(m *checkpointManifest) { m.Shards[0].Shard = "zz" }},
		{"lthash_len_0", func(m *checkpointManifest) { m.Shards[0].LtHash = nil }},
		{"lthash_len_32", func(m *checkpointManifest) { m.Shards[0].LtHash = make([]byte, 32) }},
		{"lthash_len_2047", func(m *checkpointManifest) { m.Shards[0].LtHash = make([]byte, LtHashBytes-1) }},
		{"lthash_len_2049", func(m *checkpointManifest) { m.Shards[0].LtHash = make([]byte, LtHashBytes+1) }},
		{"negative_count", func(m *checkpointManifest) { m.Shards[0].KeyCount = -1 }},
		{"int64_overflow", func(m *checkpointManifest) {
			m.Shards[0].KeyCount = math.MaxInt64
			m.Shards[1].KeyCount = 1
		}},
		{"root_mismatch", func(m *checkpointManifest) { m.StateRoot[31] ^= 0xff }},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw, _ := json.Marshal(valid)
			var m checkpointManifest
			_ = json.Unmarshal(raw, &m)
			tc.mutate(&m)
			if _, _, err := db.validateAndExtractManifest(10, m); err == nil {
				t.Fatalf("case %s should fail closed", tc.name)
			}
		})
	}

	                                                                                                                                 
	dst, err := New(testPebbleConfig(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	defer dst.Close()
	if err := dst.ApplyAccountUpdate(1, KVUpdate{Key: "v1_account_keep", Value: []byte("orig")}); err != nil {
		t.Fatal(err)
	}
	origRoot := dst.GetLiveFingerprintBytes()

	                                   
	stage := t.TempDir()
	cpName := checkpointDirName(10)
	if err := copyCheckpointImportDir(context.Background(), db.checkpointPath(10), filepath.Join(stage, cpName)); err != nil {
		t.Fatal(err)
	}
	mRaw, err := os.ReadFile(db.checkpointManifestPath(10))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stage, cpName+".manifest.json"), mRaw, 0o644); err != nil {
		t.Fatal(err)
	}

	forgedExpected := append([]byte(nil), valid.StateRoot...)
	forgedExpected[31] ^= 0x01
	if err := dst.InstallCheckpointDir(context.Background(), 10, "b10", stage, forgedExpected); err == nil {
		t.Fatal("InstallCheckpointDir must reject diag64-only colliding expectedStateRoot")
	}
	if !bytes.Equal(dst.GetLiveFingerprintBytes(), origRoot) {
		t.Fatal("failed InstallCheckpointDir must preserve original live state root")
	}

	                          
	if err := dst.InstallCheckpointDir(context.Background(), 10, "b10", stage, valid.StateRoot); err != nil {
		t.Fatalf("valid InstallCheckpointDir failed: %v", err)
	}
	if !bytes.Equal(dst.GetLiveFingerprintBytes(), valid.StateRoot) {
		t.Fatal("installed live state root mismatch")
	}
}

                                                                                     
                                                                                           
                                                                            
func TestLtHashDefeatsGF2GaussianEliminationXORCollision(t *testing.T) {
	legacyLeaf := func(k string, v []byte) [32]byte {
		h := sha256.New()
		h.Write([]byte("dex-state-leaf-v1"))
		var b [8]byte
		binary.BigEndian.PutUint64(b[:], uint64(len(k)))
		h.Write(b[:])
		h.Write([]byte(k))
		binary.BigEndian.PutUint64(b[:], uint64(len(v)))
		h.Write(b[:])
		h.Write(v)
		var out [32]byte
		copy(out[:], h.Sum(nil))
		return out
	}

	targetKey := "v1_balance_0xattacker_FB"
	honestVal := []byte("0000000000000000100")            
	forgedVal := []byte("1000000000000000000")                           

	var targetDelta [32]byte
	hLeaf, fLeaf := legacyLeaf(targetKey, honestVal), legacyLeaf(targetKey, forgedVal)
	for i := range targetDelta {
		targetDelta[i] = hLeaf[i] ^ fLeaf[i]
	}

	                                                                     
	const numPads = 320
	padKeys := make([]string, numPads)
	padV0 := make([][]byte, numPads)
	padV1 := make([][]byte, numPads)
	vecs := make([][32]byte, numPads)
	for i := 0; i < numPads; i++ {
		padKeys[i] = fmt.Sprintf("v1_account_pad_%04d", i)
		padV0[i] = []byte(fmt.Sprintf("padA-%04d", i))
		padV1[i] = []byte(fmt.Sprintf("padB-%04d", i))
		l0, l1 := legacyLeaf(padKeys[i], padV0[i]), legacyLeaf(padKeys[i], padV1[i])
		for b := range vecs[i] {
			vecs[i][b] = l0[b] ^ l1[b]
		}
	}

	                                                                                
	type basisRow struct {
		vec  [32]byte
		mask [numPads/64 + 1]uint64
	}
	var basis [256]*basisRow
	getBit := func(v *[32]byte, bit int) bool {
		return (v[bit/8] & (1 << uint(bit%8))) != 0
	}
	for i := 0; i < numPads; i++ {
		cur := basisRow{vec: vecs[i]}
		cur.mask[i/64] |= 1 << uint(i%64)
		for bit := 0; bit < 256; bit++ {
			if !getBit(&cur.vec, bit) {
				continue
			}
			if basis[bit] == nil {
				rowCopy := cur
				basis[bit] = &rowCopy
				break
			}
			for b := range cur.vec {
				cur.vec[b] ^= basis[bit].vec[b]
			}
			for w := range cur.mask {
				cur.mask[w] ^= basis[bit].mask[w]
			}
		}
	}

	rem := targetDelta
	var sol [numPads/64 + 1]uint64
	for bit := 0; bit < 256; bit++ {
		if !getBit(&rem, bit) {
			continue
		}
		if basis[bit] == nil {
			t.Fatalf("GF(2) basis incomplete at bit %d", bit)
		}
		for b := range rem {
			rem[b] ^= basis[bit].vec[b]
		}
		for w := range sol {
			sol[w] ^= basis[bit].mask[w]
		}
	}

	                                                                          
	var xorHonest, xorForged [32]byte
	var ltHonest, ltForged StateRootAccumulator

	xorInto := func(dst *[32]byte, l [32]byte) {
		for i := range dst {
			dst[i] ^= l[i]
		}
	}
	xorInto(&xorHonest, legacyLeaf(targetKey, honestVal))
	xorInto(&xorForged, legacyLeaf(targetKey, forgedVal))
	ltHonest.Add(targetKey, honestVal)
	ltForged.Add(targetKey, forgedVal)

	for i := 0; i < numPads; i++ {
		xorInto(&xorHonest, legacyLeaf(padKeys[i], padV0[i]))
		ltHonest.Add(padKeys[i], padV0[i])
		if (sol[i/64] & (1 << uint(i%64))) != 0 {
			xorInto(&xorForged, legacyLeaf(padKeys[i], padV1[i]))
			ltForged.Add(padKeys[i], padV1[i])
		} else {
			xorInto(&xorForged, legacyLeaf(padKeys[i], padV0[i]))
			ltForged.Add(padKeys[i], padV0[i])
		}
	}

	if xorHonest != xorForged {
		t.Fatal("test setup failed: legacy XOR digests should collide")
	}
	if ltHonest.KeyCount != ltForged.KeyCount ||
		ltHonest.TotalKeyBytes != ltForged.TotalKeyBytes ||
		ltHonest.TotalValueBytes != ltForged.TotalValueBytes {
		t.Fatal("test setup failed: counts/byte sizes should match")
	}
	if bytes.Equal(ltHonest.RootBytes(), ltForged.RootBytes()) {
		t.Fatal("SECURITY FAILURE: LtHash16 collided on GF(2) XOR forgery pair")
	}
}

func TestLtHashParallelRebuildMatchesSerial(t *testing.T) {
	db, err := New(testPebbleConfig(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	updates := make([]KVUpdate, 2000)
	for i := range updates {
		updates[i] = KVUpdate{
			Key:                   fmt.Sprintf("v1_account_par_rb_%05d", i),
			Value:                 []byte(fmt.Sprintf("payload-%05d", i)),
			HasOldValue:           true,
			OldExists:             false,
			OldValueAuthoritative: true,
		}
	}
	if err := db.ApplyAccountUpdate(1, updates...); err != nil {
		t.Fatal(err)
	}

	oldProcs := runtime.GOMAXPROCS(1)
	defer runtime.GOMAXPROCS(oldProcs)
	serialFPs, err := db.ComputeShardFingerprints(0)
	if err != nil {
		t.Fatal(err)
	}
	runtime.GOMAXPROCS(4)
	parallelFPs, err := db.ComputeShardFingerprints(0)
	if err != nil {
		t.Fatal(err)
	}
	if len(serialFPs) != len(parallelFPs) {
		t.Fatalf("shard count mismatch: %d vs %d", len(serialFPs), len(parallelFPs))
	}
	for i := range serialFPs {
		if serialFPs[i] != parallelFPs[i] {
			t.Fatalf("shard %d mismatch between serial and parallel rebuild", i)
		}
	}
}
