export class ApiError extends Error {
  status: number

  constructor(message: string, status: number) {
    super(message)
    this.name = 'ApiError'
    this.status = status
  }
}

async function parseError(res: Response): Promise<string> {
  const contentType = res.headers.get('Content-Type') || ''
  if (contentType.includes('application/json')) {
    try {
      const data = (await res.json()) as { error?: string; message?: string }
      return data.error || data.message || `请求失败 (${res.status})`
    } catch {
      return `请求失败 (${res.status})`
    }
  }
  try {
    const text = await res.text()
    return text || `请求失败 (${res.status})`
  } catch {
    return `请求失败 (${res.status})`
  }
}

async function getJSON<T>(url: string, init?: RequestInit): Promise<T> {
  const res = await fetch(url, {
    ...init,
    headers: {
      Accept: 'application/json',
      ...(init?.headers || {}),
    },
    cache: 'no-store',
  })
  if (!res.ok) throw new ApiError(await parseError(res), res.status)
  return (await res.json()) as T
}

export interface PrepareDownloadResponse {
  download_url: string
}

export interface ImageInfoResponse {
  success: boolean
}

export interface Repository {
  repo_name?: string
  short_description?: string
  is_official?: boolean
  star_count?: number
  pull_count?: number
  namespace?: string
}

export interface SearchResponse {
  count: number
  results: Repository[]
}

export interface TagInfo {
  name: string
  last_updated?: string
  full_size?: number
  images?: Array<{
    architecture?: string
    os?: string
    variant?: string
    size?: number
  }>
}

export interface TagPageResult {
  tags: TagInfo[]
  has_more: boolean
}

export function prepareSingleDownload(params: {
  image: string
  platform?: string
  compressed: boolean
}) {
  const q = new URLSearchParams()
  q.set('image', params.image)
  q.set('mode', 'prepare')
  q.set('compressed', String(params.compressed))
  if (params.platform?.trim()) q.set('platform', params.platform.trim())
  return getJSON<PrepareDownloadResponse>(`/api/image/download?${q}`)
}

export function fetchImageInfo(image: string) {
  const q = new URLSearchParams({ image })
  return getJSON<ImageInfoResponse>(`/api/image/info?${q}`)
}

export function prepareBatchDownload(body: {
  images: string[]
  platform?: string
  useCompressedLayers: boolean
}) {
  return getJSON<PrepareDownloadResponse>('/api/image/batch?mode=prepare', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ ...body, platform: body.platform?.trim() || undefined }),
  })
}

export function searchImages(q: string, page: number, pageSize = 25) {
  const params = new URLSearchParams({
    q,
    page: String(page),
    page_size: String(pageSize),
  })
  return getJSON<SearchResponse>(`/api/search?${params}`)
}

export function fetchTags(namespace: string, name: string, page: number, pageSize = 100) {
  const params = new URLSearchParams({
    page: String(page),
    page_size: String(pageSize),
  })
  return getJSON<TagPageResult>(
    `/api/tags/${encodeURIComponent(namespace)}/${encodeURIComponent(name)}?${params}`,
  )
}

export interface NodeInfo {
  name: string
  url: string
}

export interface NodesResponse {
  current: string
  nodes: NodeInfo[]
}

export function fetchNodes() {
  return getJSON<NodesResponse>('/api/nodes')
}

export interface FriendLink {
  slug: string
  name: string
  url: string
  description?: string
  avatar?: string
}

export interface FriendsResponse {
  items: FriendLink[]
}

export interface Sponsor {
  slug: string
  name: string
  url: string
  logo?: string
  description?: string
  tier: number
}

export interface SponsorsResponse {
  items: Sponsor[]
}

export interface FeaturesResponse {
  friends: boolean
  sponsors: boolean
}

export function fetchFriends() {
  return getJSON<FriendsResponse>('/api/friends')
}

export function fetchSponsors() {
  return getJSON<SponsorsResponse>('/api/sponsors')
}

export function fetchFeatures() {
  return getJSON<FeaturesResponse>('/api/features')
}

export function triggerDownload(url: string) {
  const link = document.createElement('a')
  link.href = url
  link.style.display = 'none'
  document.body.appendChild(link)
  link.click()
  document.body.removeChild(link)
}

// ===================== 管理后台 =====================

// CSRF Token 由登录/改密响应下发，写请求统一通过 X-CSRF-Token 请求头携带
let adminCsrfToken = ''

export function setAdminCsrfToken(token: string) {
  adminCsrfToken = token
}

export function getAdminCsrfToken() {
  return adminCsrfToken
}

export interface AdminSessionResponse {
  enabled: boolean
  authenticated: boolean
  mustChangePassword?: boolean
}

export interface AdminMeResponse {
  username: string
  mustChangePassword: boolean
  csrfToken: string
  expiresAt: string
  remember?: boolean
}

export interface AdminLoginResponse {
  username: string
  mustChangePassword: boolean
  csrfToken: string
  expiresAt: string
  sessionHours: number
  rememberDays: number
}

export interface AdminChangePasswordResponse {
  ok: boolean
  warnings?: string[]
  csrfToken?: string
  expiresAt?: string
  envOverride?: boolean
}

export interface AdminRequestOptions extends RequestInit {
  /** 写请求自动携带 CSRF 头（默认 true） */
  withCsrf?: boolean
}

async function adminRequest<T>(url: string, init?: AdminRequestOptions): Promise<T> {
  const method = (init?.method || 'GET').toUpperCase()
  const headers: Record<string, string> = {
    Accept: 'application/json',
    ...((init?.headers as Record<string, string>) || {}),
  }
  if (init?.withCsrf !== false && method !== 'GET' && method !== 'HEAD' && adminCsrfToken) {
    headers['X-CSRF-Token'] = adminCsrfToken
  }
  if (init?.body && !headers['Content-Type']) {
    headers['Content-Type'] = 'application/json'
  }
  const res = await fetch(url, {
    ...init,
    headers,
    credentials: 'same-origin',
    cache: 'no-store',
  })
  if (!res.ok) throw new ApiError(await parseError(res), res.status)
  const contentType = res.headers.get('Content-Type') || ''
  if (contentType.includes('application/json')) return (await res.json()) as T
  return (await res.text()) as unknown as T
}

export function fetchAdminSession() {
  return adminRequest<AdminSessionResponse>('/api/admin/session')
}

export function adminLogin(username: string, password: string, remember: boolean) {
  return adminRequest<AdminLoginResponse>('/api/admin/login', {
    method: 'POST',
    withCsrf: false,
    body: JSON.stringify({ username, password, remember }),
  })
}

export function adminLogout() {
  return adminRequest<{ ok: boolean }>('/api/admin/logout', { method: 'POST' })
}

export function fetchAdminMe() {
  return adminRequest<AdminMeResponse>('/api/admin/me')
}

export function adminChangePassword(currentPassword: string, newPassword: string) {
  return adminRequest<AdminChangePasswordResponse>('/api/admin/password', {
    method: 'POST',
    body: JSON.stringify({ currentPassword, newPassword }),
  })
}

export interface AdminRateLimit {
  requestLimit: number
  periodHours: number
}

export interface AdminServer {
  host: string
  port: number
  /** 后端 ByteSize 通过 TextMarshaler 序列化为字符串（如 "2147483648"） */
  fileSize: string
  enableH2C: boolean
  enableFrontend: boolean
}

export interface AdminAccess {
  whiteList: string[]
  blackList: string[]
  proxy: string
}

export interface AdminTokenCache {
  enabled: boolean
  defaultTTL: string
}

export interface AdminFeed {
  enabled: boolean
  dataDir: string
}

export interface AdminSettings {
  enabled: boolean
  username: string
  sessionHours: number
  rememberDays: number
  mustChangePassword: boolean
  hasPassword: boolean
  envPasswordOverride: boolean
}

export interface AdminRegistryMapping {
  upstream: string
  authHost: string
  authType: string
  enabled: boolean
}

export interface AdminConfig {
  server: AdminServer
  rateLimit: AdminRateLimit
  security: AdminAccess
  access: AdminAccess
  download: { maxImages: number }
  registries: Record<string, AdminRegistryMapping>
  tokenCache: AdminTokenCache
  nodes: NodeInfo[]
  friends: AdminFeed
  sponsors: AdminFeed
  admin: AdminSettings
}

export interface AdminConfigUpdateResponse {
  ok: boolean
  warnings?: string[]
  config?: AdminConfig
}

export function fetchAdminConfig() {
  return adminRequest<AdminConfig>('/api/admin/config')
}

export function updateAdminConfig(patch: Record<string, unknown>) {
  return adminRequest<AdminConfigUpdateResponse>('/api/admin/config', {
    method: 'PUT',
    body: JSON.stringify(patch),
  })
}

export function reloadAdminConfig() {
  return adminRequest<AdminConfigUpdateResponse>('/api/admin/reload', { method: 'POST' })
}

export async function downloadAdminConfigExport() {
  const res = await fetch('/api/admin/export', {
    headers: { Accept: 'text/plain' },
    credentials: 'same-origin',
    cache: 'no-store',
  })
  if (!res.ok) throw new ApiError(await parseError(res), res.status)
  const blob = await res.blob()
  const url = URL.createObjectURL(blob)
  const link = document.createElement('a')
  link.href = url
  link.download = 'egithubapi-config.toml'
  document.body.appendChild(link)
  link.click()
  document.body.removeChild(link)
  URL.revokeObjectURL(url)
}

export interface AdminCacheStats {
  enabled: boolean
  ttl: string
  total: number
  live: number
  expired: number
}

export function fetchAdminCache() {
  return adminRequest<AdminCacheStats>('/api/admin/cache')
}

export function clearAdminCache() {
  return adminRequest<{ ok: boolean; removed: number }>('/api/admin/cache', { method: 'DELETE' })
}

export interface AdminRequestStats {
  total: number
  success: number
  clientError: number
  serverError: number
  blocked: number
  startedAt: string
  lastRequest: string
  byCategory: Record<string, number>
  topPaths: Array<{ path: string; count: number }>
  avgLatencyMs: number
}

export interface AdminDashboardResponse {
  version: string
  uptimeSeconds: number
  uptimeHuman: string
  startedAt: string
  now: string
  configPath: string
  adminEnabled: boolean
  mustChange: boolean
  activeSessions: number
  cache: { enabled: boolean; ttl: string; total: number; live: number; expired: number }
  requests: AdminRequestStats
  rateLimit: AdminRateLimit
  registries: number
  nodes: number
  friendsOn: boolean
  sponsorsOn: boolean
  proxyConfig: boolean
}

export function fetchAdminDashboard() {
  return adminRequest<AdminDashboardResponse>('/api/admin/dashboard')
}

export function resetAdminStats() {
  return adminRequest<{ ok: boolean }>('/api/admin/stats/reset', { method: 'POST' })
}

export type AdminContentKind = 'friends' | 'sponsors'

export interface AdminContentItem {
  slug: string
  name: string
  url: string
  description?: string
  avatar?: string
  logo?: string
  tier?: number
  updatedAt?: string
}

export interface AdminContentListResponse {
  kind: AdminContentKind
  enabled: boolean
  dataDir: string
  items: AdminContentItem[]
  warnings?: string[]
}

export function fetchAdminContent(kind: AdminContentKind) {
  return adminRequest<AdminContentListResponse>(`/api/admin/content/${kind}`)
}

export function createAdminContent(kind: AdminContentKind, item: AdminContentItem) {
  return adminRequest<{ ok: boolean; slug: string }>(`/api/admin/content/${kind}`, {
    method: 'POST',
    body: JSON.stringify(item),
  })
}

export function updateAdminContent(kind: AdminContentKind, slug: string, item: AdminContentItem) {
  return adminRequest<{ ok: boolean; slug: string }>(`/api/admin/content/${kind}/${encodeURIComponent(slug)}`, {
    method: 'PUT',
    body: JSON.stringify(item),
  })
}

export function deleteAdminContent(kind: AdminContentKind, slug: string) {
  return adminRequest<{ ok: boolean }>(`/api/admin/content/${kind}/${encodeURIComponent(slug)}`, {
    method: 'DELETE',
  })
}

export function updateAdminRegistries(registries: Record<string, AdminRegistryMapping>) {
  return adminRequest<{ ok: boolean; warnings?: string[]; registries: Record<string, AdminRegistryMapping> }>(
    '/api/admin/registries',
    { method: 'PUT', body: JSON.stringify({ registries }) },
  )
}
