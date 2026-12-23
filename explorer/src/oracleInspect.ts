export interface ParseSpecEntry {
  key: string
  value: string
}

export interface WasmSectionInfo {
  id: number
  name: string
  size: number
}

export interface WasmInspection {
  valid: boolean
  version: number
  byteLength: number
  sections: WasmSectionInfo[]
  importCount: number
  exports: string[]
}

export interface PopoverAnchorRect {
  left: number
  top: number
  bottom: number
  width: number
}

export interface PopoverPosition {
  left: number
  top: number
  flipped: boolean
}

const WASM_SECTION_NAMES: Record<number, string> = {
  0: 'custom',
  1: 'type',
  2: 'import',
  3: 'function',
  4: 'table',
  5: 'memory',
  6: 'global',
  7: 'export',
  8: 'start',
  9: 'element',
  10: 'code',
  11: 'data',
  12: 'data_count',
}

                                                                                                      
export function safeOracleHttpsUrl(raw: string): string | null {
  if (typeof raw !== 'string') return null
  const trimmed = raw.trim()
  if (!trimmed || /[\x00-\x1f\x7f]/.test(trimmed)) return null
  try {
    const parsed = new URL(trimmed)
    return parsed.protocol === 'https:' && parsed.hostname ? parsed.href : null
  } catch {
    return null
  }
}

                                                                                          
export function splitParseSpec(spec?: string): ParseSpecEntry[] {
  if (!spec) return []
  const out: ParseSpecEntry[] = []
  for (const seg of spec.split(';')) {
    const part = seg.trim()
    if (!part) continue
    const eq = part.indexOf('=')
    if (eq > 0) {
      const key = part.slice(0, eq).trim()
      if (key) out.push({ key, value: part.slice(eq + 1).trim() })
    } else if (eq < 0) {
      out.push({ key: part, value: '' })
    }
  }
  return out
}

                                                                                          
export function decodeBase64Bytes(b64: string): Uint8Array {
  if (typeof b64 !== 'string') return new Uint8Array(0)
  const clean = b64.replace(/\s+/g, '')
  if (!clean) return new Uint8Array(0)
  try {
    const bin = atob(clean)
    const out = new Uint8Array(bin.length)
    for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i)
    return out
  } catch {
    return new Uint8Array(0)
  }
}

function readULEB128(bytes: Uint8Array, offset: number, end: number): { value: number; next: number } | null {
  let result = 0
  let shift = 0
  let pos = offset
  for (let i = 0; i < 5; i++) {
    if (pos >= end) return null
    const byte = bytes[pos++]
    result += (byte & 0x7f) * (2 ** shift)
    if ((byte & 0x80) === 0) return { value: result >>> 0, next: pos }
    shift += 7
  }
  return null
}

function decodeUtf8(slice: Uint8Array): string {
  if (typeof TextDecoder !== 'undefined') {
    return new TextDecoder('utf-8', { fatal: false }).decode(slice)
  }
  let out = ''
  for (let i = 0; i < slice.length; i++) out += String.fromCharCode(slice[i])
  return out
}

                                                                                                                               
export function inspectWasmBytecode(bytes: Uint8Array): WasmInspection {
  const byteLength = bytes.length
  if (byteLength < 8 || bytes[0] !== 0x00 || bytes[1] !== 0x61 || bytes[2] !== 0x73 || bytes[3] !== 0x6d) {
    return { valid: false, version: 0, byteLength, sections: [], importCount: 0, exports: [] }
  }
  const version = (bytes[4] | (bytes[5] << 8) | (bytes[6] << 16) | (bytes[7] << 24)) >>> 0
  if (version !== 1) {
    return { valid: false, version, byteLength, sections: [], importCount: 0, exports: [] }
  }

  const sections: WasmSectionInfo[] = []
  let importCount = 0
  const exports: string[] = []
  let pos = 8

  while (pos < byteLength) {
    const id = bytes[pos++]
    const sizeRead = readULEB128(bytes, pos, byteLength)
    if (!sizeRead || sizeRead.next + sizeRead.value > byteLength) break
    const secStart = sizeRead.next
    const secEnd = secStart + sizeRead.value
    sections.push({ id, name: WASM_SECTION_NAMES[id] ?? `section_${id}`, size: sizeRead.value })

    if (id === 2) {
      const cnt = readULEB128(bytes, secStart, secEnd)
      if (cnt) importCount = cnt.value
    } else if (id === 7) {
      const cnt = readULEB128(bytes, secStart, secEnd)
      if (cnt) {
        let ep = cnt.next
        for (let i = 0; i < cnt.value && ep < secEnd; i++) {
          const nameLen = readULEB128(bytes, ep, secEnd)
          if (!nameLen || nameLen.next + nameLen.value > secEnd) break
          const nameEnd = nameLen.next + nameLen.value
          exports.push(decodeUtf8(bytes.subarray(nameLen.next, nameEnd)))
          if (nameEnd >= secEnd) break
          const idxRead = readULEB128(bytes, nameEnd + 1, secEnd)
          if (!idxRead) break
          ep = idxRead.next
        }
      }
    }
    pos = secEnd
  }

  return { valid: true, version, byteLength, sections, importCount, exports }
}

                                                                                      
export function formatHexPreview(bytes: Uint8Array, maxBytes = 512): { text: string; truncated: boolean } {
  const limit = Math.min(bytes.length, Math.max(0, maxBytes))
  const truncated = bytes.length > limit
  const lines: string[] = []
  for (let off = 0; off < limit; off += 16) {
    const end = Math.min(off + 16, limit)
    const hexParts: string[] = []
    let ascii = ''
    for (let i = off; i < end; i++) {
      const b = bytes[i]
      hexParts.push(b.toString(16).padStart(2, '0'))
      ascii += b >= 0x20 && b <= 0x7e ? String.fromCharCode(b) : '.'
    }
    const addr = off.toString(16).padStart(4, '0')
    lines.push(`${addr}: ${hexParts.join(' ').padEnd(47, ' ')}  |${ascii}|`)
  }
  return { text: lines.join('\n'), truncated }
}

                                                                                                                                                    
export function computePopoverPosition(
  anchor: PopoverAnchorRect,
  popW: number,
  popH: number,
  vw: number,
  vh: number,
  margin = 8,
): PopoverPosition {
  const gap = 6
  const spaceBelow = vh - anchor.bottom - margin
  const spaceAbove = anchor.top - margin
  const flipped = popH + gap > spaceBelow && spaceAbove > spaceBelow
  const rawTop = flipped ? anchor.top - gap - popH : anchor.bottom + gap
  const maxLeft = Math.max(margin, vw - popW - margin)
  const maxTop = Math.max(margin, vh - popH - margin)
  return {
    left: Math.round(Math.min(Math.max(anchor.left, margin), maxLeft)),
    top: Math.round(Math.min(Math.max(rawTop, margin), maxTop)),
    flipped,
  }
}
