import { defineStore } from 'pinia'
import { login as apiLogin, login2fa as apiLogin2fa, register as apiRegister, logout as apiLogout, type RegisterPayload } from '@/api/auth'
import { getMe } from '@/api/user'
import { useSiteStore } from '@/stores/site'
import type { Role, UserInfo } from '@/api/types'

let inflightMePromise: Promise<void> | null = null

export const useAuthStore = defineStore('auth', {
  state: () => ({
    user: null as UserInfo | null,
    isInitialized: false,
    lastFetchedAt: 0,
  }),

  getters: {
    isLoggedIn: (s) => !!s.user,
    role: (s): Role | null => s.user?.role ?? null,
    // v5 起邮箱即身份（原 username 列已并入 email）
    email: (s) => s.user?.email ?? '',
    displayName: (s) => s.user?.email ?? '访客',
    avatarText: (s) => (s.user?.email?.[0] ?? '?').toUpperCase(),
  },

  actions: {
    applyUser(user: UserInfo) {
      this.user = user
      this.isInitialized = true
      this.lastFetchedAt = Date.now()
      // 订阅端点信息（subscribe_url/path）仅登录态下发，同步给 site store 供订阅页拼链接
      useSiteStore().applyMeInfo(user)
    },

    /** 登录：返回 'ok'（已签发）或 '2fa'（需二次验证）。turnstileToken 为人机验证 token（captcha 开启时必传）。 */
    async login(email: string, password: string, turnstileToken?: string): Promise<'ok' | '2fa'> {
      const { data } = await apiLogin(email, password, turnstileToken)
      if (data.code !== 0) throw new Error(data.message || '登录失败')
      if (data.data.twofa_required) return '2fa'
      this.applyUser(data.data.user!)
      return 'ok'
    },

    /** 2FA 二次验证：验证通过后签发完整令牌并写入用户信息。 */
    async verify2fa(code: string) {
      const { data } = await apiLogin2fa(code)
      if (data.code !== 0) throw new Error(data.message || '验证失败')
      this.applyUser(data.data.user!)
    },

    async register(payload: RegisterPayload) {
      const { data } = await apiRegister(payload)
      if (data.code !== 0) throw new Error(data.message || '注册失败')
      this.applyUser(data.data.user!)
    },

    /**
     * 拉取当前用户资料（刷新页面后恢复 user 信息）。
     * 传 maxAgeMs 时，若在窗口内刚拉取过则直接复用（避免首屏路由守卫与页面 onMounted 重复请求）；
     * 默认 maxAgeMs=0 始终强制拉取（支付/充值/重置订阅等写后刷新语义不变）。
     */
    async fetchMe(options?: { maxAgeMs?: number }) {
      const maxAgeMs = options?.maxAgeMs ?? 0
      if (maxAgeMs > 0 && this.user && Date.now() - this.lastFetchedAt < maxAgeMs) {
        return
      }
      if (inflightMePromise) return inflightMePromise

      const task = (async () => {
        try {
          const { data } = await getMe()
          if (data.code === 0) {
            // applyUser（而非直接赋值）：同步订阅端点信息（subscribe_url/path）给 site store，
            // 否则刷新后订阅链接回落 location.origin + /sub（站点配置丢失）
            this.applyUser(data.data)
          } else {
            this.user = null
            this.lastFetchedAt = 0
          }
        } catch {
          this.user = null
          this.lastFetchedAt = 0
        } finally {
          this.isInitialized = true
        }
      })()

      inflightMePromise = task
      void task.finally(() => {
        if (inflightMePromise === task) inflightMePromise = null
      })
      return task
    },

    async logout() {
      this.user = null
      this.isInitialized = true
      this.lastFetchedAt = 0
      try {
        await apiLogout()
      } catch {
        // ignore
      }
    },

    /** 按角色返回登录后首页。 */
    homePath(): string {
      return this.role === 'admin' ? '/admin/dashboard' : '/dashboard'
    },
  },
})
