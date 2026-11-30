// @vitest-environment happy-dom
import { createHash, webcrypto } from 'node:crypto'
import { afterEach, beforeEach, expect, it, vi, type Mock } from 'vitest'
import { acquireTokenIcon, disposeTokenIcons, prepareTokenIcon, TOKEN_ICON_LIMITS, validateTokenIconBytes } from './safeTokenIcon'

const png = Uint8Array.from(Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+aK5kAAAAASUVORK5CYII=', 'base64'))
const hash = (data: Uint8Array) => '0x' + createHash('sha256').update(data).digest('hex')
const uri = 'https://example.invalid/icon.png'
let createURL: Mock<(blob: Blob | MediaSource) => string>
let revokeURL: Mock<(url: string) => void>

function response(data: Uint8Array = png, mime = 'image/png', extra: Record<string, string> = {}) {
  return new Response(data.slice().buffer, { headers: { 'Content-Type': mime, ...extra } })
}
function pngChunk(type: string, payload: Uint8Array) {
  const chunk = new Uint8Array(payload.length + 12)
  new DataView(chunk.buffer).setUint32(0, payload.length)
  chunk.set(new TextEncoder().encode(type), 4); chunk.set(payload, 8)
  return chunk
}
function join(...parts: Uint8Array[]) {
  const data = new Uint8Array(parts.reduce((length, part) => length + part.length, 0))
  let offset = 0
  for (const part of parts) { data.set(part, offset); offset += part.length }
  return data
}
function paddedPNG(length: number) {
  return join(png.subarray(0, png.length - 12), pngChunk('tEXt', new Uint8Array(length - png.length - 12)), png.subarray(png.length - 12))
}
function jpeg(width = 1, height = 1) {
  return new Uint8Array([0xff, 0xd8, 0xff, 0xc0, 0, 11, 8, height >> 8, height & 255, width >> 8, width & 255, 1, 1, 0x11, 0,
    0xff, 0xda, 0, 8, 1, 1, 0, 0, 63, 0, 0, 0xff, 0xd9])
}
function webp(width = 1, height = 1, canvasWidth?: number, animated = false) {
  const bits = (width - 1) | ((height - 1) << 14)
  const picture = new Uint8Array([86, 80, 56, 76, 5, 0, 0, 0, 0x2f, bits & 255, (bits >>> 8) & 255, (bits >>> 16) & 255, (bits >>> 24) & 255, 0])
  const canvas = canvasWidth === undefined ? new Uint8Array() : new Uint8Array([86, 80, 56, 88, 10, 0, 0, 0, animated ? 2 : 0, 0, 0, 0, (canvasWidth - 1) & 255, (canvasWidth - 1) >>> 8, 0, (height - 1) & 255, (height - 1) >>> 8, 0])
  const data = join(new Uint8Array([82, 73, 70, 70, 0, 0, 0, 0, 87, 69, 66, 80]), canvas, picture)
  new DataView(data.buffer).setUint32(4, data.length - 8, true)
  return data
}
async function flush() { for (let i = 0; i < 12; i++) await Promise.resolve() }

beforeEach(() => {
  vi.stubGlobal('crypto', webcrypto)
  vi.stubGlobal('fetch', vi.fn(async () => response()))
  createURL = vi.fn(() => `blob:verified-${createURL.mock.calls.length}`)
  revokeURL = vi.fn()
  vi.stubGlobal('URL', class extends URL { static createObjectURL = createURL; static revokeObjectURL = revokeURL })
})
afterEach(async () => { disposeTokenIcons(); await flush(); vi.unstubAllGlobals(); vi.useRealTimers() })

it('returns only a verified blob URL, omits credentials/referrer, and reuses a released lease', async () => {
  const first = await acquireTokenIcon(uri, hash(png))
  expect(first.url).toMatch(/^blob:/)
  expect(fetch).toHaveBeenCalledExactlyOnceWith(uri, expect.objectContaining({ credentials: 'omit', referrerPolicy: 'no-referrer', redirect: 'error', signal: expect.any(AbortSignal) }))
  expect(createURL.mock.calls[0][0]).toBeInstanceOf(Blob)
  first.release(); first.release()
  const second = await acquireTokenIcon(uri, hash(png))
  expect(second.url).toBe(first.url)
  expect(fetch).toHaveBeenCalledTimes(1)
  expect(revokeURL).not.toHaveBeenCalled()
  second.release()
  disposeTokenIcons()
  expect(revokeURL).toHaveBeenCalledExactlyOnceWith(first.url)
  const restored = await acquireTokenIcon(uri, hash(png))
  expect(restored.url).not.toBe(first.url)
  restored.release()
})

it.each(['javascript:alert(1)', 'data:image/svg+xml,<svg/>', 'http://example.invalid/a', 'HTTPS://example.invalid/a', 'https://a:b@example.invalid/a', 'https://example.invalid/a#b', 'https://example.invalid/a b', 'https:\\example.invalid/a'])(
  'rejects unsafe URI before fetching: %s', async value => {
    await expect(acquireTokenIcon(value, hash(png))).rejects.toThrow()
    expect(fetch).not.toHaveBeenCalled()
  },
)
it('rejects redirects, wrong MIME, mismatched hashes and HTML disguised as PNG', async () => {
  const redirected = response()
  Object.defineProperty(redirected, 'redirected', { value: true })
  vi.mocked(fetch).mockResolvedValueOnce(redirected)
  await expect(acquireTokenIcon(uri, hash(png))).rejects.toThrow('redirected')
  vi.mocked(fetch).mockResolvedValueOnce(response(png, 'image/svg+xml'))
  await expect(acquireTokenIcon(uri, hash(png))).rejects.toThrow('MIME')
  vi.mocked(fetch).mockResolvedValueOnce(response())
  await expect(acquireTokenIcon(uri, '0x' + '0'.repeat(64))).rejects.toThrow('mismatch')
  const html = new TextEncoder().encode('<html><script>alert(1)</script></html>')
  vi.mocked(fetch).mockResolvedValueOnce(response(html))
  await expect(acquireTokenIcon(uri, hash(html))).rejects.toThrow('PNG')
  expect(createURL).not.toHaveBeenCalled()
})
it('rejects oversized Content-Length before reading and bounds unknown-length streams', async () => {
  const cancel = vi.fn()
  const stream = new ReadableStream({ start(controller) { controller.enqueue(png) }, cancel })
  vi.mocked(fetch).mockResolvedValueOnce(new Response(stream, { headers: { 'Content-Type': 'image/png', 'Content-Length': String(TOKEN_ICON_LIMITS.bytes + 1) } }))
  await expect(acquireTokenIcon(uri, hash(png))).rejects.toThrow('length')
  expect(cancel).toHaveBeenCalledTimes(1)
  const streamedCancel = vi.fn()
  vi.mocked(fetch).mockResolvedValueOnce(new Response(new ReadableStream({ start(controller) {
    controller.enqueue(new Uint8Array(TOKEN_ICON_LIMITS.bytes)); controller.enqueue(new Uint8Array(1))
  }, cancel: streamedCancel }), { headers: { 'Content-Type': 'image/png' } }))
  await expect(acquireTokenIcon(uri, hash(png))).rejects.toThrow('512 KiB')
  expect(streamedCancel).toHaveBeenCalledTimes(1)
  expect(createURL).not.toHaveBeenCalled()
})
it('uses fixed buffering for many one-byte and empty chunks without retaining chunk copies', async () => {
  const data = paddedPNG(32 * 1024)
                                                                             
                                                                           
  const chunk = new Uint8Array(1)
  const empty = new Uint8Array()
  const chunkSlice = vi.spyOn(chunk, 'slice')
  const emptySlice = vi.spyOn(empty, 'slice')
  let offset = 0, emptyTurn = false
  const reads = vi.fn(async () => {
    if (offset === data.length) return { done: true, value: undefined }
    emptyTurn = !emptyTurn
    if (emptyTurn) return { done: false, value: empty }
    chunk[0] = data[offset++]
    return { done: false, value: chunk }
  })
  const cancel = vi.fn(async () => {})
  vi.mocked(fetch).mockResolvedValueOnce({ ok: true, redirected: false, headers: new Headers({ 'Content-Type': 'image/png' }),
    body: { getReader: () => ({ read: reads, cancel }) } } as unknown as Response)
  const lease = await acquireTokenIcon(uri, hash(data))
  expect(reads).toHaveBeenCalledTimes(data.length * 2 + 1)
  expect(chunkSlice).not.toHaveBeenCalled()
  expect(emptySlice).not.toHaveBeenCalled()
  expect((createURL.mock.calls[0][0] as Blob).size).toBe(data.length)
  lease.release()
})
it('cancels a stream of tiny and empty chunks before allocating a final blob', async () => {
  const controller = new AbortController()
  let count = 0
  const cancel = vi.fn(async () => {})
  const read = vi.fn(async () => {
    if (++count === 100) controller.abort()
    return { done: false, value: new Uint8Array(count % 2) }
  })
  vi.mocked(fetch).mockResolvedValueOnce({ ok: true, redirected: false, headers: new Headers({ 'Content-Type': 'image/png' }),
    body: { getReader: () => ({ read, cancel }) } } as unknown as Response)
  await expect(acquireTokenIcon(uri, hash(png), { signal: controller.signal })).rejects.toThrow('aborted')
  await flush()
  expect(read).toHaveBeenCalledTimes(100)
  expect(cancel).toHaveBeenCalled()
  expect(createURL).not.toHaveBeenCalled()
})
it('checks complete PNG structure, including later animation or duplicate dimensions', () => {
  expect(() => validateTokenIconBytes(png, 'image/png')).not.toThrow()
  const oversized = png.slice(); new DataView(oversized.buffer).setUint32(16, 1025)
  expect(() => validateTokenIconBytes(oversized, 'image/png')).toThrow('dimensions')
  const duplicate = join(png.subarray(0, 33), png.subarray(8, 33), png.subarray(33))
  expect(() => validateTokenIconBytes(duplicate, 'image/png')).toThrow('duplicate')
  const animated = join(png.subarray(0, png.length - 12), pngChunk('acTL', new Uint8Array(8)), png.subarray(png.length - 12))
  expect(() => validateTokenIconBytes(animated, 'image/png')).toThrow('Animated')
  expect(() => validateTokenIconBytes(png.subarray(0, 40), 'image/png')).toThrow()
})
it('checks JPEG frames and rejects a second frame or dimensions larger than the first', () => {
  expect(() => validateTokenIconBytes(jpeg(), 'image/jpeg')).not.toThrow()
  expect(() => validateTokenIconBytes(jpeg(1025), 'image/jpeg')).toThrow('dimensions')
  expect(() => validateTokenIconBytes(join(jpeg().subarray(0, 15), jpeg(1025).subarray(2)), 'image/jpeg')).toThrow('duplicate')
  expect(() => validateTokenIconBytes(jpeg().subarray(0, 15), 'image/jpeg')).toThrow()
})
it('checks WebP canvas and payload dimensions and rejects animation and duplicate payloads', () => {
  expect(() => validateTokenIconBytes(webp(), 'image/webp')).not.toThrow()
  expect(() => validateTokenIconBytes(webp(1, 1, 1), 'image/webp')).not.toThrow()
  expect(() => validateTokenIconBytes(webp(1025), 'image/webp')).toThrow('dimensions')
  expect(() => validateTokenIconBytes(webp(2, 1, 1), 'image/webp')).toThrow('dimensions')
  expect(() => validateTokenIconBytes(webp(1, 1, 1, true), 'image/webp')).toThrow('animated')
  const duplicate = join(webp(), webp().subarray(12)); new DataView(duplicate.buffer).setUint32(4, duplicate.length - 8, true)
  expect(() => validateTokenIconBytes(duplicate, 'image/webp')).toThrow('Duplicate')
  for (const type of ['ANIM', 'ANMF']) {
    const animation = join(webp(), new TextEncoder().encode(type), new Uint8Array(4))
    new DataView(animation.buffer).setUint32(4, animation.length - 8, true)
    expect(() => validateTokenIconBytes(animation, 'image/webp')).toThrow('Animated')
  }
})

it('deduplicates consumers and cancels the network only when the last consumer leaves', async () => {
  let finish!: (value: Response) => void
  let signal!: AbortSignal
  vi.mocked(fetch).mockImplementation((_uri, init) => { signal = init!.signal as AbortSignal; return new Promise(resolve => { finish = resolve }) })
  const firstAbort = new AbortController(), secondAbort = new AbortController()
  const first = acquireTokenIcon(uri, hash(png), { signal: firstAbort.signal })
  const firstRejected = expect(first).rejects.toThrow('aborted')
  const second = acquireTokenIcon(uri, hash(png), { signal: secondAbort.signal })
  expect(fetch).toHaveBeenCalledTimes(1)
  firstAbort.abort(); await firstRejected
  expect(signal.aborted).toBe(false)
  finish(response())
  const lease = await second
  secondAbort.abort()
  expect(revokeURL).not.toHaveBeenCalled()
  lease.release()
})
it('limits network concurrency to four and total pending entries to 32 with queued cancellation', async () => {
  const controllers: AbortController[] = [], pending: Promise<unknown>[] = []
  vi.mocked(fetch).mockImplementation(() => new Promise(() => {}))
  for (let i = 0; i < TOKEN_ICON_LIMITS.entries; i++) {
    const controller = new AbortController(); controllers.push(controller)
    pending.push(acquireTokenIcon(`${uri}?${i}`, hash(png), { signal: controller.signal }).catch(error => error))
  }
  expect(fetch).toHaveBeenCalledTimes(4)
  await expect(acquireTokenIcon(`${uri}?overflow`, hash(png))).rejects.toThrow('queue')
  controllers[31].abort(); await flush()
  expect(fetch).toHaveBeenCalledTimes(4)
  controllers[0].abort(); await flush()
  expect(fetch).toHaveBeenCalledTimes(5)
  controllers.forEach(controller => controller.abort())
  await Promise.all(pending)
  expect(createURL).not.toHaveBeenCalled()
})
it('times out a stalled request and rejects without creating a URL', async () => {
  vi.useFakeTimers()
  vi.mocked(fetch).mockImplementation(() => new Promise(() => {}))
  const pending = acquireTokenIcon(uri, hash(png))
  const rejected = expect(pending).rejects.toThrow('aborted')
  await vi.advanceTimersByTimeAsync(TOKEN_ICON_LIMITS.timeoutMs)
  await rejected
  expect(createURL).not.toHaveBeenCalled()
})
it('cancels an in-progress body when its last visible consumer leaves', async () => {
  const cancel = vi.fn()
  vi.mocked(fetch).mockResolvedValueOnce(new Response(new ReadableStream({ start(controller) { controller.enqueue(png.subarray(0, 20)) }, cancel }), { headers: { 'Content-Type': 'image/png' } }))
  const controller = new AbortController()
  const pending = acquireTokenIcon(uri, hash(png), { signal: controller.signal })
  const rejected = expect(pending).rejects.toThrow('aborted')
  await flush()
  controller.abort()
  await rejected
  expect(cancel).toHaveBeenCalledTimes(1)
  expect(createURL).not.toHaveBeenCalled()
})
it('bounds duplicate consumers as well as unique pending entries', async () => {
  const leases = []
  for (let i = 0; i < TOKEN_ICON_LIMITS.consumers; i++) leases.push(await acquireTokenIcon(uri, hash(png)))
  await expect(acquireTokenIcon(uri, hash(png))).rejects.toThrow('consumer limit')
  expect(fetch).toHaveBeenCalledTimes(1)
  leases.forEach(lease => lease.release())
  const next = await acquireTokenIcon(uri, hash(png)); next.release()
})
it('evicts idle LRU URLs at 32 entries while retaining active leases', async () => {
  const held = await acquireTokenIcon(`${uri}?held`, hash(png))
  const oldest = await acquireTokenIcon(`${uri}?old`, hash(png)); oldest.release()
  for (let i = 0; i < 31; i++) { const lease = await acquireTokenIcon(`${uri}?lru${i}`, hash(png)); lease.release() }
  expect(createURL).toHaveBeenCalledTimes(33)
  expect(revokeURL).toHaveBeenCalledExactlyOnceWith(oldest.url)
  expect(revokeURL).not.toHaveBeenCalledWith(held.url)
  held.release()
})
it('caps encoded blob storage at 8 MiB, refusing more while every cached URL is in use', async () => {
  const large = paddedPNG(TOKEN_ICON_LIMITS.bytes)
  vi.mocked(fetch).mockImplementation(async () => response(large))
  const leases = []
  for (let i = 0; i < 16; i++) leases.push(await acquireTokenIcon(`${uri}?big${i}`, hash(large)))
  await expect(acquireTokenIcon(`${uri}?full`, hash(large))).rejects.toThrow('cache is full')
  expect(createURL).toHaveBeenCalledTimes(16)
  expect(revokeURL).not.toHaveBeenCalled()
  leases[0].release()
  const replacement = await acquireTokenIcon(`${uri}?replacement`, hash(large))
  expect(revokeURL).toHaveBeenCalledExactlyOnceWith(leases[0].url)
  replacement.release(); leases.forEach(lease => lease.release())
})

it('prepares the exact URI and SHA-256 from one safe download without creating or caching a blob', async () => {
  const exactURI = `${uri}?escaped=%2f&version=1`
  expect(await prepareTokenIcon(exactURI)).toEqual({ uri: exactURI, sha256: hash(png) })
  expect(fetch).toHaveBeenCalledExactlyOnceWith(exactURI, expect.objectContaining({ credentials: 'omit', referrerPolicy: 'no-referrer', redirect: 'error', signal: expect.any(AbortSignal) }))
  expect(createURL).not.toHaveBeenCalled()
  const changed = paddedPNG(128)
  vi.mocked(fetch).mockResolvedValueOnce(response(changed))
  expect(await prepareTokenIcon(exactURI)).toEqual({ uri: exactURI, sha256: hash(changed) })
  expect(fetch).toHaveBeenCalledTimes(2)
  expect(createURL).not.toHaveBeenCalled()
  expect(revokeURL).not.toHaveBeenCalled()
})

it.each(['javascript:alert(1)', 'data:image/png;base64,a', 'http://example.invalid/a', 'https://user@example.invalid/a', 'https://example.invalid/a#b', 'https://example.invalid/a b'])(
  'rejects an unsafe preparation URI before any download: %s', async value => {
    await expect(prepareTokenIcon(value)).rejects.toThrow()
    expect(fetch).not.toHaveBeenCalled()
  },
)

it.each([
  ['SVG MIME', () => response(png, 'image/svg+xml'), 'MIME'],
  ['HTML disguised as PNG', () => response(new TextEncoder().encode('<html><script>alert(1)</script></html>')), 'PNG'],
  ['oversized content length', () => response(png, 'image/png', { 'Content-Length': String(TOKEN_ICON_LIMITS.bytes + 1) }), 'length'],
  ['oversized dimensions', () => { const data = png.slice(); new DataView(data.buffer).setUint32(16, 1025); return response(data) }, 'dimensions'],
  ['animated PNG', () => response(join(png.subarray(0, png.length - 12), pngChunk('acTL', new Uint8Array(8)), png.subarray(png.length - 12))), 'Animated'],
  ['redirect', () => { const result = response(); Object.defineProperty(result, 'redirected', { value: true }); return result }, 'redirected'],
  ['HTTP error', () => new Response(null, { status: 404 }), 'unavailable'],
] as const)('preparation applies the display policy to %s', async (_label, reply, error) => {
  vi.mocked(fetch).mockResolvedValueOnce(reply())
  await expect(prepareTokenIcon(uri)).rejects.toThrow(error)
  expect(fetch).toHaveBeenCalledTimes(1)
  expect(createURL).not.toHaveBeenCalled()
})

it('preparation enforces the byte cap on a chunked response and cancels its reader', async () => {
  const cancel = vi.fn()
  vi.mocked(fetch).mockResolvedValueOnce(new Response(new ReadableStream({ start(controller) {
    controller.enqueue(new Uint8Array(TOKEN_ICON_LIMITS.bytes)); controller.enqueue(new Uint8Array(1))
  }, cancel }), { headers: { 'Content-Type': 'image/png' } }))
  await expect(prepareTokenIcon(uri)).rejects.toThrow('512 KiB')
  expect(cancel).toHaveBeenCalledTimes(1)
  expect(createURL).not.toHaveBeenCalled()
})

it('allows a new preparation after a failed network/CORS request', async () => {
  vi.mocked(fetch).mockRejectedValueOnce(new TypeError('Failed to fetch'))
  await expect(prepareTokenIcon(uri)).rejects.toThrow('Failed to fetch')
  expect(await prepareTokenIcon(uri)).toEqual({ uri, sha256: hash(png) })
  expect(fetch).toHaveBeenCalledTimes(2)
})

it('bounds mixed display/preparation downloads to four and rejects extra preparations', async () => {
  const waiting: { uri: RequestInfo | URL; finish: (response: Response) => void; signal: AbortSignal }[] = []
  let active = 0, peak = 0
  vi.mocked(fetch).mockImplementation((requestURI, init) => new Promise(resolve => {
    active++; peak = Math.max(peak, active)
    let finished = false
    const signal = init!.signal as AbortSignal
    const stop = () => { if (!finished) { active--; finished = true } }
    signal.addEventListener('abort', stop, { once: true })
    waiting.push({ uri: requestURI, signal, finish: value => { stop(); resolve(value) } })
  }))
  const displays = Array.from({ length: 4 }, (_, i) => acquireTokenIcon(`${uri}?display=${i}`, hash(png)))
  const prepared = prepareTokenIcon(`${uri}?prepare`)
  await expect(prepareTokenIcon(`${uri}?extra`)).rejects.toThrow('in progress')
  const queuedDisplay = acquireTokenIcon(`${uri}?last`, hash(png))
  expect(waiting).toHaveLength(4)
  waiting[0].finish(response())
  const first = await displays[0]
  expect(waiting).toHaveLength(5)
  expect(waiting[4].uri).toBe(`${uri}?prepare`)
  waiting[4].finish(response())
  expect(await prepared).toEqual({ uri: `${uri}?prepare`, sha256: hash(png) })
  expect(waiting).toHaveLength(6)
  for (const i of [1, 2, 3, 5]) waiting[i].finish(response())
  const leases = await Promise.all([...displays.slice(1), queuedDisplay])
  expect(peak).toBe(4)
  expect(createURL).toHaveBeenCalledTimes(5)                                            
  first.release(); leases.forEach(lease => lease.release())
})

it('cancels queued preparation without downloading it or blocking future work', async () => {
  vi.mocked(fetch).mockImplementation(() => new Promise(() => {}))
  const displays = Array.from({ length: 4 }, (_, i) => acquireTokenIcon(`${uri}?display=${i}`, hash(png)).catch(error => error))
  const controller = new AbortController()
  const prepared = prepareTokenIcon(uri, { signal: controller.signal })
  const rejected = expect(prepared).rejects.toThrow('aborted')
  expect(fetch).toHaveBeenCalledTimes(4)
  controller.abort(); await rejected
  expect(fetch).toHaveBeenCalledTimes(4)
  disposeTokenIcons(); await Promise.all(displays); await flush()
  vi.mocked(fetch).mockResolvedValueOnce(response())
  expect(await prepareTokenIcon(uri)).toEqual({ uri, sha256: hash(png) })
})

it('rejects an already aborted preparation without fetching', async () => {
  const controller = new AbortController(); controller.abort()
  await expect(prepareTokenIcon(uri, { signal: controller.signal })).rejects.toThrow('aborted')
  expect(fetch).not.toHaveBeenCalled()
})

it('cancels a running preparation, closes a late response body and ignores its result', async () => {
  let finish!: (value: Response) => void
  let fetchSignal!: AbortSignal
  vi.mocked(fetch).mockImplementationOnce((_uri, init) => { fetchSignal = init!.signal as AbortSignal; return new Promise(resolve => { finish = resolve }) })
  const controller = new AbortController()
  const prepared = prepareTokenIcon(uri, { signal: controller.signal })
  const rejected = expect(prepared).rejects.toThrow('aborted')
  controller.abort(); await rejected; await flush()
  expect(fetchSignal.aborted).toBe(true)
  expect(await prepareTokenIcon(`${uri}?retry`)).toEqual({ uri: `${uri}?retry`, sha256: hash(png) })
  const cancel = vi.fn()
  finish(new Response(new ReadableStream({ start(stream) { stream.enqueue(png) }, cancel }), { headers: { 'Content-Type': 'image/png' } }))
  await flush()
  expect(cancel).toHaveBeenCalledTimes(1)
  expect(createURL).not.toHaveBeenCalled()
})

it('times out preparation and releases the busy marker for retry', async () => {
  vi.useFakeTimers()
  vi.mocked(fetch).mockImplementationOnce(() => new Promise(() => {}))
  const prepared = prepareTokenIcon(uri)
  const rejected = expect(prepared).rejects.toMatchObject({ name: 'TimeoutError', message: 'Icon request timed out' })
  await vi.advanceTimersByTimeAsync(TOKEN_ICON_LIMITS.timeoutMs)
  await rejected
  expect(await prepareTokenIcon(uri)).toEqual({ uri, sha256: hash(png) })
  expect(createURL).not.toHaveBeenCalled()
})

it('includes time waiting for a shared download slot in the preparation deadline', async () => {
  vi.useFakeTimers()
  vi.mocked(fetch).mockImplementation(() => new Promise(() => {}))
  const displays = Array.from({ length: 4 }, (_, i) => acquireTokenIcon(`${uri}?display=${i}`, hash(png)).catch(error => error))
  await vi.advanceTimersByTimeAsync(4000)
  const prepared = prepareTokenIcon(uri)
  const rejected = expect(prepared).rejects.toMatchObject({ name: 'TimeoutError' })
  expect(fetch).toHaveBeenCalledTimes(4)
  await vi.advanceTimersByTimeAsync(4000)
  expect(fetch).toHaveBeenCalledTimes(5)                                                         
  const signal = vi.mocked(fetch).mock.calls[4][1]!.signal as AbortSignal
  await vi.advanceTimersByTimeAsync(3999)
  expect(signal.aborted).toBe(false)
  await vi.advanceTimersByTimeAsync(1)
  await rejected
  expect(signal.aborted).toBe(true)                                                         
  await Promise.all(displays)
})

it('disposes an active preparation and permits later acquisitions', async () => {
  vi.mocked(fetch).mockImplementationOnce(() => new Promise(() => {}))
  const prepared = prepareTokenIcon(uri)
  const rejected = expect(prepared).rejects.toThrow('aborted')
  disposeTokenIcons(); await rejected; await flush()
  expect(await prepareTokenIcon(uri)).toEqual({ uri, sha256: hash(png) })
  expect(createURL).not.toHaveBeenCalled()
})

it('disposes a mixed queue without starting the queued preparation', async () => {
  vi.mocked(fetch).mockImplementation(() => new Promise(() => {}))
  const displays = Array.from({ length: 5 }, (_, i) => acquireTokenIcon(`${uri}?display=${i}`, hash(png)).catch(error => error))
  const prepared = prepareTokenIcon(uri)
  const rejected = expect(prepared).rejects.toThrow('aborted')
  expect(fetch).toHaveBeenCalledTimes(4)
  disposeTokenIcons(); await rejected; await Promise.all(displays); await flush()
  expect(fetch).toHaveBeenCalledTimes(4)
  vi.mocked(fetch).mockResolvedValueOnce(response())
  expect(await prepareTokenIcon(uri)).toEqual({ uri, sha256: hash(png) })
})

it('prepares and acquires verified icons when crypto.subtle is unavailable (non-HTTPS LAN HTTP)', async () => {
  vi.stubGlobal('crypto', {})
  expect(await prepareTokenIcon(uri)).toEqual({ uri, sha256: hash(png) })
  const lease = await acquireTokenIcon(uri, hash(png))
  expect(lease.url).toMatch(/^blob:/)
  lease.release()
  await expect(acquireTokenIcon(`${uri}?bad`, '0x' + '0'.repeat(64))).rejects.toThrow('mismatch')
})
