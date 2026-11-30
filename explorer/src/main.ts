import { createApp } from 'vue'
import { loadLocal20Network } from './local20Network'
import i18n from './i18n'
import { installTooltip } from './tooltip'
import './style.css'
import '../style.css'

installTooltip()
void loadLocal20Network().then(async () => {
  const { default: App } = await import('./App.vue')
  createApp(App).use(i18n).mount('#app')
})

