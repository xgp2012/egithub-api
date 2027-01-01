<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import {
  Activity,
  CheckCircle2,
  Clock,
  Database,
  Globe,
  RefreshCw,
  Server,
  ShieldAlert,
  TrendingUp,
  XCircle,
  Zap,
} from 'lucide-vue-next'
import Button from 'fuxsto-design/button'
import Card from 'fuxsto-design/card'
import Alert from 'fuxsto-design/alert'
import Skeleton from 'fuxsto-design/skeleton'
import { Message } from 'fuxsto-design/message'
import {
  fetchAdminDashboard,
  resetAdminStats,
  type AdminDashboardResponse,
} from '~/utils/api'
import { errorMessage } from '~/utils/format'

const { ready } = useAdminGuard()

const data = ref<AdminDashboardResponse | null>(null)
const loading = ref(true)
const error = ref('')
const refreshing = ref(false)

const categoryLabels: Record<string, string> = {
  health: '健康检查',
  docker: 'Docker 镜像代理',
  image_tar: '离线镜像打包',
  search: '镜像搜索',
  admin: '管理后台',
  api: '其它 API',
  static: '静态资源',
  frontend: '前端页面',
  proxy: 'GitHub / HF 代理',
}

const categoryEntries = computed(() => {
  if (!data.value) return []
  return Object.entries(data.value.requests.byCategory)
    .map(([key, count]) => ({ key, label: categoryLabels[key] || key, count }))
    .sort((a, b) => b.count - a.count)
})

const maxCategoryCount = computed(() =>
  Math.max(1, ...categoryEntries.value.map((e) => e.count)),
)

const successRate = computed(() => {
  const r = data.value?.requests
  if (!r || r.total === 0) return '—'
  return `${((r.success / r.total) * 100).toFixed(1)}%`
})

// 仪表盘字段层级较深，逐项兜底避免个别字段缺失导致模板渲染崩溃
function normalizeDashboard(res: AdminDashboardResponse): AdminDashboardResponse {
  const requests = res?.requests
  const cache = res?.cache
  const rateLimit = res?.rateLimit
  return {
    ...res,
    requests: {
      total: requests?.total ?? 0,
      success: requests?.success ?? 0,
      clientError: requests?.clientError ?? 0,
      serverError: requests?.serverError ?? 0,
      blocked: requests?.blocked ?? 0,
      startedAt: requests?.startedAt ?? '',
      lastRequest: requests?.lastRequest ?? '',
      byCategory: requests?.byCategory ?? {},
      topPaths: requests?.topPaths ?? [],
      avgLatencyMs: requests?.avgLatencyMs ?? 0,
    },
    cache: {
      enabled: cache?.enabled ?? false,
      ttl: cache?.ttl ?? '',
      total: cache?.total ?? 0,
      live: cache?.live ?? 0,
      expired: cache?.expired ?? 0,
    },
    rateLimit: {
      requestLimit: rateLimit?.requestLimit ?? 0,
      periodHours: rateLimit?.periodHours ?? 0,
    },
  }
}

async function load(silent = false) {
  if (silent) refreshing.value = true
  else loading.value = true
  error.value = ''
  try {
    data.value = normalizeDashboard(await fetchAdminDashboard())
  } catch (e) {
    error.value = errorMessage(e, '加载仪表盘失败')
  } finally {
    loading.value = false
    refreshing.value = false
  }
}

async function onResetStats() {
  try {
    await resetAdminStats()
    Message.success('请求统计已重置')
    await load(true)
  } catch (e) {
    Message.error(errorMessage(e, '重置失败'))
  }
}

function formatTime(value?: string) {
  if (!value) return '—'
  const d = new Date(value)
  if (Number.isNaN(d.getTime())) return '—'
  return d.toLocaleString()
}

onMounted(() => {
  if (ready.value) load()
})

watch(ready, (v) => {
  if (v) load()
})
</script>

<template>
  <div class="space-y-6">
    <div class="flex flex-wrap items-end justify-between gap-3">
      <div>
        <h1 class="text-2xl font-semibold tracking-tight">仪表盘</h1>
        <p class="mt-1 text-sm text-muted-foreground">服务运行状态、请求统计与缓存概览</p>
      </div>
      <div class="flex gap-2">
        <Button variant="outline" size="sm" :loading="refreshing" @click="load(true)">
          <RefreshCw class="size-4" />
          刷新
        </Button>
        <Button variant="outline" size="sm" @click="onResetStats">
          <Zap class="size-4" />
          重置统计
        </Button>
      </div>
    </div>

    <Alert v-if="error" type="error" :title="error" />

    <div v-if="loading" class="space-y-4">
      <Skeleton :rows="3" :height="96" round />
      <Skeleton :rows="4" :height="64" round />
    </div>

    <template v-else-if="data">
      <Alert
        v-if="data.mustChange"
        type="warning"
        title="正在使用默认密码"
        description="请尽快在「核心配置 → 安全」中修改管理员密码。"
      />

      <!-- 关键指标 -->
      <div class="grid gap-4 sm:grid-cols-2 xl:grid-cols-4">
        <Card class="p-4">
          <div class="flex items-center gap-3">
            <span class="flex size-10 items-center justify-center rounded-lg bg-primary/10 text-primary">
              <Server class="size-5" />
            </span>
            <div class="min-w-0">
              <div class="text-xs text-muted-foreground">版本号</div>
              <div class="truncate text-lg font-semibold">{{ data.version }}</div>
            </div>
          </div>
        </Card>
        <Card class="p-4">
          <div class="flex items-center gap-3">
            <span class="flex size-10 items-center justify-center rounded-lg bg-primary/10 text-primary">
              <Clock class="size-5" />
            </span>
            <div class="min-w-0">
              <div class="text-xs text-muted-foreground">运行时长</div>
              <div class="truncate text-lg font-semibold">{{ data.uptimeHuman }}</div>
            </div>
          </div>
        </Card>
        <Card class="p-4">
          <div class="flex items-center gap-3">
            <span class="flex size-10 items-center justify-center rounded-lg bg-primary/10 text-primary">
              <Activity class="size-5" />
            </span>
            <div class="min-w-0">
              <div class="text-xs text-muted-foreground">累计请求</div>
              <div class="truncate text-lg font-semibold">{{ data.requests.total }}</div>
            </div>
          </div>
        </Card>
        <Card class="p-4">
          <div class="flex items-center gap-3">
            <span class="flex size-10 items-center justify-center rounded-lg bg-primary/10 text-primary">
              <Database class="size-5" />
            </span>
            <div class="min-w-0">
              <div class="text-xs text-muted-foreground">缓存条目</div>
              <div class="truncate text-lg font-semibold">
                {{ data.cache.live }} <span class="text-xs font-normal text-muted-foreground">/ 共 {{ data.cache.total }}</span>
              </div>
            </div>
          </div>
        </Card>
      </div>

      <!-- 请求统计 -->
      <Card class="p-5">
        <div class="mb-4 flex items-center justify-between">
          <h2 class="flex items-center gap-2 font-semibold">
            <TrendingUp class="size-4" />
            请求统计
          </h2>
          <span class="text-xs text-muted-foreground">自 {{ formatTime(data.requests.startedAt) }} 起</span>
        </div>

        <div class="grid gap-3 sm:grid-cols-2 lg:grid-cols-5">
          <div class="rounded-lg border border-border/60 p-3">
            <div class="text-xs text-muted-foreground">总请求</div>
            <div class="mt-1 text-xl font-semibold">{{ data.requests.total }}</div>
          </div>
          <div class="rounded-lg border border-border/60 p-3">
            <div class="flex items-center gap-1 text-xs text-muted-foreground">
              <CheckCircle2 class="size-3.5 text-emerald-500" />
              成功（2xx/3xx）
            </div>
            <div class="mt-1 text-xl font-semibold">{{ data.requests.success }}</div>
          </div>
          <div class="rounded-lg border border-border/60 p-3">
            <div class="flex items-center gap-1 text-xs text-muted-foreground">
              <ShieldAlert class="size-3.5 text-amber-500" />
              客户端错误（4xx）
            </div>
            <div class="mt-1 text-xl font-semibold">{{ data.requests.clientError }}</div>
          </div>
          <div class="rounded-lg border border-border/60 p-3">
            <div class="flex items-center gap-1 text-xs text-muted-foreground">
              <XCircle class="size-3.5 text-red-500" />
              服务端错误（5xx）
            </div>
            <div class="mt-1 text-xl font-semibold">{{ data.requests.serverError }}</div>
          </div>
          <div class="rounded-lg border border-border/60 p-3">
            <div class="text-xs text-muted-foreground">成功率 / 平均耗时</div>
            <div class="mt-1 text-xl font-semibold">{{ successRate }}</div>
            <div class="text-xs text-muted-foreground">{{ data.requests.avgLatencyMs.toFixed(1) }} ms</div>
          </div>
        </div>

        <div class="mt-5 grid gap-6 lg:grid-cols-2">
          <div>
            <h3 class="mb-2 text-sm font-medium">按类别分布</h3>
            <div v-if="categoryEntries.length === 0" class="text-sm text-muted-foreground">暂无请求</div>
            <div v-else class="space-y-2">
              <div v-for="entry in categoryEntries" :key="entry.key" class="space-y-1">
                <div class="flex justify-between text-xs">
                  <span>{{ entry.label }}</span>
                  <span class="text-muted-foreground">{{ entry.count }}</span>
                </div>
                <div class="h-1.5 overflow-hidden rounded-full bg-muted">
                  <div
                    class="h-full rounded-full bg-primary"
                    :style="{ width: `${Math.max(4, (entry.count / maxCategoryCount) * 100)}%` }"
                  />
                </div>
              </div>
            </div>
          </div>
          <div>
            <h3 class="mb-2 text-sm font-medium">访问最多的路径</h3>
            <div v-if="data.requests.topPaths.length === 0" class="text-sm text-muted-foreground">暂无数据</div>
            <div v-else class="space-y-1.5">
              <div
                v-for="p in data.requests.topPaths"
                :key="p.path"
                class="flex items-center justify-between gap-3 rounded-md bg-muted/40 px-3 py-1.5 text-xs"
              >
                <code class="truncate">{{ p.path }}</code>
                <span class="shrink-0 font-medium">{{ p.count }}</span>
              </div>
            </div>
          </div>
        </div>
      </Card>

      <!-- 运行配置概览 -->
      <div class="grid gap-4 lg:grid-cols-2">
        <Card class="p-5">
          <h2 class="mb-3 flex items-center gap-2 font-semibold">
            <Globe class="size-4" />
            运行概览
          </h2>
          <dl class="space-y-2 text-sm">
            <div class="flex justify-between gap-4">
              <dt class="text-muted-foreground">配置文件</dt>
              <dd class="truncate font-mono text-xs">{{ data.configPath }}</dd>
            </div>
            <div class="flex justify-between gap-4">
              <dt class="text-muted-foreground">限流策略</dt>
              <dd>{{ data.rateLimit.requestLimit }} 请求 / {{ data.rateLimit.periodHours }} 小时</dd>
            </div>
            <div class="flex justify-between gap-4">
              <dt class="text-muted-foreground">Registry 映射</dt>
              <dd>{{ data.registries }} 个</dd>
            </div>
            <div class="flex justify-between gap-4">
              <dt class="text-muted-foreground">加速节点</dt>
              <dd>{{ data.nodes }} 个</dd>
            </div>
            <div class="flex justify-between gap-4">
              <dt class="text-muted-foreground">出站代理</dt>
              <dd>{{ data.proxyConfig ? '已配置' : '未配置' }}</dd>
            </div>
            <div class="flex justify-between gap-4">
              <dt class="text-muted-foreground">活跃会话</dt>
              <dd>{{ data.activeSessions }}</dd>
            </div>
            <div class="flex justify-between gap-4">
              <dt class="text-muted-foreground">友链 / 赞助商</dt>
              <dd>{{ data.friendsOn ? '已开启' : '未开启' }} / {{ data.sponsorsOn ? '已开启' : '未开启' }}</dd>
            </div>
          </dl>
        </Card>

        <Card class="p-5">
          <h2 class="mb-3 flex items-center gap-2 font-semibold">
            <Database class="size-4" />
            缓存状态
          </h2>
          <dl class="space-y-2 text-sm">
            <div class="flex justify-between gap-4">
              <dt class="text-muted-foreground">缓存开关</dt>
              <dd>{{ data.cache.enabled ? '已启用' : '已关闭' }}</dd>
            </div>
            <div class="flex justify-between gap-4">
              <dt class="text-muted-foreground">默认 TTL</dt>
              <dd>{{ data.cache.ttl }}</dd>
            </div>
            <div class="flex justify-between gap-4">
              <dt class="text-muted-foreground">有效条目</dt>
              <dd>{{ data.cache.live }}</dd>
            </div>
            <div class="flex justify-between gap-4">
              <dt class="text-muted-foreground">已过期待清理</dt>
              <dd>{{ data.cache.expired }}</dd>
            </div>
            <div class="flex justify-between gap-4">
              <dt class="text-muted-foreground">条目总数</dt>
              <dd>{{ data.cache.total }}</dd>
            </div>
          </dl>
          <div class="mt-4">
            <NuxtLink to="/admin/cache">
              <Button variant="outline" size="sm">前往缓存管理</Button>
            </NuxtLink>
          </div>
        </Card>
      </div>
    </template>
  </div>
</template>
