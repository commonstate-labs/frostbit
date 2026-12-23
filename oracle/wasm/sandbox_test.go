package wasm

import (
	"context"
	"crypto/sha256"
	"fmt"
	"testing"
	"time"

	"dex/pb"
	"dex/protocol"
)

const (
	wasmTypeI32 byte = 0x7f
	opLoop      byte = 0x03
	opEnd       byte = 0x0b
	opBr        byte = 0x0c
	opDrop      byte = 0x1a
	opI32Store8 byte = 0x3a
	opMemGrow   byte = 0x40
	opI32Const  byte = 0x41
	blockVoid   byte = 0x40
)

type wasmCode struct{ b []byte }

func (w *wasmCode) op(ops ...byte) { w.b = append(w.b, ops...) }
func (w *wasmCode) i32(v int32)    { w.op(opI32Const); w.b = appendSLEB(w.b, v) }
func (w *wasmCode) loop()          { w.op(opLoop, blockVoid) }
func (w *wasmCode) end()           { w.op(opEnd) }
func (w *wasmCode) br(d uint32)    { w.op(opBr); w.b = appendULEB(w.b, d) }
func (w *wasmCode) store8()        { w.op(opI32Store8, 0x00, 0x00) }

func appendULEB(dst []byte, v uint32) []byte {
	for {
		b := byte(v & 0x7f)
		v >>= 7
		if v != 0 {
			b |= 0x80
		}
		dst = append(dst, b)
		if v == 0 {
			return dst
		}
	}
}

func appendSLEB(dst []byte, v int32) []byte {
	for {
		b := byte(v & 0x7f)
		v >>= 7
		done := (v == 0 && b&0x40 == 0) || (v == -1 && b&0x40 != 0)
		if !done {
			b |= 0x80
		}
		dst = append(dst, b)
		if done {
			return dst
		}
	}
}

func encodeSection(id byte, payload []byte) []byte {
	return append(appendULEB([]byte{id}, uint32(len(payload))), payload...)
}

func encodeFuncBody(extraI32Locals uint32, code []byte) []byte {
	body := appendULEB(nil, 0)
	if extraI32Locals > 0 {
		body = append(appendULEB(appendULEB(nil, 1), extraI32Locals), wasmTypeI32)
	}
	body = append(append(body, code...), opEnd)
	return append(appendULEB(nil, uint32(len(body))), body...)
}

func encodeFuncType(params, results int) []byte {
	out := appendULEB([]byte{0x60}, uint32(params))
	for i := 0; i < params; i++ {
		out = append(out, wasmTypeI32)
	}
	out = appendULEB(out, uint32(results))
	for i := 0; i < results; i++ {
		out = append(out, wasmTypeI32)
	}
	return out
}

func encodeExport(name string, kind byte, idx uint32) []byte {
	out := append(appendULEB(nil, uint32(len(name))), name...)
	return appendULEB(append(out, kind), idx)
}

func wrapModule(id string, bytecode []byte) *pb.OracleModule {
	sum := sha256.Sum256(bytecode)
	return &pb.OracleModule{
		ModuleId:     id,
		Version:      1,
		AbiVersion:   1,
		WasmBytecode: bytecode,
		Sha256:       sum[:],
		Enabled:      true,
	}
}

                                                                                                                      
func buildMaliciousModule(withImport, infiniteLoop, oomGrow bool) []byte {
	var typeSec []byte
	if withImport {
		typeSec = appendULEB(typeSec, 3)
		typeSec = append(typeSec, encodeFuncType(0, 0)...)                      
		typeSec = append(typeSec, encodeFuncType(1, 1)...)            
		typeSec = append(typeSec, encodeFuncType(6, 1)...)            
	} else {
		typeSec = appendULEB(typeSec, 2)
		typeSec = append(typeSec, encodeFuncType(1, 1)...)            
		typeSec = append(typeSec, encodeFuncType(6, 1)...)            
	}

	var impSec []byte
	if withImport {
		impSec = appendULEB(impSec, 1)
		modName := "wasi_snapshot_preview1"
		fieldName := "clock_time_get"
		impSec = appendULEB(impSec, uint32(len(modName)))
		impSec = append(impSec, modName...)
		impSec = appendULEB(impSec, uint32(len(fieldName)))
		impSec = append(impSec, fieldName...)
		impSec = append(impSec, 0x00, 0x00)                
	}

	var funcSec []byte
	funcSec = appendULEB(funcSec, 2)
	if withImport {
		funcSec = appendULEB(funcSec, 1)
		funcSec = appendULEB(funcSec, 2)
	} else {
		funcSec = appendULEB(funcSec, 0)
		funcSec = appendULEB(funcSec, 1)
	}

	var memSec []byte
	memSec = appendULEB(memSec, 1)
	memSec = append(memSec, 0x00)            
	memSec = appendULEB(memSec, 1)

	allocIdx, parseIdx := uint32(0), uint32(1)
	if withImport {
		allocIdx, parseIdx = 1, 2
	}
	var expSec []byte
	expSec = appendULEB(expSec, 3)
	expSec = append(expSec, encodeExport("memory", 0x02, 0)...)
	expSec = append(expSec, encodeExport("alloc", 0x00, allocIdx)...)
	expSec = append(expSec, encodeExport("parse", 0x00, parseIdx)...)

	var allocCode wasmCode
	allocCode.i32(1024)
	var parseCode wasmCode
	switch {
	case infiniteLoop:
		parseCode.loop()
		parseCode.br(0)
		parseCode.end()
		parseCode.i32(0)
	case oomGrow:
		                                                                                                               
		parseCode.i32(200)
		parseCode.op(opMemGrow, 0x00)
		parseCode.op(opDrop)
		parseCode.i32(100 * 65536)                                       
		parseCode.i32(1)
		parseCode.store8()
		parseCode.i32(1)
	default:
		parseCode.i32(0)
	}

	var codeSec []byte
	codeSec = appendULEB(codeSec, 2)
	codeSec = append(codeSec, encodeFuncBody(0, allocCode.b)...)
	codeSec = append(codeSec, encodeFuncBody(0, parseCode.b)...)

	var out []byte
	out = append(out, 0x00, 0x61, 0x73, 0x6d, 0x01, 0x00, 0x00, 0x00)
	out = append(out, encodeSection(1, typeSec)...)
	if withImport {
		out = append(out, encodeSection(2, impSec)...)
	}
	out = append(out, encodeSection(3, funcSec)...)
	out = append(out, encodeSection(5, memSec)...)
	out = append(out, encodeSection(7, expSec)...)
	out = append(out, encodeSection(10, codeSec)...)
	return out
}

func TestBuiltinJSONQuoteV1RealExchanges(t *testing.T) {
	ctx := context.Background()
	sb := NewSandbox(ctx)
	defer func() { _ = sb.Close(ctx) }()

	mod := BuiltinModuleRecord(1)
	if len(mod.WasmBytecode) >= 4096 {
		t.Fatalf("builtin wasm unexpectedly large: %d bytes", len(mod.WasmBytecode))
	}
	t.Logf("mod_json_quote_v1 wasm size = %d bytes", len(mod.WasmBytecode))

	cases := []struct {
		name      string
		spec      string
		body      string
		wantPrice string
		wantTs    int64
	}{
		{
			name:      "Binance spot ticker",
			spec:      "price=price",
			body:      `{"symbol":"BTCUSDT","price":"95000.12000000"}`,
			wantPrice: "95000120000000000000000",
			wantTs:    0,
		},
		{
			name:      "OKX nested array + ms timestamp",
			spec:      "price=data.0.last;ts=data.0.ts;ts_scale=ms",
			body:      `{"code":"0","msg":"","data":[{"instType":"SPOT","instId":"BTC-USDT","last":"95123.456789","ts":"1700000123456"}]}`,
			wantPrice: "95123456789000000000000",
			wantTs:    1700000123,
		},
		{
			name:      "Bybit nested object+array + numeric ms ts",
			spec:      "price=result.list.0.lastPrice;ts=time;ts_scale=ms",
			body:      `{"retCode":0,"result":{"category":"spot","list":[{"symbol":"ETHUSDT","lastPrice":"3456.78"}]},"time":1700000999888}`,
			wantPrice: "3456780000000000000000",
			wantTs:    1700000999,
		},
		{
			name:      "Coinbase spot ticker",
			spec:      "price=price",
			body:      `{"ask":"1.0002","bid":"0.9999","volume":"12345","price":"1.00005","size":"50","time":"2026-12-17T00:00:00Z"}`,
			wantPrice: "1000050000000000000",
			wantTs:    0,
		},
		{
			name:      "Kraken nested pair + array index 0",
			spec:      "price=result.XXBTZUSD.c.0",
			body:      `{"error":[],"result":{"XXBTZUSD":{"a":["95010.0","1","1.000"],"b":["94990.0","2","2.000"],"c":["95000.5","0.12"]}}}`,
			wantPrice: "95000500000000000000000",
			wantTs:    0,
		},
		{
			name:      "Bitstamp unix sec timestamp",
			spec:      "price=last;ts=timestamp",
			body:      `{"high":"1.01","last":"0.9998","timestamp":"1700000555","bid":"0.9997"}`,
			wantPrice: "999800000000000000",
			wantTs:    1700000555,
		},
		{
			name:      "KuCoin numeric price + ms ts",
			spec:      "price=data.price;ts=data.time;ts_scale=ms",
			body:      `{"code":"200000","data":{"time":1700000777123,"price":0.000000000000000001}}`,
			wantPrice: "1",
			wantTs:    1700000777,
		},
		{
			name:      "Escaped quotes and decoy nested key skipped cleanly",
			spec:      "price=quote.price",
			body:      `{"meta":{"price":"999999","note":"escaped \"quote\" { }"},"quote":{"price":"123.12345678901234567899"}}`,
			wantPrice: "123123456789012345678",
			wantTs:    0,
		},
		{
			name:      "Integer price without decimal point",
			spec:      "price=p",
			body:      `{"p":"2500"}`,
			wantPrice: "2500000000000000000000",
			wantTs:    0,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := sb.Parse(ctx, mod, []byte(tc.spec), []byte(tc.body))
			if err != nil {
				t.Fatalf("Parse failed: %v", err)
			}
			if got.PriceWad.String() != tc.wantPrice {
				t.Fatalf("price_wad=%s, want %s", got.PriceWad.String(), tc.wantPrice)
			}
			if got.SourceTsSec != tc.wantTs {
				t.Fatalf("ts_sec=%d, want %d", got.SourceTsSec, tc.wantTs)
			}
		})
	}

	                                                               
	for _, badBody := range []string{`{"price":"0"}`, `{"price":"0.000"}`, `{"price":"-10.5"}`, `{"price":"abc"}`, `{"other":"100"}`} {
		if _, err := sb.Parse(ctx, mod, []byte("price=price"), []byte(badBody)); err == nil {
			t.Fatalf("expected error for bad body %s", badBody)
		}
	}
}

func TestSandboxSecurityRejectsOversizeImportsLoopsOOMAndCapsLRU(t *testing.T) {
	ctx := context.Background()
	sb := NewSandboxWithOptions(ctx, 50*time.Millisecond, 4)
	defer func() { _ = sb.Close(ctx) }()

	                            
	bigWasm := append(BuiltinJSONQuoteV1Wasm(), make([]byte, protocol.OracleMaxWasmBytes)...)
	if _, err := sb.Parse(ctx, wrapModule("mod_big", bigWasm), []byte("price=p"), []byte(`{"p":"1"}`)); err == nil {
		t.Fatal("oversized (>64KiB) wasm must be rejected")
	}

	                                        
	impWasm := buildMaliciousModule(true, false, false)
	if _, err := sb.Parse(ctx, wrapModule("mod_imp", impWasm), []byte("price=p"), []byte(`{"p":"1"}`)); err == nil {
		t.Fatal("wasm with WASI/custom import must be rejected")
	}

	                                 
	loopWasm := buildMaliciousModule(false, true, false)
	start := time.Now()
	if _, err := sb.Parse(ctx, wrapModule("mod_loop", loopWasm), []byte("price=p"), []byte(`{"p":"1"}`)); err == nil {
		t.Fatal("infinite loop wasm must be killed by timeout")
	}
	if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
		t.Fatalf("infinite loop kill took too long: %v", elapsed)
	}

	                                                       
	oomWasm := buildMaliciousModule(false, false, true)
	if _, err := sb.Parse(ctx, wrapModule("mod_oom", oomWasm), []byte("price=p"), []byte(`{"p":"1"}`)); err == nil {
		t.Fatal("out-of-bounds memory growth/write must fail")
	}

	                                                                                                               
	baseWasm := BuiltinJSONQuoteV1Wasm()
	for i := 0; i < 6; i++ {
		                                                                                              
		customPayload := []byte{1, 'x', byte('0' + i)}
		variant := append(append([]byte(nil), baseWasm...), encodeSection(0, customPayload)...)
		m := wrapModule(fmt.Sprintf("mod_var_%d", i), variant)
		if _, err := sb.Parse(ctx, m, []byte("price=p"), []byte(`{"p":"42.5"}`)); err != nil {
			t.Fatalf("variant %d parse failed: %v", i, err)
		}
	}
	if got := sb.CachedCount(); got != 4 {
		t.Fatalf("LRU cached count=%d, want 4", got)
	}
}

func TestSandboxConcurrentColdStartIsolation(t *testing.T) {
	ctx := context.Background()
	sb := NewSandbox(ctx)
	defer func() { _ = sb.Close(ctx) }()

	mod := BuiltinModuleRecord(1)
	const workers = 16
	errCh := make(chan error, workers)
	for i := 0; i < workers; i++ {
		i := i
		go func() {
			body := fmt.Sprintf(`{"price":"%d.25"}`, 1000+i)
			got, err := sb.Parse(ctx, mod, []byte("price=price"), []byte(body))
			if err != nil {
				errCh <- err
				return
			}
			want := fmt.Sprintf("%d250000000000000000", 1000+i)
			if got.PriceWad.String() != want {
				errCh <- fmt.Errorf("worker %d: got %s want %s", i, got.PriceWad, want)
				return
			}
			errCh <- nil
		}()
	}
	for i := 0; i < workers; i++ {
		if err := <-errCh; err != nil {
			t.Fatalf("concurrent cold start failed: %v", err)
		}
	}
	if sb.CachedCount() != 1 {
		t.Fatalf("expected single compiled cache entry, got %d", sb.CachedCount())
	}
}

func TestBuiltinJSONQuoteV1StrictThousandCommas(t *testing.T) {
	ctx := context.Background()
	sb := NewSandbox(ctx)
	defer func() { _ = sb.Close(ctx) }()
	mod := BuiltinModuleRecord(1)

	valid := []struct {
		body string
		want string
	}{
		{`{"last":"3,671.03"}`, "3671030000000000000000"},
		{`{"last":"1,234,567.89"}`, "1234567890000000000000000"},
		{`{"last":"12,345"}`, "12345000000000000000000"},
		{`{"last":"999.5"}`, "999500000000000000000"},
	}
	for _, tc := range valid {
		got, err := sb.Parse(ctx, mod, []byte("price=last"), []byte(tc.body))
		if err != nil || got.PriceWad.String() != tc.want {
			t.Fatalf("valid %s failed: got=%v err=%v want=%s", tc.body, got, err, tc.want)
		}
	}

	                                                                              
	invalid := []string{
		`{"last":"1,25"}`,
		`{"last":",123"}`,
		`{"last":"1,,234"}`,
		`{"last":"1,234,"}`,
		`{"last":"1234,567"}`,
		`{"last":"1,23,456"}`,
		`{"last":"1,23.45"}`,
		`{"last":"1.2,3"}`,
	}
	for _, body := range invalid {
		if got, err := sb.Parse(ctx, mod, []byte("price=last"), []byte(body)); err == nil {
			t.Fatalf("malformed comma %s must be rejected, got %+v", body, got)
		}
	}
}

