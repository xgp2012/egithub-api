<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import {
  Download,
  KeyRound,
  RefreshCw,
  Save,
  ShieldCheck,
  Upload,
} from 'lucide-vue-next'
import Button from 'fuxsto-design/button'
import Card from 'fuxsto-design/card'
import Input from 'fuxsto-design/input'
import Textarea from 'fuxsto-design/textarea'
import Switch from 'fuxsto-design/switch'
import Alert from 'fuxsto-design/alert'
import Skeleton from 'fuxsto-design/skeleton'
import { Message } from 'fuxsto-design/message'
import {
  adminChangePassword,
  downloadAdminConfigExport,
  fetchAdminConfig,
  reloadAdminConfig,
  setAdminCsrfToken,
  updateAdminConfig,
  type AdminConfig,
} from '~/utils/api'
import { errorMessage } from '~/utils/format'

const { ready, state, markPasswordChanged } = useAdminGuard()

const loading = ref(true)
const saving = ref(false)
const reloading = ref(false)
const error = ref('')
const warnings = ref<string[]>([])
// 只有成功读取到结构完整的配置后才允许保存，避免把兜底空值写回后端
const configLoaded = ref(false)

// 表单模型（与后端配置结构对齐）
const host = ref('')
const port = ref(5000)
const fileSize = ref('2GB')
const enableH2C = ref(false)
const enableFrontend = ref(true)
const requestLimit = ref(500)
const periodHours = ref(3)
const ipWhiteList = ref('')
const ipBlackList = ref('')
const accessWhiteList = ref('')
const accessBlackList = ref('')
const accessProxy = ref('')
const maxImages = ref(10)
const cacheEnabled = ref(true)
const cacheTTL = ref('20m')
const nodes = ref<Array<{ name: string; url: string }>>([])
const friendsEnabled = ref(false)
const friendsDataDir = ref('')
const sponsorsEnabled = ref(false)
const sponsorsDataDir = ref('')
const adminEnabled = ref(true)
const adminUsername = ref('admin')
const sessionHours = ref(24)
const rememberDays = ref(7)
const envPasswordOverride = ref(false)

// 改密表单
const currentPassword = ref('')
const newPassword = ref('')
const confirmPassword = ref('')
const changingPassword = ref(false)

const linesToList = (text?: string) =>
  (text || '')
    .split('\n')
    .map((s) => s.trim())
    .filter(Boolean)

const listToLines = (list?: string[]) => (Array.isArray(list) ? list : []).join('\n')

// 每段至少应出现一个预期的 camelCase 字段。整段字段都取不到时，通常意味着
// 后端结构体缺少 json 标签（返回 PascalCase）；此时仍按默认值渲染，但会禁用保存并提示，
// 避免空表单覆盖真实配置。单个字段缺失不会触发该检查，而是由 applyConfig 按空值兜底。
const EXPECTED_FIELDS: Record<string, readonly string[]> = {
  server: ['host', 'port', 'fileSize', 'enableH2C', 'enableFrontend'],
  rateLimit: ['requestLimit', 'periodHours'],
  security: ['whiteList', 'blackList'],
  access: ['whiteList', 'blackList', 'proxy'],
  download: ['maxImages'],
  tokenCache: ['enabled', 'defaultTTL'],
  friends: ['enabled', 'dataDir'],
  sponsors: ['enabled', 'dataDir'],
  admin: ['enabled', 'username', 'sessionHours', 'rememberDays', 'envPasswordOverride'],
}

function missingConfigSections(cfg: AdminConfig | null | undefined): string[] {
  if (!cfg || typeof cfg !== 'object' || Array.isArray(cfg)) {
    return [...Object.keys(EXPECTED_FIELDS), 'nodes']
  }
  const raw = cfg as unknown as Record<string, unknown>
  const missing = Object.entries(EXPECTED_FIELDS)
    .filter(([key, fields]) => {
      const section = raw[key]
      if (!section || typeof section !== 'object' || Array.isArray(section)) return true
      const actual = Object.keys(section)
      return !fields.some((field) => actual.includes(field))
    })
    .map(([key]) => key)
  if (!Array.isArray(raw.nodes)) missing.push('nodes')
  return missing
}

function applyConfig(cfg: AdminConfig | null | undefined) {
  // 逐项兜底：后端字段缺失或为 null 时使用类型安全的默认值，避免 undefined 流入表单
  const server = cfg?.server
  host.value = server?.host ?? ''
  port.value = server?.port ?? 5000
  fileSize.value = String(server?.fileSize ?? '')
  enableH2C.value = server?.enableH2C ?? false
  enableFrontend.value = server?.enableFrontend ?? true

  const rateLimit = cfg?.rateLimit
  requestLimit.value = rateLimit?.requestLimit ?? 500
  periodHours.value = rateLimit?.periodHours ?? 3

  const security = cfg?.security
  ipWhiteList.value = listToLines(security?.whiteList)
  ipBlackList.value = listToLines(security?.blackList)

  const access = cfg?.access
  accessWhiteList.value = listToLines(access?.whiteList)
  accessBlackList.value = listToLines(access?.blackList)
  accessProxy.value = access?.proxy ?? ''

  maxImages.value = cfg?.download?.maxImages ?? 10

  const tokenCache = cfg?.tokenCache
  cacheEnabled.value = tokenCache?.enabled ?? true
  cacheTTL.value = tokenCache?.defaultTTL ?? ''

  const rawNodes = cfg?.nodes
  nodes.value = (Array.isArray(rawNodes) ? rawNodes : []).map((n) => ({
    name: n?.name ?? '',
    url: n?.url ?? '',
  }))

  const friends = cfg?.friends
  friendsEnabled.value = friends?.enabled ?? false
  friendsDataDir.value = friends?.dataDir ?? ''

  const sponsors = cfg?.sponsors
  sponsorsEnabled.value = sponsors?.enabled ?? false
  sponsorsDataDir.value = sponsors?.dataDir ?? ''

  const admin = cfg?.admin
  adminEnabled.value = admin?.enabled ?? true
  adminUsername.value = admin?.username ?? ''
  sessionHours.value = admin?.sessionHours ?? 24
  rememberDays.value = admin?.rememberDays ?? 7
  envPasswordOverride.value = admin?.envPasswordOverride ?? false
  state.value.username = adminUsername.value
}

// 应用配置响应并返回缺失的顶层字段；空数组表示结构完整
function applyConfigResponse(cfg: AdminConfig | null | undefined): string[] {
  const missing = missingConfigSections(cfg)
  applyConfig(cfg)
  return missing
}

async function load() {
  loading.value = true
  error.value = ''
  configLoaded.value = false
  try {
    const missing = applyConfigResponse(await fetchAdminConfig())
    if (missing.length) {
      error.value = `配置响应结构异常（${missing.join('、')}）：字段缺失或键名未按 camelCase 返回。已按默认值展示并禁用保存，请检查后端接口`
      return
    }
    configLoaded.value = true
  } catch (e) {
    error.value = errorMessage(e, '加载配置失败')
  } finally {
    loading.value = false
  }
}

function addNode() {
  nodes.value.push({ name: '', url: '' })
}

function removeNode(index: number) {
  nodes.value.splice(index, 1)
}

async function onSave() {
  error.value = ''
  warnings.value = []
  saving.value = true
  try {
    const res = await updateAdminConfig({
      server: {
        host: (host.value || '').trim(),
        port: Number(port.value),
        fileSize: (fileSize.value || '').trim(),
        enableH2C: enableH2C.value,
        enableFrontend: enableFrontend.value,
      },
      rateLimit: {
        requestLimit: Number(requestLimit.value),
        periodHours: Number(periodHours.value),
      },
      security: {
        whiteList: linesToList(ipWhiteList.value),
        blackList: linesToList(ipBlackList.value),
      },
      access: {
        whiteList: linesToList(accessWhiteList.value),
        blackList: linesToList(accessBlackList.value),
        proxy: (accessProxy.value || '').trim(),
      },
      download: { maxImages: Number(maxImages.value) },
      tokenCache: {
        enabled: cacheEnabled.value,
        defaultTTL: (cacheTTL.value || '').trim(),
      },
      nodes: nodes.value
        .map((n) => ({ name: (n.name || '').trim(), url: (n.url || '').trim() }))
        .filter((n) => n.url),
      friends: { enabled: friendsEnabled.value, dataDir: (friendsDataDir.value || '').trim() },
      sponsors: { enabled: sponsorsEnabled.value, dataDir: (sponsorsDataDir.value || '').trim() },
      admin: {
        enabled: adminEnabled.value,
        username: (adminUsername.value || '').trim(),
        sessionHours: Number(sessionHours.value),
        rememberDays: Number(rememberDays.value),
      },
    })
    warnings.value = res.warnings || []
    if (res.config) {
      const missing = applyConfigResponse(res.config)
      if (missing.length) {
        configLoaded.value = false
        error.value = `配置已保存，但响应结构异常（${missing.join('、')}），已禁用保存，请重新加载确认`
        return
      }
    }
    configLoaded.value = true
    Message.success('配置已保存并立即生效')
  } catch (e) {
    error.value = errorMessage(e, '保存配置失败')
  } finally {
    saving.value = false
  }
}

async function onReload() {
  error.value = ''
  warnings.value = []
  reloading.value = true
  try {
    const res = await reloadAdminConfig()
    warnings.value = res.warnings || []
    if (res.config) {
      const missing = applyConfigResponse(res.config)
      if (missing.length) {
        configLoaded.value = false
        error.value = `已从磁盘重载，但响应结构异常（${missing.join('、')}），已禁用保存，请检查后端接口`
        return
      }
      configLoaded.value = true
    }
    Message.success('已从磁盘重新加载配置')
  } catch (e) {
    error.value = errorMessage(e, '重载配置失败')
  } finally {
    reloading.value = false
  }
}

async function onExport() {
  try {
    await downloadAdminConfigExport()
    Message.success('配置已导出（管理员凭据已脱敏）')
  } catch (e) {
    Message.error(errorMessage(e, '导出失败'))
  }
}

async function onChangePassword() {
  if (!currentPassword.value) {
    Message.error('请输入当前密码')
    return
  }
  if (newPassword.value.length < 8 || !/[a-zA-Z]/.test(newPassword.value) || !/\d/.test(newPassword.value)) {
    Message.error('新密码至少 8 位，且需同时包含字母和数字')
    return
  }
  if (newPassword.value !== confirmPassword.value) {
    Message.error('两次输入的新密码不一致')
    return
  }
  changingPassword.value = true
  try {
    const res = await adminChangePassword(currentPassword.value, newPassword.value)
    if (res.csrfToken) setAdminCsrfToken(res.csrfToken)
    markPasswordChanged(state.value.username)
    currentPassword.value = ''
    newPassword.value = ''
    confirmPassword.value = ''
    if (res.envOverride) {
      Message.warning('密码已保存，但环境变量 ADMIN_PASSWORD 仍在生效，请同步更新环境变量')
    } else {
      Message.success('管理员密码已修改并立即生效')
    }
  } catch (e) {
    Message.error(errorMessage(e, '修改密码失败'))
  } finally {
    changingPassword.value = false
  }
}

const canSave = computed(() => configLoaded.value && !loading.value && !saving.value)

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
        <h1 class="text-2xl font-semibold tracking-tight">核心配置</h1>
        <p class="mt-1 text-sm text-muted-foreground">
          修改后写回 config.toml（旧文件备份为 .bak）并立即热生效
        </p>
      </div>
      <div class="flex flex-wrap gap-2">
        <Button variant="outline" size="sm" :loading="reloading" @click="onReload">
          <RefreshCw class="size-4" />
          从磁盘重载
        </Button>
        <Button variant="outline" size="sm" @click="onExport">
          <Download class="size-4" />
          导出配置
        </Button>
        <Button variant="primary" size="sm" :loading="saving" :disabled="!canSave" @click="onSave">
          <Save class="size-4" />
          保存并生效
        </Button>
      </div>
    </div>

    <Alert v-if="error" type="error" :title="error" />
    <Alert
      v-if="warnings.length"
      type="warning"
      title="配置已保存，但有以下提示"
    >
      <ul class="mt-1 list-inside list-disc space-y-0.5 text-sm">
        <li v-for="(w, i) in warnings" :key="i">{{ w }}</li>
      </ul>
    </Alert>
    <Alert
      v-if="envPasswordOverride"
      type="info"
      title="环境变量 ADMIN_PASSWORD 正在覆盖配置文件中的密码"
      description="通过本页修改的密码会写入 config.toml，但只要环境变量仍存在，登录校验仍以环境变量为准。"
    />

    <div v-if="loading" class="space-y-4">
      <Skeleton :rows="4" :height="72" round />
      <Skeleton :rows="4" :height="72" round />
    </div>

    <template v-else>
      <!-- 服务与限流 -->
      <Card class="p-5">
        <h2 class="mb-4 font-semibold">服务与限流</h2>
        <div class="grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
          <div class="space-y-1.5">
            <label class="text-sm font-medium">监听地址</label>
            <Input v-model="host" placeholder="0.0.0.0" />
            <p class="text-xs text-muted-foreground">修改后需重启服务才会更换监听地址</p>
          </div>
          <div class="space-y-1.5">
            <label class="text-sm font-medium">监听端口</label>
            <Input v-model="port" type="number" />
            <p class="text-xs text-muted-foreground">修改后需重启服务才会更换监听端口</p>
          </div>
          <div class="space-y-1.5">
            <label class="text-sm font-medium">文件大小限制</label>
            <Input v-model="fileSize" placeholder="2GB 或 2147483648" />
            <p class="text-xs text-muted-foreground">支持 "2GB"、"1.5GiB" 或裸字节数</p>
          </div>
          <div class="space-y-1.5">
            <label class="text-sm font-medium">每 IP 每周期请求数</label>
            <Input v-model="requestLimit" type="number" />
          </div>
          <div class="space-y-1.5">
            <label class="text-sm font-medium">限流周期（小时）</label>
            <Input v-model="periodHours" type="number" step="0.5" />
          </div>
          <div class="space-y-1.5">
            <label class="text-sm font-medium">批量下载最大镜像数</label>
            <Input v-model="maxImages" type="number" />
          </div>
        </div>
        <div class="mt-4 flex flex-wrap gap-6">
          <label class="flex items-center gap-2 text-sm">
            <Switch v-model="enableH2C" />
            <span>启用 H2C（HTTP/2 明文）</span>
          </label>
          <label class="flex items-center gap-2 text-sm">
            <Switch v-model="enableFrontend" />
            <span>启用内嵌 Web 界面</span>
          </label>
        </div>
      </Card>

      <!-- IP 名单 -->
      <Card class="p-5">
        <h2 class="mb-1 font-semibold">IP 黑白名单</h2>
        <p class="mb-4 text-xs text-muted-foreground">每行一条，支持单个 IP 或 CIDR 网段；白名单不受限流限制，黑名单直接拒绝</p>
        <div class="grid gap-4 sm:grid-cols-2">
          <div class="space-y-1.5">
            <label class="text-sm font-medium">IP 白名单</label>
            <Textarea v-model="ipWhiteList" :rows="6" placeholder="127.0.0.1&#10;10.0.0.0/8" />
          </div>
          <div class="space-y-1.5">
            <label class="text-sm font-medium">IP 黑名单</label>
            <Textarea v-model="ipBlackList" :rows="6" placeholder="192.168.100.0/24" />
          </div>
        </div>
      </Card>

      <!-- 仓库访问控制 -->
      <Card class="p-5">
        <h2 class="mb-1 font-semibold">仓库访问控制</h2>
        <p class="mb-4 text-xs text-muted-foreground">
          同时作用于 GitHub 仓库与 Docker 镜像，支持通配符（如 baduser/*、*/malicious-repo）；白名单为空表示不限制
        </p>
        <div class="grid gap-4 sm:grid-cols-2">
          <div class="space-y-1.5">
            <label class="text-sm font-medium">仓库白名单</label>
            <Textarea v-model="accessWhiteList" :rows="5" placeholder="owner/repo&#10;library/*" />
          </div>
          <div class="space-y-1.5">
            <label class="text-sm font-medium">仓库黑名单</label>
            <Textarea v-model="accessBlackList" :rows="5" placeholder="baduser/*" />
          </div>
        </div>
        <div class="mt-4 space-y-1.5">
          <label class="text-sm font-medium">上游代理（SOCKS5 / HTTP）</label>
          <Input v-model="accessProxy" placeholder="socks5://127.0.0.1:1080 或留空" />
          <p class="text-xs text-muted-foreground">留空表示不使用上游代理；保存后立即重建 HTTP 客户端</p>
        </div>
      </Card>

      <!-- 缓存 -->
      <Card class="p-5">
        <h2 class="mb-4 font-semibold">Token / Manifest 缓存</h2>
        <div class="flex flex-wrap items-end gap-6">
          <label class="flex items-center gap-2 text-sm">
            <Switch v-model="cacheEnabled" />
            <span>启用缓存</span>
          </label>
          <div class="w-48 space-y-1.5">
            <label class="text-sm font-medium">默认 TTL</label>
            <Input v-model="cacheTTL" placeholder="20m" />
          </div>
        </div>
        <p class="mt-2 text-xs text-muted-foreground">时长格式如 20m、1h30m、90s；同时控制 Token 与 Manifest 缓存</p>
      </Card>

      <!-- 加速节点 -->
      <Card class="p-5">
        <div class="mb-4 flex items-center justify-between">
          <div>
            <h2 class="font-semibold">加速节点</h2>
            <p class="mt-1 text-xs text-muted-foreground">展示在前台供用户切换；name 留空时自动使用域名，url 需为 http(s) 完整地址</p>
          </div>
          <Button variant="outline" size="sm" @click="addNode">添加节点</Button>
        </div>
        <div v-if="nodes.length === 0" class="text-sm text-muted-foreground">未配置节点，前台仅使用当前站点域名</div>
        <div v-else class="space-y-2">
          <div v-for="(node, i) in nodes" :key="i" class="flex items-center gap-2">
            <Input v-model="node.name" placeholder="节点名称（可选）" class="w-44" />
            <Input v-model="node.url" placeholder="https://node.example.com" class="flex-1" />
            <Button variant="ghost" size="sm" @click="removeNode(i)">删除</Button>
          </div>
        </div>
      </Card>

      <!-- 内容功能开关 -->
      <Card class="p-5">
        <h2 class="mb-1 font-semibold">本地内容功能</h2>
        <p class="mb-4 text-xs text-muted-foreground">开启后前台才会展示友情链接与赞助商；条目内容在左侧「友情链接 / 赞助商」菜单中维护</p>
        <div class="grid gap-4 sm:grid-cols-2">
          <div class="space-y-3 rounded-lg border border-border/60 p-4">
            <label class="flex items-center gap-2 text-sm font-medium">
              <Switch v-model="friendsEnabled" />
              <span>启用友情链接</span>
            </label>
            <div class="space-y-1.5">
              <label class="text-xs text-muted-foreground">数据目录（相对配置文件目录）</label>
              <Input v-model="friendsDataDir" placeholder="data/friends" />
            </div>
          </div>
          <div class="space-y-3 rounded-lg border border-border/60 p-4">
            <label class="flex items-center gap-2 text-sm font-medium">
              <Switch v-model="sponsorsEnabled" />
              <span>启用赞助商</span>
            </label>
            <div class="space-y-1.5">
              <label class="text-xs text-muted-foreground">数据目录（相对配置文件目录）</label>
              <Input v-model="sponsorsDataDir" placeholder="data/sponsors" />
            </div>
          </div>
        </div>
      </Card>

      <!-- 管理后台设置 -->
      <Card class="p-5">
        <h2 class="mb-4 font-semibold">管理后台</h2>
        <div class="grid gap-4 sm:grid-cols-2 lg:grid-cols-4">
          <div class="space-y-1.5">
            <label class="text-sm font-medium">管理员用户名</label>
            <Input v-model="adminUsername" placeholder="admin" />
          </div>
          <div class="space-y-1.5">
            <label class="text-sm font-medium">会话有效期（小时）</label>
            <Input v-model="sessionHours" type="number" />
          </div>
          <div class="space-y-1.5">
            <label class="text-sm font-medium">记住我有效期（天）</label>
            <Input v-model="rememberDays" type="number" />
          </div>
          <label class="flex items-center gap-2 pt-6 text-sm">
            <Switch v-model="adminEnabled" />
            <span>启用管理后台</span>
          </label>
        </div>
        <p class="mt-2 text-xs text-muted-foreground">
          关闭管理后台后 /api/admin/* 全部返回 404；修改用户名会使现有会话立即失效。
        </p>
      </Card>

      <!-- 修改密码 -->
      <Card class="p-5">
        <h2 class="mb-1 flex items-center gap-2 font-semibold">
          <KeyRound class="size-4" />
          修改管理员密码
        </h2>
        <p class="mb-4 text-xs text-muted-foreground">
          修改后以 bcrypt 哈希写回 config.toml 并立即生效；除当前会话外其它会话全部失效
        </p>
        <div class="grid gap-4 sm:grid-cols-3">
          <div class="space-y-1.5">
            <label class="text-sm font-medium">当前密码</label>
            <Input v-model="currentPassword" type="password" autocomplete="current-password" />
          </div>
          <div class="space-y-1.5">
            <label class="text-sm font-medium">新密码</label>
            <Input v-model="newPassword" type="password" placeholder="至少 8 位，含字母和数字" autocomplete="new-password" />
          </div>
          <div class="space-y-1.5">
            <label class="text-sm font-medium">确认新密码</label>
            <Input v-model="confirmPassword" type="password" autocomplete="new-password" />
          </div>
        </div>
        <div class="mt-4">
          <Button variant="primary" :loading="changingPassword" @click="onChangePassword">
            <ShieldCheck class="size-4" />
            修改密码
          </Button>
        </div>
      </Card>
    </template>
  </div>
</template>
