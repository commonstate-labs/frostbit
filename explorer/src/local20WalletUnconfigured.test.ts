// @vitest-environment happy-dom
// @vitest-environment-options {"url":"http://127.0.0.1:18549"}
import { expect, it, vi } from 'vitest'
import { createApp, nextTick } from 'vue'
import { createI18n } from 'vue-i18n'
import Connector from './components/Local20WalletConnector.vue'

it('shows MetaMask and OKX on an unconfigured network and reports configuration before requesting a wallet', async () => {
  const provider = { request: vi.fn(), isMetaMask: true }
  const retiredProvider = { requestAccounts: vi.fn(), getAccounts: vi.fn() }
  window.ethereum = provider
  window.okxwallet = provider
  Object.assign(window, { frostbit: retiredProvider })
  const root = document.createElement('div')
  document.body.append(root)
  const app = createApp(Connector)
  app.use(createI18n({ legacy: false, locale: 'en' }))
  app.mount(root)
  try {
    root.querySelector<HTMLButtonElement>('.icon-menu-trigger')!.click()
    await nextTick()
    expect(root.querySelector('[aria-label="Connect MetaMask"]')).not.toBeNull()
    root.querySelector<HTMLButtonElement>('[aria-label="Connect OKX Wallet"]')!.click()
    await vi.waitFor(() => expect(root.querySelector('[role="alert"]')?.textContent).toBe('Wallet transactions are not configured for this Explorer network.'))
    expect(provider.request).not.toHaveBeenCalled()
    expect(retiredProvider.requestAccounts).not.toHaveBeenCalled()
    expect(retiredProvider.getAccounts).not.toHaveBeenCalled()
  } finally {
    app.unmount()
    root.remove()
    delete window.ethereum
    delete window.okxwallet
    Reflect.deleteProperty(window, 'frostbit')
  }
})
