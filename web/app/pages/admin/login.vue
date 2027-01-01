<script setup lang="ts">
import { ref } from 'vue'
import { Lock, ShieldCheck, User, Zap } from 'lucide-vue-next'
import Button from 'fuxsto-design/button'
import Input from 'fuxsto-design/input'
import Alert from 'fuxsto-design/alert'
import { Message } from 'fuxsto-design/message'
import { errorMessage } from '~/utils/format'

useHead({ title: '管理员登录 · EGithubAPI' })

const { state, refresh, login } = useAdmin()
const router = useRouter()

const username = ref('')
const password = ref('')
const remember = ref(false)
const loading = ref(false)
const error = ref('')
const checking = ref(true)

onMounted(async () => {
  // 已登录直接进入后台；未登录保留在登录页
  const s = await refresh()
  checking.value = false
  if (s.enabled && s.authenticated) {
    await router.replace(s.mustChangePassword ? '/admin/force-password' : '/admin')
  }
})

async function onSubmit() {
  error.value = ''
  const name = (username.value || '').trim()
  if (!name) {
    error.value = '请输入用户名'
    return
  }
  if (!password.value) {
    error.value = '请输入密码'
    return
  }
  loading.value = true
  try {
    const res = await login(name, password.value, remember.value)
    Message.success('登录成功')
    await router.replace(res.mustChangePassword ? '/admin/force-password' : '/admin')
  } catch (e) {
    error.value = errorMessage(e, '登录失败')
  } finally {
    loading.value = false
  }
}
</script>

<template>
  <div class="shell-atmosphere flex min-h-screen items-center justify-center px-4 py-10 text-foreground">
    <div class="w-full max-w-sm">
      <div class="mb-8 flex flex-col items-center gap-3 text-center">
        <span class="brand-mark flex size-12 items-center justify-center rounded-xl">
          <Zap class="size-6" />
        </span>
        <div>
          <h1 class="text-xl font-semibold tracking-tight">EGithubAPI 管理后台</h1>
          <p class="mt-1 text-sm text-muted-foreground">请使用管理员账号登录</p>
        </div>
      </div>

      <div class="rounded-2xl border border-border/70 bg-background/60 p-6 shadow-sm backdrop-blur-sm">
        <div v-if="state.error" class="mb-4">
          <Alert type="error" :title="state.error" />
        </div>

        <div v-if="checking" class="py-6 text-center text-sm text-muted-foreground">正在检查登录状态…</div>

        <template v-else-if="!state.enabled">
          <Alert
            type="warning"
            title="管理后台未启用"
            description="管理员已在服务端关闭管理后台（[admin].enabled = false）。"
          />
        </template>

        <form v-else class="space-y-4" @submit.prevent="onSubmit">
          <Alert v-if="error" type="error" :title="error" />

          <div class="space-y-1.5">
            <label class="text-sm font-medium" for="admin-username">用户名</label>
            <Input
              id="admin-username"
              v-model="username"
              placeholder="admin"
              autocomplete="username"
              :prefix-icon="User"
            />
          </div>

          <div class="space-y-1.5">
            <label class="text-sm font-medium" for="admin-password">密码</label>
            <Input
              id="admin-password"
              v-model="password"
              type="password"
              placeholder="请输入密码"
              autocomplete="current-password"
              :prefix-icon="Lock"
            />
          </div>

          <label class="flex cursor-pointer items-center gap-2 text-sm text-muted-foreground">
            <input v-model="remember" type="checkbox" class="size-4 accent-primary" />
            记住我（7 天内免登录）
          </label>

          <Button type="submit" variant="primary" class="w-full" :loading="loading">
            <ShieldCheck class="size-4" />
            登录
          </Button>

          <p class="text-center text-xs text-muted-foreground">
            默认账号 admin / admin，首次登录后必须修改密码
          </p>
        </form>
      </div>

      <p class="mt-6 text-center text-xs text-muted-foreground">
        <NuxtLink to="/" class="underline-offset-4 hover:underline">← 返回前台首页</NuxtLink>
      </p>
    </div>
  </div>
</template>
