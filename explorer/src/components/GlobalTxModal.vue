<script setup lang="ts">
import { computed, defineAsyncComponent, onBeforeUnmount, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { detailRouteHref, isValidTxId, navigateToDetail } from '../detailRoutes'
import { currentRoutePath, isSpaRoutePath, normalizeSpaRoute } from '../route'
import { closeTxModal } from '../txModal'

const TxDetail = defineAsyncComponent(() => import('./TxDetail.vue'))

const props = defineProps<{
  txId: string
  requestedNode: string
  defaultNode: string
  nodes: string[]
  loadingNodes?: boolean
}>()

const { locale } = useI18n()
const zh = computed(() => locale.value !== 'en')
const dialogRef = ref<HTMLDialogElement | null>(null)
let innerPointerDown = false
let previousFocus: HTMLElement | null = null
let openedHash = ''

const validTxId = computed(() => isValidTxId(props.txId))
const unknownNode = computed(() =>
  Boolean(props.requestedNode)
  && !props.loadingNodes
  && !(props.requestedNode === 'auto' && props.nodes.length > 0)
  && !props.nodes.includes(props.requestedNode),
)
const activeNode = computed(() => {
  if (props.requestedNode) {
    if (props.requestedNode === 'auto') return (props.defaultNode || props.nodes.length > 0) ? 'auto' : ''
    return props.nodes.includes(props.requestedNode) ? props.requestedNode : ''
  }
  return props.defaultNode
})
const routeError = computed(() => !validTxId.value
  ? (zh.value ? '交易 ID 无效' : 'Invalid transaction ID')
  : unknownNode.value
    ? (zh.value ? '此节点不在当前 Explorer 节点列表中' : 'Node is unavailable in this Explorer')
    : '')
const standaloneHref = computed(() => detailRouteHref('tx', props.txId, activeNode.value))

function onWindowKeydown(event: KeyboardEvent) {
  if (event.key !== 'Escape') return
  event.preventDefault()
  event.stopPropagation()
  closeTxModal()
}

function onDialogPointerDown(event: PointerEvent) {
  innerPointerDown = event.target !== dialogRef.value
}

function onDialogClick(event: MouseEvent) {
  const shouldClose = event.target === dialogRef.value && !innerPointerDown
  innerPointerDown = false
  if (shouldClose) closeTxModal()
}

function onSurfaceClick(event: MouseEvent) {
  if (event.defaultPrevented || event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return
  const target = event.target instanceof Element ? event.target : (event.target as Node | null)?.parentElement
  const anchor = target?.closest<HTMLAnchorElement>('a[href]')
  if (!anchor || anchor.hasAttribute('download')) return
  const targetAttr = anchor.getAttribute('target')
  if (targetAttr && targetAttr !== '_self') return
  const href = anchor.getAttribute('href') || ''
  if (!href.startsWith('#') && !(href.startsWith('/') && !href.startsWith('//'))) return
  const normalized = normalizeSpaRoute(href)
  const pathname = normalized.split('?')[0] || ''
  if (!isSpaRoutePath(pathname)) return
  if (normalized === currentRoutePath()) closeTxModal()
}

function openAddress(address: string) {
  if (!address) return
  closeTxModal()
  navigateToDetail('address', address, activeNode.value)
}

onMounted(() => {
  previousFocus = document.activeElement instanceof HTMLElement ? document.activeElement : null
  openedHash = currentRoutePath()
  const el = dialogRef.value
  if (el && el.isConnected && !el.open) {
    if (typeof el.showModal === 'function') el.showModal()
    else el.setAttribute('open', '')
  }
  window.addEventListener('keydown', onWindowKeydown, true)
})

onBeforeUnmount(() => {
  window.removeEventListener('keydown', onWindowKeydown, true)
  const el = dialogRef.value
  if (el?.open) {
    if (typeof el.close === 'function') el.close()
    else el.removeAttribute('open')
  }
  if (currentRoutePath() === openedHash && previousFocus?.isConnected) {
    previousFocus.focus({ preventScroll: true })
  }
})
</script>

<template>
  <dialog
    ref="dialogRef"
    class="tx-global-dialog"
    data-testid="global-tx-modal"
    aria-modal="true"
    aria-labelledby="global-tx-modal-title"
    @cancel.prevent="closeTxModal"
    @keydown.esc.stop.prevent="closeTxModal"
    @pointerdown="onDialogPointerDown"
    @pointercancel="innerPointerDown = false"
    @click="onDialogClick"
  >
    <div class="tx-modal-surface" @click.capture="onSurfaceClick">
      <header class="tx-modal-header">
        <strong id="global-tx-modal-title">{{ zh ? '交易详情' : 'Transaction' }}</strong>
        <a
          v-if="validTxId"
          class="tx-modal-permalink"
          data-testid="global-tx-standalone"
          data-tx-standalone
          :href="standaloneHref"
          :title="zh ? '独立页面打开' : 'Open standalone page'"
          :aria-label="zh ? '独立页面打开' : 'Open standalone page'"
        >↗</a>
        <button
          type="button"
          class="tx-modal-close"
          data-testid="global-tx-close"
          :aria-label="zh ? '关闭交易详情' : 'Close transaction details'"
          @click="closeTxModal"
        >×</button>
      </header>

      <div class="tx-modal-body">
        <p v-if="routeError" class="tx-modal-error" role="alert">{{ routeError }}</p>
        <p v-else-if="!activeNode" class="tx-modal-loading">{{ zh ? '正在加载…' : 'Loading…' }}</p>
        <TxDetail v-else :tx-id="txId" :node="activeNode" presentation="page" @address-click="openAddress" />
      </div>
    </div>
  </dialog>
</template>

<style scoped>
.tx-global-dialog {
  width: min(1160px, calc(100vw - 32px));
  max-width: none;
  max-height: calc(100vh - 32px);
  margin: auto;
  padding: 0;
  border: 0;
  background: transparent;
  color: #f8fafc;
  overflow: visible;
}
.tx-global-dialog::backdrop {
  background: rgba(2, 6, 23, 0.78);
  backdrop-filter: blur(8px);
}
.tx-modal-surface {
  display: flex;
  flex-direction: column;
  max-height: calc(100vh - 32px);
  background: #0b1220;
  border: 1px solid rgba(148, 163, 184, 0.2);
  border-radius: 20px;
  box-shadow: 0 24px 64px rgba(0, 0, 0, 0.72);
  overflow: hidden;
}
.tx-modal-header {
  display: flex;
  align-items: center;
  gap: 12px;
  padding: 14px 20px;
  border-bottom: 1px solid rgba(148, 163, 184, 0.12);
  background: rgba(15, 23, 42, 0.88);
  flex-shrink: 0;
}
.tx-modal-header strong {
  flex: 1;
  font-size: 1rem;
  font-weight: 700;
  color: #f8fafc;
}
.tx-modal-permalink,
.tx-modal-close {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 34px;
  height: 34px;
  border-radius: 9px;
  border: 1px solid rgba(148, 163, 184, 0.22);
  background: rgba(30, 41, 59, 0.65);
  color: #cbd5e1;
  text-decoration: none;
  font-size: 1rem;
  font-weight: 700;
  cursor: pointer;
  flex-shrink: 0;
  transition: background 0.16s, border-color 0.16s, color 0.16s;
}
.tx-modal-permalink:hover {
  border-color: rgba(129, 140, 248, 0.5);
  color: #e0e7ff;
  background: rgba(99, 102, 241, 0.2);
}
.tx-modal-close:hover {
  border-color: rgba(248, 113, 113, 0.45);
  color: #fecaca;
  background: rgba(239, 68, 68, 0.18);
}
.tx-modal-body {
  overflow-y: auto;
  padding: 20px 24px 28px;
  min-height: 0;
}
.tx-modal-error,
.tx-modal-loading {
  margin: 0;
  padding: 24px;
  background: #0f172a;
  border-radius: 12px;
  color: #94a3b8;
}
.tx-modal-error { color: #fca5a5; }
:global(body:has(dialog.tx-global-dialog[open])) { overflow: hidden; }
@media (max-width: 768px) {
  .tx-global-dialog { width: calc(100vw - 16px); max-height: calc(100dvh - 16px); }
  .tx-modal-surface { max-height: calc(100dvh - 16px); border-radius: 14px; }
  .tx-modal-header { padding: 12px 14px; gap: 8px; }
  .tx-modal-body { padding: 14px 12px 20px; }
}
</style>
