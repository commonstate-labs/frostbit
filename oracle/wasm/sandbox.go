                                                                                       
                                                                                                                                                 
package wasm

import (
	"bytes"
	"container/list"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math/big"
	"strconv"
	"strings"
	"sync"
	"time"

	"dex/oracle/consensus"
	"dex/pb"
	"dex/protocol"

	"github.com/tetratelabs/wazero"
)

const (
	                                                                
	MaxMemoryPages uint32 = 64
	                                                                   
	MaxExecTimeout = 50 * time.Millisecond
	                                                                              
	MaxCachedModules = 16
	                                                                               
	MaxBodyBytes = 65536
	                                                                                                 
	outputBufCap uint32 = 256
)

                                                                                                         
type ParsedQuote struct {
	PriceWad    *big.Int
	SourceTsSec int64
}

type cacheEntry struct {
	key      string
	compiled wazero.CompiledModule
}

type compileFlight struct {
	done     chan struct{}
	compiled wazero.CompiledModule
	err      error
}

                                                                           
type Sandbox struct {
	rt      wazero.Runtime
	timeout time.Duration
	maxCap  int

	                                                                                                            
	evictMu   sync.RWMutex
	mu        sync.Mutex
	lru       *list.List
	index     map[string]*list.Element
	compiling map[string]*compileFlight
}

                                                                                                                         
func NewSandbox(ctx context.Context) *Sandbox {
	return NewSandboxWithOptions(ctx, MaxExecTimeout, MaxCachedModules)
}

                                                                                                         
func NewSandboxWithOptions(ctx context.Context, timeout time.Duration, cacheCap int) *Sandbox {
	if timeout <= 0 || timeout > MaxExecTimeout {
		timeout = MaxExecTimeout
	}
	if cacheCap <= 0 || cacheCap > MaxCachedModules {
		cacheCap = MaxCachedModules
	}
	cfg := wazero.NewRuntimeConfigInterpreter().
		WithCloseOnContextDone(true).
		WithMemoryLimitPages(MaxMemoryPages)
	rt := wazero.NewRuntimeWithConfig(ctx, cfg)
	return &Sandbox{
		rt:        rt,
		timeout:   timeout,
		maxCap:    cacheCap,
		lru:       list.New(),
		index:     make(map[string]*list.Element, cacheCap),
		compiling: make(map[string]*compileFlight),
	}
}

                                                                            
func (s *Sandbox) Close(ctx context.Context) error {
	s.evictMu.Lock()
	defer s.evictMu.Unlock()
	s.mu.Lock()
	for el := s.lru.Front(); el != nil; el = el.Next() {
		_ = el.Value.(*cacheEntry).compiled.Close(ctx)
	}
	s.lru.Init()
	s.index = make(map[string]*list.Element)
	s.mu.Unlock()
	return s.rt.Close(ctx)
}

                                                                                                  
func (s *Sandbox) CachedCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lru.Len()
}

                                                                                                                                 
func hasWasmImportSection(wasmBytes []byte) (bool, error) {
	if len(wasmBytes) < 8 || !bytes.Equal(wasmBytes[:8], []byte{0x00, 0x61, 0x73, 0x6d, 0x01, 0x00, 0x00, 0x00}) {
		return false, fmt.Errorf("invalid wasm magic/version")
	}
	pos := 8
	for pos < len(wasmBytes) {
		secID := wasmBytes[pos]
		pos++
		secLen, next, ok := readULEB32(wasmBytes, pos)
		if !ok || next+int(secLen) > len(wasmBytes) {
			return false, fmt.Errorf("malformed wasm section header")
		}
		if secID == 2 && secLen > 0 {
			cnt, _, ok := readULEB32(wasmBytes, next)
			if !ok || cnt > 0 {
				return true, nil
			}
		}
		pos = next + int(secLen)
	}
	return false, nil
}

func readULEB32(b []byte, pos int) (uint32, int, bool) {
	var val uint32
	var shift uint
	for i := 0; i < 5; i++ {
		if pos >= len(b) {
			return 0, 0, false
		}
		cur := b[pos]
		pos++
		val |= uint32(cur&0x7f) << shift
		if cur&0x80 == 0 {
			return val, pos, true
		}
		shift += 7
	}
	return 0, 0, false
}

                                                                                                                                   
func (s *Sandbox) compileOrGet(ctx context.Context, mod *pb.OracleModule) (wazero.CompiledModule, error) {
	if err := consensus.ValidateOracleModule(mod); err != nil {
		return nil, err
	}
	hasImp, err := hasWasmImportSection(mod.WasmBytecode)
	if err != nil {
		return nil, err
	}
	if hasImp {
		return nil, fmt.Errorf("wasm module %q rejected: imports are strictly forbidden", mod.ModuleId)
	}

	key := hex.EncodeToString(mod.Sha256)
	s.mu.Lock()
	if el, ok := s.index[key]; ok {
		s.lru.MoveToFront(el)
		compiled := el.Value.(*cacheEntry).compiled
		s.mu.Unlock()
		return compiled, nil
	}
	if fl, ok := s.compiling[key]; ok {
		s.mu.Unlock()
		select {
		case <-fl.done:
			return fl.compiled, fl.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	fl := &compileFlight{done: make(chan struct{})}
	s.compiling[key] = fl
	s.mu.Unlock()

	compiled, compErr := s.compileChecked(ctx, mod)
	var evicted []wazero.CompiledModule

	s.mu.Lock()
	delete(s.compiling, key)
	if compErr == nil {
		el := s.lru.PushFront(&cacheEntry{key: key, compiled: compiled})
		s.index[key] = el
		for s.lru.Len() > s.maxCap {
			back := s.lru.Back()
			s.lru.Remove(back)
			ent := back.Value.(*cacheEntry)
			delete(s.index, ent.key)
			evicted = append(evicted, ent.compiled)
		}
	}
	fl.compiled = compiled
	fl.err = compErr
	close(fl.done)
	s.mu.Unlock()

	if len(evicted) > 0 {
		s.evictMu.Lock()
		for _, old := range evicted {
			_ = old.Close(context.Background())
		}
		s.evictMu.Unlock()
	}
	return compiled, compErr
}

func (s *Sandbox) compileChecked(ctx context.Context, mod *pb.OracleModule) (wazero.CompiledModule, error) {
	compiled, err := s.rt.CompileModule(ctx, mod.WasmBytecode)
	if err != nil {
		return nil, fmt.Errorf("compile wasm module %q: %w", mod.ModuleId, err)
	}
	                                                                                   
	if len(compiled.ImportedFunctions()) > 0 || len(compiled.ImportedMemories()) > 0 {
		_ = compiled.Close(ctx)
		return nil, fmt.Errorf("wasm module %q rejected: host imports detected", mod.ModuleId)
	}
	expFuncs := compiled.ExportedFunctions()
	expMems := compiled.ExportedMemories()
	if _, ok := expMems["memory"]; !ok {
		_ = compiled.Close(ctx)
		return nil, fmt.Errorf("wasm module %q missing exported memory", mod.ModuleId)
	}
	if _, ok := expFuncs["alloc"]; !ok {
		_ = compiled.Close(ctx)
		return nil, fmt.Errorf("wasm module %q missing exported alloc", mod.ModuleId)
	}
	if _, ok := expFuncs["parse"]; !ok {
		_ = compiled.Close(ctx)
		return nil, fmt.Errorf("wasm module %q missing exported parse", mod.ModuleId)
	}
	return compiled, nil
}

                                                                                                                     
func (s *Sandbox) Parse(ctx context.Context, mod *pb.OracleModule, parseSpec, rawBody []byte) (*ParsedQuote, error) {
	if len(parseSpec) == 0 || len(parseSpec) > protocol.OracleMaxParseSpecBytes {
		return nil, fmt.Errorf("parse_spec size %d out of range", len(parseSpec))
	}
	if len(rawBody) == 0 || len(rawBody) > MaxBodyBytes {
		return nil, fmt.Errorf("response body size %d out of range", len(rawBody))
	}
	compiled, err := s.compileOrGet(ctx, mod)
	if err != nil {
		return nil, err
	}
	execCtx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()

	s.evictMu.RLock()
	inst, err := s.rt.InstantiateModule(execCtx, compiled, wazero.NewModuleConfig().WithName(""))
	if err != nil {
		s.evictMu.RUnlock()
		return nil, fmt.Errorf("instantiate wasm module: %w", err)
	}
	defer func() {
		_ = inst.Close(context.Background())
		s.evictMu.RUnlock()
	}()

	mem := inst.Memory()
	allocFn := inst.ExportedFunction("alloc")
	parseFn := inst.ExportedFunction("parse")
	if mem == nil || allocFn == nil || parseFn == nil {
		return nil, fmt.Errorf("wasm module missing required exports")
	}

	allocAndWrite := func(data []byte) (uint32, error) {
		res, err := allocFn.Call(execCtx, uint64(len(data)))
		if err != nil {
			return 0, fmt.Errorf("wasm alloc failed: %w", err)
		}
		ptr := uint32(res[0])
		if ptr == 0 || !mem.Write(ptr, data) {
			return 0, fmt.Errorf("wasm alloc/write out of memory bounds")
		}
		return ptr, nil
	}

	specPtr, err := allocAndWrite(parseSpec)
	if err != nil {
		return nil, err
	}
	bodyPtr, err := allocAndWrite(rawBody)
	if err != nil {
		return nil, err
	}
	outRes, err := allocFn.Call(execCtx, uint64(outputBufCap))
	if err != nil {
		return nil, fmt.Errorf("wasm alloc out failed: %w", err)
	}
	outPtr := uint32(outRes[0])
	if outPtr == 0 {
		return nil, fmt.Errorf("wasm alloc out returned 0")
	}

	ret, err := parseFn.Call(execCtx,
		uint64(specPtr), uint64(len(parseSpec)),
		uint64(bodyPtr), uint64(len(rawBody)),
		uint64(outPtr), uint64(outputBufCap),
	)
	if err != nil {
		return nil, fmt.Errorf("wasm parse execution failed: %w", err)
	}
	outLen := int32(ret[0])
	if outLen <= 0 || uint32(outLen) > outputBufCap {
		return nil, fmt.Errorf("wasm parse returned error code %d", outLen)
	}
	rawOut, ok := mem.Read(outPtr, uint32(outLen))
	if !ok {
		return nil, fmt.Errorf("wasm output read out of memory bounds")
	}
	return decodeParseOutput(string(rawOut))
}

func decodeParseOutput(out string) (*ParsedQuote, error) {
	priceStr, tsStr, hasSep := strings.Cut(out, "|")
	price, ok := consensus.ParsePositiveBigInt(priceStr)
	if !ok {
		return nil, fmt.Errorf("invalid parsed price_wad %q", priceStr)
	}
	var tsSec int64
	if hasSep && tsStr != "" {
		v, err := strconv.ParseInt(tsStr, 10, 64)
		if err != nil || v < 0 {
			return nil, fmt.Errorf("invalid parsed ts_sec %q", tsStr)
		}
		tsSec = v
	}
	return &ParsedQuote{PriceWad: price, SourceTsSec: tsSec}, nil
}

                                                                                                               
func BuiltinModuleRecord(height uint64) *pb.OracleModule {
	code := BuiltinJSONQuoteV1Wasm()
	sum := sha256.Sum256(code)
	return &pb.OracleModule{
		ModuleId:      protocol.OracleBuiltinModuleJSONQuoteV1,
		Version:       1,
		AbiVersion:    1,
		WasmBytecode:  code,
		Sha256:        sum[:],
		Enabled:       true,
		UpdatedHeight: height,
	}
}
