import { onMounted, ref } from 'vue'

/**
 * 管理页面通用的登录守卫：
 *  - 首次进入时向 /api/admin/session 探测会话；
 *  - 未登录跳转 /admin/login；
 *  - 仍在使用默认密码时跳转 /admin/force-password（强制改密页）。
 * 返回 ready 表示可以安全渲染页面内容。
 */
export function useAdminGuard() {
  const { state, refresh, markPasswordChanged } = useAdmin()
  const router = useRouter()
  const ready = ref(false)

  async function guard() {
    const s = state.value.checked ? state.value : await refresh()
    if (!s.enabled) {
      await router.replace('/admin/login')
      return
    }
    if (!s.authenticated) {
      await router.replace('/admin/login')
      return
    }
    if (s.mustChangePassword) {
      await router.replace('/admin/force-password')
      return
    }
    ready.value = true
  }

  onMounted(() => {
    guard()
  })

  return { ready, state, refresh, markPasswordChanged }
}
