<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { Plus, Save, Trash2 } from 'lucide-vue-next'
import Button from 'fuxsto-design/button'
import Card from 'fuxsto-design/card'
import Input from 'fuxsto-design/input'
import Select from 'fuxsto-design/select'
import Switch from 'fuxsto-design/switch'
import Alert from 'fuxsto-design/alert'
import Skeleton from 'fuxsto-design/skeleton'
import { Message } from 'fuxsto-design/message'
import {
  fetchAdminConfig,
  updateAdminRegistries,
  type AdminRegistryMapping,
} from '~/utils/api'
import { errorMessage } from '~/utils/format'

const { ready } = useAdminGuard()

interface RegistryRow {
  domain: string
  upstream: string
  authHost: string
  authType: string
  enabled: boolean
}

const rows = ref<RegistryRow[]>([])
const loading = ref(true)
const saving = ref(false)
const error = ref('')
const warnings = ref<string[]>([])

const authTypeOptions = [
  { label: 'github', value: 'github' },
  { label: 'google', value: 'google' },
  { label: 'quay', value: 'quay' },
  { label: 'anonymous', value: 'anonymous' },
]

async function load() {
  loading.value = true
  error.value = ''
  try {
    const cfg = await fetchAdminConfig()
    const registries = cfg?.registries ?? {}
    rows.value = Object.entries(registries)
      .sort(([a], [b]) => a.localeCompare(b))
      .map(([domain, m]) => ({
        domain,
        upstream: m?.upstream ?? '',
        authHost: m?.authHost ?? '',
        authType: m?.authType || 'anonymous',
        enabled: Boolean(m?.enabled),
      }))
  } catch (e) {
    error.value = errorMessage(e, '加载 Registry 映射失败')
  } finally {
    loading.value = false
  }
}

function addRow() {
  rows.value.push({ domain: '', upstream: '', authHost: '', authType: 'anonymous', enabled: true })
}

function removeRow(index: number) {
  rows.value.splice(index, 1)
}

async function onSave() {
  error.value = ''
  warnings.value = []
  const map: Record<string, AdminRegistryMapping> = {}
  for (const row of rows.value) {
    const domain = (row.domain || '').trim().toLowerCase()
    if (!domain) {
      error.value = 'Registry 域名不能为空'
      return
    }
    if (map[domain]) {
      error.value = `Registry 域名 ${domain} 重复`
      return
    }
    map[domain] = {
      upstream: (row.upstream || '').trim(),
      authHost: (row.authHost || '').trim(),
      authType: row.authType || 'anonymous',
      enabled: row.enabled,
    }
  }
  saving.value = true
  try {
    const res = await updateAdminRegistries(map)
    warnings.value = res.warnings || []
    Message.success('Registry 映射已保存并立即生效')
  } catch (e) {
    error.value = errorMessage(e, '保存失败')
  } finally {
    saving.value = false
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
        <h1 class="text-2xl font-semibold tracking-tight">Registry 映射</h1>
        <p class="mt-1 text-sm text-muted-foreground">
          配置多 Registry 上游映射（/v2/&lt;domain&gt;/...）；修改后写回 config.toml 并立即生效
        </p>
      </div>
      <div class="flex gap-2">
        <Button variant="outline" size="sm" @click="addRow">
          <Plus class="size-4" />
          添加 Registry
        </Button>
        <Button variant="primary" size="sm" :loading="saving" @click="onSave">
          <Save class="size-4" />
          保存并生效
        </Button>
      </div>
    </div>

    <Alert v-if="error" type="error" :title="error" />
    <Alert v-if="warnings.length" type="warning" title="已保存，但有提示">
      <ul class="mt-1 list-inside list-disc space-y-0.5 text-sm">
        <li v-for="(w, i) in warnings" :key="i">{{ w }}</li>
      </ul>
    </Alert>

    <div v-if="loading" class="space-y-4">
      <Skeleton :rows="4" :height="64" round />
    </div>

    <Card v-else class="overflow-x-auto p-0">
      <div v-if="rows.length === 0" class="p-6 text-center text-sm text-muted-foreground">
        暂无 Registry 映射，点击右上角「添加 Registry」新增
      </div>
      <table v-else class="w-full min-w-[760px] text-sm">
        <thead class="border-b border-border/60 text-left text-xs text-muted-foreground">
          <tr>
            <th class="px-4 py-3 font-medium">域名（映射键）</th>
            <th class="px-4 py-3 font-medium">上游地址 upstream</th>
            <th class="px-4 py-3 font-medium">认证地址 authHost</th>
            <th class="px-4 py-3 font-medium">认证类型</th>
            <th class="px-4 py-3 font-medium">启用</th>
            <th class="px-4 py-3 font-medium"></th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="(row, i) in rows" :key="i" class="border-b border-border/40 last:border-0">
            <td class="px-4 py-3">
              <Input v-model="row.domain" placeholder="ghcr.io" size="sm" />
            </td>
            <td class="px-4 py-3">
              <Input v-model="row.upstream" placeholder="ghcr.io" size="sm" />
            </td>
            <td class="px-4 py-3">
              <Input v-model="row.authHost" placeholder="ghcr.io/token" size="sm" />
            </td>
            <td class="px-4 py-3">
              <Select v-model="row.authType" :options="authTypeOptions" size="sm" />
            </td>
            <td class="px-4 py-3">
              <Switch v-model="row.enabled" />
            </td>
            <td class="px-4 py-3 text-right">
              <Button variant="ghost" size="sm" @click="removeRow(i)">
                <Trash2 class="size-4" />
                删除
              </Button>
            </td>
          </tr>
        </tbody>
      </table>
    </Card>

    <p class="text-xs text-muted-foreground">
      说明：authType 非标准取值仅告警不阻断；upstream 为空会被校验拒绝。所有 Registry 当前均为匿名拉取。
    </p>
  </div>
</template>
