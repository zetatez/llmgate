<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { tokensApi } from '../api'
import type { GatewayToken } from '../api'
import { fmtDateTime } from '../utils/format'
import { useCopy } from '../utils/copy'

const list = ref<GatewayToken[]>([])
const loading = ref(false)
const { copied, copy } = useCopy()

// 明文仅在创建/轮换/显式回显时出现一次，关闭弹窗后只保留末四位。
const plainToken = ref('')
const plainVisible = ref(false)

const createDialog = reactive({ visible: false, name: '', expiresInDays: 0, busy: false })

async function load() {
  loading.value = true
  try {
    list.value = await tokensApi.list()
  } catch (e: any) {
    ElMessage.error(e?.response?.data?.error || 'Failed to load tokens')
  } finally {
    loading.value = false
  }
}

function openCreate() {
  Object.assign(createDialog, { visible: true, name: '', expiresInDays: 0, busy: false })
}

async function submitCreate() {
  createDialog.busy = true
  try {
    const t = await tokensApi.create({
      name: createDialog.name.trim() || 'default',
      expires_in_days: +createDialog.expiresInDays || 0,
    })
    createDialog.visible = false
    showPlain(t.token || '')
    await load()
  } catch (e: any) {
    ElMessage.error(e?.response?.data?.error || 'Failed to create token')
  } finally {
    createDialog.busy = false
  }
}

function showPlain(token: string) {
  plainToken.value = token
  plainVisible.value = !!token
}

async function reveal(t: GatewayToken) {
  try {
    const r = await tokensApi.reveal(t.id)
    showPlain(r.token || '')
  } catch (e: any) {
    ElMessage.error(e?.response?.data?.error || 'Failed to read token')
  }
}

async function copyToken(t: GatewayToken) {
  try {
    const r = await tokensApi.reveal(t.id)
    const plain = r.token || ''
    if (!plain) {
      ElMessage.error('Token cannot be recovered')
      return
    }
    if (await copy(plain, `token:${t.id}`)) ElMessage.success('Copied')
    else ElMessage.error('Copy failed')
  } catch (e: any) {
    ElMessage.error(e?.response?.data?.error || 'Failed to copy token')
  }
}

async function toggle(t: GatewayToken) {
  const next = t.enabled ? 0 : 1
  try {
    await tokensApi.update(t.id, { enabled: next })
    t.enabled = next
  } catch (e: any) {
    ElMessage.error(e?.response?.data?.error || 'Operation failed')
  }
}

async function rotate(t: GatewayToken) {
  await ElMessageBox.confirm(`ReNew token "${t.name}"? The old token stops working immediately.`, 'ReNew token', { type: 'warning' })
  try {
    const r = await tokensApi.rotate(t.id)
    showPlain(r.token || '')
    ElMessage.success('Token renewed')
    await load()
  } catch (e: any) {
    ElMessage.error(e?.response?.data?.error || 'Failed to ReNew')
  }
}

async function remove(t: GatewayToken) {
  await ElMessageBox.confirm(`Delete token "${t.name}"? Clients using it will lose access.`, 'Delete token', { type: 'warning' })
  try {
    await tokensApi.remove(t.id)
    list.value = list.value.filter((x) => x.id !== t.id)
    ElMessage.success('Deleted')
  } catch (e: any) {
    ElMessage.error(e?.response?.data?.error || 'Failed to delete')
  }
}

onMounted(load)
</script>

<template>
  <div>
    <el-card shadow="never">
      <template #header>
        <div class="head">
          <span class="dim">{{ list.length }} API Key(s)</span>
          <el-button type="primary" size="small" @click="openCreate">New Token</el-button>
        </div>
      </template>

      

      <el-table v-loading="loading" :data="list" size="small" empty-text="No tokens yet">
        <el-table-column label="Name" min-width="180" show-overflow-tooltip>
          <template #default="{ row }"><b>{{ row.name || 'default' }}</b></template>
        </el-table-column>
        <el-table-column label="Token" width="160">
          <template #default="{ row }">
            <code>sk-...{{ row.token_tail || '****' }}</code>
          </template>
        </el-table-column>
        <el-table-column label="Status" width="100">
          <template #default="{ row }">
            <el-switch :model-value="row.enabled === 1" @change="toggle(row)" />
          </template>
        </el-table-column>
        <el-table-column label="Expires" width="150">
          <template #default="{ row }">{{ row.expires_at ? fmtDateTime(row.expires_at) : 'never' }}</template>
        </el-table-column>
        <el-table-column label="Last used" width="150">
          <template #default="{ row }">{{ fmtDateTime(row.last_used_at, 'never') }}</template>
        </el-table-column>
        <el-table-column label="Created" width="150">
          <template #default="{ row }">{{ fmtDateTime(row.created_at) }}</template>
        </el-table-column>
        <el-table-column label="Actions" width="220" fixed="right">
          <template #default="{ row }">
            <el-button link type="primary" size="small" @click="copyToken(row)">{{ copied === `token:${row.id}` ? 'copied' : 'Copy' }}</el-button>
            <el-button link type="primary" size="small" @click="reveal(row)">Show</el-button>
            <el-button link type="primary" size="small" @click="rotate(row)">ReNew</el-button>
            <el-button link type="danger" size="small" @click="remove(row)">Delete</el-button>
          </template>
        </el-table-column>
      </el-table>
    </el-card>

    <el-dialog v-model="createDialog.visible" title="New API Key" width="480px">
      <el-form label-width="120px">
        <el-form-item label="Name"><el-input v-model="createDialog.name" placeholder="e.g. claude-code / laptop" /></el-form-item>
        <el-form-item label="Expires in (days)">
          <el-input-number v-model="createDialog.expiresInDays" :min="0" :max="3650" />
          <span class="tip">0 = never expires</span>
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="createDialog.visible = false">Cancel</el-button>
        <el-button type="primary" :loading="createDialog.busy" @click="submitCreate">Create</el-button>
      </template>
    </el-dialog>

    <el-dialog v-model="plainVisible" title="Your API Key" width="560px">
      <el-alert type="warning" :closable="false" class="mb" title="Copy it now. You can reveal it again from the token list." />
      <div class="token-row">
        <code class="token-plain">{{ plainToken }}</code>
        <el-button type="primary" size="small" @click="copy(plainToken, 'plain')">{{ copied === 'plain' ? 'copied' : 'Copy' }}</el-button>
      </div>
    </el-dialog>
  </div>
</template>

<style scoped>
.head { display: flex; justify-content: space-between; align-items: center; }
.mb { margin-bottom: 10px; }
.dim { color: var(--ll-muted); }
.tip { font-size: 11.5px; color: var(--ll-muted); margin-left: 8px; }
.token-row { display: flex; align-items: center; gap: 8px; }
.token-plain { flex: 1; word-break: break-all; background: var(--ll-soft); padding: 8px 10px; border-radius: 6px; }
</style>