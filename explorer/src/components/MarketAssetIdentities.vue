<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { MarketListedAsset, TokenInfo } from '../api'
import { marketAssetIdentity } from '../marketAssetIdentity'

const props = defineProps<{ base: string, quote: string, tokens: TokenInfo[], listed: ReadonlyMap<string, MarketListedAsset> | null }>()
const { locale } = useI18n()
function verificationSource(address: string) {
  const link = props.listed?.get(address)?.verification_url
  if (!link) return ''
  try {
    const url = new URL(link)
    if (url.protocol === 'https:' && !url.username && !url.password) return url.href
  } catch {                                                                      }
  return ''
}
const assets = computed(() => [props.base, props.quote].map(id => {
  const token = props.tokens.find(token => token.address === id)
  return { id, contract: token?.native_contract, url: verificationSource(id), ...marketAssetIdentity(id, token, props.listed, locale.value !== 'zh') }
}))
</script>

<template>
  <div class="order-identities">
    <details v-for="asset in assets" :key="asset.id">
      <summary>{{ asset.name }} · {{ asset.source }}</summary>
      <code>{{ asset.id }}</code>
      <a v-if="asset.url" :href="asset.url" target="_blank" rel="noopener noreferrer">{{ locale === 'zh' ? '核对来源' : 'Verify source' }}</a>
      <code v-if="asset.contract">{{ asset.contract }}</code>
    </details>
  </div>
</template>

<style scoped>
.order-identities { margin: 7px 0; color: #abb9ce; font-size: .72rem; overflow-wrap: anywhere; }
.order-identities summary { padding: 3px 0; cursor: pointer; }
.order-identities code { display: block; user-select: all; }
</style>
