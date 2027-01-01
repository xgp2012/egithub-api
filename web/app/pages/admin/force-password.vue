<script setup lang="ts">
import { ref } from 'vue'
import { KeyRound, ShieldAlert, Zap } from 'lucide-vue-next'
import Button from 'fuxsto-design/button'
import Input from 'fuxsto-design/input'
import Alert from 'fuxsto-design/alert'
import { Message } from 'fuxsto-design/message'
import { adminChangePassword, setAdminCsrfToken } from '~/utils/api'
import { errorMessage } from '~/utils/format'

useHead({ title: '修改初始密码 · EGithubAPI' })

const { state, refresh, logout, markPasswordChanged } = useAdmin()
const router = useRouter()

const currentPassword = ref('')
const newPassword = ref('')
const confirmPassword = ref('')
const loading = ref(false)
const error = ref('')
const checking = ref(true)
const envOverride = ref(false)

onMounted(async () => {
  const s = await refresh()
  checking.value = false
  if (!s.enabled || !s.authenticated) {
    await router.replace('/admin/login')
    return
  }
  if (!s.mustChangePassword) {
    await router.replace('/admin')
  }
})

function validate(): string {
  if (!currentPassword.value) return '请输入当前密码'
  if (newPassword.value.length < 8) return '新密码至少需要 8 个字符'
  if (!/[a-zA-Z]/.test(newPassword.value) || !/\d/.test(newPassword.value)) {
    return '新密码需同时包含字母和数字'
  }
  if (newPassword.value !== confirmPassword.value) return '两次输入的新密码不一致'
  if (newPassword.value === currentPassword.value) return '新密码不能与当前密码相同'
  return ''
}

async function onSubmit() {
  error.value = ''
  const msg = validate()
  if (msg) {
    error.value = msg
    return
  }
  loading.value = true
  try {
    const res = await adminChangePassword(currentPassword.value, newPassword.value)
    if (res.csrfToken) setAdminCsrfToken(res.csrfToken)
    envOverride.value = !!res.envOverride
    markPasswordChanged(state.value.username)
    Message.success('密码已修改')
    if (!res.envOverride) {
      await router.replace('/admin')
    }
  } catch (e) {
    error.value = errorMessage(e, '修改密码失败')
  } finally {
    loading.value = false
  }
}

async function onLogout() {
  await logout()
  await router.replace('/admin/login')
}
</script>

<template>
  <div class="shell-atmosphere flex min-h-screen items-center justify-center px-4 py-10 text-foreground">
    <div class="w-full max-w-md">
      <div class="mb-8 flex flex-col items-center gap-3 text-center">
        <span class="brand-mark flex size-12 items-center justify-center rounded-xl">
          <ShieldAlert class="size-6" />
        </span>
        <div>
          <h1 class="text-xl font-semibold tracking-tight">首次登录请修改默认密码</h1>
          <p class="mt-1 text-sm text-muted-foreground">
            当前仍在使用默认凭据 admin / admin，为保障服务安全必须修改密码后才能进入后台。
          </p>
        </div>
      </div>

      <div class="rounded-2xl border border-border/70 bg-background/60 p-6 shadow-sm backdrop-blur-sm">
        <div v-if="checking" class="py-6 text-center text-sm text-muted-foreground">正在检查登录状态…</div>

        <Alert
          v-else-if="envOverride"
          type="warning"
          title="密码已修改，但环境变量 ADMIN_PASSWORD 仍在生效"
          description="当前密码由环境变量 ADMIN_PASSWORD 覆盖，请移除或更新该环境变量后重启服务。"
        >
          <template #extra>
            <div class="mt-3 flex gap-2">
              <Button variant="primary" size="sm" @click="router.replace('/admin')">仍然进入后台</Button>
              <Button variant="outline" size="sm" @click="onLogout">退出登录</Button>
            </div>
          </template>
        </Alert>

        <form v-else class="space-y-4" @submit.prevent="onSubmit">
          <Alert v-if="error" type="error" :title="error" />

          <div class="space-y-1.5">
            <label class="text-sm font-medium" for="current-password">当前密码</label>
            <Input
              id="current-password"
              v-model="currentPassword"
              type="password"
              placeholder="默认密码为 admin"
              autocomplete="current-password"
            />
          </div>

          <div class="space-y-1.5">
            <label class="text-sm font-medium" for="new-password">新密码</label>
            <Input
              id="new-password"
              v-model="newPassword"
              type="password"
              placeholder="至少 8 位，需包含字母和数字"
              autocomplete="new-password"
            />
          </div>

          <div class="space-y-1.5">
            <label class="text-sm font-medium" for="confirm-password">确认新密码</label>
            <Input
              id="confirm-password"
              v-model="confirmPassword"
              type="password"
              placeholder="再次输入新密码"
              autocomplete="new-password"
            />
          </div>

          <Button type="submit" variant="primary" class="w-full" :loading="loading">
            <KeyRound class="size-4" />
            修改密码并进入后台
          </Button>

          <div class="flex items-center justify-between text-xs text-muted-foreground">
            <span>修改后密码以 bcrypt 哈希写回 config.toml</span>
            <button type="button" class="underline-offset-4 hover:underline" @click="onLogout">退出登录</button>
          </div>
        </form>
      </div>
    </div>
  </div>
</template>
