<script setup lang="ts">
import { computed, nextTick, onMounted, reactive, ref } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { channelsApi, portalApi, syncApi, usersApi } from '../api'
import type { Channel, ChannelKeyItem, User, UserChannel, UserKey } from '../api'
import { fmtDateTime } from '../utils/format'
import { useCopy } from '../utils/copy'
import RequestLogsPanel from '../components/RequestLogsPanel.vue'

// 与 admin 共用同一套页面；scope=user 时使用用户端 API，数据与权限按本人收窄
const props = defineProps<{ scope?: 'admin' | 'user' }>()
const isUser = computed(() => props.scope === 'user')
const myID = ref(0)
const ownerLabels = ref<Record<number, string>>({})

// ---------- Channel list ----------
const list = ref<Channel[]>([])
const loading = ref(false)
const selected = ref<Channel | null>(null)
const users = ref<User[]>([])
// 渠道表实例：程序化选中首行时用 setCurrentRow 同步高亮
const channelTable = ref<{ setCurrentRow: (row: Channel) => void } | null>(null)

const channelDialog = reactive({ visible: false, editing: false, id: 0, name: '', base_url: '', adapter: 'openai', priority: 0, weight: 1, timeout_ms: 60000, enabled: 1, keys: '', headers: '', note: '', mode: 'create' as 'reuse' | 'create', reuseId: 0 })

function toChannel(c: UserChannel): Channel {
  ownerLabels.value[c.user_id] = c.user_id === 0 ? 'Admin' : (c.owner_name || 'User')
  return {
    id: c.id, user_id: c.user_id, name: c.name, base_url: c.base_url, adapter: c.adapter,
    priority: c.priority, weight: c.weight, timeout_ms: c.timeout_ms || 60000, enabled: c.enabled,
    health_state: c.health_state, extra_headers: c.extra_headers || '{}', note: c.note, created_at: 0, updated_at: 0,
  }
}

async function load() {
  loading.value = true
  try {
    list.value = isUser.value
      ? (await portalApi.channels()).map(toChannel)
      : await channelsApi.list()
    if (selected.value) {
      const fresh = list.value.find((c) => c.id === selected.value!.id)
      selected.value = fresh ?? null
    }
  } finally { loading.value = false }
}

function selectChannel(ch: Channel) {
  selected.value = ch
  keyFilter.value = ''
  loadKeys()
}

function openCreate() {
  Object.assign(channelDialog, {
    visible: true, editing: false, id: 0, name: '', base_url: '', adapter: 'openai', priority: 0, weight: 1,
    timeout_ms: 60000, enabled: 1, keys: '', headers: '', note: '',
    // 普通用户默认引导复用已有渠道：先选渠道加 Key，避免重复建渠道
    mode: isUser.value ? 'reuse' : 'create',
    reuseId: isUser.value ? (list.value[0]?.id ?? 0) : 0,
  })
}

// 复用已有渠道：选中渠道并直接打开 Add Key
function continueReuse() {
  const ch = list.value.find((c) => c.id === channelDialog.reuseId)
  if (!ch) { ElMessage.warning('Select an existing channel'); return }
  channelDialog.visible = false
  selectChannel(ch)
  openAdd('single')
}

function openEdit(ch: Channel) {
  selectChannel(ch) // 让下方 Keys 面板与编辑对象保持一致
  let headers = ''
  try { headers = JSON.stringify(JSON.parse(ch.extra_headers || '{}'), null, 2) } catch { headers = ch.extra_headers || '' }
  Object.assign(channelDialog, { visible: true, editing: true, id: ch.id, name: ch.name, base_url: ch.base_url, adapter: ch.adapter, priority: ch.priority, weight: ch.weight, timeout_ms: ch.timeout_ms, enabled: ch.enabled, keys: '', headers, note: ch.note })
}

// 批量导入只认 name=key，避免把 AK:SK 当成 name:key 拆错。
function parseKeyLines(text: string): Array<{ name: string; key: string }> {
  return text.split('\n').map((l) => l.trim()).filter(Boolean).map((line) => {
    const m = line.match(/^(.+?)\s*=\s*(.+)$/)
    if (m) return { name: m[1].trim(), key: m[2].trim() }
    return { name: '', key: line }
  })
}

async function submitChannel() {
  if (!channelDialog.name.trim() || !channelDialog.base_url.trim()) { ElMessage.warning('Name and Base URL are required'); return }
  const d: any = {
    name: channelDialog.name, base_url: channelDialog.base_url, adapter: channelDialog.adapter,
    priority: +channelDialog.priority || 0, weight: +channelDialog.weight || 1, timeout_ms: +channelDialog.timeout_ms || 60000,
    enabled: channelDialog.enabled, note: channelDialog.note,
  }
  // Extra Headers：必须为 JSON 对象（允许空对象 {}）；留空视为清空
  const headersText = channelDialog.headers.trim()
  if (headersText) {
    let parsed: unknown
    try {
      parsed = JSON.parse(headersText)
    } catch {
      ElMessage.warning('Extra Headers is not valid JSON')
      return
    }
    if (parsed === null || typeof parsed !== 'object' || Array.isArray(parsed)) {
      ElMessage.warning('Extra Headers must be a JSON object')
      return
    }
    d.extra_headers = parsed
  } else {
    d.extra_headers = {}
  }
  const extraKeys = parseKeyLines(channelDialog.keys)
  if (extraKeys.length) d.keys = extraKeys
  try {
    if (isUser.value) {
      // 用户端只允许维护本人渠道；payload 与管理员端保持一致
      const payload: any = {
        name: d.name, base_url: d.base_url, adapter: d.adapter, priority: d.priority,
        weight: d.weight, timeout_ms: d.timeout_ms, enabled: d.enabled, note: d.note,
        extra_headers: d.extra_headers,
      }
      if (d.keys) payload.keys = d.keys
      if (channelDialog.editing) await portalApi.updateChannel(channelDialog.id, payload)
      else await portalApi.createChannel(payload)
    } else if (channelDialog.editing) await channelsApi.update(channelDialog.id, d)
    else await channelsApi.create(d)
    ElMessage.success('Saved')
    channelDialog.visible = false
    load()
  } catch (e: any) { ElMessage.error(e?.response?.data?.error || 'Failed to save') }
}

async function removeChannel(ch: Channel) {
  await ElMessageBox.confirm(`Delete channel "${ch.name}"? Its keys and routes will also be deleted.`, 'Delete Channel', { type: 'warning' })
  try {
    if (isUser.value) await portalApi.removeChannel(ch.id)
    else await channelsApi.remove(ch.id)
    if (selected.value?.id === ch.id) selected.value = null
    ElMessage.success('Deleted')
    load()
  } catch (e: any) { ElMessage.error(e?.response?.data?.error || 'Failed to delete') }
}

// 快捷启用/停用渠道
async function toggleChannel(ch: Channel) {
  const d: any = { enabled: ch.enabled ? 0 : 1 }
  if (!d.enabled) {
    try {
      await ElMessageBox.confirm(`Disable channel "${ch.name}"? Its requests will stop immediately.`, 'Disable channel', { type: 'warning' })
    } catch { return }
  }
  try {
    if (isUser.value) await portalApi.updateChannel(ch.id, { enabled: d.enabled } as any)
    else await channelsApi.update(ch.id, d)
    ch.enabled = d.enabled
    ElMessage.success(d.enabled ? 'Channel enabled' : 'Channel disabled')
  } catch (e: any) { ElMessage.error('Operation failed: ' + (e?.response?.data?.error || e)) }
}

async function testChannel(ch: Channel) {
  try {
    const r = await channelsApi.test(ch.id)
    if (r.ok) ElMessage.success(`Connection OK (${r.latency_ms}ms)`)
    else ElMessage.error(`Connection failed: ${r.error || `status ${r.status}`}`)
  } catch (e: any) { ElMessage.error(e?.response?.data?.error || 'Test failed') }
}

async function clearCooldowns() {
  clearing.value = true
  try {
    await channelsApi.resetPenalties()
    ElMessage.success('Cooldowns cleared')
    await load()
  } catch (e: any) {
    ElMessage.error(e?.response?.data?.error || 'Failed to clear cooldowns')
  } finally {
    clearing.value = false
  }
}

// 立即全局同步一次模型路由（等效定时任务立即执行）
const syncing = ref(false)
const clearing = ref(false)
async function syncNow() {
  if (syncing.value) return
  syncing.value = true
  try {
    const r = isUser.value ? await portalApi.syncModels() : await syncApi.now()
    ElMessage.success(`Synced: +${r.created} new, -${r.removed} stale, ${r.skipped} kept${r.errored ? `, ${r.errored} channel(s) failed` : ''} (${r.cost_ms}ms)`)
    if (r.errored > 0) ElMessage.warning(`${r.errored} channel(s) failed to sync — check channel keys/connectivity`)
  } catch (e: any) { ElMessage.error(e?.response?.data?.error || 'Sync failed') } finally { syncing.value = false }
}

// ---------- Key pool (master-detail) ----------
const keys = ref<ChannelKeyItem[]>([])
const keyFilter = ref('')
const statusFilter = ref<'all' | 'enabled' | 'disabled'>('all')
const keysLoading = ref(false)
// 明文只在复制时取一次，按 key id 缓存；列表里的 AK/SK 展示直接用后端返回的掩码
const keySecrets = ref<Record<number, { key: string; ak: string; sk: string }>>({})

// 渠道表固定 5 行：紧凑样式下行高 28px、表头 32px（见下方 .channel-table 规则）。
// 5 行 + 表头 = 5 × 28 + 32 = 172px
const CHANNEL_TABLE_H = 172

// Keys 表同样固定 5 行：表头 32px + 5 × 28px = 172px
const KEYS_TABLE_H = 172

const filteredKeys = computed(() => {
  const q = keyFilter.value.trim().toLowerCase()
  return keys.value.filter((k) => {
    if (statusFilter.value === 'enabled' && !k.enabled) return false
    if (statusFilter.value === 'disabled' && k.enabled) return false
    if (!q) return true
    return (k.name || '').toLowerCase().includes(q) ||
      (k.remark || '').toLowerCase().includes(q) ||
      (k.key_tail || '').toLowerCase().includes(q)
  })
})

const keyStats = computed(() => {
  const total = keys.value.length
  const enabled = keys.value.filter((k) => k.enabled).length
  return { total, enabled }
})

function toKeyItem(k: UserKey): ChannelKeyItem {
  const channelOn = selected.value?.enabled === 1
  return {
    id: k.id, channel_id: k.channel_id, user_id: myID.value, owner_name: 'You',
    name: k.name, source: k.source, remark: k.remark, masked: k.masked, key_tail: k.key_tail,
    has_ak: k.has_ak, ak_masked: k.ak_masked, sk_masked: k.sk_masked,
    enabled: k.enabled, effective_enabled: k.enabled === 1 && channelOn ? 1 : 0, weight: 1, last_used_at: k.last_used_at,
  }
}

async function loadKeys() {
  if (!selected.value) return
  keySecrets.value = {}
  keysLoading.value = true
  try {
    if (isUser.value) {
      const all = await portalApi.keys()
      keys.value = all.filter((k) => k.channel_id === selected.value!.id).map(toKeyItem)
    } else {
      keys.value = await channelsApi.keys(selected.value.id)
    }
  } finally { keysLoading.value = false }
}

async function toggleKey(k: ChannelKeyItem) {
  const next = k.enabled ? 0 : 1
  if (!next) {
    try {
      await ElMessageBox.confirm(`Disable key "${k.name || k.key_tail}"? It will stop serving requests.`, 'Disable key', { type: 'warning' })
    } catch { return }
  }
  try {
    if (isUser.value) await portalApi.updateKey(k.id, { enabled: next })
    else await channelsApi.updateKey(k.id, { enabled: next })
    k.enabled = next
  } catch (e: any) { ElMessage.error('Operation failed: ' + (e?.response?.data?.error || e)) }
}

const { copied, copy } = useCopy()

// 掩码展示：列表接口已返回 AK/SK 的掩码，展示不再依赖按需拉取明文
function displaySecret(s: string | undefined): string {
  return s && s.trim() ? s : '—'
}

// 每行只取一次明文（后端按首个冒号拆成 ak / sk），复制 AK/SK 共用缓存
async function loadKeySecret(k: ChannelKeyItem): Promise<{ key: string; ak: string; sk: string } | null> {
  const cached = keySecrets.value[k.id]
  if (cached) return cached
  try {
    const s = isUser.value ? await portalApi.keySecret(k.id) : await channelsApi.keySecret(k.id)
    keySecrets.value = { ...keySecrets.value, [k.id]: s }
    return s
  } catch (e: any) {
    ElMessage.error(e?.response?.data?.error || 'Failed to read key')
    return null
  }
}

// 直接复制 AK 或 SK，无需菜单
async function copyPart(k: ChannelKeyItem, part: 'ak' | 'sk') {
  const s = await loadKeySecret(k)
  if (!s) return
  const text = part === 'ak' ? s.ak : s.sk
  if (!text) { ElMessage.warning(`This key has no ${part.toUpperCase()}`); return }
  if (await copy(text, `${k.id}:${part}`)) ElMessage.success(`Copied ${part.toUpperCase()}`)
  else ElMessage.error('Copy failed')
}

async function testKeyAction(k: ChannelKeyItem) {
  try {
    const r = isUser.value ? await portalApi.testKey(k.id) : await channelsApi.testKey(k.id)
    if (r.ok) ElMessage.success(`Key OK (${r.latency_ms}ms)`)
    else ElMessage.error(`Key failed: ${r.error || `status ${r.status}`}`)
  } catch (e: any) {
    ElMessage.error(e?.response?.data?.error || 'Key test failed')
  }
}

async function updateKeyWeight(k: ChannelKeyItem, weight: number) {
  try {
    if (isUser.value) await portalApi.updateKey(k.id, { weight: +weight || 1 } as any)
    else await channelsApi.updateKey(k.id, { weight: +weight || 1 })
    k.weight = +weight || 1
  } catch (e: any) { ElMessage.error('Failed to save weight') }
}

async function removeKey(k: ChannelKeyItem) {
  await ElMessageBox.confirm(`Delete key "${k.name || k.masked}"?`, 'Delete Key', { type: 'warning' })
  try {
    if (isUser.value) await portalApi.removeKey(k.id)
    else await channelsApi.removeKey(k.id)
    keys.value = keys.value.filter((x) => x.id !== k.id)
    ElMessage.success('Deleted')
  } catch (e: any) { ElMessage.error(e?.response?.data?.error || 'Failed to delete') }
}

// Edit account (name/remark, replace secret, enable, weight, owner)
const editKeyDialog = reactive({ visible: false, id: 0, name: '', remark: '', ak: '', sk: '', enabled: 1, weight: 1, user_id: 0, busy: false })

function openEditKey(k: ChannelKeyItem) {
  Object.assign(editKeyDialog, {
    visible: true, id: k.id, name: k.name, remark: k.remark, ak: '', sk: '', enabled: k.enabled, weight: k.weight, user_id: k.user_id || 0, busy: false,
  })
}

async function submitEditKey() {
  const ak = editKeyDialog.ak.trim()
  const sk = editKeyDialog.sk.trim()
  // AK/SK 要么一起重录，要么都留空保持原密钥；只填 AK 无法确定 SK，拒绝。
  if (ak && !sk) { ElMessage.warning('Please enter the SK as well when replacing the AK'); return }
  editKeyDialog.busy = true
  try {
    const d: any = { name: editKeyDialog.name, remark: editKeyDialog.remark, enabled: editKeyDialog.enabled, weight: +editKeyDialog.weight || 1, user_id: editKeyDialog.user_id || 0 }
    if (sk) d.key = composeSecret(ak, sk)
    if (isUser.value) {
      delete d.user_id
      await portalApi.updateKey(editKeyDialog.id, d)
    } else {
      await channelsApi.updateKey(editKeyDialog.id, d)
    }
    ElMessage.success(sk ? 'Saved (secret replaced)' : 'Saved')
    editKeyDialog.visible = false
    await loadKeys()
  } catch (e: any) { ElMessage.error(e?.response?.data?.error || 'Failed to save') } finally { editKeyDialog.busy = false }
}

// Add key
const addDialog = reactive({ visible: false, mode: 'single' as 'single' | 'batch', name: '', remark: '', ak: '', sk: '', batchText: '', busy: false })

// 录入时 AK/SK 分开填：AK 可选，填了就按 "AK:SK" 存储（后端按首个冒号拆分）。
function composeSecret(ak: string, sk: string): string {
  const a = ak.trim()
  const s = sk.trim()
  return a ? `${a}:${s}` : s
}

function openAdd(mode: 'single' | 'batch' = 'single') {
  Object.assign(addDialog, { visible: true, mode, name: '', remark: '', ak: '', sk: '', batchText: '', busy: false })
}

function resetAddForm() {
  addDialog.name = ''; addDialog.remark = ''; addDialog.ak = ''; addDialog.sk = ''
}

async function submitAdd() {
  if (!selected.value) return
  addDialog.busy = true
  try {
    const entries: Array<{ name?: string; remark?: string; key: string }> = []
    if (addDialog.mode === 'single') {
      if (!addDialog.sk.trim()) { ElMessage.warning('Please enter the SK'); return }
      entries.push({ name: addDialog.name, remark: addDialog.remark, key: composeSecret(addDialog.ak, addDialog.sk) })
    } else {
      const lines = parseKeyLines(addDialog.batchText)
      if (!lines.length) { ElMessage.warning('Nothing to add'); return }
      entries.push(...lines.map((l) => ({ name: l.name, key: l.key })))
    }
    const r = isUser.value
      ? await portalApi.addKeys(selected.value.id, entries)
      : await channelsApi.addKeys(selected.value.id, entries)
    ElMessage.success(`Added ${r.added} key(s)`)
    if (addDialog.mode === 'single') resetAddForm()
    else addDialog.batchText = ''
    await loadKeys()
  } catch (e: any) { ElMessage.error(e?.response?.data?.error || 'Failed to add') } finally { addDialog.busy = false }
}

async function loadUsers() {
  try { users.value = await usersApi.list() } catch { /* keep empty */ }
}

function ownerName(id: number): string {
  if (isUser.value) return ownerLabels.value[id] || (id === 0 ? 'Admin' : '—')
  const u = users.value.find((x) => x.id === id)
  return u ? (u.username || u.name) : '—'
}

onMounted(async () => {
  if (isUser.value) {
    try { myID.value = (await portalApi.me()).id } catch { /* ignore */ }
  } else {
    loadUsers()
  }
  try {
    await load()
  } catch {
    return // 列表加载失败时保持未选中，显示占位卡片
  }
  // 首次加载后默认选中第一个渠道，Keys 面板随之就位
  await nextTick()
  const first = list.value[0]
  if (!first || selected.value) return
  // 先同步表格高亮（current-change 会走上面的 selectChannel 并加载 Key），
  // 未能触发时再兜底选中一次，保证只加载一次 Key。
  channelTable.value?.setCurrentRow(first)
  if (selected.value !== first) selectChannel(first)
})
</script>

<template>
  <div>
    <!-- 上下布局：上方渠道 + Key（内部滚动），下方约 45% 视口的请求日志 -->
    <div class="channels-page">
      <div class="channels-main">
        <el-card shadow="never" class="channel-card">
          <template #header>
            <div class="head">
              <span class="dim">{{ list.length }} channel(s)</span>
              <div>
                <el-button v-if="!isUser" size="small" class="mr" :loading="clearing" :disabled="clearing" @click="clearCooldowns">
                  {{ clearing ? 'Clearing…' : 'Clear cooldowns' }}
                </el-button>
                <el-button
                  size="small"
                  class="mr"
                  :loading="syncing"
                  :disabled="syncing"
                  @click="syncNow"
                >
                  {{ syncing ? 'Syncing…' : 'Sync All Routes' }}
                </el-button>
                <el-button type="primary" size="small" @click="openCreate">Add Channel</el-button>
              </div>
            </div>
          </template>
          <el-table
            ref="channelTable"
            v-loading="loading"
            :data="list"
            size="small"
            :height="CHANNEL_TABLE_H"
            class="channel-table"
            highlight-current-row
            empty-text="No channels yet"
            @current-change="(row: Channel) => row && selectChannel(row)"
          >
            <el-table-column prop="name" label="Name" min-width="180" show-overflow-tooltip />
            <el-table-column prop="adapter" label="Adapter" width="100" />
            <el-table-column prop="base_url" label="Base URL" min-width="260" show-overflow-tooltip />
            <el-table-column label="Owner" width="130" show-overflow-tooltip>
              <template #default="{ row }">
                <el-tag v-if="row.user_id" size="small" type="success" effect="light">{{ ownerName(row.user_id) }}</el-tag>
                <span v-else class="dim">Admin</span>
              </template>
            </el-table-column>
            <el-table-column label="Status" width="90">
              <template #default="{ row }">
                <el-switch :model-value="row.enabled === 1" :disabled="isUser && row.user_id !== myID" @change="toggleChannel(row)" />
              </template>
            </el-table-column>
            <el-table-column prop="priority" label="Priority" width="80" />
            <el-table-column prop="weight" label="Weight" width="80" />
            <el-table-column v-if="!isUser" label="Keys / Routes" width="120" align="right">
              <template #default="{ row }">{{ row.key_count ?? 0 }} / {{ row.route_count ?? 0 }}</template>
            </el-table-column>
            <el-table-column label="Health" width="100">
              <template #default="{ row }">
                <el-tag :type="row.health_state === 'cooldown' ? 'danger' : 'success'" size="small">{{ row.health_state === 'cooldown' ? 'Cooling' : 'OK' }}</el-tag>
              </template>
            </el-table-column>
            <el-table-column label="Actions" width="230" fixed="right">
              <template #default="{ row }">
                <el-button v-if="!isUser && row.adapter !== 'deepgram'" link type="primary" size="small" @click.stop="testChannel(row)">Test</el-button>
                <template v-if="!isUser || row.user_id === myID">
                  <el-button link type="primary" size="small" @click.stop="openEdit(row)">Edit</el-button>
                  <el-button link type="danger" size="small" @click.stop="removeChannel(row)">Delete</el-button>
                </template>
              </template>
            </el-table-column>
          </el-table>
        </el-card>

        <!-- 选中渠道的 Key 池：内联跟随在渠道列表下方，不放进任何 Tab -->
        <el-card v-if="selected" shadow="never" class="keys-card">
          <template #header>
            <div class="head">
              <span>
                Keys · <b>{{ selected.name }}</b>
                <el-tag size="small" class="ml">{{ keyStats.total }} key(s)</el-tag>
                <el-tag v-if="keyStats.enabled < keyStats.total" type="warning" size="small" class="ml">{{ keyStats.enabled }} enabled</el-tag>
              </span>
              <div class="toolbar">
                <el-input v-model="keyFilter" placeholder="Search name/remark/tail" clearable style="width: 200px" class="mr" />
                <el-select v-model="statusFilter" style="width: 110px" class="mr">
                  <el-option label="All" value="all" />
                  <el-option label="Enabled" value="enabled" />
                  <el-option label="Disabled" value="disabled" />
                </el-select>
                <span class="count">showing {{ filteredKeys.length }}/{{ keys.length }}</span>
                <el-button size="small" class="ml" @click="openAdd('batch')">Bulk Import</el-button>
                <el-button type="primary" size="small" @click="openAdd('single')">Add Key</el-button>
              </div>
            </div>
          </template>

          <el-alert
            v-if="selected.enabled !== 1"
            type="warning"
            :closable="false"
            class="mb"
            title="Channel disabled; its keys are unused."
          />

          <!-- 行式表格：一次载入全部，表头冻结，固定 5 行后内部滚动 -->
          <el-table v-loading="keysLoading" :data="filteredKeys" size="small" :height="KEYS_TABLE_H" row-key="id" class="keys-table" empty-text="No keys yet">
            <el-table-column type="index" label="#" width="45" />
            <el-table-column label="Name" min-width="130" show-overflow-tooltip>
              <template #default="{ row }"><b :class="{ dim: !row.name }">{{ row.name || 'Unnamed' }}</b></template>
            </el-table-column>
            <el-table-column label="Owner" width="120" show-overflow-tooltip>
              <template #default="{ row }">
                <el-tag v-if="row.user_id" size="small" type="success">{{ row.owner_name || '—' }}</el-tag>
                <el-tag v-else size="small" type="info">Admin</el-tag>
              </template>
            </el-table-column>
            <el-table-column label="Remark" min-width="150" show-overflow-tooltip>
              <template #default="{ row }">{{ row.remark || '—' }}</template>
            </el-table-column>
            <el-table-column label="AK" width="190" show-overflow-tooltip>
              <template #default="{ row }">
                <div class="token-cell">
                  <code :class="{ dim: !row.has_ak }">{{ displaySecret(row.ak_masked) }}</code>
                  <el-button v-if="row.has_ak" link type="primary" size="small" @click="copyPart(row, 'ak')">{{ copied === row.id + ':ak' ? 'copied' : 'Copy' }}</el-button>
                </div>
              </template>
            </el-table-column>
            <el-table-column label="SK" width="190" show-overflow-tooltip>
              <template #default="{ row }">
                <div class="token-cell">
                  <code :class="{ dim: !row.key_tail }">{{ displaySecret(row.sk_masked) }}</code>
                  <el-button v-if="row.key_tail" link type="primary" size="small" @click="copyPart(row, 'sk')">{{ copied === row.id + ':sk' ? 'copied' : 'Copy' }}</el-button>
                </div>
              </template>
            </el-table-column>
            <el-table-column label="Weight" width="100">
              <template #default="{ row }">
                <el-input-number :model-value="row.weight" :min="1" size="small" controls-position="right" style="width: 90px" @change="(v: any) => updateKeyWeight(row, v)" />
              </template>
            </el-table-column>
            <el-table-column prop="last_used_at" label="Last used" width="140" sortable>
              <template #default="{ row }">{{ fmtDateTime(row.last_used_at, 'never') }}</template>
            </el-table-column>
            <el-table-column label="Status" width="150" fixed="right">
              <template #default="{ row }">
                <el-switch :model-value="row.enabled === 1" @change="toggleKey(row)" />
                <el-tooltip :content="row.effective_enabled ? 'Key and channel enabled: participates in routing' : (selected?.enabled ? 'Key is individually disabled' : 'Channel is disabled: key is stored but not used')">
                  <el-tag v-if="row.enabled && !row.effective_enabled" type="info" size="small" class="ml">channel off</el-tag>
                  <el-tag v-else :type="row.effective_enabled ? 'success' : 'info'" size="small" class="ml">
                    {{ row.effective_enabled ? 'Active' : 'Off' }}
                  </el-tag>
                </el-tooltip>
              </template>
            </el-table-column>
            <el-table-column label="Actions" width="170" fixed="right">
              <template #default="{ row }">
                <el-button v-if="selected?.adapter !== 'deepgram'" link type="primary" size="small" @click="testKeyAction(row)">Test</el-button>
                <el-button link type="primary" size="small" @click="openEditKey(row)">Edit</el-button>
                <el-button link type="danger" size="small" @click="removeKey(row)">Remove</el-button>
              </template>
            </el-table-column>
          </el-table>
        </el-card>
        <el-card v-else shadow="never" class="placeholder-card">
          <el-empty description="Select a channel to manage its keys" :image-size="40" />
        </el-card>
      </div>

      <div class="channels-logs">
        <RequestLogsPanel
          dense
          fill
          :scope="scope"
          compact
        />
      </div>
    </div>

    <!-- Channel edit / create -->
    <el-dialog v-model="channelDialog.visible" :title="channelDialog.editing ? 'Edit Channel' : (isUser ? 'Add Channel / Key' : 'Add Channel')" width="560px">
      <el-radio-group v-if="isUser && !channelDialog.editing" v-model="channelDialog.mode" class="mb">
        <el-radio-button value="reuse">Use existing channel</el-radio-button>
        <el-radio-button value="create">Create new channel</el-radio-button>
      </el-radio-group>

      <template v-if="isUser && !channelDialog.editing && channelDialog.mode === 'reuse'">
        <el-alert type="info" :closable="false" class="mb" title="Prefer an existing channel — just add your key." />
        <el-form label-width="110px">
          <el-form-item label="Channel" required>
            <el-select v-model="channelDialog.reuseId" style="width: 100%" filterable>
              <el-option v-for="c in list" :key="c.id" :label="`${c.name} · ${c.base_url}`" :value="c.id" />
            </el-select>
          </el-form-item>
        </el-form>
      </template>

      <el-form v-else label-width="110px">
        <el-form-item label="Name" required><el-input v-model="channelDialog.name" /></el-form-item>
        <el-form-item label="Base URL" required><el-input v-model="channelDialog.base_url" placeholder="https://api.deepseek.com or .../v1" /></el-form-item>
        <el-form-item label="Protocol"><el-select v-model="channelDialog.adapter" style="width: 100%"><el-option label="OpenAI compatible" value="openai" />
              <el-option label="Deepgram" value="deepgram" /></el-select></el-form-item>
        <el-form-item label="Priority"><el-input-number v-model="channelDialog.priority" :min="-10" :max="10" /><span class="tip">lower = preferred</span></el-form-item>
        <el-form-item label="Weight"><el-input-number v-model="channelDialog.weight" :min="1" /><span class="tip">higher = more traffic</span></el-form-item>
        <el-form-item label="Timeout (ms)"><el-input-number v-model="channelDialog.timeout_ms" :min="1000" :step="5000" /><span class="tip">upstream request timeout</span></el-form-item>
        <el-form-item label="Enabled"><el-switch v-model="channelDialog.enabled" :active-value="1" :inactive-value="0" /></el-form-item>
        <el-form-item v-if="!channelDialog.editing" label="API Keys">
          <el-input v-model="channelDialog.keys" type="textarea" :rows="3" placeholder="name=key, one per line (values may be AK:SK)" />
        </el-form-item>
        <el-form-item v-else label="API Keys">
          <div class="tip">Keys are managed in the <b>Keys</b> tab above: select the channel, then use <b>Edit</b> on a key to replace its secret.</div>
        </el-form-item>
        <el-form-item label="Note"><el-input v-model="channelDialog.note" /></el-form-item>
        <el-form-item label="Extra Headers">
          <el-input v-model="channelDialog.headers" type="textarea" :rows="3" class="code" placeholder='{"x-opencode-session":"your session"}' />
          <div class="tip">JSON headers sent upstream; optional.</div>
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="channelDialog.visible = false">Cancel</el-button>
        <el-button v-if="isUser && !channelDialog.editing && channelDialog.mode === 'reuse'" type="primary" @click="continueReuse">Add Key</el-button>
        <el-button v-else type="primary" @click="submitChannel">Save</el-button>
      </template>
    </el-dialog>

    <!-- Add key -->
    <el-dialog v-model="addDialog.visible" :title="`Add Key · ${selected?.name ?? ''}`" width="560px">
      <el-tabs v-model="addDialog.mode">
        <el-tab-pane label="Single" name="single">
          <el-form label-width="80px">
            <el-form-item label="Name"><el-input v-model="addDialog.name" placeholder="e.g. main / backup" /></el-form-item>
            <el-form-item label="Remark"><el-input v-model="addDialog.remark" placeholder="e.g. expires end of year" /></el-form-item>
            <el-form-item label="AK"><el-input v-model="addDialog.ak" autocomplete="off" placeholder="Access Key（可选，填了就按 AK:SK 保存）" /></el-form-item>
            <el-form-item label="SK" required><el-input v-model="addDialog.sk" autocomplete="off" placeholder="Secret Key / sk-...（必填）" /></el-form-item>
          </el-form>
          <el-button type="primary" :loading="addDialog.busy" @click="submitAdd">Add</el-button>
        </el-tab-pane>
        <el-tab-pane label="Bulk" name="batch">
          <el-input v-model="addDialog.batchText" type="textarea" :rows="6" placeholder="name=key, one per line (values may be AK:SK)" />
          <el-button type="primary" :loading="addDialog.busy" class="mt" @click="submitAdd">Add All</el-button>
        </el-tab-pane>
      </el-tabs>
    </el-dialog>

    <!-- Edit key -->
    <el-dialog v-model="editKeyDialog.visible" :title="`Edit Key · ${selected?.name ?? ''}`" width="480px">
      <el-form label-width="90px">
        <el-form-item label="Name"><el-input v-model="editKeyDialog.name" placeholder="e.g. main / backup" /></el-form-item>
        <el-form-item label="Remark"><el-input v-model="editKeyDialog.remark" placeholder="e.g. expires end of year" /></el-form-item>
        <el-form-item label="New AK">
          <el-input v-model="editKeyDialog.ak" autocomplete="new-password" name="llmgate-key-ak" placeholder="留空则保留原 AK（与 SK 一起重录）" />
        </el-form-item>
        <el-form-item label="New SK">
          <el-input v-model="editKeyDialog.sk" type="password" show-password autocomplete="new-password" name="llmgate-key-secret" placeholder="留空则保留原 SK" />
        </el-form-item>
        <el-form-item v-if="!isUser" label="Owner">
          <el-select v-model="editKeyDialog.user_id" style="width: 100%">
            <el-option label="Admin / global (not used by users)" :value="0" />
            <el-option v-for="u in users" :key="u.id" :label="`${u.name || u.username} (#${u.id})`" :value="u.id" />
          </el-select>
        </el-form-item>
        <el-form-item label="Enabled">
          <el-switch v-model="editKeyDialog.enabled" :active-value="1" :inactive-value="0" />
        </el-form-item>
        <el-form-item label="Weight"><el-input-number v-model="editKeyDialog.weight" :min="1" /></el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="editKeyDialog.visible = false">Cancel</el-button>
        <el-button type="primary" :loading="editKeyDialog.busy" @click="submitEditKey">Save</el-button>
      </template>
    </el-dialog>
  </div>
</template>

<style scoped>
.head { display: flex; justify-content: space-between; align-items: center; flex-wrap: wrap; gap: 8px; }
.toolbar { display: flex; align-items: center; flex-wrap: wrap; gap: 4px; }
/* 上下布局：页面高度锁定为视口减去顶栏(32px)与 main 上下内边距(2×16px) = 64px */
.channels-page { display: flex; flex-direction: column; gap: 8px; height: calc(100vh - 64px); min-height: 520px; }
.channels-main { flex: 0 0 auto; min-height: 0; display: flex; flex-direction: column; gap: 8px; }
.channel-card { flex: 0 0 auto; }
/* Keys 卡片自然高度（头部 + 工具栏 + 5 行表格），多余空间让给底部日志 */
.keys-card { flex: 0 0 auto; display: flex; flex-direction: column; }
.keys-card :deep(.el-card__body) { padding: 6px 10px; }
.placeholder-card { flex: 0 0 auto; }
/* 收紧两张卡片的头部/内边距与标题字号 */
.channel-card :deep(.el-card__header),
.keys-card :deep(.el-card__header),
.channel-card :deep(.el-card__body) { padding: 6px 10px; }
.channel-card .head,
.keys-card .head { font-size: 11.5px; gap: 6px; }
.keys-card .count { font-size: 10.5px; }
.channel-card :deep(.el-tag),
.keys-card :deep(.el-tag) { font-size: 9.5px; height: 18px; padding: 0 4px; }
/* 渠道/Keys 表：11px 字号 + 紧凑行距；行高固定，保证渠道表正好 5 行 */
.channel-table :deep(.el-table),
.keys-table :deep(.el-table) { font-size: 10.5px; }
.channel-table :deep(.el-table .cell),
.keys-table :deep(.el-table .cell) { padding: 0 5px; line-height: 1.25; }
.channel-table :deep(.el-table__cell),
.keys-table :deep(.el-table__cell) { padding: 3px 5px; }
.channel-table :deep(.el-table__header .el-table__cell),
.keys-table :deep(.el-table__header .el-table__cell) { height: 32px; font-size: 10.5px; }
.channel-table :deep(.el-table__body .el-table__cell),
.keys-table :deep(.el-table__body .el-table__cell) { height: 28px; }
/* 只隐藏渠道表与 Keys 表的纵向滚动条，滚轮/键盘滚动仍可用 */
.channel-table :deep(.el-scrollbar__bar.is-vertical),
.keys-table :deep(.el-scrollbar__bar.is-vertical) { display: none; }
/* AK/SK 列：值 + 复制按钮同一行，长密钥不换行撑开列宽 */
.token-cell { display: flex; align-items: center; gap: 6px; white-space: nowrap; }
/* 日志固定在底部约 45% 视口高度，高度与上方 Keys 内容无关 */
.channels-logs { flex: 0 0 45%; min-height: 200px; max-height: 65vh; display: flex; flex-direction: column; overflow: hidden; }
.channels-logs > * { min-height: 0; }
/* 窄屏：取消视口锁定，页面自然流动，日志移到渠道/Key 之后 */
@media (max-width: 900px) {
  .channels-page { height: auto; min-height: 0; }
  .channels-main { display: block; overflow: visible; }
  .keys-card, .placeholder-card { display: block; margin-top: 12px; }
  .channels-logs { flex: 0 0 auto; height: 45vh; min-height: 200px; }
}
.tip { font-size: 11.5px; color: var(--ll-muted); margin-left: 8px; }
.mt { margin-top: 12px; }
.mr { margin-right: 8px; }
.ml { margin-left: 6px; }
.mb { margin-bottom: 10px; }
.model-list { display: flex; flex-wrap: wrap; gap: 6px; max-height: 180px; overflow-y: auto; }
.model-tag { background: var(--ll-soft); border-radius: 4px; padding: 2px 8px; font-size: 11.5px; color: var(--ll-muted); }
.dim { color: var(--ll-muted); font-weight: normal; }
.count { font-size: 11.5px; color: var(--ll-muted); margin-right: 8px; }
</style>