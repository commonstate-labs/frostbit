import { createApp } from 'vue'
import { loadLocal20Network } from './local20Network'
import i18n, { ensureLocaleLoaded, initialLocale } from './i18n'
import { installTooltip } from './tooltip'
import './style.css'
import '../style.css'

installTooltip()
void loadLocal20Network()
void Promise.all([ensureLocaleLoaded(initialLocale), import('./App.vue')]).then(([, { default: App }]) => {
  createApp(App).use(i18n).mount('#app')
})

