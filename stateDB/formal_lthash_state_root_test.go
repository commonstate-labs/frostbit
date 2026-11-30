package statedb

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"testing"

	"golang.org/x/crypto/sha3"
)

                                                                                
                                                                           
const (
	refLeafDomain = "dex-state-leaf-lthash16-v2"
	refRootDomain = "dex-state-root-lthash16-v2"
)

type refLtHash [LtHashElements]uint16

func refHashLeaf(bizKey string, value []byte) refLtHash {
	h := sha3.NewShake256()
	var lenBuf [8]byte
	_, _ = h.Write([]byte(refLeafDomain))
	binary.BigEndian.PutUint64(lenBuf[:], uint64(len(bizKey)))
	_, _ = h.Write(lenBuf[:])
	_, _ = h.Write([]byte(bizKey))
	binary.BigEndian.PutUint64(lenBuf[:], uint64(len(value)))
	_, _ = h.Write(lenBuf[:])
	_, _ = h.Write(value)
	var raw [LtHashBytes]byte
	_, _ = h.Read(raw[:])
	var out refLtHash
	for i := range out {
		out[i] = binary.LittleEndian.Uint16(raw[i*2:])
	}
	return out
}

func refRootFromParts(keyCount, keyBytes, valBytes int64, lanes refLtHash) []byte {
	h := sha256.New()
	var lenBuf [8]byte
	_, _ = h.Write([]byte(refRootDomain))
	binary.BigEndian.PutUint64(lenBuf[:], uint64(keyCount))
	_, _ = h.Write(lenBuf[:])
	binary.BigEndian.PutUint64(lenBuf[:], uint64(keyBytes))
	_, _ = h.Write(lenBuf[:])
	binary.BigEndian.PutUint64(lenBuf[:], uint64(valBytes))
	_, _ = h.Write(lenBuf[:])
	var raw [LtHashBytes]byte
	for i, v := range lanes {
		binary.LittleEndian.PutUint16(raw[i*2:], v)
	}
	_, _ = h.Write(raw[:])
	return h.Sum(nil)
}

func refRootFromKVMap(state map[string][]byte) ([]byte, int64, int64, int64, refLtHash) {
	var kc, kb, vb int64
	var lanes refLtHash
	for k, v := range state {
		leaf := refHashLeaf(k, v)
		for i := range lanes {
			lanes[i] += leaf[i]
		}
		kc++
		kb += int64(len(k))
		vb += int64(len(v))
	}
	return refRootFromParts(kc, kb, vb, lanes), kc, kb, vb, lanes
}

func formalLtHashConfig(dir string, width int) Config {
	return Config{
		Backend:         BackendPebble,
		DataDir:         filepath.Join(dir, fmt.Sprintf("state_w%d", width)),
		ShardHexWidth:   width,
		CheckpointEvery: 10000,
		CheckpointKeep:  4,
		PageSize:        256,
		BlockCacheSize:  1 << 20,
	}
}

type failOnceUpdateStore struct {
	kvStore
	failNextUpdate bool
}

func (s *failOnceUpdateStore) Update(fn func(kvWriter) error) error {
	if s.failNextUpdate {
		s.failNextUpdate = false
		return errors.New("formal injected store.Update failure")
	}
	return s.kvStore.Update(fn)
}

func requireFormalLiveConsistent(t *testing.T, db *DB, expected map[string][]byte) {
	t.Helper()
	wantRoot, wantKC, wantKB, wantVB, wantLanes := refRootFromKVMap(expected)
	gotRoot := db.GetLiveFingerprintBytes()
	if !bytes.Equal(gotRoot, wantRoot) {
		t.Fatalf("live root mismatch (width=%d): got=%x want=%x", db.conf.ShardHexWidth, gotRoot, wantRoot)
	}
	                                                                                                 
	rebuilt, err := db.ComputeShardFingerprints(0)
	if err != nil {
		t.Fatalf("ComputeShardFingerprints(0): %v", err)
	}
	live := db.GetLiveShardFingerprints()
	sort.Slice(rebuilt, func(i, j int) bool { return rebuilt[i].Shard < rebuilt[j].Shard })
	sort.Slice(live, func(i, j int) bool { return live[i].Shard < live[j].Shard })
	if len(live) != len(rebuilt) {
		t.Fatalf("shard count mismatch: live=%d rebuilt=%d", len(live), len(rebuilt))
	}
	var acc StateRootAccumulator
	for i := range rebuilt {
		if live[i] != rebuilt[i] {
			t.Fatalf("shard %q drift: live=%+v rebuilt=%+v", rebuilt[i].Shard, live[i], rebuilt[i])
		}
		if err := acc.AddShard(rebuilt[i].KeyCount, rebuilt[i].TotalKeyBytes, rebuilt[i].TotalValueBytes, &rebuilt[i].LtHash); err != nil {
			t.Fatalf("AddShard(%s): %v", rebuilt[i].Shard, err)
		}
	}
	if acc.KeyCount != wantKC || acc.TotalKeyBytes != wantKB || acc.TotalValueBytes != wantVB {
		t.Fatalf("aggregate metadata mismatch: got=(%d,%d,%d) want=(%d,%d,%d)",
			acc.KeyCount, acc.TotalKeyBytes, acc.TotalValueBytes, wantKC, wantKB, wantVB)
	}
	if acc.Digest != LtHash(wantLanes) {
		t.Fatalf("aggregate LtHash mismatch against independent x/crypto oracle")
	}
	if !bytes.Equal(acc.RootBytes(), wantRoot) {
		t.Fatalf("rebuilt root mismatch: got=%x want=%x", acc.RootBytes(), wantRoot)
	}
	for k, wantVal := range expected {
		gotVal, exists, err := db.Get(k)
		if err != nil || !exists || !bytes.Equal(gotVal, wantVal) {
			t.Fatalf("disk key %q mismatch: exists=%v err=%v got=%x want=%x", k, exists, err, gotVal, wantVal)
		}
	}
}

                                                                                       
                                                                                      
                                                                                 
func TestFormalLtHashIndependentOracleAndEncoding(t *testing.T) {
	samples := []struct {
		k string
		v []byte
	}{
		{"v1_account_formal_01", []byte("alpha")},
		{"v1_account_formal_02", []byte{}},
		{"v1_account_formal_03", nil},
		{"v1_balance_formal_04", []byte{0x00, 0xff, 0x10, 0x20, 0x30}},
		{"ab", []byte("c")},
		{"a", []byte("bc")},
	}
	for _, s := range samples {
		prod := HashStateKVLeaf(s.k, s.v)
		ref := refHashLeaf(s.k, s.v)
		if prod != LtHash(ref) {
			t.Fatalf("leaf hash mismatch for key=%q against independent x/crypto/sha3 oracle", s.k)
		}
	}

	                                                      
	hAB := HashStateKVLeaf("ab", []byte("c"))
	hBC := HashStateKVLeaf("a", []byte("bc"))
	if hAB == hBC {
		t.Fatal("INV-LTHASH-06 violated: length-prefix split collision between (ab,c) and (a,bc)")
	}

	                                                                                  
	hEmpty := HashStateKVLeaf("v1_account_formal_empty", []byte{})
	hNil := HashStateKVLeaf("v1_account_formal_empty", nil)
	if hEmpty != hNil || hEmpty.IsZero() {
		t.Fatalf("INV-LTHASH-06 violated: empty/nil mismatch or zero leaf")
	}
	var emptyAcc, oneEmptyAcc StateRootAccumulator
	oneEmptyAcc.Add("v1_account_formal_empty", nil)
	if bytes.Equal(emptyAcc.RootBytes(), oneEmptyAcc.RootBytes()) {
		t.Fatal("INV-LTHASH-06 violated: present empty value collided with absent key")
	}

	                                                                                            
	dbl := hAB
	dbl.Add(&hAB)
	if dbl.IsZero() {
		t.Fatal("INV-LTHASH-06 violated: LtHash.Add self-cancelled like XOR")
	}
	var wrap LtHash
	for i := range wrap {
		wrap[i] = 65530 + uint16(i%6)
	}
	origWrap := wrap
	wrap.Add(&hAB)
	wrap.Add(&hBC)
	wrap.Sub(&hAB)
	wrap.Sub(&hBC)
	if wrap != origWrap {
		t.Fatal("INV-LTHASH-06 violated: modular uint16 wrap/borrow inverse failed")
	}

	                                                                         
	emptyRoot := emptyAcc.RootBytes()
	wantEmptyRoot := refRootFromParts(0, 0, 0, refLtHash{})
	if len(emptyRoot) != StateRootSize || IsZeroFingerprintBytes(emptyRoot) || !bytes.Equal(emptyRoot, wantEmptyRoot) {
		t.Fatalf("INV-LTHASH-06 violated: empty root mismatch got=%x want=%x", emptyRoot, wantEmptyRoot)
	}
	legacyV1 := sha256.New()
	_, _ = legacyV1.Write([]byte("dex-state-root-v1"))
	var zero24 [24]byte
	var zero2048 [LtHashBytes]byte
	_, _ = legacyV1.Write(zero24[:])
	_, _ = legacyV1.Write(zero2048[:])
	if bytes.Equal(emptyRoot, legacyV1.Sum(nil)) {
		t.Fatal("INV-LTHASH-06 violated: v2 root collided with v1 domain")
	}

	                                                                        
	kvList := []struct {
		k string
		v []byte
	}{
		{"v1_account_p1", []byte("v1")},
		{"v1_account_p2", []byte{}},
		{"v1_account_p3", []byte("longer-payload-3")},
		{"v1_balance_p4", []byte{1, 2, 3, 4, 5, 6, 7}},
	}
	perms := [][]int{
		{0, 1, 2, 3},
		{3, 2, 1, 0},
		{2, 0, 3, 1},
		{1, 3, 0, 2},
	}
	kvMap := make(map[string][]byte, len(kvList))
	for _, p := range kvList {
		kvMap[p.k] = p.v
	}
	wantPermRoot, _, _, _, wantPermLanes := refRootFromKVMap(kvMap)
	for _, perm := range perms {
		var acc StateRootAccumulator
		for _, idx := range perm {
			acc.Add(kvList[idx].k, kvList[idx].v)
		}
		if acc.Digest != LtHash(wantPermLanes) || !bytes.Equal(acc.RootBytes(), wantPermRoot) {
			t.Fatalf("INV-LTHASH-01 violated on perm %v", perm)
		}
	}
	                                
	var batchA, batchB, merged StateRootAccumulator
	batchA.Add(kvList[0].k, kvList[0].v)
	batchA.Add(kvList[2].k, kvList[2].v)
	batchB.Add(kvList[3].k, kvList[3].v)
	batchB.Add(kvList[1].k, kvList[1].v)
	if err := merged.AddShard(batchA.KeyCount, batchA.TotalKeyBytes, batchA.TotalValueBytes, &batchA.Digest); err != nil {
		t.Fatal(err)
	}
	if err := merged.AddShard(batchB.KeyCount, batchB.TotalKeyBytes, batchB.TotalValueBytes, &batchB.Digest); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(merged.RootBytes(), wantPermRoot) {
		t.Fatal("INV-LTHASH-01 violated on split batch merge")
	}
}

                                                          
type itfBigInt struct {
	Val string `json:"#bigint"`
}

func (b itfBigInt) Int64() int64 {
	v, err := strconv.ParseInt(b.Val, 10, 64)
	if err != nil {
		panic(err)
	}
	return v
}

type itfIntMap struct {
	Pairs [][2]itfBigInt `json:"#map"`
}

func (m itfIntMap) ToMap() map[int64]int64 {
	out := make(map[int64]int64, len(m.Pairs))
	for _, p := range m.Pairs {
		out[p[0].Int64()] = p[1].Int64()
	}
	return out
}

func loadITFStates[T any](t *testing.T, envVar string) []T {
	t.Helper()
	pattern := os.Getenv(envVar)
	if pattern == "" {
		t.Skipf("set %s (via formal/formal_lthash_state_root.ps1) to replay model ITF", envVar)
	}
	paths, err := filepath.Glob(pattern)
	if err != nil || len(paths) != 1 {
		t.Fatalf("expected 1 ITF matching %q, got %v (err=%v)", pattern, paths, err)
	}
	data, err := os.ReadFile(paths[0])
	if err != nil {
		t.Fatalf("read ITF %s: %v", paths[0], err)
	}
	var doc struct {
		States []T `json:"states"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatalf("unmarshal ITF %s: %v", paths[0], err)
	}
	if len(doc.States) < 2 {
		t.Fatalf("ITF %s too short: %d states", paths[0], len(doc.States))
	}
	return doc.States
}

var formalHotKeys = map[int64]string{
	1: "v1_account_lthash_k1",
	2: "v1_account_lthash_k2",
	3: "v1_account_lthash_k3",
	4: "v1_account_lthash_k4",
}

func formalValBytes(code int64) ([]byte, bool) {
	switch code {
	case 0:
		return nil, false
	case 1:
		return []byte{}, true
	case 2:
		return []byte("val-A"), true
	case 3:
		return []byte("val-B-5"), true
	case 4:
		return nil, true                                              
	default:
		panic(fmt.Sprintf("unknown model value code %d", code))
	}
}

func modelDiskToProdMap(m map[int64]int64) map[string][]byte {
	out := make(map[string][]byte)
	for k, code := range m {
		if b, present := formalValBytes(code); present {
			if b == nil {
				b = []byte{}
			}
			out[formalHotKeys[k]] = b
		}
	}
	return out
}

                                                                                    
                                                                                
                                                                                    
func TestFormalLtHashHotPathITF(t *testing.T) {
	type hotState struct {
		StepCount           itfBigInt `json:"stepCount"`
		Disk                itfIntMap `json:"disk"`
		LastOp              itfBigInt `json:"lastOp"`
		LastErr             bool      `json:"lastErr"`
		LastHasUnknownKey   bool      `json:"lastHasUnknownKey"`
		LastNonStatefulOnly bool      `json:"lastNonStatefulOnly"`
	}
	states := loadITFStates[hotState](t, "DEX_FORMAL_ITF_LTHASH_HOTPATH")
	if len(states) != 13 {
		t.Fatalf("expected 13 states (init + 12 edges), got %d", len(states))
	}

	db16, err := New(formalLtHashConfig(t.TempDir(), 1))
	if err != nil {
		t.Fatal(err)
	}
	defer db16.Close()
	db256, err := New(formalLtHashConfig(t.TempDir(), 2))
	if err != nil {
		t.Fatal(err)
	}
	defer db256.Close()

	wrap16 := &failOnceUpdateStore{kvStore: db16.store}
	wrap256 := &failOnceUpdateStore{kvStore: db256.store}
	db16.store = wrap16
	db256.store = wrap256

	requireFormalLiveConsistent(t, db16, map[string][]byte{})
	requireFormalLiveConsistent(t, db256, map[string][]byte{})

	const (
		kvOnlyKey   = "v1_txraw_formal_ignored"
		excludedKey = "v1_spot_acc_order_formal_excluded"
		unknownKey  = "unregistered_formal_unknown_key"
	)

	var appliedH uint64
	for edge := 0; edge < 12; edge++ {
		st := states[edge+1]
		beforeRoot16 := append([]byte(nil), db16.GetLiveFingerprintBytes()...)
		beforeRoot256 := append([]byte(nil), db256.GetLiveFingerprintBytes()...)

		var kvs []KVUpdate
		var injectTxFail bool
		isInternalMeta := false

		switch edge {
		case 0:                                                       
			kvs = []KVUpdate{
				{Key: formalHotKeys[1], Value: []byte("val-A"), HasOldValue: true, OldExists: false, OldValueAuthoritative: true},
				{Key: formalHotKeys[2], Value: []byte{}, HasOldValue: true, OldExists: false, OldValueAuthoritative: true},
				{Key: kvOnlyKey, Value: []byte("ignore-kv")},
			}
		case 1:                                                                        
			kvs = []KVUpdate{
				{Key: formalHotKeys[3], Value: []byte("val-B-5"), HasOldValue: true, OldExists: false, OldValueAuthoritative: true},
				{Key: formalHotKeys[4], Value: nil},
				{Key: excludedKey, Value: []byte("ignore-excluded")},
			}
		case 2:                                                                                    
			kvs = []KVUpdate{
				{Key: formalHotKeys[1], Value: []byte("val-B-5")},
				{Key: formalHotKeys[3], Value: []byte("val-B-5"), HasOldValue: true, OldExists: false, OldValueAuthoritative: false},
			}
		case 3:                                                               
			kvs = []KVUpdate{
				{Key: formalHotKeys[2], Value: []byte("val-A"), HasOldValue: true, OldExists: true, OldValue: []byte{}},
				{Key: formalHotKeys[4], Value: []byte("val-A")},
			}
		case 4:                                                                                       
			kvs = []KVUpdate{
				{Key: formalHotKeys[1], Value: []byte("val-A"), HasOldValue: true, OldExists: true, OldValue: []byte("val-B-5")},
				{Key: formalHotKeys[1], Value: nil, HasOldValue: true, OldExists: true, OldValue: []byte("val-A")},
			}
		case 5:                                                                                                
			kvs = []KVUpdate{
				{Key: formalHotKeys[3], Deleted: true},
				{Key: formalHotKeys[1], Deleted: true, HasOldValue: true, OldExists: true, OldValue: nil},
			}
		case 6:                                                   
			kvs = []KVUpdate{
				{Key: formalHotKeys[1], Deleted: true, HasOldValue: true, OldExists: false, OldValueAuthoritative: false},
			}
		case 7:                                                                                 
			injectTxFail = true
			kvs = []KVUpdate{
				{Key: formalHotKeys[2], Value: []byte("val-B-5"), HasOldValue: true, OldExists: true, OldValue: []byte("val-A")},
				{Key: formalHotKeys[4], Deleted: true},
			}
		case 8:                        
			kvs = []KVUpdate{{Key: kvOnlyKey, Value: []byte("kv-only-step8")}}
		case 9:                              
			kvs = []KVUpdate{{Key: excludedKey, Value: []byte("excluded-only-step9")}}
		case 10:                                                            
			kvs = []KVUpdate{
				{Key: formalHotKeys[1], Value: []byte("val-A"), HasOldValue: true, OldExists: false, OldValueAuthoritative: true},
				{Key: unknownKey, Value: []byte("must-reject")},
			}
		case 11:                                                            
			isInternalMeta = true
		}

		var err16, err256 error
		if isInternalMeta {
			writeMeta := func(db *DB) error {
				return db.store.Update(func(tx kvWriter) error {
					if err := tx.Set(kMetaAppliedBlock(999999), []byte("meta-only")); err != nil {
						return err
					}
					return tx.Set(kCpIndex(999999), []byte("cp-only"))
				})
			}
			err16 = writeMeta(db16)
			err256 = writeMeta(db256)
		} else {
			nextH := appliedH + 1
			if injectTxFail {
				wrap16.failNextUpdate = true
				wrap256.failNextUpdate = true
			}
			err16 = db16.ApplyAccountUpdateWithOptions(nextH, ApplyOptions{BlockID: fmt.Sprintf("b-%d", nextH)}, kvs...)
			err256 = db256.ApplyAccountUpdateWithOptions(nextH, ApplyOptions{BlockID: fmt.Sprintf("b-%d", nextH)}, kvs...)
			if err16 == nil && err256 == nil {
				appliedH = nextH
			}
		}

		if (err16 != nil) != st.LastErr || (err256 != nil) != st.LastErr {
			t.Fatalf("edge %d err mismatch: err16=%v err256=%v wantErr=%v", edge, err16, err256, st.LastErr)
		}
		if st.LastErr || st.LastNonStatefulOnly {
			if !bytes.Equal(db16.GetLiveFingerprintBytes(), beforeRoot16) ||
				!bytes.Equal(db256.GetLiveFingerprintBytes(), beforeRoot256) {
				t.Fatalf("edge %d polluted live fingerprint (lastErr=%v nonStateOnly=%v)", edge, st.LastErr, st.LastNonStatefulOnly)
			}
		}

		expectedMap := modelDiskToProdMap(st.Disk.ToMap())
		requireFormalLiveConsistent(t, db16, expectedMap)
		requireFormalLiveConsistent(t, db256, expectedMap)
		if !bytes.Equal(db16.GetLiveFingerprintBytes(), db256.GetLiveFingerprintBytes()) {
			t.Fatalf("edge %d INV-LTHASH-04 violated: 16-shard root != 256-shard root", edge)
		}
	}
}

                                                              
                                                                                
                                                                               
                                      
func TestFormalLtHashParallelWorkerAndLayoutEquivalence(t *testing.T) {
	db16, err := New(formalLtHashConfig(t.TempDir(), 1))
	if err != nil {
		t.Fatal(err)
	}
	defer db16.Close()
	db256, err := New(formalLtHashConfig(t.TempDir(), 2))
	if err != nil {
		t.Fatal(err)
	}
	defer db256.Close()

	wrap16 := &failOnceUpdateStore{kvStore: db16.store}
	wrap256 := &failOnceUpdateStore{kvStore: db256.store}
	db16.store = wrap16
	db256.store = wrap256

	const nKeys = 600                                                                         
	expected := make(map[string][]byte, nKeys)

	                                                                                            
	seed := make([]KVUpdate, 0, nKeys+20)
	for i := 0; i < nKeys; i++ {
		k := fmt.Sprintf("v1_account_par_%04d", i)
		var v []byte
		switch i % 4 {
		case 0:
			v = []byte{}
		case 1:
			v = nil
		default:
			v = []byte(fmt.Sprintf("seed-value-%04d", i))
		}
		if i%2 == 0 {
			seed = append(seed, KVUpdate{Key: k, Value: v, HasOldValue: true, OldExists: false, OldValueAuthoritative: true})
		} else {
			seed = append(seed, KVUpdate{Key: k, Value: v})
		}
		if v == nil {
			expected[k] = []byte{}
		} else {
			expected[k] = v
		}
	}
	for i := 0; i < 20; i++ {
		seed = append(seed, KVUpdate{Key: fmt.Sprintf("v1_txraw_par_kv_%d", i), Value: []byte("kv")})
	}
	if err := db16.ApplyAccountUpdate(1, seed...); err != nil {
		t.Fatal(err)
	}
	if err := db256.ApplyAccountUpdate(1, seed...); err != nil {
		t.Fatal(err)
	}
	requireFormalLiveConsistent(t, db16, expected)
	requireFormalLiveConsistent(t, db256, expected)
	if !bytes.Equal(db16.GetLiveFingerprintBytes(), db256.GetLiveFingerprintBytes()) {
		t.Fatal("16-shard vs 256-shard mismatch after parallel seed")
	}

	                                                                                             
	                                                                   
	b2 := make([]KVUpdate, 0, nKeys+80)
	for i := 0; i < nKeys; i++ {
		k := fmt.Sprintf("v1_account_par_%04d", i)
		oldV := expected[k]
		switch i % 6 {
		case 0:                  
			nv := []byte(fmt.Sprintf("auth-upd-%d", i))
			b2 = append(b2, KVUpdate{Key: k, Value: nv, HasOldValue: true, OldExists: true, OldValue: oldV})
			expected[k] = nv
		case 1:                                          
			nv := []byte(fmt.Sprintf("nonauth-upd-%d", i))
			b2 = append(b2, KVUpdate{Key: k, Value: nv})
			expected[k] = nv
		case 2:                                             
			b2 = append(b2, KVUpdate{Key: k, Value: []byte{}, HasOldValue: true, OldExists: false, OldValueAuthoritative: false})
			expected[k] = []byte{}
		case 3:               
			b2 = append(b2, KVUpdate{Key: k, Deleted: true, HasOldValue: true, OldExists: true, OldValue: oldV})
			delete(expected, k)
		case 4:                   
			b2 = append(b2, KVUpdate{Key: k, Deleted: true})
			delete(expected, k)
		case 5:                                                                       
			nv1 := []byte("intermediate")
			nv2 := []byte(fmt.Sprintf("final-dedup-%d", i))
			b2 = append(b2,
				KVUpdate{Key: k, Value: nv1, HasOldValue: true, OldExists: true, OldValue: oldV},
				KVUpdate{Key: k, Value: nv2, HasOldValue: true, OldExists: true, OldValue: nv1},
			)
			expected[k] = nv2
		}
	}
	for i := 0; i < 40; i++ {
		b2 = append(b2, KVUpdate{Key: fmt.Sprintf("v1_account_absent_%d", i), Deleted: true})
	}
	if err := db16.ApplyAccountUpdate(2, b2...); err != nil {
		t.Fatal(err)
	}
	if err := db256.ApplyAccountUpdate(2, b2...); err != nil {
		t.Fatal(err)
	}
	requireFormalLiveConsistent(t, db16, expected)
	requireFormalLiveConsistent(t, db256, expected)
	if !bytes.Equal(db16.GetLiveFingerprintBytes(), db256.GetLiveFingerprintBytes()) {
		t.Fatal("INV-LTHASH-04 violated: 16-shard vs 256-shard mismatch after mixed parallel block")
	}

	                                                                                               
	rootBeforeFail := append([]byte(nil), db16.GetLiveFingerprintBytes()...)
	b3 := make([]KVUpdate, 0, 320)
	for i := 0; i < 320; i++ {
		b3 = append(b3, KVUpdate{Key: fmt.Sprintf("v1_account_fail_%04d", i), Value: []byte("must-rollback")})
	}
	wrap16.failNextUpdate = true
	wrap256.failNextUpdate = true
	if err := db16.ApplyAccountUpdate(3, b3...); err == nil {
		t.Fatal("expected injected failure on db16")
	}
	if err := db256.ApplyAccountUpdate(3, b3...); err == nil {
		t.Fatal("expected injected failure on db256")
	}
	if !bytes.Equal(db16.GetLiveFingerprintBytes(), rootBeforeFail) || !bytes.Equal(db256.GetLiveFingerprintBytes(), rootBeforeFail) {
		t.Fatal("INV-LTHASH-05 violated: failed multi-worker batch polluted RAM fingerprints")
	}
	requireFormalLiveConsistent(t, db16, expected)
	requireFormalLiveConsistent(t, db256, expected)
}

                                                                                       
                                                                                                      
                                                                 
func TestFormalLtHashManifestAndAuthITF(t *testing.T) {
	type mfDisk struct {
		K1 itfBigInt `json:"k1"`
		K2 itfBigInt `json:"k2"`
		K3 itfBigInt `json:"k3"`
		K4 itfBigInt `json:"k4"`
	}
	type mfState struct {
		StepCount             itfBigInt `json:"stepCount"`
		Disk                  mfDisk    `json:"disk"`
		Height                itfBigInt `json:"height"`
		LastOp                itfBigInt `json:"lastOp"`
		LastErr               bool      `json:"lastErr"`
		LastManifestCase      itfBigInt `json:"lastManifestCase"`
		LastManifestTarget    mfDisk    `json:"lastManifestTargetDisk"`
		LastManifestSelfValid bool      `json:"lastManifestSelfValid"`
		LastManifestAccepted  bool      `json:"lastManifestAccepted"`
		LastCompareMatched    bool      `json:"lastCompareMatched"`
		LastCompareAuthOK     bool      `json:"lastCompareAuthOK"`
	}
	states := loadITFStates[mfState](t, "DEX_FORMAL_ITF_LTHASH_MANIFEST")
	if len(states) != 29 {
		t.Fatalf("expected 29 states (init + 28 edges), got %d", len(states))
	}

	toDiskMap := func(d mfDisk) map[string][]byte {
		m := map[int64]int64{1: d.K1.Int64(), 2: d.K2.Int64(), 3: d.K3.Int64(), 4: d.K4.Int64()}
		return modelDiskToProdMap(m)
	}

	                                                                                         
	buildExportDir := func(t *testing.T, height uint64, targetMap map[string][]byte) (string, checkpointManifest) {
		t.Helper()
		srcDir := t.TempDir()
		srcDB, err := New(formalLtHashConfig(srcDir, 1))
		if err != nil {
			t.Fatal(err)
		}
		defer srcDB.Close()
		kvs := make([]KVUpdate, 0, len(targetMap))
		for k, v := range targetMap {
			kvs = append(kvs, KVUpdate{Key: k, Value: v})
		}
		if err := srcDB.ApplyAccountUpdateWithOptions(height, ApplyOptions{ForceCheckpoint: true, BlockID: fmt.Sprintf("src-%d", height)}, kvs...); err != nil {
			t.Fatal(err)
		}
		m, err := srcDB.readCheckpointManifest(height)
		if err != nil {
			t.Fatal(err)
		}
		exportRoot := t.TempDir()
		cpName := checkpointDirName(height)
		if err := copyCheckpointImportDir(context.Background(), srcDB.checkpointPath(height), filepath.Join(exportRoot, cpName)); err != nil {
			t.Fatal(err)
		}
		rawM, err := json.MarshalIndent(m, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(exportRoot, cpName+".manifest.json"), rawM, 0o644); err != nil {
			t.Fatal(err)
		}
		return exportRoot, m
	}

	writeManifest := func(t *testing.T, exportRoot string, height uint64, m checkpointManifest) {
		t.Helper()
		rawM, err := json.MarshalIndent(m, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(exportRoot, checkpointDirName(height)+".manifest.json"), rawM, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	liveDB, err := New(formalLtHashConfig(t.TempDir(), 1))
	if err != nil {
		t.Fatal(err)
	}
	defer liveDB.Close()

	for edge := 0; edge < 28; edge++ {
		st := states[edge+1]
		beforeRoot := append([]byte(nil), liveDB.GetLiveFingerprintBytes()...)

		switch st.LastOp.Int64() {
		case 1:                 
			caseID := st.LastManifestCase.Int64()
			targetMap := toDiskMap(st.LastManifestTarget)
			targetH := uint64(edge + 1)
			if caseID == 0 && !st.LastErr {
				targetH = uint64(st.Height.Int64())
			}

			                                                                                         
			if caseID == 0 && st.LastErr {
				                                                                                                    
				rbDB, err := New(formalLtHashConfig(t.TempDir(), 1))
				if err != nil {
					t.Fatal(err)
				}
				seedMap := map[string][]byte{formalHotKeys[2]: []byte("pre-rollback")}
				if err := rbDB.ApplyAccountUpdateWithOptions(1, ApplyOptions{BlockID: "seed-1"}, KVUpdate{Key: formalHotKeys[2], Value: []byte("pre-rollback")}); err != nil {
					rbDB.Close()
					t.Fatal(err)
				}
				preRoot := append([]byte(nil), rbDB.GetLiveFingerprintBytes()...)
				exportDir, goodM := buildExportDir(t, 2, targetMap)
				                                                                                          
				                                                                                             
				                                             
				tamperedM := goodM
				tamperedM.StateRoot = append([]byte(nil), goodM.StateRoot...)
				tamperedM.StateRoot[31] ^= 0x01
				cpSubDir := filepath.Join(exportDir, checkpointDirName(2))
				if err := rbDB.replaceLiveWithExtractedCheckpoint(2, "block-2", cpSubDir, tamperedM); err == nil {
					rbDB.Close()
					t.Fatal("edge 18: expected midpoint install failure")
				}
				if !bytes.Equal(rbDB.GetLiveFingerprintBytes(), preRoot) {
					rbDB.Close()
					t.Fatal("INV-LTHASH-05 violated: checkpoint install rollback left polluted RAM liveFingerprints")
				}
				requireFormalLiveConsistent(t, rbDB, seedMap)
				rbDB.Close()
				continue
			}

			exportDir, goodM := buildExportDir(t, targetH, targetMap)
			m := goodM
			checkH := targetH
			expRoot := append([]byte(nil), goodM.StateRoot...)

			switch caseID {
			case 0:            
			case 1:                     
				m.Version = 1
			case 2:                  
				checkH = 0
				m.Height = 0
			case 3:                      
				m.Height = targetH + 1
			case 4:                   
				m.StateRoot = goodM.StateRoot[:8]
			case 5:                
				m.StateRoot = make([]byte, StateRootSize)
				expRoot = make([]byte, StateRootSize)
			case 6:                   
				m.Shards = nil
			case 7:                       
				m.Shards[0].Shard = ""
			case 8:                                                                                       
				emptyIdx := -1
				var emptyShard checkpointShardManifest
				for i, sh := range m.Shards {
					if sh.KeyCount == 0 {
						emptyIdx = i
						emptyShard = sh
						break
					}
				}
				if emptyIdx < 0 {
					t.Fatal("expected at least one empty shard in 16-shard layout")
				}
				dupIdx := -1
				for i := range m.Shards {
					if i != emptyIdx && m.Shards[i].KeyCount == 0 {
						dupIdx = i
						break
					}
				}
				if dupIdx < 0 {
					t.Fatal("expected two empty shards in 16-shard layout")
				}
				m.Shards[dupIdx] = emptyShard                                                                  
			case 9:                    
				for i, sh := range m.Shards {
					if sh.KeyCount == 0 {
						m.Shards = append(m.Shards[:i], m.Shards[i+1:]...)
						break
					}
				}
			case 10:                    
				m.Shards[0].Shard = "zz"
			case 11:                      
				m.Shards = append(m.Shards, checkpointShardManifest{Shard: "10", LtHash: make([]byte, LtHashBytes)})
			case 12:                                                
				m.Shards[0].LtHash = make([]byte, 32)
			case 13:               
				m.Shards[0].KeyCount = -1
			case 14:                                                            
				m.Shards[0].TotalValueBytes = math.MaxInt64/2 + 100
				m.Shards[1].TotalValueBytes = math.MaxInt64/2 + 100
				                                                                  
				wrappedVB := m.Shards[0].TotalValueBytes + m.Shards[1].TotalValueBytes
				for i := 2; i < len(m.Shards); i++ {
					wrappedVB += m.Shards[i].TotalValueBytes
				}
				m.TotalValueBytes = wrappedVB
				var accDigest LtHash
				for _, sh := range m.Shards {
					d, _ := UnmarshalLtHash(sh.LtHash)
					accDigest.Add(&d)
				}
				m.StateRoot = StateRootFromParts(m.KeyCount, m.TotalKeyBytes, m.TotalValueBytes, &accDigest)
				expRoot = m.StateRoot
			case 15:                             
				m.KeyCount++
			case 16:                                                             
				m.StateRoot = append([]byte(nil), goodM.StateRoot...)
				m.StateRoot[31] ^= 0x01
				expRoot = m.StateRoot
			case 17:                                                                          
				cpPath := filepath.Join(exportDir, checkpointDirName(targetH))
				stStore, err := newPebbleStore(cpPath, Config{TableCacheShards: 1, BlockCacheSize: 1 << 20})
				if err != nil {
					t.Fatal(err)
				}
				tamperKey := kState(shardOf(formalHotKeys[1], 1), formalHotKeys[1])
				if err := stStore.Update(func(tx kvWriter) error {
					return tx.Set(tamperKey, []byte("tampered-sst-payload"))
				}); err != nil {
					stStore.Close()
					t.Fatal(err)
				}
				stStore.Close()
			case 18:                                                                                   
				expRoot = append([]byte(nil), goodM.StateRoot...)
				expRoot[31] ^= 0x01
			default:
				t.Fatalf("unexpected manifest case %d", caseID)
			}

			                                                                             
			_, _, selfErr := liveDB.validateAndExtractManifest(checkH, m)
			if caseID == 5 && (selfErr == nil || !bytes.Contains([]byte(selfErr.Error()), []byte("zero"))) {
				t.Fatalf("edge %d (MF_ZERO_ROOT) must fail explicitly on zero-root guard, got err=%v", edge, selfErr)
			}
			selfValid := (selfErr == nil) && (len(expRoot) == StateRootSize && !IsZeroFingerprintBytes(expRoot) && bytes.Equal(m.StateRoot, expRoot))
			if selfValid != st.LastManifestSelfValid {
				t.Fatalf("edge %d (case %d) self-validation mismatch: got=%v (err=%v) want=%v",
					edge, caseID, selfValid, selfErr, st.LastManifestSelfValid)
			}

			                                                                                                                
			if checkH > 0 {
				writeManifest(t, exportDir, targetH, m)
			}
			if caseID == 17 {
				                                                                                                  
				cpSub := filepath.Join(exportDir, checkpointDirName(targetH))
				mfFile := filepath.Join(exportDir, checkpointDirName(targetH)+".manifest.json")
				if _, err := liveDB.validateExtractedCheckpoint(checkH, cpSub, mfFile, expRoot); err == nil {
					t.Fatalf("edge %d (MF_SST_TAMPERED) escaped validateExtractedCheckpoint", edge)
				}
			}
			installErr := liveDB.InstallCheckpointDir(context.Background(), checkH, fmt.Sprintf("blk-%d", checkH), exportDir, expRoot)
			if (installErr == nil) != st.LastManifestAccepted {
				t.Fatalf("edge %d (case %d) InstallCheckpointDir mismatch: err=%v wantAccepted=%v",
					edge, caseID, installErr, st.LastManifestAccepted)
			}
			if st.LastErr {
				if !bytes.Equal(liveDB.GetLiveFingerprintBytes(), beforeRoot) {
					t.Fatalf("edge %d (case %d) failed install polluted live fingerprint", edge, caseID)
				}
			}
			requireFormalLiveConsistent(t, liveDB, toDiskMap(st.Disk))

		case 2:                                                        
			mode := edge - 20
			curRoot := liveDB.GetLiveFingerprintBytes()
			var left, right []byte
			switch mode {
			case 0:                   
				left, right = curRoot, append([]byte(nil), curRoot...)
			case 1:                                                 
				forged := append([]byte(nil), curRoot...)
				forged[31] ^= 0x80
				left, right = curRoot, forged
			case 2:                    
				left, right = curRoot, FingerprintToBytes(ParseFingerprintFromBytes(curRoot))
			case 3:                                                     
				diag := FingerprintToBytes(ParseFingerprintFromBytes(curRoot))
				left, right = diag, append([]byte(nil), diag...)
			case 4:                       
				left, right = curRoot, make([]byte, StateRootSize)
			case 5:                                
				left, right = make([]byte, StateRootSize), make([]byte, StateRootSize)
			case 6:                                                        
				acc := liveDB.getLiveAccumulatorLocked()
				h := sha256.New()
				_, _ = h.Write([]byte("dex-state-root-v1"))
				writeU64Hash(h, uint64(acc.KeyCount))
				writeU64Hash(h, uint64(acc.TotalKeyBytes))
				writeU64Hash(h, uint64(acc.TotalValueBytes))
				raw := acc.Digest.Bytes()
				_, _ = h.Write(raw[:])
				left, right = curRoot, h.Sum(nil)
			case 7:              
				left, right = curRoot, append(append([]byte(nil), curRoot...), 0x00)
			default:
				t.Fatalf("unexpected compare mode %d", mode)
			}
			_, _, matched := CompareFingerprintBytes(left, right)
			authOK := matched && !IsZeroFingerprintBytes(left) && !IsZeroFingerprintBytes(right)
			if matched != st.LastCompareMatched || authOK != st.LastCompareAuthOK {
				t.Fatalf("edge %d (compare mode %d) mismatch: got=(matched=%v,auth=%v) want=(matched=%v,auth=%v)",
					edge, mode, matched, authOK, st.LastCompareMatched, st.LastCompareAuthOK)
			}
		default:
			t.Fatalf("unexpected lastOp %d on edge %d", st.LastOp.Int64(), edge)
		}
	}
}
