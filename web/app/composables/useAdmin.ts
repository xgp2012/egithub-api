import {
  adminLogin,
  adminLogout,
  fetchAdminSession,
  setAdminCsrfToken,
  type AdminSessionResponse,
} from '~/utils/api'
import { errorMessage } from '~/utils/format'

export interface AdminState {
  checked: boolean
  enabled: boolean
  authenticated: boolean
  mustChangePassword: boolean
  username: string
  /** 会话探测失败原因，供登录页展示（避免静默跳转） */
  error: string
}

const EMPTY_STATE: AdminState = {
  checked: false,
  enabled: true,
  authenticated: false,
  mustChangePassword: false,
  username: '',
  error: '',
}

export function useAdmin() {
  // useState 跨管理页面共享登录态；SSR 关闭，仅客户端使用
  const state = useState<AdminState>('admin-state', () => ({ ...EMPTY_STATE }))

  async function refresh(): Promise<AdminState> {
    try {
      const res: AdminSessionResponse = await fetchAdminSession()
      state.value = {
        checked: true,
        enabled: !!res.enabled,
        authenticated: !!res.authenticated,
        mustChangePassword: !!res.mustChangePassword,
        username: res.authenticated ? state.value.username : '',
        error: '',
      }
    } catch (e) {
      state.value = { ...EMPTY_STATE, checked: true, error: errorMessage(e, '检查登录状态失败') }
    }
    return state.value
  }

  async function login(username: string, password: string, remember: boolean) {
    const res = await adminLogin(username, password, remember)
    setAdminCsrfToken(res.csrfToken || '')
    state.value = {
      checked: true,
      enabled: true,
      authenticated: true,
      mustChangePassword: !!res.mustChangePassword,
      username: res.username || '',
      error: '',
    }
    return res
  }

  async function logout() {
    try {
      await adminLogout()
    } catch {
      // 会话可能已失效，忽略登出错误
    }
    setAdminCsrfToken('')
    state.value = { checked: true, enabled: true, authenticated: false, mustChangePassword: false, username: '', error: '' }
  }

  function markPasswordChanged(username: string) {
    state.value = {
      checked: true,
      enabled: true,
      authenticated: true,
      mustChangePassword: false,
      username,
      error: '',
    }
  }

  return { state, refresh, login, logout, markPasswordChanged }
}
