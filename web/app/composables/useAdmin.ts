import {
  adminLogin,
  adminLogout,
  fetchAdminSession,
  setAdminCsrfToken,
  type AdminSessionResponse,
} from '~/utils/api'

export interface AdminState {
  checked: boolean
  enabled: boolean
  authenticated: boolean
  mustChangePassword: boolean
  username: string
}

const EMPTY_STATE: AdminState = {
  checked: false,
  enabled: true,
  authenticated: false,
  mustChangePassword: false,
  username: '',
}

export function useAdmin() {
  // useState 跨管理页面共享登录态；SSR 关闭，仅客户端使用
  const state = useState<AdminState>('admin-state', () => ({ ...EMPTY_STATE }))

  async function refresh(): Promise<AdminState> {
    try {
      const res: AdminSessionResponse = await fetchAdminSession()
      state.value = {
        checked: true,
        enabled: res.enabled,
        authenticated: res.authenticated,
        mustChangePassword: !!res.mustChangePassword,
        username: res.authenticated ? state.value.username : '',
      }
    } catch {
      state.value = { ...EMPTY_STATE, checked: true }
    }
    return state.value
  }

  async function login(username: string, password: string, remember: boolean) {
    const res = await adminLogin(username, password, remember)
    setAdminCsrfToken(res.csrfToken)
    state.value = {
      checked: true,
      enabled: true,
      authenticated: true,
      mustChangePassword: res.mustChangePassword,
      username: res.username,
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
    state.value = { checked: true, enabled: true, authenticated: false, mustChangePassword: false, username: '' }
  }

  function markPasswordChanged(username: string) {
    state.value = {
      checked: true,
      enabled: true,
      authenticated: true,
      mustChangePassword: false,
      username,
    }
  }

  return { state, refresh, login, logout, markPasswordChanged }
}
