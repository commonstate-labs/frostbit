<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { explorerStore, addExplorer, removeExplorer } from '../explorerStore'
import { txModal } from '../txModal'
import type { AppTab } from '../pageTitle'

interface MoreSection {
  labelKey: string
  items: { key: string; labelKey: string; icon: string; href?: string; tab?: AppTab }[]
}

const props = defineProps<{
  open: boolean
  activeTab: AppTab
  hasDetailRoute: boolean
  navigationGroups: { id: string; tabs: AppTab[] }[]
  icons: Record<AppTab, string>
  moreLinkSections: MoreSection[]
}>()

const emit = defineEmits<{
  'update:open': [value: boolean]
  'select-tab': [tab: AppTab]
  'toggle-language': []
}>()

const { t, locale } = useI18n()

const PRIMARY_TABS: { id: AppTab; labelKey: string }[] = [
  { id: 'trading', labelKey: 'mobileNav.trade' },
  { id: 'bridge', labelKey: 'mobileNav.bridge' },
  { id: 'assets', labelKey: 'mobileNav.assets' },
  { id: 'search', labelKey: 'mobileNav.explore' },
]
const primarySet = new Set<AppTab>(PRIMARY_TABS.map(item => item.id))

const isSecondaryActive = computed(() => !props.hasDetailRoute && !primarySet.has(props.activeTab))

const customExplorerInput = ref('')
const customExplorerField = ref<HTMLInputElement | null>(null)

function closeDrawer() {
  emit('update:open', false)
}

function chooseTab(tab: AppTab) {
  closeDrawer()
  emit('select-tab', tab)
}

function handleAddExplorer() {
  const v = customExplorerInput.value.trim()
  if (!v) return
  try {
    addExplorer(v)
    customExplorerField.value?.setCustomValidity('')
    customExplorerInput.value = ''
  } catch {
    customExplorerField.value?.setCustomValidity(
      locale.value === 'en'
        ? 'Enter an HTTP(S) URL without credentials, query or fragment. HTTPS pages require an HTTPS backend.'
        : '请输入不含账号密码、查询参数或片段的 HTTP(S) 地址；HTTPS 页面需要 HTTPS 后端。',
    )
    customExplorerField.value?.reportValidity()
  }
}

function onKeydown(e: KeyboardEvent) {
  if (e.key === 'Escape' && props.open && !txModal.open) closeDrawer()
}

watch(() => props.open, (isOpen) => {
  if (typeof document === 'undefined') return
  document.body.classList.toggle('m-scroll-lock', isOpen)
  if (isOpen) document.addEventListener('keydown', onKeydown)
  else document.removeEventListener('keydown', onKeydown)
}, { immediate: true })

onUnmounted(() => {
  if (typeof document === 'undefined') return
  document.body.classList.remove('m-scroll-lock')
  document.removeEventListener('keydown', onKeydown)
})
</script>

<template>
  <nav class="m-tabbar" :aria-label="t('mobileNav.navigation')">
    <button
      v-for="item in PRIMARY_TABS"
      :key="item.id"
      type="button"
      class="m-tab-btn"
      :class="{ active: !hasDetailRoute && activeTab === item.id }"
      :aria-current="!hasDetailRoute && activeTab === item.id ? 'page' : undefined"
      @click="chooseTab(item.id)"
    >
      <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.1" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true" v-html="icons[item.id]"></svg>
      <span>{{ t(item.labelKey) }}</span>
    </button>
    <button
      type="button"
      class="m-tab-btn"
      :class="{ active: open, 'has-secondary': !open && isSecondaryActive }"
      :aria-expanded="open"
      aria-controls="m-nav-drawer"
      @click="emit('update:open', !open)"
    >
      <span class="m-tab-icon-wrap">
        <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.1" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
          <rect x="3" y="3" width="7" height="7" rx="1.5" />
          <rect x="14" y="3" width="7" height="7" rx="1.5" />
          <rect x="3" y="14" width="7" height="7" rx="1.5" />
          <rect x="14" y="14" width="7" height="7" rx="1.5" />
        </svg>
        <i v-if="!open && isSecondaryActive" class="m-tab-dot" aria-hidden="true"></i>
      </span>
      <span>{{ t('mobileNav.more') }}</span>
    </button>
  </nav>

  <Transition name="m-drawer" :duration="220">
    <div v-if="open" class="m-drawer-root">
      <div class="m-drawer-backdrop" aria-hidden="true" @click="closeDrawer"></div>
      <aside id="m-nav-drawer" class="m-drawer-panel" role="dialog" aria-modal="true" :aria-label="t('mobileNav.navigation')">
        <header class="m-drawer-head">
          <div class="m-drawer-brand">
            <span class="m-drawer-snowflake" aria-hidden="true">❄</span>
            <strong>{{ t('hero.title') }}</strong>
          </div>
          <div class="m-drawer-head-actions">
            <button type="button" class="m-drawer-lang-btn" @click="emit('toggle-language')">
              <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="m5 8 6 6"/><path d="m4 14 6-6 2-3"/><path d="M2 5h12"/><path d="M7 2h1"/><path d="m22 22-5-10-5 10"/><path d="M14 18h6"/></svg>
              <span>{{ locale === 'en' ? '中文' : 'EN' }}</span>
            </button>
            <button type="button" class="m-drawer-close" :aria-label="t('mobileNav.close')" @click="closeDrawer">
              <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><line x1="18" y1="6" x2="6" y2="18"/><line x1="6" y1="6" x2="18" y2="18"/></svg>
            </button>
          </div>
        </header>

        <div class="m-drawer-body">
          <section v-for="group in navigationGroups" :key="group.id" class="m-drawer-group">
            <div class="m-drawer-group-title">{{ t('navGroup.' + group.id) }}</div>
            <div class="m-drawer-grid">
              <button
                v-for="id in group.tabs"
                :key="id"
                type="button"
                class="m-drawer-tab"
                :class="{ active: !hasDetailRoute && activeTab === id }"
                :aria-current="!hasDetailRoute && activeTab === id ? 'page' : undefined"
                @click="chooseTab(id)"
              >
                <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.1" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true" v-html="icons[id]"></svg>
                <span>{{ t('nav.' + id) }}</span>
              </button>
            </div>
          </section>

          <section v-for="section in moreLinkSections" :key="section.labelKey" class="m-drawer-group">
            <div class="m-drawer-group-title">{{ t(section.labelKey) }}</div>
            <div class="m-drawer-ext-grid">
              <template v-for="item in section.items" :key="item.key">
                <a
                  v-if="item.tab"
                  class="m-drawer-ext-item"
                  :class="{ active: !hasDetailRoute && activeTab === item.tab }"
                  :aria-current="!hasDetailRoute && activeTab === item.tab ? 'page' : undefined"
                  :href="'/' + item.tab"
                  @click.prevent="chooseTab(item.tab)"
                >
                  <svg class="m-ext-icon" width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true" v-html="item.icon"></svg>
                  <span class="m-ext-text">{{ t(item.labelKey) }}</span>
                </a>
                <a
                  v-else
                  class="m-drawer-ext-item"
                  :href="item.href"
                  target="_blank"
                  rel="noopener noreferrer"
                  @click="closeDrawer"
                >
                  <svg class="m-ext-icon" width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true" v-html="item.icon"></svg>
                  <span class="m-ext-text">{{ t(item.labelKey) }}</span>
                  <svg class="m-ext-arrow" width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M7 17 17 7"/><path d="M7 7h10v10"/></svg>
                </a>
              </template>
            </div>
          </section>

          <section class="m-drawer-group m-drawer-source">
            <div class="m-drawer-group-title">{{ t('mobileNav.dataSource') }}</div>
            <select v-model="explorerStore.current" class="m-drawer-select" :aria-label="t('explorerSelector.tooltip')">
              <option value="">{{ t('explorerSelector.sameOrigin') }}</option>
              <option v-for="url in explorerStore.custom" :key="url" :value="url">{{ url }}</option>
            </select>
            <div class="m-drawer-source-row">
              <input
                ref="customExplorerField"
                v-model="customExplorerInput"
                class="m-drawer-input"
                :placeholder="t('explorerSelector.addPlaceholder')"
                @input="customExplorerField?.setCustomValidity('')"
                @keyup.enter="handleAddExplorer"
              />
              <button type="button" class="m-drawer-source-btn" :aria-label="t('explorerSelector.addPlaceholder')" @click="handleAddExplorer">+</button>
              <button
                v-if="explorerStore.current && explorerStore.custom.includes(explorerStore.current)"
                type="button"
                class="m-drawer-source-btn danger"
                :aria-label="t('explorerSelector.remove')"
                @click="removeExplorer(explorerStore.current)"
              >×</button>
            </div>
          </section>
        </div>
      </aside>
    </div>
  </Transition>
</template>

<style scoped>
.m-tabbar {
  display: none;
}

.m-drawer-root {
  position: fixed;
  inset: 0;
  z-index: 220;
  display: flex;
  justify-content: flex-end;
}

.m-drawer-backdrop {
  position: absolute;
  inset: 0;
  background: rgba(2, 6, 23, 0.72);
  backdrop-filter: blur(6px);
  -webkit-backdrop-filter: blur(6px);
}

.m-drawer-panel {
  position: relative;
  z-index: 221;
  width: min(86vw, 340px);
  height: 100dvh;
  background: #080d1b;
  border-left: 1px solid rgba(148, 163, 184, 0.16);
  box-shadow: -16px 0 48px rgba(0, 0, 0, 0.65);
  display: flex;
  flex-direction: column;
  overscroll-behavior: contain;
  color: #e2e8f0;
}

.m-drawer-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  padding: calc(12px + env(safe-area-inset-top)) 14px 12px 16px;
  border-bottom: 1px solid rgba(148, 163, 184, 0.12);
  background: rgba(15, 23, 42, 0.75);
  flex-shrink: 0;
}

.m-drawer-brand {
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: 1rem;
  font-weight: 800;
  letter-spacing: -0.02em;
  color: #f8fafc;
}

.m-drawer-snowflake {
  font-size: 24px;
  line-height: 1;
  background: linear-gradient(135deg, #58a6ff, #a5d6ff);
  -webkit-background-clip: text;
  background-clip: text;
  -webkit-text-fill-color: transparent;
}

.m-drawer-head-actions {
  display: flex;
  align-items: center;
  gap: 8px;
}

.m-drawer-lang-btn {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  min-height: 38px;
  padding: 0 11px;
  border-radius: 10px;
  border: 1px solid rgba(148, 163, 184, 0.18);
  background: rgba(30, 41, 59, 0.6);
  color: #cbd5e1;
  font-size: 0.8rem;
  font-weight: 700;
  cursor: pointer;
}

.m-drawer-lang-btn svg { color: #818cf8; }

.m-drawer-close {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 38px;
  height: 38px;
  border-radius: 10px;
  border: 1px solid rgba(148, 163, 184, 0.18);
  background: rgba(30, 41, 59, 0.6);
  color: #cbd5e1;
  cursor: pointer;
}

.m-drawer-body {
  flex: 1;
  min-height: 0;
  overflow-y: auto;
  padding: 14px 14px calc(24px + env(safe-area-inset-bottom));
  display: flex;
  flex-direction: column;
  gap: 18px;
  scrollbar-width: thin;
  scrollbar-color: rgba(148, 163, 184, 0.25) transparent;
}

.m-drawer-group {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.m-drawer-group-title {
  font-size: 0.68rem;
  font-weight: 800;
  letter-spacing: 0.1em;
  text-transform: uppercase;
  color: #64748b;
  padding-inline: 2px;
}

.m-drawer-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 8px;
}

.m-drawer-tab {
  display: flex;
  align-items: center;
  gap: 8px;
  min-height: 44px;
  padding: 8px 10px;
  border-radius: 11px;
  border: 1px solid rgba(148, 163, 184, 0.12);
  background: rgba(15, 23, 42, 0.62);
  color: #cbd5e1;
  font-family: inherit;
  font-size: 0.82rem;
  font-weight: 600;
  text-align: left;
  cursor: pointer;
  transition: background 0.15s, border-color 0.15s, color 0.15s;
}

.m-drawer-tab svg { color: #94a3b8; flex-shrink: 0; }
.m-drawer-tab span { min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }

.m-drawer-tab.active {
  background: linear-gradient(135deg, rgba(99, 102, 241, 0.24), rgba(56, 189, 248, 0.14));
  border-color: rgba(129, 140, 248, 0.55);
  color: #ffffff;
}

.m-drawer-tab.active svg { color: #a5b4fc; }

.m-drawer-ext-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 7px;
}

.m-drawer-ext-item {
  display: flex;
  align-items: center;
  gap: 7px;
  min-height: 40px;
  padding: 6px 10px;
  border-radius: 10px;
  border: 1px solid rgba(148, 163, 184, 0.1);
  background: rgba(15, 23, 42, 0.45);
  color: #cbd5e1;
  font-size: 0.78rem;
  font-weight: 600;
  text-decoration: none;
}

.m-drawer-ext-item.active {
  background: linear-gradient(135deg, rgba(99, 102, 241, 0.24), rgba(56, 189, 248, 0.14));
  border-color: rgba(129, 140, 248, 0.55);
  color: #ffffff;
}
.m-ext-icon { color: #818cf8; flex-shrink: 0; }
.m-ext-text { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.m-ext-arrow { color: #64748b; flex-shrink: 0; }

.m-drawer-source {
  padding-top: 12px;
  border-top: 1px solid rgba(148, 163, 184, 0.1);
}

.m-drawer-select,
.m-drawer-input {
  width: 100%;
  box-sizing: border-box;
  min-height: 40px;
  padding: 8px 10px;
  border-radius: 10px;
  border: 1px solid rgba(148, 163, 184, 0.16);
  background: rgba(2, 6, 23, 0.65);
  color: #e2e8f0;
  font-family: 'JetBrains Mono', monospace;
  font-size: 16px;
  outline: none;
}

.m-drawer-input:focus,
.m-drawer-select:focus { border-color: rgba(99, 102, 241, 0.55); }

.m-drawer-source-row {
  display: flex;
  gap: 6px;
}

.m-drawer-input { flex: 1; min-width: 0; }

.m-drawer-source-btn {
  min-width: 40px;
  min-height: 40px;
  border-radius: 10px;
  border: 1px solid rgba(99, 102, 241, 0.35);
  background: rgba(99, 102, 241, 0.16);
  color: #c7d2fe;
  font-size: 1.05rem;
  font-weight: 700;
  cursor: pointer;
  flex-shrink: 0;
}

.m-drawer-source-btn.danger {
  border-color: rgba(239, 68, 68, 0.35);
  background: rgba(239, 68, 68, 0.12);
  color: #fca5a5;
}

.m-drawer-enter-active,
.m-drawer-leave-active { transition: opacity 0.2s ease; }
.m-drawer-enter-active .m-drawer-panel,
.m-drawer-leave-active .m-drawer-panel { transition: transform 0.22s cubic-bezier(0.22, 1, 0.36, 1); }
.m-drawer-enter-from,
.m-drawer-leave-to { opacity: 0; }
.m-drawer-enter-from .m-drawer-panel,
.m-drawer-leave-to .m-drawer-panel { transform: translateX(100%); }

@media (prefers-reduced-motion: reduce) {
  .m-drawer-enter-active,
  .m-drawer-leave-active,
  .m-drawer-enter-active .m-drawer-panel,
  .m-drawer-leave-active .m-drawer-panel { transition: none; }
}

@media (max-width: 768px) {
  .m-tabbar {
    position: fixed;
    left: 0;
    right: 0;
    bottom: 0;
    z-index: 90;
    display: grid;
    grid-template-columns: repeat(5, minmax(0, 1fr));
    align-items: stretch;
    padding: 4px 6px calc(4px + env(safe-area-inset-bottom));
    background: rgba(8, 13, 27, 0.9);
    backdrop-filter: blur(20px);
    -webkit-backdrop-filter: blur(20px);
    border-top: 1px solid rgba(148, 163, 184, 0.14);
    box-shadow: 0 -8px 28px rgba(0, 0, 0, 0.42);
  }

  .m-tab-btn {
    position: relative;
    display: flex;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    gap: 3px;
    min-height: 52px;
    padding: 4px 2px;
    border: 0;
    border-radius: 10px;
    background: transparent;
    color: #94a3b8;
    font-family: inherit;
    font-size: 11px;
    font-weight: 600;
    line-height: 1.1;
    cursor: pointer;
    transition: color 0.15s ease, transform 0.12s ease;
  }

  .m-tab-btn:active { transform: scale(0.95); }

  .m-tab-btn.active {
    color: #f8fafc;
  }

  .m-tab-btn.active svg { color: #818cf8; }

  .m-tab-btn.active::before {
    content: '';
    position: absolute;
    top: 0;
    left: 50%;
    transform: translateX(-50%);
    width: 24px;
    height: 2.5px;
    border-radius: 999px;
    background: linear-gradient(90deg, #6366f1, #38bdf8);
    box-shadow: 0 0 8px rgba(99, 102, 241, 0.7);
  }

  .m-tab-btn.has-secondary { color: #cbd5e1; }
  .m-tab-btn.has-secondary svg { color: #38bdf8; }

  .m-tab-icon-wrap {
    position: relative;
    display: inline-flex;
  }

  .m-tab-dot {
    position: absolute;
    top: -1px;
    right: -3px;
    width: 6px;
    height: 6px;
    border-radius: 999px;
    background: #38bdf8;
    box-shadow: 0 0 6px rgba(56, 189, 248, 0.85);
  }
}
</style>
