<script setup lang="ts">
import { computed, ref, watch, onMounted, onUnmounted } from 'vue'
import {
  assetChainIconUrl,
  assetIconUrl,
  hasMarketIcon,
} from '../assetIcons'
import { assetMetadataForAddress, curatedAssetIconForAddress } from '../assetMetadata'
import { builtinAssetForAddress, isAssetID } from '../../../shared/assetMetadata.mjs'
import { acquireTokenIcon } from '../safeTokenIcon'
import { base64ToHex } from '../tokenMetadata'

const props = withDefaults(defineProps<{
  asset?: string | number | null
  size?: number | string
}>(), {
  size: 22,
})

const failed = ref(false)
const chainFailed = ref(false)
const element = ref<HTMLElement>()
const visible = ref(false)
const verifiedURL = ref('')
const iconLoadError = ref('')
let observer: IntersectionObserver | undefined
onMounted(() => {
  if (typeof IntersectionObserver === 'undefined' || !element.value) return
  observer = new IntersectionObserver(entries => { visible.value = entries.some(entry => entry.isIntersecting) })
  observer.observe(element.value)
})
onUnmounted(() => observer?.disconnect())

watch(() => props.asset, () => {
  failed.value = false
  chainFailed.value = false
})

const sizePx = computed(() => typeof props.size === 'number' ? `${props.size}px` : props.size)
const metadata = computed(() => assetMetadataForAddress(props.asset))
watch(() => [visible.value, metadata.value?.icon_uri, metadata.value?.icon_sha256, metadata.value?.icon_error] as const, async ([isVisible, uri, hash, iconError], _old, cleanup) => {
  verifiedURL.value = ''
  iconLoadError.value = ''
  const controller = new AbortController()
  let release: (() => void) | undefined
  cleanup(() => { controller.abort(); release?.() })
  if (!isVisible || !uri || !hash || iconError) return
  try {
    const lease = await acquireTokenIcon(uri, base64ToHex(hash), { signal: controller.signal })
    if (controller.signal.aborted) { lease.release(); return }
    release = lease.release
    verifiedURL.value = lease.url
  } catch (error) {
    if (!controller.signal.aborted) iconLoadError.value = error instanceof Error ? error.message : 'Icon unavailable'
  }
}, { immediate: true })
const iconAsset = computed(() => metadata.value?.icon_asset || '')
const primaryUrl = computed(() => {
  if (failed.value) return ''
  if (metadata.value?.icon_uri) return verifiedURL.value
  if (metadata.value?.native_token) return ''
  const curated = curatedAssetIconForAddress(props.asset)
  if (curated) return curated
  if (metadata.value?.icon_url?.startsWith('/api/token-icon?')) return metadata.value.icon_url
                                                                             
  const rawAsset = String(props.asset ?? '').trim()
  if (builtinAssetForAddress(props.asset) || /^(BTC|ETH|BNB|TRX|BASE|ARB)$/.test(rawAsset.toUpperCase())) {
    return assetIconUrl(iconAsset.value || props.asset)
  }
  if (rawAsset && !isAssetID(rawAsset) && hasMarketIcon(rawAsset)) {
    return assetIconUrl(rawAsset)
  }
  return ''
})
const chainUrl = computed(() => metadata.value?.native_token || chainFailed.value || !primaryUrl.value ? '' : assetChainIconUrl(iconAsset.value))
const title = computed(() => [metadata.value?.icon_asset || metadata.value?.symbol || '', props.asset || '', metadata.value?.icon_error || iconLoadError.value || (failed.value ? 'Icon decode failed' : '')].filter(Boolean).join(' · '))
const blank = computed(() => !primaryUrl.value)
</script>

<template>
  <span ref="element" class="asset-icon" :class="{ blank }" :style="{ width: sizePx, height: sizePx }" :title="title">
    <img v-if="primaryUrl" class="asset-icon-img" :src="primaryUrl" :alt="title" @error="failed = true" />
    <img v-if="chainUrl" class="asset-chain-badge" :src="chainUrl" :alt="`${title} chain`" @error="chainFailed = true" />
  </span>
</template>

<style scoped>
.asset-icon {
  position: relative;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex: 0 0 auto;
  border-radius: 999px;
  background: rgba(15, 23, 42, 0.88);
  box-shadow: inset 0 0 0 1px rgba(148, 163, 184, 0.24);
  vertical-align: middle;
}
.asset-icon-img {
  width: 100%;
  height: 100%;
  border-radius: inherit;
  object-fit: cover;
  display: block;
}
.asset-icon.blank {
  background: transparent;
  box-shadow: none;
}
.asset-chain-badge {
  position: absolute;
  right: -10%;
  bottom: -10%;
  width: 46%;
  height: 46%;
  min-width: 10px;
  min-height: 10px;
  border-radius: 999px;
  object-fit: cover;
  background: #020617;
  box-shadow: 0 0 0 1.5px #020617;
}
</style>
