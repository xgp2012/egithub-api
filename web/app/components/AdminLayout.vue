<script setup lang="ts">
import {
  Activity,
  Container,
  Database,
  ExternalLink,
  FileText,
  HeartHandshake,
  LayoutDashboard,
  Link2,
  LogOut,
  Menu,
  Moon,
  Settings,
  Sun,
  X,
  Zap,
} from 'lucide-vue-next'
import Button from 'fuxsto-design/button'
import { Message } from 'fuxsto-design/message'

useHead({ title: '管理后台 · EGithubAPI' })

const { state, logout } = useAdmin()
const { isDark, init, toggle } = useTheme()
const route = useRoute()
const router = useRouter()

const navItems = [
  { to: '/admin', label: '仪表盘', icon: LayoutDashboard, exact: true },
  { to: '/admin/config', label: '核心配置', icon: Settings, exact: false },
  { to: '/admin/registries', label: 'Registry 映射', icon: Database, exact: false },
  { to: '/admin/friends', label: '友情链接', icon: Link2, exact: false },
  { to: '/admin/sponsors', label: '赞助商', icon: HeartHandshake, exact: false },
  { to: '/admin/cache', label: '缓存管理', icon: Activity, exact: false },
] as const

const menuOpen = ref(false)

function isActive(item: { to: string; exact: boolean }) {
  return item.exact ? route.path === item.to : route.path === item.to || route.path.startsWith(item.to + '/')
}

async function onLogout() {
  await logout()
  Message.success('已退出登录')
  await router.push('/admin/login')
}

onMounted(() => {
  init()
})
</script>

<template>
  <div class="shell-atmosphere flex min-h-screen flex-col text-foreground">
    <!-- 顶栏（移动端） -->
    <header class="sticky top-0 z-50 border-b border-border/50 bg-background/70 backdrop-blur-xl md:hidden">
      <div class="flex h-16 items-center justify-between px-4">
        <NuxtLink to="/admin" class="flex items-center gap-2.5 font-semibold">
          <span class="brand-mark flex size-8 items-center justify-center rounded-lg">
            <Zap class="size-4" />
          </span>
          <span>管理后台</span>
        </NuxtLink>
        <div class="flex items-center gap-1">
          <Button
            variant="ghost"
            size="sm"
            class="!rounded-full !px-2"
            :aria-label="isDark ? '切换到浅色模式' : '切换到深色模式'"
            @click="toggle"
          >
            <Sun v-if="isDark" class="size-4" />
            <Moon v-else class="size-4" />
          </Button>
          <Button
            variant="ghost"
            size="sm"
            class="!rounded-full !px-2"
            aria-label="菜单"
            @click="menuOpen = !menuOpen"
          >
            <X v-if="menuOpen" class="size-4" />
            <Menu v-else class="size-4" />
          </Button>
        </div>
      </div>
      <Transition name="menu">
        <nav v-if="menuOpen" class="space-y-1 border-t border-border px-4 py-3">
          <NuxtLink
            v-for="item in navItems"
            :key="item.to"
            :to="item.to"
            class="flex items-center gap-2.5 rounded-lg px-3 py-2 text-sm transition-colors"
            :class="isActive(item) ? 'bg-primary text-primary-foreground' : 'text-muted-foreground hover:bg-accent hover:text-foreground'"
            @click="menuOpen = false"
          >
            <component :is="item.icon" class="size-4" />
            {{ item.label }}
          </NuxtLink>
          <button
            class="flex w-full items-center gap-2.5 rounded-lg px-3 py-2 text-sm text-muted-foreground hover:bg-accent hover:text-foreground"
            @click="onLogout"
          >
            <LogOut class="size-4" />
            退出登录
          </button>
        </nav>
      </Transition>
    </header>

    <div class="mx-auto flex w-full max-w-[1400px] flex-1">
      <!-- 侧边栏（桌面端） -->
      <aside class="sticky top-0 hidden h-screen w-60 shrink-0 flex-col border-r border-border/60 bg-background/40 px-4 py-6 backdrop-blur-sm md:flex">
        <NuxtLink to="/admin" class="mb-8 flex items-center gap-2.5 px-2 text-lg font-semibold tracking-tight">
          <span class="brand-mark flex size-9 items-center justify-center rounded-lg">
            <Zap class="size-[18px]" />
          </span>
          <span>管理后台</span>
        </NuxtLink>

        <nav class="flex flex-1 flex-col gap-1">
          <NuxtLink
            v-for="item in navItems"
            :key="item.to"
            :to="item.to"
            class="flex items-center gap-2.5 rounded-lg px-3 py-2 text-sm font-medium transition-colors"
            :class="isActive(item) ? 'bg-primary text-primary-foreground' : 'text-muted-foreground hover:bg-accent hover:text-foreground'"
          >
            <component :is="item.icon" class="size-4" />
            {{ item.label }}
          </NuxtLink>
        </nav>

        <div class="mt-6 space-y-3 border-t border-border/60 pt-4">
          <div class="flex items-center justify-between px-2">
            <span class="truncate text-sm text-muted-foreground">{{ state.username || '管理员' }}</span>
            <Button
              variant="ghost"
              size="sm"
              class="!rounded-full !px-2"
              :aria-label="isDark ? '切换到浅色模式' : '切换到深色模式'"
              @click="toggle"
            >
              <Sun v-if="isDark" class="size-4" />
              <Moon v-else class="size-4" />
            </Button>
          </div>
          <NuxtLink
            to="/"
            target="_blank"
            class="flex items-center gap-2 rounded-lg px-3 py-2 text-sm text-muted-foreground hover:bg-accent hover:text-foreground"
          >
            <ExternalLink class="size-4" />
            访问前台
          </NuxtLink>
          <button
            class="flex w-full items-center gap-2 rounded-lg px-3 py-2 text-sm text-muted-foreground hover:bg-accent hover:text-foreground"
            @click="onLogout"
          >
            <LogOut class="size-4" />
            退出登录
          </button>
        </div>
      </aside>

      <main class="min-w-0 flex-1 px-4 py-6 sm:px-8 sm:py-8">
        <slot />
      </main>
    </div>
  </div>
</template>
