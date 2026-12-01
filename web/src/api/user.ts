import { http } from './http'
import type { ApiResp, UserInfo, NoticeItem, UserNotificationsResult } from './types'

export function getMe() {
  return http.get<ApiResp<UserInfo>>('/user/me')
}

// 自动续费双开关（到期 / 流量耗尽；触发即按现有购买语义扣费重购）
export function setAutoRenew(payload: { auto_renew_expire?: boolean; auto_renew_exhaust?: boolean }) {
  return http.post<ApiResp<{ ok: boolean }>>('/user/auto-renew', payload)
}

export function changePassword(oldPassword: string, newPassword: string) {
  return http.post<ApiResp<{ ok: boolean }>>('/user/password', {
    old_password: oldPassword,
    new_password: newPassword,
  })
}

// ---- TOTP 2FA（2026-08-14 方向③）----

export interface TwoFASetupResult {
  secret: string
  otpauth_url: string
}

export function setup2FA() {
  return http.post<ApiResp<TwoFASetupResult>>('/user/2fa/setup')
}

export function confirm2FA(secret: string, code: string) {
  return http.post<ApiResp<{ backup_codes: string[] }>>('/user/2fa/confirm', { secret, code })
}

export function disable2FA(payload: { code?: string; password?: string }) {
  return http.post<ApiResp<{ ok: boolean }>>('/user/2fa/disable', payload)
}

export function resetSubscribeToken() {
  return http.post<ApiResp<{ subscribe_token: string }>>('/user/subscribe/reset')
}

// ---- 用户端节点可用性（J15）----

export interface MyServerItem {
  id: number
  name: string
  public_name?: string
  location: string
  online: boolean
  last_seen_at: string | null
}

export function getMyServers() {
  return http.get<ApiResp<{ items: MyServerItem[] }>>('/user/servers')
}

// ---- 用户端公告（方向 2）----

export function getUserNotices() {
  return http.get<ApiResp<NoticeItem[]>>('/user/notices')
}

// ---- 用户端通知收件箱 ----

export const USER_NOTIF_REFRESH_EVENT = 'xpanel:user-notifications-refresh'

export function getUserNotifications() {
  return http.get<ApiResp<UserNotificationsResult>>('/user/notifications')
}

export function markUserNotificationRead(key: string) {
  return http.post<ApiResp<{ read: boolean }>>(`/user/notifications/${encodeURIComponent(key)}/read`)
}

export function markAllUserNotificationsRead() {
  return http.post<ApiResp<{ marked: number }>>('/user/notifications/read-all')
}

export function deleteUserNotification(key: string) {
  return http.delete<ApiResp<{ deleted: boolean }>>(`/user/notifications/${encodeURIComponent(key)}`)
}

export function clearReadUserNotifications(scope: 'all' | 'system' | 'notice' = 'all') {
  return http.post<ApiResp<{ deleted: number }>>('/user/notifications/clear-read', { scope })
}
