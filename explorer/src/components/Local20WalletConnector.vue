<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { ChevronDown, Coins, LogOut, Network, Wallet } from 'lucide-vue-next'
import Local20IconMenu from './Local20IconMenu.vue'
import Local20WalletLogo from './Local20WalletLogo.vue'
import { activeWalletChainHex, activeWalletChainId, activeWalletNetworkName, isLocal20NetworkConfigured } from '../local20Network'
import { shortAddr } from '../walletStore'
import {
  connectLocal20Wallet,
  disconnectLocal20Wallet,
  discoveredLocal20Wallets,
  getLocal20WalletName,
  listAvailableLocal20Wallets,
  local20Wallet,
  local20WalletErrorMessage,
  mountLocal20WalletSession,
  type DiscoveredLocal20Wallet,
  type Local20WalletID,
} from '../local20Wallet'
const emit = defineEmits<{ assets: [] }>()
const { locale } = useI18n()
const errorText = ref('')
const english = computed(() => locale.value === 'en')
const availableWallets = computed<DiscoveredLocal20Wallet[]>(() => {
  void discoveredLocal20Wallets.length
  return listAvailableLocal20Wallets()
})
const selectedWallet = computed(() => local20Wallet.address ? local20Wallet.walletId : '')
const menuLabel = computed(() => selectedWallet.value
  ? `${getLocal20WalletName(selectedWallet.value)} · ${local20Wallet.address}`
  : english.value ? 'Connect wallet' : '连接钱包')
const assetsLabel = computed(() => english.value ? 'My assets' : '我的资产')
const switchLabel = computed(() => {
  const shortNet = activeWalletChainId() === 50120 ? 'Local20' : activeWalletNetworkName()
  return english.value ? `Switch to ${shortNet}` : `切换到 ${shortNet}`
})
const disconnectLabel = computed(() => english.value ? 'Disconnect wallet' : '断开钱包')

let stopSession: (() => void) | undefined
watch(isLocal20NetworkConfigured, configured => {
  if (configured) {
    errorText.value = ''
    if (!stopSession) stopSession = mountLocal20WalletSession()
  } else {
    stopSession?.()
    stopSession = undefined
  }
}, { immediate: true })
onUnmounted(() => { stopSession?.(); stopSession = undefined })

function walletLabel(w: DiscoveredLocal20Wallet): string {
  if (w.id === selectedWallet.value) {
    return english.value ? `Reconnect ${w.name}` : `重新连接 ${w.name}`
  }
  return english.value ? `Connect ${w.name}` : `连接 ${w.name}`
}

async function connect(id: Local20WalletID, close: () => void) {
  close()
  errorText.value = ''
  try {
    await connectLocal20Wallet(id)
  } catch (error) {
    errorText.value = local20WalletErrorMessage(error, english.value)
  }
}

function showAssets(close: () => void) {
  close()
  emit('assets')
}

function disconnect(close: () => void) {
  close()
  errorText.value = ''
  disconnectLocal20Wallet()
}
</script>

<template>
  <div class="local-wallet" :class="{ connected: selectedWallet }">
    <Local20IconMenu :label="menuLabel" :disabled="local20Wallet.busy">
      <template #trigger>
        <template v-if="selectedWallet">
          <Local20WalletLogo :wallet-id="selectedWallet" />
          <code class="local-wallet-address" dir="ltr">{{ shortAddr(local20Wallet.address) }}</code>
        </template>
        <Wallet v-else :size="17" aria-hidden="true" />
        <ChevronDown :size="13" aria-hidden="true" />
      </template>
      <template #default="{ close }">
        <code v-if="selectedWallet" class="local-wallet-full-address" dir="ltr">{{ local20Wallet.address }}</code>
        <div class="local-wallet-options">
          <button
            v-for="w in availableWallets"
            :key="w.id"
            class="local-wallet-control"
            type="button"
            :aria-label="walletLabel(w)"
            :title="walletLabel(w)"
            :aria-current="w.id === selectedWallet ? 'true' : undefined"
            :disabled="local20Wallet.busy"
            @click="connect(w.id, close)"
          >
            <Local20WalletLogo :wallet-id="w.id" :icon="w.icon" :name="w.name" />
          </button>
          <template v-if="selectedWallet">
            <button class="local-wallet-control" type="button" :aria-label="assetsLabel" :title="assetsLabel" @click="showAssets(close)">
              <Coins :size="17" aria-hidden="true" />
            </button>
            <button
              v-if="local20Wallet.chainId !== activeWalletChainHex()"
              class="local-wallet-control"
              type="button"
              :aria-label="switchLabel"
              :title="switchLabel"
              :disabled="local20Wallet.busy"
              @click="connect(selectedWallet, close)"
            >
              <Network :size="17" aria-hidden="true" />
            </button>
            <button
              class="local-wallet-control"
              type="button"
              :aria-label="disconnectLabel"
              :title="disconnectLabel"
              :disabled="local20Wallet.busy"
              @click="disconnect(close)"
            >
              <LogOut :size="17" aria-hidden="true" />
            </button>
          </template>
        </div>
      </template>
    </Local20IconMenu>
    <div v-if="errorText" class="local-wallet-error" role="alert">{{ errorText }}</div>
  </div>
</template>

<style scoped>
.local-wallet { position: relative; min-width: 0; }
.local-wallet-address { font-size: .78rem; white-space: nowrap; }
.local-wallet-full-address {
  display: block;
  padding: 5px 7px;
  color: #dbeafe;
  font-size: .78rem;
  overflow-wrap: anywhere;
  user-select: text;
}
.local-wallet-options { display: flex; align-items: center; gap: 4px; }
.local-wallet-control {
  display: inline-grid;
  place-items: center;
  width: 34px;
  height: 34px;
  border: 1px solid transparent;
  border-radius: 8px;
  color: inherit;
  background: transparent;
  cursor: pointer;
}
.local-wallet-control:hover:not(:disabled), .local-wallet-control:focus-visible { background: rgba(148, 163, 184, .16); }
.local-wallet-control[aria-current='true'] { border-color: rgba(52, 211, 153, .48); }
.local-wallet-control:disabled { cursor: default; }
.local-wallet-error { color: #f87171; font-size: .78rem; margin-top: 5px; }
@media (max-width: 768px) {
  .local-wallet :deep(.icon-menu-content) {
    position: fixed;
    top: calc(58px + env(safe-area-inset-top));
    right: 12px;
    left: auto;
    width: min(320px, calc(100vw - 24px));
    padding: 10px;
    z-index: 120;
  }
  .local-wallet-options { flex-wrap: wrap; gap: 6px; }
  .local-wallet-control { width: 40px; height: 40px; }
}
</style>
