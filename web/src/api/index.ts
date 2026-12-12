import { adminApi } from './client'
import type {
  Channel, ChannelDayStat, ChannelKeyItem, DashboardPayload, GatewayToken, ModelRoute,
  ModelUsage, RequestLog, SettingItem, SettingValue, UsageModelPoint, UsagePoint, UsageSummary,
} from './types'

interface DataEnvelope<T> { data: T }

const unwrap = <T>(res: { data: DataEnvelope<T> }): T => res.data.data

// KeyEntry 是新增 Key 的提交形态：显式 ak/sk 优先，key 为旧版合并写法（"AK:SK" 或纯 SK）。
export interface KeyEntry {
  name?: string
  source?: string
  remark?: string
  key?: string
  ak?: string
  sk?: string
}

export const channelsApi = {
  list: () => adminApi.get<DataEnvelope<Channel[]>>('/channels').then(unwrap),
  create: (d: Partial<Channel> & { keys?: string[] }) => adminApi.post<DataEnvelope<{ id: number }>>('/channels', d).then(unwrap),
  update: (id: number, d: Partial<Channel>) => adminApi.put<DataEnvelope<Channel>>(`/channels/${id}`, d).then(unwrap),
  remove: (id: number) => adminApi.delete(`/channels/${id}`),
  test: (id: number) => adminApi.post<DataEnvelope<{ ok: boolean; error?: string; latency_ms?: number; status?: number }>>(`/channels/${id}/test`).then(unwrap),
  resetPenalties: () => adminApi.post<DataEnvelope<string>>('/penalties/reset', {}).then(unwrap),
  testKey: (keyId: number) =>
    adminApi.post<DataEnvelope<{ ok: boolean; status?: number; error?: string; latency_ms?: number }>>(`/channels/keys/${keyId}/test`, {}).then(unwrap),
  keySecret: (keyId: number) =>
    adminApi.get<DataEnvelope<{ key: string; ak: string; sk: string }>>(`/channels/keys/${keyId}/secret`).then(unwrap),

  keys: (id: number) => adminApi.get<DataEnvelope<ChannelKeyItem[]>>(`/channels/${id}/keys`).then(unwrap),
  addKeys: (id: number, keys: KeyEntry[]) =>
    adminApi.post<DataEnvelope<{ added: number }>>(`/channels/${id}/keys`, { keys }).then(unwrap),
  updateKey: (keyId: number, d: { name?: string; source?: string; remark?: string; key?: string; ak?: string; sk?: string; enabled?: number; weight?: number }) =>
    adminApi.put<DataEnvelope<ChannelKeyItem>>(`/channels/keys/${keyId}`, d).then(unwrap),
  removeKey: (keyId: number) => adminApi.delete(`/channels/keys/${keyId}`),
}

export const modelRoutesApi = {
  list: () => adminApi.get<DataEnvelope<ModelRoute[]>>('/model-routes').then(unwrap),
  create: (d: Partial<ModelRoute>) => adminApi.post<DataEnvelope<{ id: number }>>('/model-routes', d).then(unwrap),
  update: (id: number, d: Partial<ModelRoute>) => adminApi.put<DataEnvelope<ModelRoute>>(`/model-routes/${id}`, d).then(unwrap),
  remove: (id: number) => adminApi.delete(`/model-routes/${id}`),
}

export const tokensApi = {
  list: () => adminApi.get<DataEnvelope<GatewayToken[]>>('/tokens').then(unwrap),
  create: (d: { name?: string; expires_in_days?: number }) =>
    adminApi.post<DataEnvelope<GatewayToken>>('/tokens', d).then(unwrap),
  reveal: (id: number) => adminApi.get<DataEnvelope<GatewayToken>>(`/tokens/${id}/secret`).then(unwrap),
  update: (id: number, d: { name?: string; enabled?: number; expires_in_days?: number }) =>
    adminApi.put<DataEnvelope<GatewayToken>>(`/tokens/${id}`, d).then(unwrap),
  rotate: (id: number) => adminApi.post<DataEnvelope<GatewayToken>>(`/tokens/${id}/rotate`, {}).then(unwrap),
  remove: (id: number) => adminApi.delete(`/tokens/${id}`),
}

export const logsApi = {
  list: (params: Record<string, string | number>) =>
    adminApi.get<DataEnvelope<RequestLog[]>>('/logs', { params }).then(unwrap),
  count: (params: Record<string, string | number>) =>
    adminApi.get<DataEnvelope<number>>('/logs/count', { params }).then(unwrap),
  dashboard: (days = 7) =>
    adminApi.get<DataEnvelope<DashboardPayload>>('/logs/usage/dashboard', { params: { days } }).then(unwrap),
}

export const gatewayApi = {
  endpoints: () => adminApi.get<DataEnvelope<string[]>>('/gateway-endpoints').then(unwrap),
}

export const settingsApi = {
  get: () => adminApi.get<DataEnvelope<SettingItem[]>>('/settings').then(unwrap),
  update: (items: SettingValue[]) => adminApi.put<DataEnvelope<string>>('/settings', { data: items }).then(unwrap),
}

export interface SyncResult { at: number; created: number; skipped: number; removed: number; errored: number; cost_ms: number }

export const syncApi = {
  now: () => adminApi.post<DataEnvelope<SyncResult>>('/model-sync').then(unwrap),
}

export type { Channel, ChannelDayStat, ChannelKeyItem, DashboardPayload, GatewayToken, ModelRoute, ModelUsage, RequestLog, SettingItem, SettingValue, UsageModelPoint, UsagePoint, UsageSummary }