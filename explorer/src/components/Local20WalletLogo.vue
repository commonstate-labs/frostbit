<script setup lang="ts">
import type { Local20WalletID } from '../local20Wallet'
import metamaskLogo from '../assets/wallet-icons/metamask.svg'
import okxLogo from '../assets/wallet-icons/okx.svg'

defineProps<{ walletId: Local20WalletID }>()
const logos = { metamask: metamaskLogo, okx: okxLogo }
</script>

<template>
  <img class="wallet-logo" :src="logos[walletId]" alt="" aria-hidden="true" width="20" height="20" />
</template>

<style scoped>
.wallet-logo { width: 20px; height: 20px; flex: none; border-radius: 4px; object-fit: contain; }
</style>
