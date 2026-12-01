import { defineStore } from 'pinia'
import { getPublicConfig, type PublicConfig } from '@/api/config'

let inflightConfigPromise: Promise<void> | null = null

export const useSiteStore = defineStore('site', {
  state: () => ({
    appName: window.__PANEL_SETTINGS__?.app_name || 'XrayPanel',
    appDescription: window.__PANEL_SETTINGS__?.app_description || '订阅与节点管理平台',
    logo: window.__PANEL_SETTINGS__?.logo || '',
    favicon: window.__PANEL_SETTINGS__?.favicon || '',
    stopRegister: window.__PANEL_SETTINGS__?.stop_register === '1',
    captchaEnable: false,
    turnstileSiteKey: '',
    // 订阅端点属登录态信息：公开面（window.__PANEL_SETTINGS__）不下发，登录后由 /user/me 填充
    subscribeUrl: '',
    subscribePath: '',
    isLoaded: false,
  }),

  actions: {
    async fetchConfig(force = false) {
      if (this.isLoaded && !force) return
      if (inflightConfigPromise && !force) return inflightConfigPromise

      const task: Promise<void> = (async () => {
        try {
          const { data } = await getPublicConfig()
          if (data.code === 0) {
            this.applyConfig(data.data)
          }
        } catch {
          // ignore
        } finally {
          this.isLoaded = true
        }
      })()

      inflightConfigPromise = task
      void task.finally(() => {
        if (inflightConfigPromise === task) {
          inflightConfigPromise = null
        }
      })
      return task
    },

    /** 登录态填充订阅端点信息（来源 /user/me；公开面不携带该信息）。 */
    applyMeInfo(user: { subscribe_url?: string; subscribe_path?: string }) {
      if (user.subscribe_url !== undefined) this.subscribeUrl = user.subscribe_url || ''
      if (user.subscribe_path !== undefined) this.subscribePath = user.subscribe_path || ''
    },

    applyConfig(cfg: Partial<PublicConfig>) {
      if (cfg.app_name !== undefined) this.appName = cfg.app_name || 'XrayPanel'
      if (cfg.app_description !== undefined) this.appDescription = cfg.app_description || '订阅与节点管理平台'
      if (cfg.logo !== undefined) this.logo = cfg.logo || ''
      if (cfg.favicon !== undefined) this.favicon = cfg.favicon || ''
      if (cfg.stop_register !== undefined) this.stopRegister = !!cfg.stop_register
      if (cfg.captcha_enable !== undefined) this.captchaEnable = !!cfg.captcha_enable
      if (cfg.turnstile_site_key !== undefined) this.turnstileSiteKey = cfg.turnstile_site_key || ''

      // 同步更新网页 Favicon
      if (this.favicon) {
        let link = document.querySelector("link[rel~='icon']") as HTMLLinkElement | null
        if (!link) {
          link = document.createElement('link')
          link.rel = 'icon'
          document.head.appendChild(link)
        }
        link.href = this.favicon
      }
    },
  },
})
