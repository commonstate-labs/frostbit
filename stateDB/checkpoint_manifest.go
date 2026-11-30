package statedb

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"sort"
)

const checkpointManifestVersion = 2

type checkpointShardManifest struct {
	Shard           string `json:"shard"`
	KeyCount        int64  `json:"key_count"`
	TotalKeyBytes   int64  `json:"total_key_bytes"`
	TotalValueBytes int64  `json:"total_value_bytes"`
	LtHash          []byte `json:"lt_hash"`
}

type checkpointManifest struct {
	Version         int                       `json:"version"`
	Height          uint64                    `json:"height"`
	StateRoot       []byte                    `json:"state_root"`
	KeyCount        int64                     `json:"key_count"`
	TotalKeyBytes   int64                     `json:"total_key_bytes"`
	TotalValueBytes int64                     `json:"total_value_bytes"`
	Shards          []checkpointShardManifest `json:"shards"`
	CreatedUnixNano int64                     `json:"created_unix_nano"`
}

func (s *DB) checkpointManifestPath(height uint64) string {
	return s.checkpointPath(height) + ".manifest.json"
}

func (s *DB) buildCheckpointManifestLocked(height uint64, createdUnixNano int64) checkpointManifest {
	fps := make([]ShardFingerprint, 0, len(s.shards))
	for _, sh := range s.shards {
		if fp := s.liveFingerprints[sh]; fp != nil {
			fps = append(fps, *fp)
		} else {
			fps = append(fps, ShardFingerprint{Shard: sh})
		}
	}
	return buildCheckpointManifestFromSlice(height, createdUnixNano, fps)
}

func buildCheckpointManifestFromSlice(height uint64, createdUnixNano int64, fingerprints []ShardFingerprint) checkpointManifest {
	var acc StateRootAccumulator
	m := checkpointManifest{
		Version:         checkpointManifestVersion,
		Height:          height,
		CreatedUnixNano: createdUnixNano,
		Shards:          make([]checkpointShardManifest, 0, len(fingerprints)),
	}
	for i := range fingerprints {
		fp := &fingerprints[i]
		acc.KeyCount += fp.KeyCount
		acc.TotalKeyBytes += fp.TotalKeyBytes
		acc.TotalValueBytes += fp.TotalValueBytes
		acc.Digest.Add(&fp.LtHash)
		m.Shards = append(m.Shards, checkpointShardManifest{
			Shard:           fp.Shard,
			KeyCount:        fp.KeyCount,
			TotalKeyBytes:   fp.TotalKeyBytes,
			TotalValueBytes: fp.TotalValueBytes,
			LtHash:          fp.LtHash.BytesSlice(),
		})
	}
	m.StateRoot = acc.RootBytes()
	m.KeyCount = acc.KeyCount
	m.TotalKeyBytes = acc.TotalKeyBytes
	m.TotalValueBytes = acc.TotalValueBytes
	sort.Slice(m.Shards, func(i, j int) bool { return m.Shards[i].Shard < m.Shards[j].Shard })
	return m
}

func (s *DB) buildCheckpointManifestFromStore(height uint64, createdUnixNano int64, store kvStore) (checkpointManifest, error) {
	fps, err := s.computeShardFingerprintsFromStore(store)
	if err != nil {
		return checkpointManifest{}, err
	}
	return buildCheckpointManifestFromSlice(height, createdUnixNano, fps), nil
}

func (s *DB) writeCheckpointManifestLocked(height uint64, createdUnixNano int64) error {
	path := s.checkpointManifestPath(height)
	data, err := json.MarshalIndent(s.buildCheckpointManifestLocked(height, createdUnixNano), "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	_ = os.Remove(path)
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func (s *DB) readCheckpointManifest(height uint64) (checkpointManifest, error) {
	return readCheckpointManifestFile(s.checkpointManifestPath(height))
}

func readCheckpointManifestFile(path string) (checkpointManifest, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return checkpointManifest{}, err
	}
	var got checkpointManifest
	if err := json.Unmarshal(data, &got); err != nil {
		return checkpointManifest{}, err
	}
	return got, nil
}

func (s *DB) validateAndExtractManifest(height uint64, got checkpointManifest) ([]ShardInfo, []ShardFingerprint, error) {
	if height == 0 {
		return nil, nil, fmt.Errorf("checkpoint manifest height must be > 0")
	}
	if got.Version != checkpointManifestVersion {
		return nil, nil, fmt.Errorf("manifest version mismatch: got=%d want=%d", got.Version, checkpointManifestVersion)
	}
	if got.Height != height {
		return nil, nil, fmt.Errorf("manifest height mismatch: got=%d want=%d", got.Height, height)
	}
	if len(got.StateRoot) != StateRootSize {
		return nil, nil, fmt.Errorf("manifest state root length mismatch: got=%d want=%d", len(got.StateRoot), StateRootSize)
	}
	if IsZeroFingerprintBytes(got.StateRoot) {
		return nil, nil, fmt.Errorf("manifest state root is zero")
	}
	if len(got.Shards) != len(s.shards) {
		return nil, nil, fmt.Errorf("manifest shard count mismatch: got=%d want=%d", len(got.Shards), len(s.shards))
	}

	expectedShards := make(map[string]struct{}, len(s.shards))
	for _, sh := range s.shards {
		expectedShards[sh] = struct{}{}
	}
	shards := make([]ShardInfo, 0, len(got.Shards))
	fingerprints := make([]ShardFingerprint, 0, len(got.Shards))
	seen := make(map[string]struct{}, len(got.Shards))
	var acc StateRootAccumulator
	for _, sh := range got.Shards {
		if sh.Shard == "" {
			return nil, nil, fmt.Errorf("manifest contains empty shard")
		}
		if _, ok := expectedShards[sh.Shard]; !ok {
			return nil, nil, fmt.Errorf("manifest contains unexpected shard %q", sh.Shard)
		}
		if _, ok := seen[sh.Shard]; ok {
			return nil, nil, fmt.Errorf("manifest contains duplicate shard %q", sh.Shard)
		}
		seen[sh.Shard] = struct{}{}
		digest, err := UnmarshalLtHash(sh.LtHash)
		if err != nil {
			return nil, nil, fmt.Errorf("manifest shard %q: %w", sh.Shard, err)
		}
		if err := acc.AddShard(sh.KeyCount, sh.TotalKeyBytes, sh.TotalValueBytes, &digest); err != nil {
			return nil, nil, fmt.Errorf("manifest shard %q: %w", sh.Shard, err)
		}
		shards = append(shards, ShardInfo{Shard: sh.Shard, Count: sh.KeyCount})
		fingerprints = append(fingerprints, ShardFingerprint{
			Shard:           sh.Shard,
			KeyCount:        sh.KeyCount,
			TotalKeyBytes:   sh.TotalKeyBytes,
			TotalValueBytes: sh.TotalValueBytes,
			LtHash:          digest,
		})
	}
	if got.KeyCount != acc.KeyCount || got.TotalKeyBytes != acc.TotalKeyBytes || got.TotalValueBytes != acc.TotalValueBytes {
		return nil, nil, fmt.Errorf("manifest aggregate metadata mismatch")
	}
	if !bytes.Equal(got.StateRoot, acc.RootBytes()) {
		return nil, nil, fmt.Errorf("manifest state root does not match shard metadata")
	}
	sort.Slice(shards, func(i, j int) bool { return shards[i].Shard < shards[j].Shard })
	sort.Slice(fingerprints, func(i, j int) bool { return fingerprints[i].Shard < fingerprints[j].Shard })
	return shards, fingerprints, nil
}

func (s *DB) LoadCheckpointShardMetadata(height uint64) ([]ShardInfo, []ShardFingerprint, error) {
	if height == 0 {
		return nil, nil, fmt.Errorf("checkpoint manifest height must be > 0")
	}
	got, err := s.readCheckpointManifest(height)
	if err != nil {
		return nil, nil, err
	}
	return s.validateAndExtractManifest(height, got)
}

func compareCheckpointManifest(got, want checkpointManifest) error {
	if got.Version != want.Version {
		return fmt.Errorf("manifest version mismatch: got=%d want=%d", got.Version, want.Version)
	}
	if got.Height != want.Height {
		return fmt.Errorf("manifest height mismatch: got=%d want=%d", got.Height, want.Height)
	}
	if len(got.StateRoot) != StateRootSize || len(want.StateRoot) != StateRootSize || !bytes.Equal(got.StateRoot, want.StateRoot) {
		return fmt.Errorf("manifest state root mismatch")
	}
	if got.KeyCount != want.KeyCount || got.TotalKeyBytes != want.TotalKeyBytes || got.TotalValueBytes != want.TotalValueBytes {
		return fmt.Errorf("manifest aggregate metadata mismatch")
	}
	if len(got.Shards) != len(want.Shards) {
		return fmt.Errorf("manifest shard count mismatch: got=%d want=%d", len(got.Shards), len(want.Shards))
	}
	sort.Slice(got.Shards, func(i, j int) bool { return got.Shards[i].Shard < got.Shards[j].Shard })
	for i := range want.Shards {
		g, w := got.Shards[i], want.Shards[i]
		if g.Shard != w.Shard || g.KeyCount != w.KeyCount || g.TotalKeyBytes != w.TotalKeyBytes || g.TotalValueBytes != w.TotalValueBytes || !bytes.Equal(g.LtHash, w.LtHash) {
			return fmt.Errorf("manifest shard %q mismatch", w.Shard)
		}
	}
	return nil
}

func (s *DB) validateCheckpointManifestFastLocked(height uint64, compareLive bool) error {
	got, err := s.readCheckpointManifest(height)
	if err != nil {
		return err
	}
	if _, _, err := s.validateAndExtractManifest(height, got); err != nil {
		return err
	}
	if !compareLive {
		return nil
	}
	return compareCheckpointManifest(got, s.buildCheckpointManifestLocked(height, got.CreatedUnixNano))
}

func (s *DB) validateCheckpointManifestLocked(height uint64) error {
	got, err := s.readCheckpointManifest(height)
	if err != nil {
		return err
	}
	if _, _, err := s.validateAndExtractManifest(height, got); err != nil {
		return err
	}
	store, err := s.openCheckpointStore(height)
	if err != nil {
		return err
	}
	defer store.Close()
	want, err := s.buildCheckpointManifestFromStore(height, got.CreatedUnixNano, store)
	if err != nil {
		return err
	}
	return compareCheckpointManifest(got, want)
}

func (s *DB) removeCheckpointFiles(height uint64) error {
	if err := os.RemoveAll(s.checkpointPath(height)); err != nil {
		return err
	}
	if err := os.Remove(s.checkpointManifestPath(height)); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}
