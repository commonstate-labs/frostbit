import { sha256 as ethersSha256 } from 'ethers'
import { validateIconURI } from './tokenMetadata'

export const TOKEN_ICON_LIMITS = Object.freeze({ bytes: 512 * 1024, dimension: 1024, concurrent: 4, entries: 32, cacheBytes: 8 * 1024 * 1024, consumers: 256, timeoutMs: 8000 })
export interface TokenIconLease { url: string; release: () => void }
export interface PreparedTokenIcon { uri: string; sha256: string }
interface Consumer { resolve: (lease: TokenIconLease) => void; reject: (error: Error) => void; release: () => void; settled: boolean }
interface Entry {
  key: string; uri: string; hash: string; controller: AbortController; state: 'queued' | 'loading' | 'ready'
  consumers: Set<Consumer>; url?: string; bytes: number
}
interface Preparation {
  uri: string; controller: AbortController; state: 'queued' | 'loading'
  finish: (error?: Error, result?: PreparedTokenIcon) => void
}
const entries = new Map<string, Entry>()                                                           
let preparation: Preparation | undefined
let running = 0
let cacheBytes = 0
let consumerCount = 0
const fail = (message: string): never => { throw new Error(message) }
const aborted = () => new DOMException('Icon request aborted', 'AbortError')
const ascii = (data: Uint8Array, offset: number, length: number) => String.fromCharCode(...data.subarray(offset, offset + length))
const u32 = (data: Uint8Array, offset: number, little = false) => new DataView(data.buffer, data.byteOffset, data.byteLength).getUint32(offset, little)
const u16 = (data: Uint8Array, offset: number) => (data[offset] << 8) | data[offset + 1]
function dimensions(width: number, height: number) {
  if (!width || !height || width > TOKEN_ICON_LIMITS.dimension || height > TOKEN_ICON_LIMITS.dimension) fail('Icon dimensions exceed 1024 × 1024')
  return `${width}x${height}`
}

function checkPNG(data: Uint8Array) {
  if (data.length < 33 || ![137, 80, 78, 71, 13, 10, 26, 10].every((value, i) => data[i] === value)) fail('Invalid PNG signature')
  let offset = 8, header = false, pixels = false
  while (offset + 12 <= data.length) {
    const length = u32(data, offset), type = ascii(data, offset + 4, 4), start = offset + 8
    if (length > data.length - start - 4) fail('Truncated PNG chunk')
    if (!header && type !== 'IHDR') fail('PNG header is missing')
    if (type === 'IHDR') {
      if (header || length !== 13) fail('Invalid or duplicate PNG header')
      dimensions(u32(data, start), u32(data, start + 4)); header = true
    }
    if (['acTL', 'fcTL', 'fdAT'].includes(type)) fail('Animated PNG is unsupported')
    if (type === 'IDAT') pixels = true
    offset = start + length + 4
    if (type === 'IEND') {
      if (length !== 0 || !pixels || offset !== data.length) fail('Invalid PNG end')
      return
    }
  }
  fail('PNG end is missing')
}

function checkJPEG(data: Uint8Array) {
  if (data.length < 4 || data[0] !== 0xff || data[1] !== 0xd8) fail('Invalid JPEG signature')
  let offset = 2, frame = false, scan = false, entropy = false
  while (offset < data.length) {
    if (entropy) {
      while (offset < data.length && data[offset] !== 0xff) offset++
    }
    if (data[offset++] !== 0xff) fail('Invalid JPEG marker')
    while (data[offset] === 0xff) offset++
    const marker = data[offset++]
    if (entropy && (marker === 0 || (marker >= 0xd0 && marker <= 0xd7))) continue
    entropy = false
    if (marker === 0xd9) {
      if (!frame || !scan || offset !== data.length) fail('Invalid JPEG end')
      return
    }
    if (marker === 0xdc || marker === 0xd8 || marker === 0 || marker === undefined) fail('Unsupported JPEG frame')
    if (offset + 2 > data.length) fail('Truncated JPEG segment')
    const length = u16(data, offset)
    if (length < 2 || length > data.length - offset) fail('Truncated JPEG segment')
    const isFrame = marker >= 0xc0 && marker <= 0xcf && ![0xc4, 0xc8, 0xcc].includes(marker)
    if (isFrame) {
      if (frame || ![0xc0, 0xc2].includes(marker) || length < 8) fail('Unsupported or duplicate JPEG frame')
      dimensions(u16(data, offset + 5), u16(data, offset + 3)); frame = true
    }
    if (marker === 0xda) {
      if (!frame) fail('JPEG scan precedes frame')
      scan = true; entropy = true
    }
    offset += length
  }
  fail('JPEG end is missing')
}

function checkWebP(data: Uint8Array) {
  if (data.length < 20 || ascii(data, 0, 4) !== 'RIFF' || ascii(data, 8, 4) !== 'WEBP' || u32(data, 4, true) !== data.length - 8) fail('Invalid WebP signature')
  let offset = 12, canvas = '', picture = ''
  while (offset + 8 <= data.length) {
    const type = ascii(data, offset, 4), length = u32(data, offset + 4, true), start = offset + 8
    if (length > data.length - start) fail('Truncated WebP chunk')
    if (type === 'ANIM' || type === 'ANMF') fail('Animated WebP is unsupported')
    if (type === 'VP8X') {
      if (canvas || picture || length !== 10 || (data[start] & 2)) fail('Invalid or animated WebP canvas')
      const width = 1 + data[start + 4] + (data[start + 5] << 8) + (data[start + 6] << 16)
      const height = 1 + data[start + 7] + (data[start + 8] << 8) + (data[start + 9] << 16)
      canvas = dimensions(width, height)
    }
    if (type === 'VP8 ' || type === 'VP8L') {
      if (picture) fail('Duplicate WebP picture')
      if (type === 'VP8 ') {
        if (length < 10 || (data[start] & 1) || ascii(data, start + 3, 3) !== '\x9d\x01\x2a') fail('Invalid WebP lossy frame')
        picture = dimensions((data[start + 6] | (data[start + 7] << 8)) & 0x3fff, (data[start + 8] | (data[start + 9] << 8)) & 0x3fff)
      } else {
        if (length < 5 || data[start] !== 0x2f) fail('Invalid WebP lossless frame')
        const bits = u32(data, start + 1, true)
        if (bits >>> 29) fail('Unsupported WebP version')
        picture = dimensions((bits & 0x3fff) + 1, ((bits >>> 14) & 0x3fff) + 1)
      }
    }
    offset = start + length + (length & 1)
  }
  if (offset !== data.length || !picture || (canvas && canvas !== picture)) fail('Invalid WebP dimensions or container')
}

                                                                               
export function validateTokenIconBytes(data: Uint8Array, mime: string) {
  if (!data.length || data.byteLength > TOKEN_ICON_LIMITS.bytes) fail('Icon exceeds 512 KiB')
  if (mime === 'image/png') checkPNG(data)
  else if (mime === 'image/jpeg') checkJPEG(data)
  else if (mime === 'image/webp') checkWebP(data)
  else fail('Unsupported icon MIME type')
}

function touch(entry: Entry) { if (entries.get(entry.key) === entry) { entries.delete(entry.key); entries.set(entry.key, entry) } }
function remove(entry: Entry) {
  if (entries.get(entry.key) === entry) entries.delete(entry.key)
  if (entry.url) { URL.revokeObjectURL(entry.url); entry.url = undefined; cacheBytes -= entry.bytes; entry.bytes = 0 }
}
function makeRoom(extraBytes: number, extraEntries = 0) {
  for (const entry of entries.values()) {
    if (cacheBytes + extraBytes <= TOKEN_ICON_LIMITS.cacheBytes && entries.size + extraEntries <= TOKEN_ICON_LIMITS.entries) return true
    if (entry.state === 'ready' && entry.consumers.size === 0) remove(entry)
  }
  return cacheBytes + extraBytes <= TOKEN_ICON_LIMITS.cacheBytes && entries.size + extraEntries <= TOKEN_ICON_LIMITS.entries
}
async function withAbort<T>(promise: Promise<T>, signal: AbortSignal): Promise<T> {
  if (signal.aborted) throw aborted()
  return new Promise((resolve, reject) => {
    const onAbort = () => { signal.removeEventListener('abort', onAbort); reject(aborted()) }
    signal.addEventListener('abort', onAbort, { once: true })
    promise.then(resolve, reject).finally(() => signal.removeEventListener('abort', onAbort))
  })
}
async function fetchValidatedIcon(uri: string, signal: AbortSignal): Promise<{ data: Uint8Array<ArrayBuffer>, mime: string, sha256: string }> {
  if (signal.aborted) throw aborted()
  const response = await withAbort(fetch(uri, { credentials: 'omit', referrerPolicy: 'no-referrer', redirect: 'error', signal }).then(value => {
                                                                                      
    if (signal.aborted) { void value.body?.cancel().catch(() => {}); throw aborted() }
    return value
  }), signal)
  const body = response.body
  if (!response.ok || response.redirected || !body) {
    void body?.cancel().catch(() => {})
    return fail('Icon response is unavailable or redirected')
  }
  const mime = (response.headers.get('content-type') || '').split(';')[0].trim().toLowerCase()
  const declared = response.headers.get('content-length')
  if (!['image/png', 'image/jpeg', 'image/webp'].includes(mime) || (declared !== null && (!/^\d+$/.test(declared) || Number(declared) > TOKEN_ICON_LIMITS.bytes))) {
    void body.cancel().catch(() => {}); fail('Invalid icon MIME or length')
  }
  const reader = body.getReader()
  const cancel = () => { void reader.cancel().catch(() => {}) }
  signal.addEventListener('abort', cancel, { once: true })
                                                                            
                                                                                
  const buffer = new Uint8Array(TOKEN_ICON_LIMITS.bytes)
  let length = 0
  try {
    while (true) {
      const { done, value } = await withAbort(reader.read(), signal)
      if (done) break
      if (value.byteLength > buffer.length - length) fail('Icon exceeds 512 KiB')
      if (value.byteLength) buffer.set(value, length)
      length += value.byteLength
    }
    if (signal.aborted) throw aborted()
    const data = buffer.slice(0, length)
    validateTokenIconBytes(data, mime)
    return { data, mime, sha256: ethersSha256(data) }
  } finally {
    signal.removeEventListener('abort', cancel)
    cancel()
  }
}
function pump() {
  if (preparation?.state === 'queued' && running < TOKEN_ICON_LIMITS.concurrent) {
    preparation.state = 'loading'; running++
    void runPreparation(preparation)
  }
  for (const entry of entries.values()) {
    if (running >= TOKEN_ICON_LIMITS.concurrent) break
    if (entry.state !== 'queued' || !entry.consumers.size) continue
    entry.state = 'loading'; running++
    void run(entry)
  }
}
async function run(entry: Entry) {
  const timeout = setTimeout(() => entry.controller.abort(), TOKEN_ICON_LIMITS.timeoutMs)
  try {
    const { data, mime, sha256 } = await fetchValidatedIcon(entry.uri, entry.controller.signal)
    if (sha256 !== entry.hash) fail('Icon SHA-256 mismatch')
    if (entry.controller.signal.aborted || !entry.consumers.size) throw aborted()
    if (!makeRoom(data.byteLength)) fail('Icon cache is full')
    entry.url = URL.createObjectURL(new Blob([data], { type: mime }))
    entry.bytes = data.byteLength; cacheBytes += entry.bytes; entry.state = 'ready'; touch(entry)
    for (const consumer of entry.consumers) { consumer.settled = true; consumer.resolve({ url: entry.url, release: consumer.release }) }
  } catch (error) {
    const cause = error instanceof Error ? error : new Error('Icon load failed')
    for (const consumer of Array.from(entry.consumers)) { consumer.reject(cause); consumer.settled = true; consumer.release() }
    remove(entry)
  } finally { clearTimeout(timeout); running--; pump() }
}

async function runPreparation(task: Preparation) {
  try {
    const { sha256 } = await fetchValidatedIcon(task.uri, task.controller.signal)
    if (task.controller.signal.aborted) throw aborted()
    task.finish(undefined, { uri: task.uri, sha256 })
  } catch (error) {
    task.finish(error instanceof Error ? error : new Error('Icon validation failed'))
  } finally { running--; pump() }
}

                                                                                       
export async function prepareTokenIcon(uri: string, options: { signal?: AbortSignal } = {}): Promise<PreparedTokenIcon> {
  validateIconURI(uri)
  if (options.signal?.aborted) throw aborted()
  if (preparation) fail('Another icon preparation is in progress')
  return new Promise((resolve, reject) => {
    let settled = false
    let timeout: ReturnType<typeof setTimeout>
    let timedOut = false
    const task: Preparation = {
      uri, controller: new AbortController(), state: 'queued',
      finish: (error, result) => {
        if (settled) return
        settled = true
        clearTimeout(timeout)
        options.signal?.removeEventListener('abort', cancel)
        task.controller.signal.removeEventListener('abort', onAbort)
        if (preparation === task) preparation = undefined
        if (error) reject(error)
        else resolve(result!)
      },
    }
    const cancel = () => task.controller.abort()
    const onAbort = () => {
      task.finish(timedOut ? new DOMException('Icon request timed out', 'TimeoutError') : aborted())
      if (task.state === 'queued') pump()
    }
    preparation = task
    options.signal?.addEventListener('abort', cancel, { once: true })
    task.controller.signal.addEventListener('abort', onAbort, { once: true })
                                                                                  
    timeout = setTimeout(() => { timedOut = true; cancel() }, TOKEN_ICON_LIMITS.timeoutMs)
    pump()
  })
}

export async function acquireTokenIcon(uri: string, hashHex: string, options: { signal?: AbortSignal } = {}): Promise<TokenIconLease> {
  validateIconURI(uri)
  if (!/^0x[0-9a-f]{64}$/i.test(hashHex)) fail('Invalid icon SHA-256')
  if (options.signal?.aborted) throw aborted()
  if (consumerCount >= TOKEN_ICON_LIMITS.consumers) fail('Icon consumer limit reached')
  const hash = hashHex.toLowerCase(), key = `${uri}\n${hash}`
  let entry = entries.get(key)
  if (entry?.controller.signal.aborted) fail('Previous icon request is stopping')
  if (!entry) {
    if (!makeRoom(0, 1)) fail('Icon queue is full')
    entry = { key, uri, hash, controller: new AbortController(), state: 'queued', consumers: new Set(), bytes: 0 }
    entries.set(key, entry)
  }
  const target = entry
  touch(target)
  return new Promise((resolve, reject) => {
    let released = false
    const consumer: Consumer = { resolve, reject, settled: false, release: () => {
      if (released) return
      released = true; options.signal?.removeEventListener('abort', onAbort)
      target.consumers.delete(consumer); consumerCount--
      if (!target.consumers.size && target.state !== 'ready') {
        target.controller.abort()
        if (target.state === 'queued') remove(target)
      }
    } }
    const onAbort = () => { if (!consumer.settled) reject(aborted()); consumer.release() }
    target.consumers.add(consumer); consumerCount++
    options.signal?.addEventListener('abort', onAbort, { once: true })
    if (target.state === 'ready') { consumer.settled = true; resolve({ url: target.url!, release: consumer.release }) }
    else pump()
  })
}

                                                                                   
export function disposeTokenIcons() {
  preparation?.controller.abort()
  for (const entry of Array.from(entries.values())) {
    entry.controller.abort()
    for (const consumer of Array.from(entry.consumers)) { if (!consumer.settled) consumer.reject(aborted()); consumer.settled = true; consumer.release() }
    remove(entry)
  }
}
if (typeof window !== 'undefined') window.addEventListener('pagehide', disposeTokenIcons)
