// @vitest-environment happy-dom

import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { createHash, webcrypto } from 'node:crypto'
import { createApp, h, nextTick, reactive, type App } from 'vue'
import { createI18n } from 'vue-i18n'
import TokenPanel from './components/TokenPanel.vue'
import en from './locales/en'
import { disposeTokenIcons } from './safeTokenIcon'

const mocks = vi.hoisted(() => ({
  fetchToken: vi.fn(),
  saveAssetMetadata: vi.fn(),
  sendWalletTransaction: vi.fn(),
  prepareTokenIcon: vi.fn(),
  wallet: { connected: true, address: '' },
  local20Wallet: { walletId: 'metamask', chainId: '0xc3c8' },
}))

vi.mock('./api', () => ({ fetchToken: mocks.fetchToken }))
vi.mock('./assetMetadata', async importOriginal => ({
  ...await importOriginal<typeof import('./assetMetadata')>(),
  saveAssetMetadata: mocks.saveAssetMetadata,
}))
vi.mock('./local20Wallet', async importOriginal => {
  mocks.local20Wallet = (await import('vue')).reactive(mocks.local20Wallet)
  return { ...await importOriginal<typeof import('./local20Wallet')>(), local20Wallet: mocks.local20Wallet }
})
vi.mock('./safeTokenIcon', async importOriginal => ({
  ...await importOriginal<typeof import('./safeTokenIcon')>(),
  prepareTokenIcon: mocks.prepareTokenIcon,
}))
vi.mock('./walletStore', async () => {
  mocks.wallet = (await import('vue')).reactive(mocks.wallet)
  return { wallet: mocks.wallet, sendWalletTransaction: mocks.sendWalletTransaction }
})

const firstOwner = '0x1111111111111111111111111111111111111111'
const secondOwner = '0x2222222222222222222222222222222222222222'
const iconHash = '0x' + 'ab'.repeat(32)
const context = reactive({ node: '127.0.0.1:16000' })
let app: App<Element> | undefined
let root: HTMLDivElement | undefined

beforeEach(() => {
  context.node = '127.0.0.1:16000'
  mocks.wallet.connected = true
  mocks.wallet.address = firstOwner
  mocks.local20Wallet.walletId = 'metamask'
  mocks.local20Wallet.chainId = '0xc3c8'
  mocks.fetchToken.mockReset()
  mocks.saveAssetMetadata.mockReset()
  mocks.sendWalletTransaction.mockReset().mockImplementation(async (_node, _description, options) => {
    options?.onSubmitting?.()
    return { txId: 'token-tx' }
  })
  mocks.prepareTokenIcon.mockReset().mockImplementation(async (uri: string) => ({ uri, sha256: iconHash }))
})

afterEach(() => {
  app?.unmount()
  app = undefined
  root?.remove()
  disposeTokenIcons()
  vi.unstubAllGlobals()
})

function mount() {
  root = document.createElement('div')
  document.body.appendChild(root)
  app = createApp({ render: () => h(TokenPanel, { node: context.node }) })
  app.use(createI18n({ legacy: false, locale: 'en', messages: { en } }))
  app.mount(root)
  return root
}

function fill(input: HTMLInputElement, value: string) {
  input.value = value
  input.dispatchEvent(new Event('input'))
}

async function flush() {
  for (let i = 0; i < 4; i++) {
    await Promise.resolve()
    await nextTick()
  }
}

it('issues through the selected Local20 node and preserves the signed request metadata', async () => {
  const legacy = vi.fn()
  vi.stubGlobal('frostbit', { sendTransaction: legacy })
  const element = mount()
  const [name, symbol, , supply, description, url] = Array.from(element.querySelectorAll<HTMLInputElement>('.form-card input.field-input'))
  fill(name, 'Example Token')
  fill(symbol, 'EX')
  fill(supply, '1.5')
  fill(description, '  Example description  ')
  fill(url, 'https://images.example/icon.png')
  element.querySelector<HTMLButtonElement>('.form-card .submit-btn')!.click()
  await flush()

  expect(mocks.sendWalletTransaction).toHaveBeenCalledExactlyOnceWith(context.node, {
    type: 'issue_token',
    metadataVersion: 1, name: 'Example Token', symbol: 'EX', decimals: 8, description: '  Example description  ', iconURI: 'https://images.example/icon.png', iconSHA256: iconHash,
    totalSupply: '150000000',
    canMint: false,
    canFreeze: false,
    canBurn: false,
  }, { signal: expect.any(AbortSignal), onSubmitting: expect.any(Function) })
  expect(mocks.prepareTokenIcon).toHaveBeenCalledExactlyOnceWith('https://images.example/icon.png', { signal: expect.any(AbortSignal) })
  expect(mocks.saveAssetMetadata).not.toHaveBeenCalled()
  expect(element.textContent).toContain('AssetID = transaction ID:')
  expect(legacy).not.toHaveBeenCalled()
})

it('abandons mint preparation if the account changes during the token lookup', async () => {
  let completeLookup: ((response: unknown) => void) | undefined
  mocks.fetchToken.mockImplementation(() => new Promise(resolve => { completeLookup = resolve }))
  const element = mount()
  element.querySelectorAll<HTMLButtonElement>('.mode-tabs button')[1].click()
  await nextTick()
  const [, token, amount] = Array.from(element.querySelectorAll<HTMLInputElement>('.form-card input.field-input'))
  fill(token, 'asset-1')
  fill(amount, '2')
  element.querySelector<HTMLButtonElement>('.form-card .submit-btn.violet')!.click()
  expect(mocks.fetchToken).toHaveBeenCalledExactlyOnceWith(context.node, 'asset-1')

  mocks.wallet.address = secondOwner
  completeLookup!({ token: { address: 'asset-1', decimals: 8 } })
  await flush()
  expect(mocks.sendWalletTransaction).not.toHaveBeenCalled()
})

it('submits explicit zero decimals and queries the issued ID without minting or rendering metadata HTML', async () => {
  const element = mount()
  const [name, symbol, decimals, supply, description, url] = Array.from(element.querySelectorAll<HTMLInputElement>('.form-card input.field-input'))
  fill(name, '<img src=x onerror=alert(1)>')
  fill(symbol, 'FB')
  fill(decimals, '0')
  fill(supply, '123')
  fill(description, '<script>alert(1)</script>')
  fill(url, 'https://images.example/icon.png')
  element.querySelector<HTMLButtonElement>('.form-card .submit-btn')!.click()
  await flush()
  expect(mocks.sendWalletTransaction).toHaveBeenCalledWith(context.node, expect.objectContaining({ decimals: 0, totalSupply: '123' }), { signal: expect.any(AbortSignal), onSubmitting: expect.any(Function) })
  mocks.fetchToken.mockResolvedValue({ token: { address: 'token-tx', name: '<img src=x onerror=alert(1)>', metadata: { version: 1, name: '<img src=x onerror=alert(1)>', symbol: 'FB', decimals: 0, description: '<script>alert(1)</script>' } } })
  const query = Array.from(element.querySelectorAll<HTMLButtonElement>('.tx-result button')).find(button => button.textContent === 'Query / manage')!
  query.click()
  await flush()
  expect(mocks.fetchToken).toHaveBeenCalledExactlyOnceWith(context.node, 'token-tx', { signal: expect.any(AbortSignal) })
  expect(mocks.sendWalletTransaction).toHaveBeenCalledTimes(1)
  expect(element.textContent).toContain('<script>alert(1)</script>')
  expect(element.querySelector('script')).toBeNull()
  expect(element.querySelector('img[src="x"]')).toBeNull()
})

function createForm(icon = 'https://images.example/icon.png') {
  const element = mount()
  const [name, symbol, decimals, supply, description, url] = Array.from(element.querySelectorAll<HTMLInputElement>('.form-card input.field-input'))
  fill(name, 'Example Token')
  fill(symbol, 'EX')
  fill(supply, '1.5')
  fill(description, 'Example description')
  fill(url, icon)
  const submit = element.querySelector<HTMLButtonElement>('.form-card .submit-btn')!
  return { element, name, symbol, decimals, supply, description, url, submit }
}

function deferred<T>() {
  let resolve!: (value: T) => void
  let reject!: (error: unknown) => void
  const promise = new Promise<T>((done, fail) => { resolve = done; reject = fail })
  return { promise, resolve, reject }
}

it('prepares the URL only on submit and pairs its computed digest with the signed URI', async () => {
  const { element, submit } = createForm('  https://images.example/icon.png  ')
  expect(mocks.prepareTokenIcon).not.toHaveBeenCalled()
  expect(element.querySelector('input[type="file"]')).toBeNull()
  expect(element.textContent).not.toMatch(/SHA-256|Hash a local image/)
  submit.click()
  await flush()
  expect(mocks.prepareTokenIcon).toHaveBeenCalledExactlyOnceWith('https://images.example/icon.png', { signal: expect.any(AbortSignal) })
  expect(mocks.sendWalletTransaction).toHaveBeenCalledExactlyOnceWith(context.node, expect.objectContaining({
    type: 'issue_token', iconURI: 'https://images.example/icon.png', iconSHA256: iconHash,
  }), { signal: mocks.prepareTokenIcon.mock.calls[0][1].signal, onSubmitting: expect.any(Function) })
})

it('submits the actual SHA-256 of one securely fetched PNG through the real preparation pipeline', async () => {
  const loader = await vi.importActual<typeof import('./safeTokenIcon')>('./safeTokenIcon')
  const png = Uint8Array.from(Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+aK5kAAAAASUVORK5CYII=', 'base64'))
  const digest = '0x' + createHash('sha256').update(png).digest('hex')
  vi.stubGlobal('crypto', webcrypto)
  vi.stubGlobal('fetch', vi.fn(async () => new Response(png.slice().buffer, { headers: { 'Content-Type': 'image/png' } })))
  mocks.prepareTokenIcon.mockImplementation(loader.prepareTokenIcon)
  const { submit } = createForm()
  submit.click()
  await vi.waitFor(() => expect(mocks.sendWalletTransaction).toHaveBeenCalledTimes(1))
  expect(fetch).toHaveBeenCalledExactlyOnceWith('https://images.example/icon.png', expect.objectContaining({
    credentials: 'omit', redirect: 'error', referrerPolicy: 'no-referrer', signal: expect.any(AbortSignal),
  }))
  expect(mocks.sendWalletTransaction).toHaveBeenCalledExactlyOnceWith(context.node, expect.objectContaining({
    iconURI: 'https://images.example/icon.png', iconSHA256: digest,
  }), { signal: mocks.prepareTokenIcon.mock.calls[0][1].signal, onSubmitting: expect.any(Function) })
})

it('locks the form during validation and ignores rapid duplicate submissions', async () => {
  const pending = deferred<{ uri: string; sha256: string }>()
  mocks.prepareTokenIcon.mockReturnValue(pending.promise)
  const { element, submit } = createForm()
  submit.click()
  submit.click()
  await flush()
  expect(mocks.prepareTokenIcon).toHaveBeenCalledTimes(1)
  expect(mocks.sendWalletTransaction).not.toHaveBeenCalled()
  expect(submit.textContent).toContain('Validating icon')
  expect(Array.from(element.querySelectorAll<HTMLInputElement>('.form-card input')).every(input => input.disabled)).toBe(true)
  expect(Array.from(element.querySelectorAll<HTMLButtonElement>('.mode-tabs button')).every(button => button.disabled)).toBe(true)
  pending.resolve({ uri: 'https://images.example/icon.png', sha256: iconHash })
  await flush()
  expect(mocks.sendWalletTransaction).toHaveBeenCalledTimes(1)
  expect(submit.disabled).toBe(false)
})

it.each([
  'Invalid HTTPS icon URL', 'HTTP 404', 'Invalid MIME', 'Malformed PNG',
  'Image exceeds byte limit', 'Image dimensions exceed limit', 'Redirected response',
  'Icon request timed out', 'Failed to fetch (CORS)',
])('does not open the wallet when image preparation fails: %s', async message => {
  mocks.prepareTokenIcon.mockRejectedValue(new Error(message))
  const { element, submit } = createForm()
  submit.click()
  await flush()
  expect(mocks.sendWalletTransaction).not.toHaveBeenCalled()
  expect(element.querySelector('.tx-result.error')?.textContent).toMatch(/HTTPS image URL|Icon validation failed/)
  expect(submit.disabled).toBe(false)
})

it.each([
  ['symbol', 'NOT VALID!'], ['supply', '-1'], ['decimals', '19'],
  ['description', ''], ['description', ' \t\n '], ['url', ''], ['url', ' \t\n '],
] as const)('validates %s = %j before making an image request', async (field, value) => {
  const form = createForm()
  fill(form[field], value)
  form.submit.click()
  await flush()
  expect(mocks.prepareTokenIcon).not.toHaveBeenCalled()
  expect(mocks.sendWalletTransaction).not.toHaveBeenCalled()
  expect(form.element.querySelector('.tx-result.error')).not.toBeNull()
  if (field === 'description') expect(form.element.textContent).toContain('Enter a token description')
  if (field === 'url') expect(form.element.textContent).toContain('Enter an HTTPS image URL for the token icon')
})

it.each(['address', 'address roundtrip', 'wallet', 'disconnect', 'chain', 'node', 'url', 'unmount'])('cancels pending image preparation after %s changes and ignores its late result', async change => {
  const pending = deferred<{ uri: string; sha256: string }>()
  mocks.prepareTokenIcon.mockReturnValue(pending.promise)
  const { url, submit } = createForm()
  submit.click()
  const signal = mocks.prepareTokenIcon.mock.calls[0][1].signal as AbortSignal
  switch (change) {
    case 'address': mocks.wallet.address = secondOwner; break
    case 'address roundtrip': mocks.wallet.address = secondOwner; mocks.wallet.address = firstOwner; break
    case 'wallet': mocks.local20Wallet.walletId = 'okx'; break
    case 'disconnect': mocks.wallet.connected = false; break
    case 'chain': mocks.local20Wallet.chainId = '0x1'; break
    case 'node': context.node = '127.0.0.1:16001'; break
    case 'url': fill(url, 'https://images.example/other.png'); break
    case 'unmount': app!.unmount(); app = undefined; break
  }
  await flush()
  expect(signal.aborted).toBe(true)
  pending.resolve({ uri: 'https://images.example/icon.png', sha256: iconHash })
  await flush()
  expect(mocks.sendWalletTransaction).not.toHaveBeenCalled()
})

it('keeps a new request intact when a cancelled image finishes late', async () => {
  const old = deferred<{ uri: string; sha256: string }>()
  const current = deferred<{ uri: string; sha256: string }>()
  mocks.prepareTokenIcon.mockReturnValueOnce(old.promise).mockReturnValueOnce(current.promise)
  const { element, url, submit } = createForm()
  submit.click()
  fill(url, 'https://images.example/new.png')
  await flush()
  submit.click()
  await flush()
  old.resolve({ uri: 'https://images.example/icon.png', sha256: iconHash })
  await flush()
  expect(submit.disabled).toBe(true)
  expect(submit.textContent).toContain('Validating icon')
  expect(mocks.sendWalletTransaction).not.toHaveBeenCalled()
  const newHash = '0x' + 'cd'.repeat(32)
  current.resolve({ uri: 'https://images.example/new.png', sha256: newHash })
  await flush()
  expect(mocks.sendWalletTransaction).toHaveBeenCalledExactlyOnceWith(context.node, expect.objectContaining({
    iconURI: 'https://images.example/new.png', iconSHA256: newHash,
  }), { signal: mocks.prepareTokenIcon.mock.calls[1][1].signal, onSubmitting: expect.any(Function) })
  expect(element.querySelector('.tx-result.error')).toBeNull()
  expect(submit.disabled).toBe(false)
})

it('passes cancellation through a pending wallet prompt and keeps it locked until the prompt settles', async () => {
  const signed = deferred<{ txId: string }>()
  mocks.sendWalletTransaction.mockReturnValue(signed.promise)
  const { element, submit } = createForm()
  submit.click()
  await flush()
  const signal = mocks.sendWalletTransaction.mock.calls[0][2].signal as AbortSignal
  context.node = '127.0.0.1:16001'
  await flush()
  expect(signal.aborted).toBe(true)
  expect(submit.disabled).toBe(true)
  submit.click()
  expect(mocks.prepareTokenIcon).toHaveBeenCalledTimes(1)
  signed.resolve({ txId: 'stale-tx' })
  await flush()
  expect(element.textContent).not.toContain('stale-tx')
  expect(element.querySelector('.tx-result.error')?.textContent).toContain('Creation cancelled')
  expect(submit.disabled).toBe(false)
})

it('allows the wallet signing flow to switch to the configured chain after validation', async () => {
  mocks.sendWalletTransaction.mockImplementation(async (_node, _description, options) => {
    mocks.local20Wallet.chainId = '0xc3c8'
    options.onSubmitting()
    return { txId: 'chain-switch-tx' }
  })
  mocks.local20Wallet.chainId = '0x1'
  const { element, submit } = createForm()
  submit.click()
  await flush()
  expect(mocks.sendWalletTransaction.mock.calls[0][2].signal.aborted).toBe(false)
  expect(element.textContent).toContain('chain-switch-tx')
})

it('retains a submitted transaction and its original context after changing node and account', async () => {
  const submitted = deferred<{ txId: string }>()
  mocks.sendWalletTransaction.mockImplementation((_node, _description, options) => {
    options.onSubmitting()
    return submitted.promise
  })
  const originalNode = context.node
  const { element, submit } = createForm()
  submit.click()
  await flush()
  const signal = mocks.sendWalletTransaction.mock.calls[0][2].signal as AbortSignal
  context.node = '127.0.0.1:16001'
  mocks.wallet.address = secondOwner
  await flush()
  expect(signal.aborted).toBe(false)
  expect(submit.disabled).toBe(true)
  expect(element.textContent).not.toContain('Creation cancelled')
  submitted.resolve({ txId: 'submitted-on-original-node' })
  await flush()
  expect(element.textContent).toContain('submitted-on-original-node')
  expect(element.textContent).toContain(`Submission node: ${originalNode}`)
  expect(element.textContent).toContain(`Issuing account: ${firstOwner}`)
  const buttons = () => Array.from(element.querySelectorAll<HTMLButtonElement>('.tx-result button')).map(button => button.textContent)
  expect(buttons()).toContain('Copy AssetID')
  expect(buttons()).not.toContain('Query / manage')
  expect(mocks.sendWalletTransaction).toHaveBeenCalledTimes(1)
  context.node = originalNode
  await flush()
  expect(buttons()).toContain('Query / manage')
  context.node = '127.0.0.1:16002'
  await flush()
  expect(element.textContent).toContain('submitted-on-original-node')
  expect(buttons()).not.toContain('Query / manage')
})

it('reports an uncertain submission outcome instead of cancellation or a retry instruction', async () => {
  const submitted = deferred<{ txId: string }>()
  mocks.sendWalletTransaction.mockImplementation((_node, _description, options) => {
    options.onSubmitting()
    return submitted.promise
  })
  const originalNode = context.node
  const { element, submit } = createForm()
  submit.click()
  await flush()
  context.node = '127.0.0.1:16001'
  mocks.wallet.address = secondOwner
  await flush()
  submitted.reject(new Error('Request timed out'))
  await flush()
  const result = element.querySelector('.tx-result.error')?.textContent
  expect(result).toContain('submission outcome is unconfirmed')
  expect(result).toContain('transaction history on the original node')
  expect(result).toContain(originalNode)
  expect(result).toContain(firstOwner)
  expect(result).not.toMatch(/Creation cancelled|Please submit again/)
  expect(mocks.sendWalletTransaction.mock.calls[0][2].signal.aborted).toBe(false)
  expect(mocks.sendWalletTransaction).toHaveBeenCalledTimes(1)
  expect(submit.disabled).toBe(false)
})

it('does not abort a submitted request when the component unmounts', async () => {
  const submitted = deferred<{ txId: string }>()
  mocks.sendWalletTransaction.mockImplementation((_node, _description, options) => {
    options.onSubmitting()
    return submitted.promise
  })
  const { submit } = createForm()
  submit.click()
  await flush()
  const signal = mocks.sendWalletTransaction.mock.calls[0][2].signal as AbortSignal
  app!.unmount()
  app = undefined
  expect(signal.aborted).toBe(false)
  submitted.resolve({ txId: 'submitted-before-unmount' })
  await flush()
  expect(mocks.sendWalletTransaction).toHaveBeenCalledTimes(1)
})
