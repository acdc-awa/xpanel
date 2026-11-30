import { http } from './http'
import type { ApiResp } from './types'

export interface MediaItem {
  filename: string
  name: string
  url: string
  ext: string
  mime: string
  size: number
  width: number
  height: number
  created_at: string
}

export interface MediaListResult {
  items: MediaItem[]
  total_count: number
  total_bytes: number
  max_total_bytes: number
  max_file_bytes: number
}

export interface MediaUploadResult {
  item: MediaItem
  deduplicated: boolean
}

export function listMedia() {
  return http.get<ApiResp<MediaListResult>>('/admin/media')
}

export function uploadMedia(file: Blob, filename = 'image.png', name = '') {
  const fd = new FormData()
  fd.append('file', file, filename)
  const trimmed = name.trim()
  if (trimmed) {
    fd.append('name', trimmed)
  }
  return http.post<ApiResp<MediaUploadResult>>('/admin/media/upload', fd, { timeout: 60000 })
}

export function renameMedia(filename: string, name: string) {
  return http.patch<ApiResp<MediaItem>>(
    `/admin/media/${encodeURIComponent(filename)}`,
    { name: name.trim() },
  )
}

export function deleteMedia(filename: string) {
  return http.delete<ApiResp<{ deleted: boolean; filename: string }>>(
    `/admin/media/${encodeURIComponent(filename)}`,
  )
}
