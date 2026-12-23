<script setup lang="ts">
import { ref, useId, watch } from 'vue'

const props = defineProps<{ label: string; disabled?: boolean }>()
const menuId = useId()
const root = ref<HTMLElement>()
const trigger = ref<HTMLButtonElement>()
const open = ref(false)

function close(restoreFocus = true) {
  open.value = false
  if (restoreFocus && !props.disabled) trigger.value?.focus({ preventScroll: true })
}

function dismissOnFocusOut(event: FocusEvent) {
  if (event.relatedTarget instanceof Node && !root.value?.contains(event.relatedTarget)) close(false)
}

function dismissOnEscape(event: KeyboardEvent) {
  if (!open.value) return
  event.preventDefault()
  event.stopPropagation()
  close()
}

watch(open, (visible, _previous, onCleanup) => {
  if (!visible) return
  function dismissOnOutsideClick(event: PointerEvent) {
    if (root.value && !event.composedPath().includes(root.value)) close(false)
  }
  document.addEventListener('pointerdown', dismissOnOutsideClick, true)
  onCleanup(() => document.removeEventListener('pointerdown', dismissOnOutsideClick, true))
}, { flush: 'sync' })

watch(() => props.disabled, disabled => {
  if (disabled && open.value) close(false)
})
</script>

<template>
  <div ref="root" class="icon-menu" :class="{ 'is-open': open }" @focusout="dismissOnFocusOut" @keydown.esc="dismissOnEscape">
    <button ref="trigger" class="icon-menu-trigger" type="button" :disabled="disabled"
      :aria-label="label" :aria-expanded="open" :aria-controls="open ? menuId : undefined" @click="open = !open">
      <slot name="trigger" />
    </button>
    <span v-if="!open" class="icon-menu-tooltip" aria-hidden="true">{{ label }}</span>
    <div v-if="open" :id="menuId" class="icon-menu-content" role="group" :aria-label="label">
      <slot :close="close" />
    </div>
  </div>
</template>

<style scoped>
.icon-menu { position: relative; display: inline-flex; align-items: center; }
.icon-menu.is-open { z-index: 12; }
.icon-menu-trigger { display: inline-flex; align-items: center; justify-content: center; gap: 4px; min-width: 34px; min-height: 34px; padding: 0 7px; border: 1px solid #334762; border-radius: 8px; color: #dbeafe; background: #192a42; cursor: pointer; }
.icon-menu-trigger:hover:not(:disabled), .icon-menu-trigger[aria-expanded='true'] { background: #243a57; }
.icon-menu-trigger:focus-visible { outline: 2px solid #93c5fd; outline-offset: 2px; }
.icon-menu-trigger:disabled { opacity: .5; cursor: default; }
.icon-menu-tooltip { position: absolute; z-index: 14; inset-inline-end: 0; inset-block-start: calc(100% + 6px); width: max-content; max-width: min(16rem, calc(100vw - 24px)); padding: 5px 8px; border: 1px solid #334762; border-radius: 6px; background: #0f172a; color: #e2e8f0; font-size: .76rem; line-height: 1.35; overflow-wrap: anywhere; opacity: 0; pointer-events: none; }
.icon-menu-trigger:focus-visible + .icon-menu-tooltip { opacity: 1; }
@media (hover: hover) and (pointer: fine) {
  .icon-menu-trigger:hover + .icon-menu-tooltip { opacity: 1; }
}
.icon-menu-content { position: absolute; inset-inline-end: 0; inset-block-start: calc(100% + 6px); width: max-content; max-width: calc(100vw - 24px); padding: 5px; border: 1px solid #334762; border-radius: 9px; background: #0f172a; box-shadow: 0 8px 24px rgba(0, 0, 0, .32); }
@media (max-width: 768px) {
  .icon-menu-trigger { min-width: 38px; min-height: 38px; padding: 0 9px; border-radius: 10px; }
}
</style>
