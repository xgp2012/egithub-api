<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { Database, RefreshCw, Trash2 } from 'lucide-vue-next'
import Button from 'fuxsto-design/button'
import Card from 'fuxsto-design/card'
import Alert from 'fuxsto-design/alert'
import Skeleton from 'fuxsto-design/skeleton'
import { Message } from 'fuxsto-design/message'
import { clearAdminCache, fetchAdminCache, type AdminCacheStats } from '~/utils/api'
import { errorMessage } from '~/utils/format'

const { ready } = useAdminGuard()

const stats = ref<AdminCacheStats | null>(null)
const loading = ref(true)
const clearing = ref(false)
const error = ref('')

async function load() {
  loading.value = true
  error.value = ''
  try {
    stats.value = await fetchAdminCache()
  } catch (e) {
    error.value = errorMessage(e, '加载缓存状态失败')
  } finally {
    loading.value = false
  }
}

async function onClear() {
  clearing.value = true
  try {
    const res = await clearAdminCache()
    Message.success(`已清空缓存，共移除 ${res.removed ?? 0} 个条目`)
    await load()
  } catch (e) {
    Message.error(errorMessage(e, '清空缓存失败'))
  } finally {
    clearing.value = false
  }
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
        <h1 class="text-2xl font-semibold tracking-tight">缓存管理</h1>
        <p class="mt-1 text-sm text-muted-foreground">
          Token 与 Manifest 共用同一内存缓存；清空后下次请求将回源上游重新获取
        </p>
      </div>
      <div class="flex gap-2">
        <Button variant="outline" size="sm" :loading="loading" @click="load">
          <RefreshCw class="size-4" />
          刷新
        </Button>
        <Button variant="outline" size="sm" :loading="clearing" @click="onClear">
          <Trash2 class="size-4" />
          清空缓存
        </Button>
      </div>
    </div>

    <Alert v-if="error" type="error" :title="error" />

    <div v-if="loading" class="space-y-4">
      <Skeleton :rows="3" :height="80" round />
    </div>

    <template v-else-if="stats">
      <div class="grid gap-4 sm:grid-cols-2 lg:grid-cols-4">
        <Card class="p-4">
          <div class="text-xs text-muted-foreground">缓存开关</div>
          <div class="mt-1 text-xl font-semibold">{{ stats.enabled ? '已启用' : '已关闭' }}</div>
          <div class="mt-1 text-xs text-muted-foreground">默认 TTL：{{ stats.ttl }}</div>
        </Card>
        <Card class="p-4">
          <div class="text-xs text-muted-foreground">有效条目</div>
          <div class="mt-1 text-xl font-semibold">{{ stats.live }}</div>
        </Card>
        <Card class="p-4">
          <div class="text-xs text-muted-foreground">已过期（待清理）</div>
          <div class="mt-1 text-xl font-semibold">{{ stats.expired }}</div>
        </Card>
        <Card class="p-4">
          <div class="text-xs text-muted-foreground">条目总数</div>
          <div class="mt-1 text-xl font-semibold">{{ stats.total }}</div>
        </Card>
      </div>

      <Card class="p-5">
        <h2 class="mb-2 flex items-center gap-2 font-semibold">
          <Database class="size-4" />
          说明
        </h2>
        <ul class="list-inside list-disc space-y-1 text-sm text-muted-foreground">
          <li>缓存键包含 manifest 镜像引用与 token 查询串，条目按各自 TTL 惰性过期。</li>
          <li>过期条目会在访问时被删除，后台每 20 分钟也会批量清理一次。</li>
          <li>「清空缓存」会立即移除全部条目（含未过期的 manifest 与 token）。</li>
          <li>缓存开关与默认 TTL 可在「核心配置」页面修改并立即生效。</li>
        </ul>
      </Card>
    </template>
  </div>
</template>
