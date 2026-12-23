// @vitest-environment happy-dom
import { afterEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick, type App } from 'vue'
import { createI18n } from 'vue-i18n'
import BuybackOraclePanel from './components/BuybackOraclePanel.vue'
import {
  computePopoverPosition,
  decodeBase64Bytes,
  formatHexPreview,
  inspectWasmBytecode,
  safeOracleHttpsUrl,
  splitParseSpec,
} from './oracleInspect'

function buildSection(id: number, body: number[]): number[] {
  return [id, body.length, ...body]
}

function encodeString(s: string): number[] {
  const bytes = Array.from(new TextEncoder().encode(s))
  return [bytes.length, ...bytes]
}

                                                                                                              
function buildMinimalValidWasm(): Uint8Array {
  const typeSec = buildSection(1, [1, 0x60, 0, 0])                    
  const importSec = buildSection(2, [0])             
  const funcSec = buildSection(3, [1, 0])                    
  const memSec = buildSection(5, [1, 0x00, 1])                       
  const exportSec = buildSection(7, [
    2,
    ...encodeString('memory'), 0x02, 0,
    ...encodeString('parse'), 0x00, 0,
  ])
  const codeSec = buildSection(10, [1, 2, 0, 0x0b])                      
  return new Uint8Array([
    0x00, 0x61, 0x73, 0x6d,         
    0x01, 0x00, 0x00, 0x00,             
    ...typeSec,
    ...importSec,
    ...funcSec,
    ...memSec,
    ...exportSec,
    ...codeSec,
  ])
}

describe('oracleInspect utilities', () => {
  it('validates https URLs strictly and rejects unsafe schemes or control chars', () => {
    expect(safeOracleHttpsUrl('https://api.binance.com/api/v3/ticker/price?symbol=BTCUSDT')).toBe(
      'https://api.binance.com/api/v3/ticker/price?symbol=BTCUSDT',
    )
    expect(safeOracleHttpsUrl('  https://okx.com/api/v5/market/ticker  ')).toBe('https://okx.com/api/v5/market/ticker')
    expect(safeOracleHttpsUrl('http://api.binance.com/ticker')).toBeNull()
    expect(safeOracleHttpsUrl('javascript:alert(1)')).toBeNull()
    expect(safeOracleHttpsUrl('data:text/html,<script>alert(1)</script>')).toBeNull()
    expect(safeOracleHttpsUrl('https://api.example.com/a\nb')).toBeNull()
    expect(safeOracleHttpsUrl('https://api.example.com/a\x00b')).toBeNull()
    expect(safeOracleHttpsUrl('not a url')).toBeNull()
    expect(safeOracleHttpsUrl('')).toBeNull()
  })

  it('splits parse_spec entries cleanly including values containing "="', () => {
    expect(splitParseSpec('price=data.0.last;ts=data.0.ts;ts_scale=ms')).toEqual([
      { key: 'price', value: 'data.0.last' },
      { key: 'ts', value: 'data.0.ts' },
      { key: 'ts_scale', value: 'ms' },
    ])
    expect(splitParseSpec('filter=a==1; ; expr=x=y+1;')).toEqual([
      { key: 'filter', value: 'a==1' },
      { key: 'expr', value: 'x=y+1' },
    ])
    expect(splitParseSpec('')).toEqual([])
    expect(splitParseSpec(undefined)).toEqual([])
  })

  it('inspects valid WASM 1.0 bytecode and degrades safely on malformed or truncated inputs', () => {
    const wasm = buildMinimalValidWasm()
    const b64 = btoa(String.fromCharCode(...wasm))
    const decoded = decodeBase64Bytes(b64)
    expect(decoded).toEqual(wasm)

    const info = inspectWasmBytecode(decoded)
    expect(info.valid).toBe(true)
    expect(info.version).toBe(1)
    expect(info.byteLength).toBe(wasm.length)
    expect(info.importCount).toBe(0)
    expect(info.exports).toEqual(['memory', 'parse'])
    expect(info.sections.map(s => s.name)).toEqual(['type', 'import', 'function', 'memory', 'export', 'code'])

                   
    const badMagic = inspectWasmBytecode(new Uint8Array([0xde, 0xad, 0xbe, 0xef, 1, 0, 0, 0]))
    expect(badMagic.valid).toBe(false)
    expect(badMagic.sections).toEqual([])

                   
    const badVer = inspectWasmBytecode(new Uint8Array([0x00, 0x61, 0x73, 0x6d, 2, 0, 0, 0]))
    expect(badVer.valid).toBe(false)
    expect(badVer.version).toBe(2)

                                                                             
    const truncated = new Uint8Array([0x00, 0x61, 0x73, 0x6d, 1, 0, 0, 0, 1, 4, 1, 0x60, 0, 0, 7, 50, 1, 2])
    const truncInfo = inspectWasmBytecode(truncated)
    expect(truncInfo.valid).toBe(true)
    expect(truncInfo.sections).toEqual([{ id: 1, name: 'type', size: 4 }])
    expect(truncInfo.exports).toEqual([])

                                 
    expect(decodeBase64Bytes('!!!not-base64!!!').length).toBe(0)
  })

  it('formats hex/ASCII preview with and without truncation', () => {
    const sample = new Uint8Array([0x00, 0x61, 0x73, 0x6d, 0x01, 0x00, 0x00, 0x00])
    const full = formatHexPreview(sample, 512)
    expect(full.truncated).toBe(false)
    expect(full.text).toBe(`0000: ${'00 61 73 6d 01 00 00 00'.padEnd(47, ' ')}  |.asm....|`)

    const big = new Uint8Array(600)
    big.set(sample, 0)
    const preview = formatHexPreview(big, 32)
    expect(preview.truncated).toBe(true)
    expect(preview.text.split('\n')).toHaveLength(2)
    expect(preview.text.split('\n')[1]?.startsWith('0010: ')).toBe(true)
  })

  it('computes popover position with default below, flip above near bottom, and viewport clamping', () => {
                            
    expect(computePopoverPosition({ left: 100, top: 80, bottom: 104, width: 120 }, 400, 300, 1280, 800)).toEqual({
      left: 100,
      top: 110,
      flipped: false,
    })
                                                           
    expect(computePopoverPosition({ left: 100, top: 650, bottom: 674, width: 120 }, 400, 300, 1280, 800)).toEqual({
      left: 100,
      top: 344,
      flipped: true,
    })
                                                            
    expect(computePopoverPosition({ left: 1100, top: 80, bottom: 104, width: 120 }, 400, 300, 1280, 800)).toEqual({
      left: 872,
      top: 110,
      flipped: false,
    })
                                       
    expect(computePopoverPosition({ left: 50, top: 40, bottom: 60, width: 100 }, 500, 480, 360, 400, 8)).toEqual({
      left: 8,
      top: 8,
      flipped: false,
    })
  })
})

describe('BuybackOraclePanel feed inspect popover', () => {
  let app: App<Element> | undefined
  let root: HTMLDivElement | undefined

  async function flush() {
    for (let i = 0; i < 6; i++) {
      await Promise.resolve()
      await nextTick()
    }
  }

  afterEach(() => {
    app?.unmount()
    app = undefined
    root?.remove()
    root = undefined
    vi.useRealTimers()
    vi.unstubAllGlobals()
  })

  it('opens on hover/click, enforces https link sanitization, lazy-loads & caches WASM, and closes on Esc', async () => {
    vi.useFakeTimers()
    const wasm = buildMinimalValidWasm()
    const wasmBase64 = btoa(String.fromCharCode(...wasm))
    let moduleFetches = 0

    vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input)
      if (url.includes('/api/oracle/feeds')) {
        return Response.json({
          feeds: [{
            feed_id: 'CRYPTO_BTC_USDT',
            version: 1,
            asset_class: 'ORACLE_ASSET_CRYPTO',
            base_symbol: 'BTC',
            quote_symbol: 'USDT',
            source_count: 1,
            min_sources: 3,
            enabled: true,
            updated_height: 100,
            price_wad: '95000000000000000000000',
            valid: true,
            sources: [{
              source_id: 'binance_btc',
              version: 2,
              canonical_upstream_id: 'binance',
              is_aggregator: false,
              underlying_upstreams: [],
              module_id: 'json_path_v1',
              allowed_hosts: ['api.binance.com'],
              endpoints: [
                { region_tag: 'global', url_template: 'https://api.binance.com/api/v3/ticker/price?symbol=BTCUSDT' },
                { region_tag: 'bad', url_template: 'javascript:alert(1)' },
              ],
              parse_spec: 'price=price;ts_scale=ms',
              allow_relay: true,
              enabled: true,
              updated_height: 100,
            }],
          }],
          modules: {
            json_path_v1: {
              module_id: 'json_path_v1',
              version: 1,
              abi_version: 1,
              sha256: 'a'.repeat(64),
              size_bytes: wasm.length,
              enabled: true,
              updated_height: 100,
            },
          },
        })
      }
      if (url.includes('/api/oracle/module')) {
        moduleFetches++
        return Response.json({
          module: {
            module_id: 'json_path_v1',
            version: 1,
            abi_version: 1,
            sha256: 'a'.repeat(64),
            size_bytes: wasm.length,
            enabled: true,
            updated_height: 100,
            wasm_base64: wasmBase64,
          },
        })
      }
      return Response.json({})
    }))

    root = document.createElement('div')
    document.body.appendChild(root)
    app = createApp({
      render: () => h(BuybackOraclePanel, { node: 'node-1:6000', initialSection: 'oracle' }),
    })
    app.use(createI18n({ legacy: false, locale: 'en' }))
    app.mount(root)
    await flush()

                                                                    
    expect(moduleFetches).toBe(0)
    expect(document.body.querySelector('[data-testid="oracle-feed-popover"]')).toBeNull()

    const feedBtn = root.querySelector<HTMLButtonElement>('.feed-inspect-btn')!
    feedBtn.dispatchEvent(new MouseEvent('mouseenter'))
    await flush()

    const pop = document.body.querySelector('[data-testid="oracle-feed-popover"]')!
    expect(pop).not.toBeNull()
    expect(moduleFetches).toBe(1)
    expect(pop.textContent).toContain('binance_btc')
    expect(pop.textContent).toContain('0 imports')
    expect(pop.textContent).toContain('parse')
    expect(pop.textContent).toContain('00 61 73 6d')

                                                                      
    const links = Array.from(pop.querySelectorAll('a'))
    expect(links).toHaveLength(1)
    expect(links[0]?.getAttribute('href')).toBe('https://api.binance.com/api/v3/ticker/price?symbol=BTCUSDT')
    expect(pop.querySelector('.pop-url-code')?.textContent).toBe('javascript:alert(1)')

                                            
    feedBtn.dispatchEvent(new MouseEvent('mouseleave'))
    await vi.advanceTimersByTimeAsync(200)
    await flush()
    expect(document.body.querySelector('[data-testid="oracle-feed-popover"]')).toBeNull()

                                                                                                      
    feedBtn.click()
    await flush()
    expect(moduleFetches).toBe(1)
    expect(document.body.querySelector('[data-testid="oracle-feed-popover"]')?.textContent).toContain('Pinned')
    feedBtn.dispatchEvent(new MouseEvent('mouseleave'))
    await vi.advanceTimersByTimeAsync(300)
    await flush()
    expect(document.body.querySelector('[data-testid="oracle-feed-popover"]')).not.toBeNull()

    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }))
    await flush()
    expect(document.body.querySelector('[data-testid="oracle-feed-popover"]')).toBeNull()
  })
})
