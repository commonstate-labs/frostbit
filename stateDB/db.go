package statedb

import (
	"bytes"
	"dex/blocktrace"
	"dex/logs"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

var (
	ErrStateDBClosed    = errors.New("stateDB is closed")
	ErrStateDBSwitching = errors.New("stateDB is switching")
	ErrCompactBusy      = errors.New("stateDB compaction already running")
)

type DB struct {
	conf           Config
	store          kvStore
	liveDir        string
	checkpointsDir string

	mu sync.RWMutex

	closeOnce sync.Once
	closeErr  error

	shards []string

	                                                                        
	                                                       
	liveFingerprints map[string]*ShardFingerprint

	cpRefMu sync.Mutex
	cpCache map[uint64]*cpCacheEntry
	                                                                     
	                                                                        
	holderCheckpointHeight uint64
	holderCheckpointEntry  *cpCacheEntry

	                                                                              
	bgMu             sync.Mutex
	bgCond           *sync.Cond
	bgActive         int
	bgPaused         bool
	closed           bool
	bgStopRequested  atomic.Bool
	compactRunning   atomic.Bool
	compactShardHook func(shard string)

	driftAudit bool
}

                                                                      
func (s *DB) SetDriftAudit(enabled bool) {
	s.mu.Lock()
	s.driftAudit = enabled
	s.mu.Unlock()
}

const (
	stateDBDefaultCheckpointEvery       uint64 = 100
	stateDBCheckpointProbeWarnThreshold        = 100 * time.Millisecond
	stateDBCheckpointStageWarnThreshold        = 20 * time.Millisecond
	stateDBCheckpointProbeInfoThreshold        = 20 * time.Millisecond
)

func New(cfg Config) (*DB, error) {
	if cfg.Backend == "" {
		cfg.Backend = BackendPebble
	}
	if cfg.CheckpointEvery == 0 {
		cfg.CheckpointEvery = stateDBDefaultCheckpointEvery
	}
	if cfg.ShardHexWidth != 1 && cfg.ShardHexWidth != 2 {
		cfg.ShardHexWidth = 1
	}
	if cfg.PageSize <= 0 {
		cfg.PageSize = 1000
	}
	if cfg.BlockCacheSize <= 0 {
		cfg.BlockCacheSize = 32 << 20
	}
	if cfg.CheckpointKeep <= 0 {
		cfg.CheckpointKeep = 50
	}

	if cfg.ReadOnly {
		if st, err := os.Stat(cfg.DataDir); err != nil {
			return nil, err
		} else if !st.IsDir() {
			return nil, fmt.Errorf("stateDB path is not directory: %s", cfg.DataDir)
		}
	} else if err := os.MkdirAll(cfg.DataDir, 0o755); err != nil {
		return nil, err
	}

	liveDir := filepath.Join(cfg.DataDir, "live")
	checkpointsDir := filepath.Join(cfg.DataDir, "checkpoints")
	if !cfg.ReadOnly {
		if err := os.MkdirAll(liveDir, 0o755); err != nil {
			return nil, err
		}
		if err := os.MkdirAll(checkpointsDir, 0o755); err != nil {
			return nil, err
		}
	}

	var (
		store kvStore
		err   error
	)
	switch cfg.Backend {
	case BackendPebble:
		if cfg.ReadOnly {
			store, err = newPebbleStoreReadOnly(liveDir, cfg)
		} else {
			store, err = newPebbleStore(liveDir, cfg)
		}
	case BackendBadger:
		return nil, fmt.Errorf("stateDB backend %q is not available in this build", BackendBadger)
	default:
		return nil, fmt.Errorf("unsupported stateDB backend: %s", cfg.Backend)
	}
	if err != nil {
		return nil, fmt.Errorf("failed to open %s store: %w", cfg.Backend, err)
	}

	var shards []string
	if cfg.ShardHexWidth == 1 {
		for i := 0; i < 16; i++ {
			shards = append(shards, fmt.Sprintf("%x", i))
		}
	} else {
		for i := 0; i < 256; i++ {
			shards = append(shards, fmt.Sprintf("%02x", i))
		}
	}

	db := &DB{
		conf:             cfg,
		store:            store,
		liveDir:          liveDir,
		checkpointsDir:   checkpointsDir,
		shards:           shards,
		liveFingerprints: make(map[string]*ShardFingerprint, len(shards)),
		cpCache:          make(map[uint64]*cpCacheEntry),
	}
	db.bgCond = sync.NewCond(&db.bgMu)
	for _, sh := range shards {
		db.liveFingerprints[sh] = &ShardFingerprint{Shard: sh}
	}
	if err := db.rebuildLiveFingerprints(); err != nil {
		logs.Warn("[StateDB] rebuildLiveFingerprints failed (non-fatal): %v", err)
	}
	return db, nil
}

func (s *DB) pauseAndWaitLiveMaintenanceLocked(closing bool) {
	s.bgMu.Lock()
	s.bgPaused = true
	if closing {
		s.closed = true
	}
	s.bgStopRequested.Store(true)
	for s.bgActive > 0 {
		s.bgCond.Wait()
	}
	s.bgMu.Unlock()
}

func (s *DB) resumeLiveMaintenanceLocked() {
	s.bgMu.Lock()
	if !s.closed {
		s.bgPaused = false
		s.bgStopRequested.Store(false)
	}
	s.bgMu.Unlock()
}

func (s *DB) liveMaintenanceStopErr() error {
	s.bgMu.Lock()
	closed := s.closed
	s.bgMu.Unlock()
	if closed {
		return ErrStateDBClosed
	}
	return ErrStateDBSwitching
}

func (s *DB) Close() error {
	s.closeOnce.Do(func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.pauseAndWaitLiveMaintenanceLocked(true)
		s.cpRefMu.Lock()
		s.closeErr = s.releaseHolderCheckpointCacheLocked()
		s.cpRefMu.Unlock()
		if s.store != nil {
			if err := s.store.Close(); s.closeErr == nil {
				s.closeErr = err
			}
			s.store = nil
		}
	})
	return s.closeErr
}

                                                             
func (s *DB) Config() Config {
	return s.conf
}

func checkpointOf(height uint64, every uint64) bool {
	return every > 0 && height%every == 0
}

func (s *DB) checkpointEvery() uint64 {
	return s.conf.CheckpointEvery
}

func (s *DB) checkpointPath(height uint64) string {
	return filepath.Join(s.checkpointsDir, fmt.Sprintf("h_%020d", height))
}

func (s *DB) parseCheckpointHeight(name string) (uint64, bool) {
	if !strings.HasPrefix(name, "h_") {
		return 0, false
	}
	n, err := strconv.ParseUint(strings.TrimPrefix(name, "h_"), 10, 64)
	if err != nil {
		return 0, false
	}
	return n, true
}

func (s *DB) listCheckpointHeightsOnDisk() ([]uint64, error) {
	entries, err := os.ReadDir(s.checkpointsDir)
	if err != nil {
		return nil, err
	}
	heights := make([]uint64, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		if h, ok := s.parseCheckpointHeight(entry.Name()); ok {
			heights = append(heights, h)
		}
	}
	sort.Slice(heights, func(i, j int) bool { return heights[i] < heights[j] })
	return heights, nil
}

func (s *DB) pruneOldCheckpointsLocked() error {
	if s.conf.CheckpointKeep <= 0 {
		return nil
	}
	heights, err := s.listCheckpointHeightsOnDisk()
	if err != nil {
		return err
	}
	if len(heights) <= s.conf.CheckpointKeep {
		return nil
	}

	candidates := heights[:len(heights)-s.conf.CheckpointKeep]
	s.cpRefMu.Lock()
	toDelete := make([]uint64, 0, len(candidates))
	for _, h := range candidates {
		if s.holderCheckpointEntry != nil && s.holderCheckpointHeight == h {
			if err := s.releaseHolderCheckpointCacheLocked(); err != nil {
				s.cpRefMu.Unlock()
				return err
			}
		}
		if entry, ok := s.cpCache[h]; !ok || entry.refCount <= 0 {
			toDelete = append(toDelete, h)
		}
	}
	s.cpRefMu.Unlock()
	for _, h := range toDelete {
		if err := s.removeCheckpointFiles(h); err != nil {
			return err
		}
	}

	return s.store.Update(func(tx kvWriter) error {
		for _, h := range toDelete {
			if err := tx.Delete(kCpIndex(h)); err != nil && !s.store.IsNotFound(err) {
				return err
			}
		}
		if len(heights) > 0 {
			if err := tx.Set(kCpLatest(), u64ToBytes(heights[len(heights)-1])); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *DB) lastAppliedHeightLocked() (uint64, bool, error) {
	if s.store == nil {
		return 0, false, ErrStateDBClosed
	}
	var height uint64
	err := s.store.View(func(tx kvReader) error {
		raw, err := tx.Get(kMetaLastAppliedHeight())
		if err != nil {
			if s.store.IsNotFound(err) {
				return nil
			}
			return err
		}
		if len(raw) < 8 {
			return fmt.Errorf("invalid last applied height")
		}
		height = bytesToU64(raw)
		return nil
	})
	if err != nil {
		return 0, false, err
	}
	return height, height > 0, nil
}

                                                                           
                                                                          
                                                                        
func (s *DB) LastAppliedHeight() (uint64, bool, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.lastAppliedHeightLocked()
}

                                                                          
                                                                   
func (s *DB) AppliedBlockID(height uint64) (string, bool, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.store == nil {
		return "", false, ErrStateDBClosed
	}
	var blockID string
	err := s.store.View(func(tx kvReader) error {
		raw, err := tx.Get(kMetaAppliedBlock(height))
		if err != nil {
			if s.store.IsNotFound(err) {
				return nil
			}
			return err
		}
		blockID = string(raw)
		return nil
	})
	if err != nil {
		return "", false, err
	}
	return blockID, blockID != "", nil
}

                                                                            
                                                      
func (s *DB) AppliedBlockIDs(fromHeight, toHeight uint64) (map[uint64]string, error) {
	out := make(map[uint64]string)
	if fromHeight > toHeight {
		return out, nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.store == nil {
		return nil, errors.New("stateDB is not initialized")
	}
	prefix := kMetaAppliedBlockPrefix()
	var startAfter []byte
	if fromHeight > 0 {
		startAfter = []byte(fmt.Sprintf("%020d", fromHeight-1))
	}
	stopScan := errors.New("stop scan")
	err := s.store.View(func(tx kvReader) error {
		return tx.IteratePrefix(prefix, startAfter, func(key, value []byte) error {
			if len(key) <= len(prefix) {
				return nil
			}
			h, parseErr := strconv.ParseUint(string(key[len(prefix):]), 10, 64)
			if parseErr != nil || h < fromHeight {
				return nil
			}
			if h > toHeight {
				return stopScan
			}
			if len(value) > 0 {
				out[h] = string(value)
			}
			return nil
		})
	})
	if err != nil && !errors.Is(err, stopScan) {
		return nil, err
	}
	return out, nil
}

func (s *DB) checkpointInUseLocked(height uint64) bool {
	s.cpRefMu.Lock()
	defer s.cpRefMu.Unlock()
	entry, ok := s.cpCache[height]
	return ok && entry.refCount > 0
}

func (s *DB) recordCheckpointMetaLocked(height uint64) error {
	return s.store.Update(func(tx kvWriter) error {
		latest := height
		if latestRaw, getErr := tx.Get(kCpLatest()); getErr == nil {
			if len(latestRaw) >= 8 {
				if h := bytesToU64(latestRaw); h > latest {
					latest = h
				}
			}
		} else if !s.store.IsNotFound(getErr) {
			return getErr
		}
		if err := tx.Set(kCpLatest(), u64ToBytes(latest)); err != nil {
			return err
		}
		return tx.Set(kCpIndex(height), u64ToBytes(height))
	})
}

func (s *DB) createCheckpointLocked(height uint64, force bool) (err error) {
	if height == 0 {
		return nil
	}
	startAt := time.Now()
	var (
		durRemove     time.Duration
		durMkdir      time.Duration
		durCheckpoint time.Duration
		durMeta       time.Duration
		durPrune      time.Duration
	)
	cpPath := s.checkpointPath(height)
	liveHeight, hasLiveHeight, err := s.lastAppliedHeightLocked()
	if err != nil {
		return err
	}
	liveAtRequestedHeight := hasLiveHeight && liveHeight == height
	defer func() {
		total := time.Since(startAt)
		blocktrace.Record(height, "", "StateDB.createCheckpoint", total,
			blocktrace.F("remove", durRemove), blocktrace.F("mkdir", durMkdir),
			blocktrace.F("checkpoint", durCheckpoint), blocktrace.F("meta", durMeta),
			blocktrace.F("prune", durPrune), blocktrace.F("force", force),
			blocktrace.F("path", cpPath), blocktrace.F("err", err),
		)
		if err == nil &&
			total < stateDBCheckpointProbeInfoThreshold &&
			durCheckpoint < stateDBCheckpointStageWarnThreshold &&
			durPrune < stateDBCheckpointStageWarnThreshold {
			return
		}
		if err != nil ||
			total >= stateDBCheckpointProbeWarnThreshold ||
			durCheckpoint >= stateDBCheckpointStageWarnThreshold ||
			durPrune >= stateDBCheckpointStageWarnThreshold {
			logs.Warn(
				"[StateDB][Checkpoint] height=%d total=%s remove=%s mkdir=%s checkpoint=%s meta=%s prune=%s path=%s err=%v",
				height, total, durRemove, durMkdir, durCheckpoint, durMeta, durPrune, cpPath, err,
			)
		}
	}()

	existingCheckpointInvalid := false
	if info, statErr := os.Stat(cpPath); statErr == nil {
		if !info.IsDir() {
			return fmt.Errorf("checkpoint path is not directory: %s", cpPath)
		}
		if force {
			if !liveAtRequestedHeight {
				if !hasLiveHeight {
					return fmt.Errorf("checkpoint %d cannot be force-recreated before any live height is applied", height)
				}
				return fmt.Errorf("checkpoint %d cannot be force-recreated while live state is at height %d", height, liveHeight)
			}
			logs.Debug("[StateDB][Checkpoint] height=%d force recreate existing checkpoint path=%s", height, cpPath)
		} else if manifestErr := s.validateCheckpointManifestFastLocked(height, liveAtRequestedHeight); manifestErr == nil {
			metaAt := time.Now()
			err = s.recordCheckpointMetaLocked(height)
			durMeta = time.Since(metaAt)
			if err != nil {
				return err
			}
			logs.Debug("[StateDB][Checkpoint] height=%d reuse existing checkpoint path=%s", height, cpPath)
			return nil
		} else {
			if !liveAtRequestedHeight {
				return fmt.Errorf("checkpoint %d exists but failed fast validation while live height is %d: %w", height, liveHeight, manifestErr)
			}
			existingCheckpointInvalid = true
			logs.Warn("[StateDB][Checkpoint] height=%d existing checkpoint manifest invalid, recreate path=%s err=%v", height, cpPath, manifestErr)
		}
	} else if !os.IsNotExist(statErr) {
		return statErr
	}

	if !liveAtRequestedHeight {
		if !hasLiveHeight {
			return fmt.Errorf("checkpoint %d cannot be created before any live height is applied", height)
		}
		return fmt.Errorf("checkpoint %d missing and live state is already at height %d; cannot create historical checkpoint from current live DB", height, liveHeight)
	}

	                                                                       
	                                                                        
	if err = s.releaseHolderCheckpointCacheAtHeight(height); err != nil {
		return err
	}
	if s.checkpointInUseLocked(height) {
		if force {
			return fmt.Errorf("checkpoint %d cannot be force-recreated while checkpoint is in use", height)
		}
		if existingCheckpointInvalid {
			return fmt.Errorf("checkpoint %d manifest invalid while checkpoint is in use", height)
		}
		return nil
	}

	removeAt := time.Now()
	if err = s.removeCheckpointFiles(height); err != nil {
		durRemove = time.Since(removeAt)
		return err
	}
	durRemove = time.Since(removeAt)

	mkdirAt := time.Now()
	if err = os.MkdirAll(s.checkpointsDir, 0o755); err != nil {
		durMkdir = time.Since(mkdirAt)
		return err
	}
	durMkdir = time.Since(mkdirAt)

	preRoot := s.getLiveFingerprintBytesLocked()
	checkpointAt := time.Now()
	if err = s.store.Checkpoint(cpPath, true); err != nil {
		durCheckpoint = time.Since(checkpointAt)
		return err
	}
	durCheckpoint = time.Since(checkpointAt)

	postRoot := s.getLiveFingerprintBytesLocked()
	if !bytes.Equal(preRoot, postRoot) {
		logs.Warn("[StateDB][Checkpoint] height=%d live fingerprint changed during checkpoint pre=%016x post=%016x", height, ParseFingerprintFromBytes(preRoot), ParseFingerprintFromBytes(postRoot))
	}

	if err = s.writeCheckpointManifestLocked(height, time.Now().UnixNano()); err != nil {
		return err
	}

	metaAt := time.Now()
	err = s.recordCheckpointMetaLocked(height)
	durMeta = time.Since(metaAt)
	if err != nil {
		return err
	}

	pruneAt := time.Now()
	err = s.pruneOldCheckpointsLocked()
	durPrune = time.Since(pruneAt)
	if err != nil {
		return err
	}
	return nil
}

func (s *DB) openCheckpointStore(height uint64) (kvStore, error) {
	s.cpRefMu.Lock()
	defer s.cpRefMu.Unlock()
	return s.openCheckpointStoreLocked(height)
}

func (s *DB) openCheckpointStoreLocked(height uint64) (kvStore, error) {

	if entry, ok := s.cpCache[height]; ok {
		entry.refCount++
		return &refCountedStore{entry: entry, db: s, height: height}, nil
	}

	path := s.checkpointPath(height)
	info, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("checkpoint path is not directory: %s", path)
	}
	inner, err := newCheckpointStoreReadOnly(path, s.conf)
	if err != nil {
		return nil, err
	}
	entry := &cpCacheEntry{store: inner, refCount: 1}
	s.cpCache[height] = entry
	return &refCountedStore{entry: entry, db: s, height: height}, nil
}

                                                                          
                                                                           
func (s *DB) openHolderCheckpointStore(height uint64) (kvStore, error) {
	if s.store == nil {
		return nil, fmt.Errorf("state database is closed")
	}
	s.cpRefMu.Lock()
	defer s.cpRefMu.Unlock()
	if s.holderCheckpointEntry != nil && s.holderCheckpointHeight != height {
		if err := s.releaseHolderCheckpointCacheLocked(); err != nil {
			return nil, err
		}
	}
	reader, err := s.openCheckpointStoreLocked(height)
	if err != nil {
		return nil, err
	}
	if s.holderCheckpointEntry == nil {
		entry := s.cpCache[height]
		entry.refCount++
		s.holderCheckpointEntry = entry
		s.holderCheckpointHeight = height
	}
	return reader, nil
}

func (s *DB) releaseHolderCheckpointCacheAtHeight(height uint64) error {
	s.cpRefMu.Lock()
	defer s.cpRefMu.Unlock()
	if s.holderCheckpointEntry != nil && s.holderCheckpointHeight == height {
		return s.releaseHolderCheckpointCacheLocked()
	}
	return nil
}

                                                                            
                                                                             
func (s *DB) releaseHolderCheckpointCacheLocked() error {
	entry, height := s.holderCheckpointEntry, s.holderCheckpointHeight
	s.holderCheckpointEntry, s.holderCheckpointHeight = nil, 0
	if entry == nil {
		return nil
	}
	entry.refCount--
	if entry.refCount <= 0 {
		err := entry.store.Close()
		if s.cpCache[height] == entry {
			delete(s.cpCache, height)
		}
		return err
	}
	return nil
}

type cpCacheEntry struct {
	store    kvStore
	refCount int32
}

                                                                           
                                                                             
                                                           
func (s *DB) Sync() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.store == nil {
		return ErrStateDBClosed
	}
	return s.store.Sync()
}

type refCountedStore struct {
	entry  *cpCacheEntry
	db     *DB
	height uint64
	once   sync.Once
}

func (r *refCountedStore) Close() error {
	var err error
	r.once.Do(func() {
		r.db.cpRefMu.Lock()
		r.entry.refCount--
		if r.entry.refCount <= 0 {
			err = r.entry.store.Close()
			if r.db.cpCache[r.height] == r.entry {
				delete(r.db.cpCache, r.height)
			}
		}
		r.db.cpRefMu.Unlock()
	})
	return err
}

func (r *refCountedStore) Get(key []byte) ([]byte, error)       { return r.entry.store.Get(key) }
func (r *refCountedStore) View(fn func(kvReader) error) error   { return r.entry.store.View(fn) }
func (r *refCountedStore) Update(fn func(kvWriter) error) error { return r.entry.store.Update(fn) }
func (r *refCountedStore) Sync() error                          { return r.entry.store.Sync() }
func (r *refCountedStore) Checkpoint(dst string, restrict bool) error {
	return r.entry.store.Checkpoint(dst, restrict)
}
func (r *refCountedStore) IsNotFound(err error) bool { return r.entry.store.IsNotFound(err) }
