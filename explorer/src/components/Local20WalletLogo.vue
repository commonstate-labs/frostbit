<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { Wallet } from 'lucide-vue-next'
import { getLocal20WalletIcon, getLocal20WalletName, sanitizeWalletIconDataUri, type Local20WalletID } from '../local20Wallet'
import metamaskLogo from '../assets/wallet-icons/metamask.svg'
import okxLogo from '../assets/wallet-icons/okx.svg'

const props = defineProps<{ walletId: Local20WalletID; icon?: string; name?: string }>()
const builtins: Record<string, string> = { metamask: metamaskLogo, okx: okxLogo }
const broken = ref(false)
watch(() => [props.walletId, props.icon], () => { broken.value = false })

const safeSrc = computed(() => {
  if (builtins[props.walletId]) return builtins[props.walletId]
  return sanitizeWalletIconDataUri(props.icon ?? getLocal20WalletIcon(props.walletId))
})
const badgeLetter = computed(() => (props.name || getLocal20WalletName(props.walletId) || '').trim().slice(0, 1).toUpperCase())
</script>

<template>
  <img
    v-if="safeSrc && !broken"
    class="wallet-logo"
    :src="safeSrc"
    alt=""
    aria-hidden="true"
    referrerpolicy="no-referrer"
    width="20"
    height="20"
    @error="broken = true"
  />
  <span v-else-if="badgeLetter" class="wallet-logo-badge" aria-hidden="true">{{ badgeLetter }}</span>
  <Wallet v-else :size="18" class="wallet-logo-icon" aria-hidden="true" />
</template>

<style scoped>
.wallet-logo { width: 20px; height: 20px; flex: none; border-radius: 4px; object-fit: contain; }
.wallet-logo-badge {
  display: inline-grid;
  place-items: center;
  width: 20px;
  height: 20px;
  flex: none;
  border-radius: 5px;
  background: rgba(56, 189, 248, 0.18);
  border: 1px solid rgba(56, 189, 248, 0.35);
  color: #7dd3fc;
  font-size: 0.72rem;
  font-weight: 700;
}
.wallet-logo-icon { flex: none; color: #94a3b8; }
</style>
