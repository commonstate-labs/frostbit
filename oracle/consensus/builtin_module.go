package consensus

import (
	"crypto/sha256"
	"sync"
)

                                                                                                          
const (
	wasmTypeI32 byte = 0x7f

	opBlock     byte = 0x02
	opLoop      byte = 0x03
	opIf        byte = 0x04
	opElse      byte = 0x05
	opEnd       byte = 0x0b
	opBr        byte = 0x0c
	opBrIf      byte = 0x0d
	opReturn    byte = 0x0f
	opCall      byte = 0x10
	opDrop      byte = 0x1a
	opLocalGet  byte = 0x20
	opLocalSet  byte = 0x21
	opLocalTee  byte = 0x22
	opGlobalGet byte = 0x23
	opGlobalSet byte = 0x24
	opI32Load8U byte = 0x2d
	opI32Store8 byte = 0x3a
	opMemSize   byte = 0x3f
	opMemGrow   byte = 0x40
	opI32Const  byte = 0x41
	opI32Eqz    byte = 0x45
	opI32Eq     byte = 0x46
	opI32Ne     byte = 0x47
	opI32LtS    byte = 0x48
	opI32LtU    byte = 0x49
	opI32GtS    byte = 0x4a
	opI32GtU    byte = 0x4b
	opI32LeS    byte = 0x4c
	opI32LeU    byte = 0x4d
	opI32GeS    byte = 0x4e
	opI32GeU    byte = 0x4f
	opI32Add    byte = 0x6a
	opI32Sub    byte = 0x6b
	opI32Mul    byte = 0x6c
	opI32And    byte = 0x71
	opI32Or     byte = 0x72
	opI32Shl    byte = 0x74
	opI32ShrU   byte = 0x76

	blockVoid byte = 0x40
)

                     
const (
	gHeap        uint32 = 0                                            
	gValPtr      uint32 = 1                                  
	gValLen      uint32 = 2                            
	gSpecPStart  uint32 = 3                                      
	gSpecPEnd    uint32 = 4                                      
	gSpecTStart  uint32 = 5                                   
	gSpecTEnd    uint32 = 6                                   
	gSpecScaleMs uint32 = 7                                     
)

               
const (
	fnAlloc      uint32 = 0
	fnSkipWS     uint32 = 1
	fnSkipString uint32 = 2
	fnSkipValue  uint32 = 3
	fnBytesEq    uint32 = 4
	fnJsonFind   uint32 = 5
	fnWriteWAD   uint32 = 6
	fnWriteTS    uint32 = 7
	fnParseSpec  uint32 = 8
	fnParse      uint32 = 9
)

type wasmCode struct{ b []byte }

func (w *wasmCode) op(ops ...byte)         { w.b = append(w.b, ops...) }
func (w *wasmCode) u32(v uint32)           { w.b = appendULEB(w.b, v) }
func (w *wasmCode) s32(v int32)            { w.b = appendSLEB(w.b, v) }
func (w *wasmCode) i32(v int32)            { w.op(opI32Const); w.s32(v) }
func (w *wasmCode) lget(i uint32)          { w.op(opLocalGet); w.u32(i) }
func (w *wasmCode) lset(i uint32)          { w.op(opLocalSet); w.u32(i) }
func (w *wasmCode) ltee(i uint32)          { w.op(opLocalTee); w.u32(i) }
func (w *wasmCode) gget(i uint32)          { w.op(opGlobalGet); w.u32(i) }
func (w *wasmCode) gset(i uint32)          { w.op(opGlobalSet); w.u32(i) }
func (w *wasmCode) call(fn uint32)         { w.op(opCall); w.u32(fn) }
func (w *wasmCode) block()                 { w.op(opBlock, blockVoid) }
func (w *wasmCode) loop()                  { w.op(opLoop, blockVoid) }
func (w *wasmCode) ifVoid()                { w.op(opIf, blockVoid) }
func (w *wasmCode) els()                   { w.op(opElse) }
func (w *wasmCode) end()                   { w.op(opEnd) }
func (w *wasmCode) br(d uint32)            { w.op(opBr); w.u32(d) }
func (w *wasmCode) brIf(d uint32)          { w.op(opBrIf); w.u32(d) }
func (w *wasmCode) load8u()                { w.op(opI32Load8U, 0x00, 0x00) }
func (w *wasmCode) store8()                { w.op(opI32Store8, 0x00, 0x00) }
func (w *wasmCode) ret()                   { w.op(opReturn) }
func (w *wasmCode) retConst(v int32)       { w.i32(v); w.ret() }
func (w *wasmCode) loadByteLocal(p uint32) { w.lget(p); w.load8u() }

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
	out := []byte{id}
	out = appendULEB(out, uint32(len(payload)))
	return append(out, payload...)
}

func encodeFuncBody(extraI32Locals uint32, code []byte) []byte {
	var body []byte
	if extraI32Locals > 0 {
		body = appendULEB(body, 1)
		body = appendULEB(body, extraI32Locals)
		body = append(body, wasmTypeI32)
	} else {
		body = appendULEB(body, 0)
	}
	body = append(body, code...)
	body = append(body, opEnd)
	out := appendULEB(nil, uint32(len(body)))
	return append(out, body...)
}

func buildAlloc() []byte {
	var c wasmCode
	c.lget(0); c.i32(0); c.op(opI32LeS); c.ifVoid(); c.retConst(0); c.end()
	c.lget(0); c.i32(4194304); c.op(opI32GtU); c.ifVoid(); c.retConst(0); c.end()
	c.lget(0); c.i32(7); c.op(opI32Add); c.i32(-8); c.op(opI32And); c.lset(0)
	c.gget(gHeap); c.ltee(1); c.lget(0); c.op(opI32Add); c.lset(2)
	c.lget(2); c.i32(4194304); c.op(opI32GtU); c.lget(2); c.lget(1); c.op(opI32LtU); c.op(opI32Or)
	c.ifVoid(); c.retConst(0); c.end()
	c.op(opMemSize, 0x00); c.i32(16); c.op(opI32Shl); c.lset(3)
	c.lget(2); c.lget(3); c.op(opI32GtU); c.ifVoid()
	c.lget(2); c.lget(3); c.op(opI32Sub); c.i32(65535); c.op(opI32Add); c.i32(16); c.op(opI32ShrU); c.lset(4)
	c.lget(4); c.op(opMemGrow, 0x00); c.i32(-1); c.op(opI32Eq); c.ifVoid(); c.retConst(0); c.end()
	c.end()
	c.lget(2); c.gset(gHeap)
	c.lget(1)
	return encodeFuncBody(4, c.b)
}

func buildSkipWS() []byte {
	var c wasmCode
	c.block(); c.loop()
	c.lget(0); c.lget(1); c.op(opI32GeU); c.brIf(1)
	c.loadByteLocal(0); c.ltee(2)
	c.i32(' '); c.op(opI32Eq)
	c.lget(2); c.i32('\t'); c.op(opI32Eq); c.op(opI32Or)
	c.lget(2); c.i32('\n'); c.op(opI32Eq); c.op(opI32Or)
	c.lget(2); c.i32('\r'); c.op(opI32Eq); c.op(opI32Or)
	c.ifVoid()
	c.lget(0); c.i32(1); c.op(opI32Add); c.lset(0)
	c.br(1)
	c.end()
	c.br(1)
	c.end(); c.end()
	c.lget(0)
	return encodeFuncBody(1, c.b)
}

func buildSkipString() []byte {
	var c wasmCode
	c.lget(0); c.lget(1); c.op(opI32GeU); c.ifVoid(); c.retConst(-1); c.end()
	c.loadByteLocal(0); c.i32('"'); c.op(opI32Ne); c.ifVoid(); c.retConst(-1); c.end()
	c.lget(0); c.i32(1); c.op(opI32Add); c.lset(0)
	c.block(); c.loop()
	c.lget(0); c.lget(1); c.op(opI32GeU); c.ifVoid(); c.retConst(-1); c.end()
	c.loadByteLocal(0); c.ltee(2)
	c.i32('\\'); c.op(opI32Eq); c.ifVoid()
	c.lget(0); c.i32(2); c.op(opI32Add); c.lset(0)
	c.lget(0); c.lget(1); c.op(opI32GtU); c.ifVoid(); c.retConst(-1); c.end()
	c.br(1)
	c.end()
	c.lget(2); c.i32('"'); c.op(opI32Eq); c.ifVoid()
	c.lget(0); c.i32(1); c.op(opI32Add); c.ret()
	c.end()
	c.lget(0); c.i32(1); c.op(opI32Add); c.lset(0)
	c.br(0)
	c.end(); c.end()
	c.i32(-1)
	return encodeFuncBody(1, c.b)
}

func buildSkipValue() []byte {
	var c wasmCode
	c.lget(0); c.lget(1); c.call(fnSkipWS); c.lset(0)
	c.lget(0); c.lget(1); c.op(opI32GeU); c.ifVoid(); c.retConst(-1); c.end()
	c.loadByteLocal(0); c.ltee(2)
	c.i32('"'); c.op(opI32Eq); c.ifVoid()
	c.lget(0); c.lget(1); c.call(fnSkipString); c.ret()
	c.end()
	c.lget(2); c.i32('{'); c.op(opI32Eq); c.lget(2); c.i32('['); c.op(opI32Eq); c.op(opI32Or)
	c.ifVoid()
	c.i32(0); c.lset(3)
	c.block(); c.loop()
	c.lget(0); c.lget(1); c.op(opI32GeU); c.ifVoid(); c.retConst(-1); c.end()
	c.loadByteLocal(0); c.ltee(2)
	c.i32('"'); c.op(opI32Eq); c.ifVoid()
	c.lget(0); c.lget(1); c.call(fnSkipString); c.lset(0)
	c.lget(0); c.i32(0); c.op(opI32LtS); c.ifVoid(); c.retConst(-1); c.end()
	c.br(1)
	c.end()
	c.lget(2); c.i32('{'); c.op(opI32Eq); c.lget(2); c.i32('['); c.op(opI32Eq); c.op(opI32Or)
	c.ifVoid()
	c.lget(3); c.i32(1); c.op(opI32Add); c.lset(3)
	c.lget(0); c.i32(1); c.op(opI32Add); c.lset(0)
	c.br(1)
	c.end()
	c.lget(2); c.i32('}'); c.op(opI32Eq); c.lget(2); c.i32(']'); c.op(opI32Eq); c.op(opI32Or)
	c.ifVoid()
	c.lget(3); c.i32(1); c.op(opI32Sub); c.lset(3)
	c.lget(0); c.i32(1); c.op(opI32Add); c.lset(0)
	c.lget(3); c.op(opI32Eqz); c.ifVoid(); c.lget(0); c.ret(); c.end()
	c.br(1)
	c.end()
	c.lget(0); c.i32(1); c.op(opI32Add); c.lset(0)
	c.br(0)
	c.end(); c.end()
	c.retConst(-1)
	c.end()
	c.block(); c.loop()
	c.lget(0); c.lget(1); c.op(opI32GeU); c.brIf(1)
	c.loadByteLocal(0); c.ltee(2)
	c.i32(','); c.op(opI32Eq)
	c.lget(2); c.i32('}'); c.op(opI32Eq); c.op(opI32Or)
	c.lget(2); c.i32(']'); c.op(opI32Eq); c.op(opI32Or)
	c.lget(2); c.i32(' '); c.op(opI32Eq); c.op(opI32Or)
	c.lget(2); c.i32('\t'); c.op(opI32Eq); c.op(opI32Or)
	c.lget(2); c.i32('\n'); c.op(opI32Eq); c.op(opI32Or)
	c.lget(2); c.i32('\r'); c.op(opI32Eq); c.op(opI32Or)
	c.brIf(1)
	c.lget(0); c.i32(1); c.op(opI32Add); c.lset(0)
	c.br(0)
	c.end(); c.end()
	c.lget(0)
	return encodeFuncBody(2, c.b)
}

func buildBytesEq() []byte {
	var c wasmCode
	c.lget(1); c.lget(3); c.op(opI32Ne); c.ifVoid(); c.retConst(0); c.end()
	c.i32(0); c.lset(4)
	c.block(); c.loop()
	c.lget(4); c.lget(1); c.op(opI32GeU); c.brIf(1)
	c.lget(0); c.lget(4); c.op(opI32Add); c.load8u()
	c.lget(2); c.lget(4); c.op(opI32Add); c.load8u()
	c.op(opI32Ne); c.ifVoid(); c.retConst(0); c.end()
	c.lget(4); c.i32(1); c.op(opI32Add); c.lset(4)
	c.br(0)
	c.end(); c.end()
	c.i32(1)
	return encodeFuncBody(1, c.b)
}

func buildJsonFind() []byte {
	var c wasmCode
	c.lget(0); c.lget(1); c.call(fnSkipWS); c.lset(4)
	c.lget(2); c.lset(5)

	c.block(); c.loop()
	c.lget(5); c.lget(3); c.op(opI32GeU); c.brIf(1)
	c.lget(5); c.lset(6)
	c.block(); c.loop()
	c.lget(6); c.lget(3); c.op(opI32GeU); c.brIf(1)
	c.loadByteLocal(6); c.i32('.'); c.op(opI32Eq); c.brIf(1)
	c.lget(6); c.i32(1); c.op(opI32Add); c.lset(6)
	c.br(0)
	c.end(); c.end()

	c.lget(6); c.lget(5); c.op(opI32Sub); c.lset(7)
	c.lget(7); c.op(opI32Eqz); c.ifVoid(); c.retConst(0); c.end()

	c.lget(4); c.lget(1); c.call(fnSkipWS); c.lset(4)
	c.lget(4); c.lget(1); c.op(opI32GeU); c.ifVoid(); c.retConst(0); c.end()
	c.loadByteLocal(4); c.lset(8)

	c.lget(8); c.i32('{'); c.op(opI32Eq); c.ifVoid()
	c.lget(4); c.i32(1); c.op(opI32Add); c.lset(4)
	c.block(); c.loop()
	c.lget(4); c.lget(1); c.call(fnSkipWS); c.lset(4)
	c.lget(4); c.lget(1); c.op(opI32GeU); c.ifVoid(); c.retConst(0); c.end()
	c.loadByteLocal(4); c.i32('}'); c.op(opI32Eq); c.ifVoid(); c.retConst(0); c.end()
	c.loadByteLocal(4); c.i32('"'); c.op(opI32Ne); c.ifVoid(); c.retConst(0); c.end()
	c.lget(4); c.i32(1); c.op(opI32Add); c.lset(9)
	c.lget(4); c.lget(1); c.call(fnSkipString); c.lset(10)
	c.lget(10); c.i32(0); c.op(opI32LtS); c.ifVoid(); c.retConst(0); c.end()
	c.lget(10); c.lget(1); c.call(fnSkipWS); c.lset(4)
	c.lget(4); c.lget(1); c.op(opI32GeU); c.ifVoid(); c.retConst(0); c.end()
	c.loadByteLocal(4); c.i32(':'); c.op(opI32Ne); c.ifVoid(); c.retConst(0); c.end()
	c.lget(4); c.i32(1); c.op(opI32Add); c.lget(1); c.call(fnSkipWS); c.lset(4)
	c.lget(9); c.lget(10); c.i32(1); c.op(opI32Sub); c.lget(9); c.op(opI32Sub)
	c.lget(5); c.lget(7); c.call(fnBytesEq)
	c.brIf(1)
	c.lget(4); c.lget(1); c.call(fnSkipValue); c.lset(4)
	c.lget(4); c.i32(0); c.op(opI32LtS); c.ifVoid(); c.retConst(0); c.end()
	c.lget(4); c.lget(1); c.call(fnSkipWS); c.lset(4)
	c.lget(4); c.lget(1); c.op(opI32GeU); c.ifVoid(); c.retConst(0); c.end()
	c.loadByteLocal(4); c.i32(','); c.op(opI32Eq); c.ifVoid()
	c.lget(4); c.i32(1); c.op(opI32Add); c.lset(4)
	c.br(1)
	c.end()
	c.retConst(0)
	c.end(); c.end()
	c.els()
	c.lget(8); c.i32('['); c.op(opI32Eq); c.ifVoid()
	c.i32(0); c.lset(11)
	c.lget(5); c.lset(9)
	c.block(); c.loop()
	c.lget(9); c.lget(6); c.op(opI32GeU); c.brIf(1)
	c.loadByteLocal(9); c.ltee(10)
	c.i32('0'); c.op(opI32LtU); c.lget(10); c.i32('9'); c.op(opI32GtU); c.op(opI32Or)
	c.ifVoid(); c.retConst(0); c.end()
	c.lget(11); c.i32(10); c.op(opI32Mul); c.lget(10); c.i32('0'); c.op(opI32Sub); c.op(opI32Add); c.lset(11)
	c.lget(9); c.i32(1); c.op(opI32Add); c.lset(9)
	c.br(0)
	c.end(); c.end()

	c.lget(4); c.i32(1); c.op(opI32Add); c.lset(4)
	c.i32(0); c.lset(12)
	c.block(); c.loop()
	c.lget(4); c.lget(1); c.call(fnSkipWS); c.lset(4)
	c.lget(4); c.lget(1); c.op(opI32GeU); c.ifVoid(); c.retConst(0); c.end()
	c.loadByteLocal(4); c.i32(']'); c.op(opI32Eq); c.ifVoid(); c.retConst(0); c.end()
	c.lget(12); c.lget(11); c.op(opI32Eq); c.brIf(1)
	c.lget(4); c.lget(1); c.call(fnSkipValue); c.lset(4)
	c.lget(4); c.i32(0); c.op(opI32LtS); c.ifVoid(); c.retConst(0); c.end()
	c.lget(4); c.lget(1); c.call(fnSkipWS); c.lset(4)
	c.lget(4); c.lget(1); c.op(opI32GeU); c.ifVoid(); c.retConst(0); c.end()
	c.loadByteLocal(4); c.i32(','); c.op(opI32Ne); c.ifVoid(); c.retConst(0); c.end()
	c.lget(4); c.i32(1); c.op(opI32Add); c.lset(4)
	c.lget(12); c.i32(1); c.op(opI32Add); c.lset(12)
	c.br(0)
	c.end(); c.end()
	c.els()
	c.retConst(0)
	c.end()
	c.end()

	c.lget(6); c.lset(5)
	c.lget(5); c.lget(3); c.op(opI32LtU); c.ifVoid()
	c.loadByteLocal(5); c.i32('.'); c.op(opI32Eq); c.ifVoid()
	c.lget(5); c.i32(1); c.op(opI32Add); c.lset(5)
	c.end()
	c.end()
	c.br(0)
	c.end(); c.end()

	c.lget(4); c.lget(1); c.call(fnSkipWS); c.lset(4)
	c.lget(4); c.lget(1); c.op(opI32GeU); c.ifVoid(); c.retConst(0); c.end()
	c.loadByteLocal(4); c.ltee(8)
	c.i32('"'); c.op(opI32Eq); c.ifVoid()
	c.lget(4); c.lget(1); c.call(fnSkipString); c.lset(10)
	c.lget(10); c.i32(0); c.op(opI32LtS); c.ifVoid(); c.retConst(0); c.end()
	c.lget(4); c.i32(1); c.op(opI32Add); c.gset(gValPtr)
	c.lget(10); c.i32(1); c.op(opI32Sub); c.gget(gValPtr); c.op(opI32Sub); c.gset(gValLen)
	c.retConst(1)
	c.end()
	c.lget(8); c.i32('{'); c.op(opI32Eq); c.lget(8); c.i32('['); c.op(opI32Eq); c.op(opI32Or)
	c.ifVoid(); c.retConst(0); c.end()
	c.lget(4); c.lget(1); c.call(fnSkipValue); c.lset(10)
	c.lget(10); c.lget(4); c.op(opI32LeS); c.ifVoid(); c.retConst(0); c.end()
	c.lget(4); c.gset(gValPtr)
	c.lget(10); c.lget(4); c.op(opI32Sub); c.gset(gValLen)
	c.i32(1)
	return encodeFuncBody(9, c.b)
}

func buildWriteWAD() []byte {
	var c wasmCode
	                                           
	                                                                                                                  
	c.lget(1); c.i32(0); c.op(opI32LeS); c.ifVoid(); c.retConst(-3); c.end()
	c.i32(-1); c.lset(6)
	c.i32(0); c.lset(12)
	c.i32(0); c.lset(13)
	c.i32(0); c.lset(4)
	c.block(); c.loop()
	c.lget(4); c.lget(1); c.op(opI32GeU); c.brIf(1)
	c.lget(0); c.lget(4); c.op(opI32Add); c.load8u(); c.ltee(5)
	c.i32('.'); c.op(opI32Eq); c.ifVoid()
	c.lget(6); c.i32(0); c.op(opI32GeS); c.ifVoid(); c.retConst(-3); c.end()
	                                                                                                                               
	c.lget(12); c.ifVoid()
	c.lget(13); c.i32(3); c.op(opI32Ne); c.ifVoid(); c.retConst(-3); c.end()
	c.end()
	c.lget(4); c.lset(6)
	c.els()
	c.lget(5); c.i32(','); c.op(opI32Eq); c.ifVoid()
	                                                                                                               
	c.lget(6); c.i32(0); c.op(opI32GeS); c.ifVoid(); c.retConst(-3); c.end()
	c.lget(13); c.op(opI32Eqz); c.ifVoid(); c.retConst(-3); c.end()
	c.lget(12); c.op(opI32Eqz); c.ifVoid()
	c.lget(13); c.i32(3); c.op(opI32GtU); c.ifVoid(); c.retConst(-3); c.end()
	c.els()
	c.lget(13); c.i32(3); c.op(opI32Ne); c.ifVoid(); c.retConst(-3); c.end()
	c.end()
	c.i32(1); c.lset(12)
	c.i32(0); c.lset(13)
	c.els()
	c.lget(5); c.i32('0'); c.op(opI32LtU); c.lget(5); c.i32('9'); c.op(opI32GtU); c.op(opI32Or)
	c.ifVoid(); c.retConst(-3); c.end()
	c.lget(6); c.i32(0); c.op(opI32LtS); c.ifVoid()
	c.lget(13); c.i32(1); c.op(opI32Add); c.lset(13)
	c.end()
	c.end()
	c.end()
	c.lget(4); c.i32(1); c.op(opI32Add); c.lset(4)
	c.br(0)
	c.end(); c.end()

	                                                                                                              
	c.lget(6); c.i32(0); c.op(opI32LtS); c.ifVoid()
	c.lget(12); c.ifVoid()
	c.lget(13); c.i32(3); c.op(opI32Ne); c.ifVoid(); c.retConst(-3); c.end()
	c.end()
	c.lget(1); c.lset(7)
	c.lget(1); c.lset(8)
	c.els()
	c.lget(6); c.lset(7)
	c.lget(6); c.i32(1); c.op(opI32Add); c.lset(8)
	c.end()

	c.i32(0); c.lset(9)
	c.i32(0); c.lset(10)

	c.i32(0); c.lset(4)
	c.block(); c.loop()
	c.lget(4); c.lget(7); c.op(opI32GeU); c.brIf(1)
	c.lget(0); c.lget(4); c.op(opI32Add); c.load8u(); c.lset(5)
	c.lget(5); c.i32(','); c.op(opI32Eq); c.ifVoid()
	c.els()
	c.lget(10); c.op(opI32Eqz); c.lget(5); c.i32('0'); c.op(opI32Eq); c.op(opI32And)
	c.ifVoid()
	c.els()
	c.i32(1); c.lset(10)
	c.lget(9); c.lget(3); c.op(opI32GeU); c.ifVoid(); c.retConst(-4); c.end()
	c.lget(2); c.lget(9); c.op(opI32Add); c.lget(5); c.store8()
	c.lget(9); c.i32(1); c.op(opI32Add); c.lset(9)
	c.end()
	c.end()
	c.lget(4); c.i32(1); c.op(opI32Add); c.lset(4)
	c.br(0)
	c.end(); c.end()

	c.i32(0); c.lset(11)
	c.block(); c.loop()
	c.lget(11); c.i32(18); c.op(opI32GeU); c.brIf(1)
	c.lget(8); c.lget(11); c.op(opI32Add); c.lget(1); c.op(opI32LtU); c.ifVoid()
	c.lget(0); c.lget(8); c.lget(11); c.op(opI32Add); c.op(opI32Add); c.load8u(); c.lset(5)
	c.els()
	c.i32('0'); c.lset(5)
	c.end()
	c.lget(10); c.op(opI32Eqz); c.lget(5); c.i32('0'); c.op(opI32Eq); c.op(opI32And)
	c.ifVoid()
	c.els()
	c.i32(1); c.lset(10)
	c.lget(9); c.lget(3); c.op(opI32GeU); c.ifVoid(); c.retConst(-4); c.end()
	c.lget(2); c.lget(9); c.op(opI32Add); c.lget(5); c.store8()
	c.lget(9); c.i32(1); c.op(opI32Add); c.lset(9)
	c.end()
	c.lget(11); c.i32(1); c.op(opI32Add); c.lset(11)
	c.br(0)
	c.end(); c.end()

	c.lget(10); c.op(opI32Eqz); c.ifVoid(); c.retConst(-3); c.end()
	c.lget(9)
	return encodeFuncBody(10, c.b)
}

func buildWriteTS() []byte {
	var c wasmCode
	c.i32(0); c.lset(5)
	c.block(); c.loop()
	c.lget(5); c.lget(1); c.op(opI32GeU); c.brIf(1)
	c.lget(0); c.lget(5); c.op(opI32Add); c.load8u(); c.ltee(6)
	c.i32('.'); c.op(opI32Eq); c.brIf(1)
	c.lget(6); c.i32('0'); c.op(opI32LtU); c.lget(6); c.i32('9'); c.op(opI32GtU); c.op(opI32Or)
	c.ifVoid(); c.retConst(-5); c.end()
	c.lget(5); c.i32(1); c.op(opI32Add); c.lset(5)
	c.br(0)
	c.end(); c.end()

	c.lget(2); c.ifVoid()
	c.lget(5); c.i32(3); c.op(opI32LeU); c.ifVoid()
	c.i32(0); c.lset(5)
	c.els()
	c.lget(5); c.i32(3); c.op(opI32Sub); c.lset(5)
	c.end()
	c.end()

	c.i32(0); c.lset(7)
	c.i32(0); c.lset(8)
	c.i32(0); c.lset(9)
	c.block(); c.loop()
	c.lget(7); c.lget(5); c.op(opI32GeU); c.brIf(1)
	c.lget(0); c.lget(7); c.op(opI32Add); c.load8u(); c.lset(6)
	c.lget(9); c.op(opI32Eqz); c.lget(6); c.i32('0'); c.op(opI32Eq); c.op(opI32And)
	c.ifVoid()
	c.els()
	c.i32(1); c.lset(9)
	c.lget(8); c.lget(4); c.op(opI32GeU); c.ifVoid(); c.retConst(-4); c.end()
	c.lget(3); c.lget(8); c.op(opI32Add); c.lget(6); c.store8()
	c.lget(8); c.i32(1); c.op(opI32Add); c.lset(8)
	c.end()
	c.lget(7); c.i32(1); c.op(opI32Add); c.lset(7)
	c.br(0)
	c.end(); c.end()

	c.lget(8); c.op(opI32Eqz); c.ifVoid()
	c.lget(4); c.i32(1); c.op(opI32LtU); c.ifVoid(); c.retConst(-4); c.end()
	c.lget(3); c.i32('0'); c.store8()
	c.retConst(1)
	c.end()
	c.lget(8)
	return encodeFuncBody(5, c.b)
}

func matchPrefixEmit(c *wasmCode, ptrLocal, endLocal uint32, lit string) {
	c.lget(endLocal); c.lget(ptrLocal); c.op(opI32Sub); c.i32(int32(len(lit))); c.op(opI32GeU)
	for i := 0; i < len(lit); i++ {
		c.lget(ptrLocal)
		if i > 0 {
			c.i32(int32(i)); c.op(opI32Add)
		}
		c.load8u(); c.i32(int32(lit[i])); c.op(opI32Eq)
		c.op(opI32And)
	}
}

func buildParseSpec() []byte {
	var c wasmCode
	c.i32(0); c.gset(gSpecPStart)
	c.i32(0); c.gset(gSpecPEnd)
	c.i32(0); c.gset(gSpecTStart)
	c.i32(0); c.gset(gSpecTEnd)
	c.i32(0); c.gset(gSpecScaleMs)

	c.lget(0); c.lset(2)
	c.lget(0); c.lget(1); c.op(opI32Add); c.lset(3)

	c.block(); c.loop()
	c.lget(2); c.lget(3); c.op(opI32GeU); c.brIf(1)
	c.lget(2); c.lset(4)
	c.block(); c.loop()
	c.lget(4); c.lget(3); c.op(opI32GeU); c.brIf(1)
	c.loadByteLocal(4); c.i32(';'); c.op(opI32Eq); c.brIf(1)
	c.lget(4); c.i32(1); c.op(opI32Add); c.lset(4)
	c.br(0)
	c.end(); c.end()

	matchPrefixEmit(&c, 2, 4, "price=")
	c.ifVoid()
	c.lget(2); c.i32(6); c.op(opI32Add); c.gset(gSpecPStart)
	c.lget(4); c.gset(gSpecPEnd)
	c.end()

	matchPrefixEmit(&c, 2, 4, "ts=")
	c.ifVoid()
	c.lget(2); c.i32(3); c.op(opI32Add); c.gset(gSpecTStart)
	c.lget(4); c.gset(gSpecTEnd)
	c.end()

	matchPrefixEmit(&c, 2, 4, "ts_scale=ms")
	c.lget(4); c.lget(2); c.op(opI32Sub); c.i32(11); c.op(opI32Eq); c.op(opI32And)
	c.ifVoid()
	c.i32(1); c.gset(gSpecScaleMs)
	c.end()

	c.lget(4); c.lset(2)
	c.lget(2); c.lget(3); c.op(opI32LtU); c.ifVoid()
	c.lget(2); c.i32(1); c.op(opI32Add); c.lset(2)
	c.end()
	c.br(0)
	c.end(); c.end()
	return encodeFuncBody(3, c.b)
}

func buildParse() []byte {
	var c wasmCode
	c.lget(1); c.i32(0); c.op(opI32LeS)
	c.lget(3); c.i32(0); c.op(opI32LeS); c.op(opI32Or)
	c.lget(5); c.i32(4); c.op(opI32LtS); c.op(opI32Or)
	c.ifVoid(); c.retConst(-1); c.end()

	c.lget(0); c.lget(1); c.call(fnParseSpec)
	c.gget(gSpecPStart); c.gget(gSpecPEnd); c.op(opI32GeU); c.ifVoid(); c.retConst(-1); c.end()

	c.lget(2); c.lget(3); c.op(opI32Add); c.lset(6)
	c.lget(2); c.lget(6); c.gget(gSpecPStart); c.gget(gSpecPEnd); c.call(fnJsonFind)
	c.op(opI32Eqz); c.ifVoid(); c.retConst(-2); c.end()

	c.gget(gValPtr); c.gget(gValLen); c.lget(4); c.lget(5); c.call(fnWriteWAD); c.ltee(7)
	c.i32(0); c.op(opI32LeS); c.ifVoid(); c.lget(7); c.ret(); c.end()

	c.lget(7); c.i32(2); c.op(opI32Add); c.lget(5); c.op(opI32GtU); c.ifVoid(); c.retConst(-4); c.end()
	c.lget(4); c.lget(7); c.op(opI32Add); c.i32('|'); c.store8()
	c.lget(7); c.i32(1); c.op(opI32Add); c.lset(8)

	c.gget(gSpecTStart); c.gget(gSpecTEnd); c.op(opI32LtU); c.ifVoid()
	c.lget(2); c.lget(6); c.gget(gSpecTStart); c.gget(gSpecTEnd); c.call(fnJsonFind)
	c.ifVoid()
	c.gget(gValPtr); c.gget(gValLen); c.gget(gSpecScaleMs)
	c.lget(4); c.lget(8); c.op(opI32Add)
	c.lget(5); c.lget(8); c.op(opI32Sub)
	c.call(fnWriteTS); c.ltee(9)
	c.i32(0); c.op(opI32GtS); c.ifVoid()
	c.lget(8); c.lget(9); c.op(opI32Add); c.ret()
	c.end()
	c.end()
	c.end()

	c.lget(4); c.lget(8); c.op(opI32Add); c.i32('0'); c.store8()
	c.lget(8); c.i32(1); c.op(opI32Add)
	return encodeFuncBody(4, c.b)
}

func encodeFuncType(params, results int) []byte {
	out := []byte{0x60}
	out = appendULEB(out, uint32(params))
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
	out := appendULEB(nil, uint32(len(name)))
	out = append(out, name...)
	out = append(out, kind)
	return appendULEB(out, idx)
}

func encodeGlobalI32Mut(initVal int32) []byte {
	var c wasmCode
	c.op(wasmTypeI32, 0x01)
	c.i32(initVal)
	c.end()
	return c.b
}

func buildBuiltinJSONQuoteV1Wasm() []byte {
	var typeSec []byte
	typeSec = appendULEB(typeSec, 6)
	typeSec = append(typeSec, encodeFuncType(1, 1)...)
	typeSec = append(typeSec, encodeFuncType(2, 1)...)
	typeSec = append(typeSec, encodeFuncType(4, 1)...)
	typeSec = append(typeSec, encodeFuncType(5, 1)...)
	typeSec = append(typeSec, encodeFuncType(2, 0)...)
	typeSec = append(typeSec, encodeFuncType(6, 1)...)

	funcTypes := []uint32{0, 1, 1, 1, 2, 2, 2, 3, 4, 5}
	var funcSec []byte
	funcSec = appendULEB(funcSec, uint32(len(funcTypes)))
	for _, ft := range funcTypes {
		funcSec = appendULEB(funcSec, ft)
	}

	var memSec []byte
	memSec = appendULEB(memSec, 1)
	memSec = append(memSec, 0x01)
	memSec = appendULEB(memSec, 2)
	memSec = appendULEB(memSec, 64)

	var globSec []byte
	globSec = appendULEB(globSec, 8)
	globSec = append(globSec, encodeGlobalI32Mut(0x1000)...)
	for i := 1; i < 8; i++ {
		globSec = append(globSec, encodeGlobalI32Mut(0)...)
	}

	var expSec []byte
	expSec = appendULEB(expSec, 3)
	expSec = append(expSec, encodeExport("memory", 0x02, 0)...)
	expSec = append(expSec, encodeExport("alloc", 0x00, fnAlloc)...)
	expSec = append(expSec, encodeExport("parse", 0x00, fnParse)...)

	bodies := [][]byte{
		buildAlloc(),
		buildSkipWS(),
		buildSkipString(),
		buildSkipValue(),
		buildBytesEq(),
		buildJsonFind(),
		buildWriteWAD(),
		buildWriteTS(),
		buildParseSpec(),
		buildParse(),
	}
	var codeSec []byte
	codeSec = appendULEB(codeSec, uint32(len(bodies)))
	for _, b := range bodies {
		codeSec = append(codeSec, b...)
	}

	var out []byte
	out = append(out, 0x00, 0x61, 0x73, 0x6d, 0x01, 0x00, 0x00, 0x00)
	out = append(out, encodeSection(1, typeSec)...)
	out = append(out, encodeSection(3, funcSec)...)
	out = append(out, encodeSection(5, memSec)...)
	out = append(out, encodeSection(6, globSec)...)
	out = append(out, encodeSection(7, expSec)...)
	out = append(out, encodeSection(10, codeSec)...)
	return out
}

var (
	builtinOnce      sync.Once
	builtinWasmBytes []byte
	builtinWasmHash  [32]byte
)

                                                                                                                                                           
func BuiltinJSONQuoteV1Wasm() []byte {
	builtinOnce.Do(func() {
		builtinWasmBytes = buildBuiltinJSONQuoteV1Wasm()
		builtinWasmHash = sha256.Sum256(builtinWasmBytes)
	})
	return append([]byte(nil), builtinWasmBytes...)
}

                                                                                                
func BuiltinJSONQuoteV1SHA256() [32]byte {
	_ = BuiltinJSONQuoteV1Wasm()
	return builtinWasmHash
}
