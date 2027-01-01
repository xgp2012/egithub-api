<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { Pencil, Plus, Trash2 } from 'lucide-vue-next'
import Button from 'fuxsto-design/button'
import Card from 'fuxsto-design/card'
import Input from 'fuxsto-design/input'
import Textarea from 'fuxsto-design/textarea'
import Alert from 'fuxsto-design/alert'
import Skeleton from 'fuxsto-design/skeleton'
import Dialog from 'fuxsto-design/dialog'
import { Message } from 'fuxsto-design/message'
import {
  createAdminContent,
  deleteAdminContent,
  fetchAdminContent,
  updateAdminContent,
  type AdminContentItem,
  type AdminContentKind,
} from '~/utils/api'
import { errorMessage } from '~/utils/format'

const props = defineProps<{ kind: AdminContentKind }>()

const { ready } = useAdminGuard()

const isFriends = props.kind === 'friends'
const title = isFriends ? '友情链接' : '赞助商'
const description = isFriends
  ? '维护 data/friends 下的友链条目，保存后前台约 5 秒内生效'
  : '维护 data/sponsors 下的赞助商条目，tier 越小展示越靠前'

const items = ref<AdminContentItem[]>([])
const enabled = ref(false)
const dataDir = ref('')
const loading = ref(true)
const error = ref('')
const saving = ref(false)

const dialogOpen = ref(false)
const editingSlug = ref('')
const form = ref<AdminContentItem>({ slug: '', name: '', url: '' })
const formError = ref('')

const deleting = ref('')

async function load() {
  loading.value = true
  error.value = ''
  try {
    const res = await fetchAdminContent(props.kind)
    items.value = Array.isArray(res.items) ? res.items : []
    enabled.value = res.enabled ?? false
    dataDir.value = res.dataDir ?? ''
  } catch (e) {
    error.value = errorMessage(e, '加载列表失败')
  } finally {
    loading.value = false
  }
}

function openCreate() {
  editingSlug.value = ''
  form.value = { slug: '', name: '', url: '', description: '', avatar: '', logo: '', tier: 0 }
  formError.value = ''
  dialogOpen.value = true
}

function openEdit(item: AdminContentItem) {
  editingSlug.value = item.slug ?? ''
  form.value = {
    ...item,
    slug: item.slug ?? '',
    name: item.name ?? '',
    url: item.url ?? '',
  }
  formError.value = ''
  dialogOpen.value = true
}

function validateForm(): string {
  if (!String(form.value.name ?? '').trim()) return '名称不能为空'
  const url = String(form.value.url ?? '').trim()
  if (!/^https?:\/\/[^/\s]+/i.test(url)) return '链接需为 http:// 或 https:// 完整地址'
  if (!editingSlug.value && form.value.slug && !/^[a-z0-9_-]{1,64}$/.test(form.value.slug)) {
    return '标识只能包含小写字母、数字、短横线和下划线'
  }
  return ''
}

async function onSubmit() {
  formError.value = validateForm()
  if (formError.value) return
  saving.value = true
  try {
    // fuxsto-design 的 Input 始终 emit 字符串；tier 需转回整数，否则后端 int 字段反序列化失败
    const tier = Number(form.value.tier)
    const payload: AdminContentItem = { ...form.value, tier: Number.isFinite(tier) ? Math.trunc(tier) : 0 }
    if (editingSlug.value) {
      await updateAdminContent(props.kind, editingSlug.value, payload)
      Message.success('条目已更新')
    } else {
      await createAdminContent(props.kind, payload)
      Message.success('条目已创建')
    }
    dialogOpen.value = false
    await load()
  } catch (e) {
    formError.value = errorMessage(e, '保存失败')
  } finally {
    saving.value = false
  }
}

async function onDelete(item: AdminContentItem) {
  if (deleting.value) return
  deleting.value = item.slug
  try {
    await deleteAdminContent(props.kind, item.slug)
    Message.success('条目已删除')
    await load()
  } catch (e) {
    Message.error(errorMessage(e, '删除失败'))
  } finally {
    deleting.value = ''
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
        <h1 class="text-2xl font-semibold tracking-tight">{{ title }}</h1>
        <p class="mt-1 text-sm text-muted-foreground">{{ description }}</p>
      </div>
      <Button variant="primary" size="sm" :disabled="!enabled" @click="openCreate">
        <Plus class="size-4" />
        新增{{ isFriends ? '友链' : '赞助商' }}
      </Button>
    </div>

    <Alert v-if="error" type="error" :title="error" />
    <Alert
      v-if="!loading && !enabled"
      type="warning"
      title="该功能尚未启用"
      description="请先在「核心配置 → 本地内容功能」中开启并保存，然后才能维护条目。"
    />

    <div v-if="loading" class="space-y-4">
      <Skeleton :rows="4" :height="64" round />
    </div>

    <template v-else-if="enabled">
      <p class="text-xs text-muted-foreground">
        数据目录：<code class="rounded bg-muted px-1.5 py-0.5">{{ dataDir || '未配置' }}</code>
        （每个条目保存为一个 TOML 文件，文件名为标识）
      </p>

      <div v-if="items.length === 0" class="rounded-xl border border-dashed border-border/70 p-8 text-center text-sm text-muted-foreground">
        暂无条目，点击右上角按钮新增
      </div>

      <div v-else class="space-y-3">
        <Card v-for="item in items" :key="item.slug" class="p-4">
          <div class="flex flex-wrap items-start justify-between gap-3">
            <div class="min-w-0 flex-1 space-y-1">
              <div class="flex flex-wrap items-center gap-2">
                <span class="font-medium">{{ item.name }}</span>
                <code class="rounded bg-muted px-1.5 py-0.5 text-xs text-muted-foreground">{{ item.slug }}</code>
                <span
                  v-if="!isFriends && item.tier !== undefined && item.tier !== 0"
                  class="rounded-full bg-primary/10 px-2 py-0.5 text-xs text-primary"
                >
                  tier {{ item.tier }}
                </span>
              </div>
              <a
                :href="item.url"
                target="_blank"
                rel="noopener noreferrer"
                class="block truncate text-sm text-primary hover:underline"
              >
                {{ item.url }}
              </a>
              <p v-if="item.description" class="text-sm text-muted-foreground">{{ item.description }}</p>
              <p v-if="isFriends ? item.avatar : item.logo" class="truncate text-xs text-muted-foreground">
                图标：{{ isFriends ? item.avatar : item.logo }}
              </p>
            </div>
            <div class="flex shrink-0 gap-2">
              <Button variant="outline" size="sm" @click="openEdit(item)">
                <Pencil class="size-3.5" />
                编辑
              </Button>
              <Button variant="ghost" size="sm" :loading="deleting === item.slug" @click="onDelete(item)">
                <Trash2 class="size-3.5" />
                删除
              </Button>
            </div>
          </div>
        </Card>
      </div>
    </template>

    <!-- 新增/编辑弹窗 -->
    <Dialog
      v-model:open="dialogOpen"
      :title="editingSlug ? `编辑${isFriends ? '友链' : '赞助商'}` : `新增${isFriends ? '友链' : '赞助商'}`"
      size="md"
      :show-confirm="false"
      cancel-text="关闭"
    >
      <form class="space-y-4" @submit.prevent="onSubmit">
        <Alert v-if="formError" type="error" :title="formError" />

        <div class="space-y-1.5">
          <label class="text-sm font-medium">标识（slug）</label>
          <Input
            v-model="form.slug"
            :disabled="!!editingSlug"
            placeholder="留空则按名称自动生成；仅小写字母、数字、短横线、下划线"
          />
          <p v-if="editingSlug" class="text-xs text-muted-foreground">标识创建后不可修改（对应文件名）</p>
        </div>

        <div class="space-y-1.5">
          <label class="text-sm font-medium">名称 <span class="text-red-500">*</span></label>
          <Input v-model="form.name" placeholder="站点 / 赞助商名称" />
        </div>

        <div class="space-y-1.5">
          <label class="text-sm font-medium">链接 <span class="text-red-500">*</span></label>
          <Input v-model="form.url" placeholder="https://example.com" />
        </div>

        <div v-if="isFriends" class="space-y-1.5">
          <label class="text-sm font-medium">头像地址（可选）</label>
          <Input v-model="form.avatar" placeholder="https://example.com/avatar.png" />
        </div>
        <div v-else class="space-y-1.5">
          <label class="text-sm font-medium">Logo 地址（可选）</label>
          <Input v-model="form.logo" placeholder="https://example.com/logo.svg" />
        </div>

        <div v-if="!isFriends" class="space-y-1.5">
          <label class="text-sm font-medium">排序权重 tier（可选）</label>
          <Input v-model="form.tier" type="number" placeholder="数字越小越靠前，默认 0" />
        </div>

        <div class="space-y-1.5">
          <label class="text-sm font-medium">简介（可选）</label>
          <Textarea v-model="form.description" :rows="3" placeholder="一句话简介" />
        </div>

        <div class="flex justify-end gap-2 pt-2">
          <Button variant="outline" type="button" @click="dialogOpen = false">取消</Button>
          <Button variant="primary" type="submit" :loading="saving">保存</Button>
        </div>
      </form>
    </Dialog>
  </div>
</template>
