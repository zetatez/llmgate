<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
// 按需引入 ECharts：只打包用到的柱/折线图与组件，显著缩小 Dashboard 包体。
import * as echarts from 'echarts/core'
import { BarChart, LineChart } from 'echarts/charts'
import { GridComponent, LegendComponent, TooltipComponent } from 'echarts/components'
import { CanvasRenderer } from 'echarts/renderers'

echarts.use([BarChart, LineChart, GridComponent, LegendComponent, TooltipComponent, CanvasRenderer])
import { logsApi, settingsApi } from '../api'
import type { DashboardPayload } from '../api'
import { ElMessage } from 'element-plus'
import { Connection, ChatDotRound, WarningFilled, CopyDocument, Refresh, Document, EditPen, CircleCheck } from '@element-plus/icons-vue'
import { usageVendorOf } from '../utils/vendor'
import { fmtShort } from '../utils/format'
import { useCopy } from '../utils/copy'
import { PALETTE, AXIS_TOOLTIP, buildDailyStack } from '../utils/chart'
import type { DailyTokenPoint } from '../utils/chart'

const router = useRouter()
const payload = ref<DashboardPayload | null>(null)
const loading = ref(false)
const logsPath = '/logs'
const chartEl = ref<HTMLDivElement>()
let chart: echarts.ECharts | null = null
const shareEl = ref<HTMLDivElement>()
let shareChart: echarts.ECharts | null = null
const hourEl = ref<HTMLDivElement>()
let hourChart: echarts.ECharts | null = null
const shareMode = ref<'model' | 'vendor'>('model')
const gatewayBase = ref('')
const days = ref(7)

function humanNum(n: number | null | undefined): string {
  if (n == null || Number.isNaN(n)) return '-'
  const abs = Math.abs(n)
  if (abs >= 1e9) return +(n / 1e9).toFixed(2) + 'B'
  if (abs >= 1e6) return +(n / 1e6).toFixed(2) + 'M'
  if (abs >= 1e3) return +(n / 1e3).toFixed(1) + 'k'
  return String(n)
}

async function load() {
  loading.value = true
  try {
    payload.value = await logsApi.dashboard(days.value)
  } catch (e: any) {
    ElMessage.error('Failed to load overview: ' + (e?.message || e))
  } finally {
    loading.value = false
    // 等待 v-if 的图表容器渲染完成后再初始化，否则首屏 ref 为空导致图表不显示
    await nextTick()
    renderChart()
    renderHourChart()
    renderShareChart()
  }
}

async function loadGatewayBase() {
  try {
    let p = '/'
    const items = await settingsApi.get()
    p = items.find((i) => i.key === 'gateway_prefix')?.val || '/'
    const prefix = p === '/' ? '' : p.replace(/\/$/, '')
    gatewayBase.value = `${window.location.origin}${prefix}/v1`
  } catch { /* keep fallback */ }
}

const { copied, copy } = useCopy()

async function copyGatewayBase() {
  if (await copy(gatewayBase.value, 'gw')) ElMessage.success('Copied')
}

// 区间统计（按所选天数求和）
const range = computed(() => {
  const w = payload.value?.week || []
  return w.reduce((s, p) => ({
    req: s.req + (p.requests || 0),
    tokens: s.tokens + (p.total_tokens || 0),
    prompt: s.prompt + (p.prompt_tokens || 0),
    errors: s.errors + (p.errors || 0),
  }), { req: 0, tokens: 0, prompt: 0, errors: 0 })
})

// pct 计算成功率；分母为 0 时返回 "-"。
function pct(ok: number, total: number): string {
  if (!total) return '-'
  return ((ok / total) * 100).toFixed(1) + '%'
}

interface Stat {
  label: string
  value: string
  today: string
  icon: unknown
  color: string
  bg: string
}

const stats = computed<Stat[]>(() => {
  const r = range.value
  const t = payload.value?.today
  const comp = Math.max(0, r.tokens - r.prompt)
  const todayComp = Math.max(0, (t?.total_tokens ?? 0) - (t?.prompt_tokens ?? 0))
  return [
    { label: 'Requests', value: humanNum(r.req), today: `today ${t?.total_requests ?? 0}`, icon: Connection, color: 'var(--el-color-primary)', bg: 'rgba(138,144,160,.16)' },
    { label: 'Tokens', value: humanNum(r.tokens), today: `today ${humanNum(t?.total_tokens)}`, icon: ChatDotRound, color: '#6f9a86', bg: 'rgba(111,154,134,.15)' },
    { label: 'Prompt', value: humanNum(r.prompt), today: `today ${humanNum(t?.prompt_tokens)}`, icon: Document, color: '#d3b27f', bg: 'rgba(211,178,127,.16)' },
    { label: 'Completion', value: humanNum(comp), today: `today ${humanNum(todayComp)}`, icon: EditPen, color: '#7a93b8', bg: 'rgba(122,147,184,.16)' },
    { label: 'Success', value: pct(r.req - r.errors, r.req), today: `today ${pct((t?.total_requests ?? 0) - (t?.errors ?? 0), t?.total_requests ?? 0)}`, icon: CircleCheck, color: '#6f9a86', bg: 'rgba(111,154,134,.15)' },
    { label: 'Errors', value: humanNum(r.errors), today: `today ${t?.errors ?? 0}`, icon: WarningFilled, color: r.errors > 0 ? '#c9808a' : '#6f9a86', bg: r.errors > 0 ? 'rgba(201,128,138,.16)' : 'rgba(111,154,134,.15)' },
  ]
})

const weekEmpty = computed(() => {
  const w = payload.value?.week || []
  return w.length === 0 || w.every((p) => p.total_tokens === 0 && p.requests === 0)
})

// Top 模型排名：区间内按 token 汇总，附厂商、占比与环比变化
interface ModelRank {
  model: string
  vendor: string
  requests: number
  tokens: number
  share: number
  change: number | null
  isNew: boolean
}
const modelRanks = computed<ModelRank[]>(() => {
  const cur = payload.value?.models || []
  const prevMap = new Map((payload.value?.models_prev || []).map((m) => [m.model, m.total_tokens]))
  const total = cur.reduce((s, m) => s + m.total_tokens, 0) || 1
  return [...cur]
    .sort((a, b) => b.total_tokens - a.total_tokens)
    .map((m) => {
      const p = prevMap.get(m.model) ?? 0
      const isNew = p === 0 && m.total_tokens > 0
      const change = p > 0 ? ((m.total_tokens - p) / p) * 100 : null
      return {
        model: m.model,
        vendor: usageVendorOf(m.model),
        requests: m.requests,
        tokens: m.total_tokens,
        share: (m.total_tokens / total) * 100,
        change,
        isNew,
      }
    })
})

// Top Models 卡：前 8 名常驻，其余在固定高度的区域内滚动，卡片高度不随模型数增长
const topModelRanks = computed(() => modelRanks.value.slice(0, 8))
const moreModelRanks = computed(() => modelRanks.value.slice(8))

// 按日份额：模型 / 厂商 / 渠道
const dailyModelPoints = computed<DailyTokenPoint[]>(() =>
  (payload.value?.week_models || []).map((p) => ({ date: p.date, name: p.model, tokens: p.tokens })),
)

const dailyVendorPoints = computed<DailyTokenPoint[]>(() => {
  const m = new Map<string, number>()
  for (const p of payload.value?.week_models || []) {
    const key = p.date + '\u0000' + usageVendorOf(p.model)
    m.set(key, (m.get(key) || 0) + p.tokens)
  }
  return [...m.entries()].map(([k, tokens]) => {
    const [date, name] = k.split('\u0000')
    return { date, name, tokens }
  })
})

const sharePoints = computed(() =>
  shareMode.value === 'model' ? dailyModelPoints.value : dailyVendorPoints.value,
)

function renderHourChart() {
  if (!hourEl.value) return
  const hours = payload.value?.hours || []
  hourChart?.dispose()
  hourChart = echarts.init(hourEl.value)
  hourChart.setOption({
    tooltip: {
      ...AXIS_TOOLTIP,
      valueFormatter: (v: any) => humanNum(v) + ' token',
    },
    grid: { left: 56, right: 16, top: 16, bottom: 26 },
    xAxis: { type: 'category', data: hours.map((h) => h.hour), axisTick: { show: false }, axisLine: { lineStyle: { color: '#dfe3ea' } }, axisLabel: { color: '#5b6472', interval: 2 } },
    yAxis: { type: 'value', axisLabel: { formatter: (v: number) => humanNum(v), color: '#5b6472' }, splitLine: { lineStyle: { color: '#eef0f4' } } },
    series: [{
      type: 'bar',
      barMaxWidth: 14,
      data: hours.map((h) => h.tokens),
      itemStyle: { color: '#8a90a0', borderRadius: [3, 3, 0, 0] },
    }],
  })
  hourChart.resize()
}

const MODEL_COLORS = PALETTE

function renderChart() {
  if (!payload.value || !chartEl.value) return
  const daysLabel = payload.value.week.map((p) => p.date)
  const marks = payload.value.week_models || []
  const totals = new Map<string, number>()
  for (const m of marks) totals.set(m.model, (totals.get(m.model) || 0) + m.tokens)
  const topModelsArr = [...totals.entries()].sort((a, b) => b[1] - a[1]).slice(0, 7).map(([m]) => m)

  const seriesByModel = new Map<string, number[]>()
  for (const m of marks) {
    if (!topModelsArr.includes(m.model)) continue
    if (!seriesByModel.has(m.model)) seriesByModel.set(m.model, daysLabel.map(() => 0))
    const idx = daysLabel.indexOf(m.date)
    if (idx >= 0) seriesByModel.get(m.model)![idx] += m.tokens
  }

  chart?.dispose()
  chart = echarts.init(chartEl.value)
  chart.setOption({
    tooltip: {
      ...AXIS_TOOLTIP,
      formatter(params: any[]) {
        const p0 = params[0]
        let html = p0.axisValue + '<br/>'
        const total = params.reduce((s: number, p: any) => s + (p.value || 0), 0)
        for (const p of params) {
          const share = total > 0 ? ' (' + ((p.value / total) * 100).toFixed(1) + '%)' : ''
          html += `${p.marker}${p.seriesName}: ${humanNum(p.value)} token${share}<br/>`
        }
        html += `<b>Total: ${humanNum(total)} token</b>`
        return html
      },
    },
    legend: { type: 'scroll', top: 0, left: 0, right: 0, icon: 'roundRect', itemWidth: 10, itemHeight: 10, itemGap: 12, textStyle: { color: '#5b6472', fontSize: 11 } },
    grid: { left: 48, right: 20, top: 40, bottom: 26 },
    xAxis: { type: 'category', boundaryGap: false, data: daysLabel, axisTick: { show: false }, axisLine: { lineStyle: { color: '#dfe3ea' } }, axisLabel: { color: '#5b6472' } },
    yAxis: { type: 'value', axisLabel: { formatter: (v: number) => humanNum(v), color: '#5b6472' }, splitLine: { lineStyle: { color: '#eef0f4' } } },
    series: [
      ...topModelsArr.map((m, i) => ({
        name: m,
        type: 'line',
        stack: 'models',
        smooth: 0.3,
        symbol: 'none',
        lineStyle: { width: 1, color: MODEL_COLORS[i % MODEL_COLORS.length] },
        areaStyle: { color: MODEL_COLORS[i % MODEL_COLORS.length], opacity: 0.55 },
        data: daysLabel.map((_, j) => seriesByModel.get(m)![j] || 0),
      })),
    ],
  })
}

// 按日堆叠柱：时间线 + 垂直条形图
function renderDailyStack(
  el: HTMLDivElement | undefined,
  dates: string[],
  points: DailyTokenPoint[],
  topN: number,
  current: echarts.ECharts | null,
): echarts.ECharts | null {
  if (!el) {
    current?.dispose()
    return null
  }
  const { names, series } = buildDailyStack(dates, points, topN)
  if (!dates.length || !names.length) {
    current?.dispose()
    return null
  }
  current?.dispose()
  const c = echarts.init(el)
  c.setOption({
    tooltip: {
      ...AXIS_TOOLTIP,
      formatter: (params: any[]) => {
        const total = params.reduce((s, p) => s + (p.value || 0), 0)
        let html = (params[0]?.axisValue ?? '') + '<br/>'
        for (const p of params) {
          const share = total > 0 ? ((p.value / total) * 100).toFixed(1) : '0'
          html += `${p.marker}${p.seriesName}: ${humanNum(p.value)} (${share}%)<br/>`
        }
        return html + `<b>Total: ${humanNum(total)}</b>`
      },
    },
    legend: { type: 'scroll', top: 0, left: 0, right: 0, icon: 'roundRect', itemWidth: 10, itemHeight: 10, itemGap: 12, textStyle: { color: '#5b6472', fontSize: 11 } },
    grid: { left: 48, right: 12, top: 34, bottom: 26 },
    xAxis: { type: 'category', data: dates, axisTick: { show: false }, axisLine: { lineStyle: { color: '#dfe3ea' } }, axisLabel: { color: '#5b6472', interval: dates.length <= 10 ? 0 : ('auto' as const), formatter: (v: string) => v.slice(5) } },
    yAxis: { type: 'value', axisLabel: { formatter: (v: number) => humanNum(v), color: '#5b6472' }, splitLine: { lineStyle: { color: '#eef0f4' } } },
    series: names.map((name, i) => ({
      name,
      type: 'bar',
      stack: 'share',
      barMaxWidth: 26,
      data: series[i],
      itemStyle: { color: PALETTE[i % PALETTE.length] },
    })),
  })
  c.resize()
  return c
}

async function renderShareChart() {
  await nextTick()
  const dates = payload.value?.week.map((p) => p.date) || []
  shareChart = renderDailyStack(shareEl.value, dates, sharePoints.value, 7, shareChart)
}

watch(shareMode, () => renderShareChart())

function onResize() {
  chart?.resize()
  hourChart?.resize()
  shareChart?.resize()
}

onMounted(async () => {
  await Promise.all([load(), loadGatewayBase()])
  window.addEventListener('resize', onResize)
})
onBeforeUnmount(() => {
  window.removeEventListener('resize', onResize)
  chart?.dispose()
  hourChart?.dispose()
  shareChart?.dispose()
})
</script>

<template>
  <div v-loading="loading">
    <!-- 顶行：时间范围 + 刷新 -->
    <el-card shadow="never" class="toolbar-card">
      <div class="toolbar">
        <el-radio-group v-model="days" size="small" @change="load">
          <el-radio-button :value="1">Today</el-radio-button>
          <el-radio-button :value="7">7 days</el-radio-button>
          <el-radio-button :value="30">30 days</el-radio-button>
        </el-radio-group>
        <el-button size="small" text :loading="loading" @click="load"><el-icon :size="15"><Refresh /></el-icon>&nbsp;Refresh</el-button>
        <div class="spacer" />
        <div class="gateway">
          <span class="gl">Gateway</span>
          <code>{{ gatewayBase }}</code>
          <el-button link type="primary" size="small" @click="copyGatewayBase"><el-icon :size="14"><CopyDocument /></el-icon>&nbsp;{{ copied === 'gw' ? 'copied' : 'copy' }}</el-button>
        </div>
      </div>
    </el-card>

    <!-- 统计卡（区间） -->
    <el-row :gutter="14" class="mt">
      <el-col v-for="s in stats" :key="s.label" :xs="12" :sm="8" :md="8" :lg="4">
        <el-card shadow="never" class="stat-card">
          <div class="stat-row">
            <div class="stat-icon" :style="{ background: s.bg, color: s.color }">
              <el-icon :size="14"><component :is="s.icon" /></el-icon>
            </div>
            <div class="stat-meta">
              <div class="stat-num">{{ s.value }}</div>
              <div class="stat-label">{{ s.label }} · <span class="stat-today">{{ s.today }}</span></div>
            </div>
          </div>
        </el-card>
      </el-col>
    </el-row>

    <!-- 图表并排：按小时 + 用量趋势 -->
    <el-row :gutter="14" class="mt">
      <el-col :xs="24" :lg="10">
        <el-card shadow="never" class="chart-card">
          <template #header>
            <div class="head">
              <span>Hourly tokens (last 24h)</span>
            </div>
          </template>
          <div ref="hourEl" style="height: 140px"></div>
        </el-card>
      </el-col>
      <el-col :xs="24" :lg="14">
        <el-card shadow="never" class="chart-card">
          <template #header>
            <div class="head">
              <span>Usage trend</span>
              <span class="week-sum">{{ humanNum(range.tokens) }} tokens</span>
            </div>
          </template>
          <template v-if="!weekEmpty">
            <div ref="chartEl" style="height: 140px"></div>
          </template>
          <el-empty v-else description="No usage in the selected period" :image-size="60" />
        </el-card>
      </el-col>
    </el-row>

    <!-- 排名 + 厂商占比 -->
    <el-row :gutter="14" class="mt">
      <el-col :xs="24" :lg="14">
        <el-card shadow="never" class="chart-card">
          <template #header>
            <div class="head">
              <span>Top Models</span>
              <span class="week-sum">vs previous period</span>
            </div>
          </template>
          <template v-if="modelRanks.length">
            <!-- 高度锁定为 8 行：前 8 名直接展示，其余在卡内滚动 -->
            <div class="rank-scroll">
              <div v-for="(m, i) in topModelRanks" :key="m.model" class="rank-item">
                <span class="rank-no">{{ i + 1 }}</span>
                <div class="rank-body">
                  <div class="rank-head">
                    <span class="model-name" :title="m.model">{{ m.model }}</span>
                    <span class="vendor">{{ m.vendor }}</span>
                    <span class="rank-val">{{ humanNum(m.tokens) }} <span class="dim">tok</span></span>
                    <span class="rank-share">{{ m.share.toFixed(1) }}%</span>
                    <span v-if="m.isNew" class="change new">new</span>
                    <span v-else-if="m.change !== null" class="change" :class="m.change >= 0 ? 'up' : 'down'">
                      {{ m.change >= 0 ? '▲' : '▼' }}{{ Math.abs(m.change).toFixed(0) }}%
                    </span>
                    <span v-else class="change dim">—</span>
                  </div>
                  <div class="bar"><div class="bar-inner" :style="{ width: m.share + '%', background: PALETTE[i % PALETTE.length] }"></div></div>
                </div>
              </div>
              <template v-if="moreModelRanks.length">
                <div class="rank-divider">more models</div>
                <div v-for="(m, i) in moreModelRanks" :key="m.model" class="rank-item">
                  <span class="rank-no">{{ i + 9 }}</span>
                  <div class="rank-body">
                    <div class="rank-head">
                      <span class="model-name" :title="m.model">{{ m.model }}</span>
                      <span class="vendor">{{ m.vendor }}</span>
                      <span class="rank-val">{{ humanNum(m.tokens) }} <span class="dim">tok</span></span>
                      <span class="rank-share">{{ m.share.toFixed(1) }}%</span>
                      <span v-if="m.isNew" class="change new">new</span>
                      <span v-else-if="m.change !== null" class="change" :class="m.change >= 0 ? 'up' : 'down'">
                        {{ m.change >= 0 ? '▲' : '▼' }}{{ Math.abs(m.change).toFixed(0) }}%
                      </span>
                      <span v-else class="change dim">—</span>
                    </div>
                    <div class="bar"><div class="bar-inner" :style="{ width: m.share + '%', background: PALETTE[(i + 8) % PALETTE.length] }"></div></div>
                  </div>
                </div>
              </template>
            </div>
          </template>
          <el-empty v-else description="No model usage yet" :image-size="50" />
        </el-card>
      </el-col>
      <el-col :xs="24" :lg="10">
        <el-card shadow="never" class="chart-card">
          <template #header>
            <div class="head">
              <span>Market share</span>
              <el-radio-group v-model="shareMode" size="small">
                <el-radio-button value="model">Model</el-radio-button>
                <el-radio-button value="vendor">Vendor</el-radio-button>
              </el-radio-group>
            </div>
          </template>
          <template v-if="sharePoints.length">
            <div ref="shareEl" style="height: 180px"></div>
          </template>
          <el-empty v-else description="No usage yet" :image-size="60" />
        </el-card>
      </el-col>
    </el-row>

    <!-- 底部：最近失败 -->
    <el-row :gutter="14" class="mt">
      <el-col :span="24">
        <el-card shadow="never">
          <template #header>
            <div class="head">
              <span>Recent Failures</span>
              <div>
                <el-tag v-if="payload?.recent_failures" type="danger" size="small">{{ payload.recent_failures }}</el-tag>
                <el-button link type="primary" size="small" class="ml" @click="router.push(logsPath)">View logs</el-button>
              </div>
            </div>
          </template>
          <el-table :data="payload?.failures ?? []" size="small" max-height="150">
            <el-table-column label="Time" width="96">
              <template #default="{ row }">{{ fmtShort(row.created_at) }}</template>
            </el-table-column>
            <el-table-column prop="display_model" label="Model" min-width="100" show-overflow-tooltip />
            <el-table-column prop="error_code" label="Error" min-width="100" show-overflow-tooltip>
              <template #default="{ row }"><span class="dim err">{{ row.error_code || row.status }}</span></template>
            </el-table-column>
          </el-table>
          <el-empty v-if="!payload?.failures?.length" description="No failures lately" :image-size="50" />
        </el-card>
      </el-col>
    </el-row>
  </div>
</template>

<style scoped>
.chart-card { height: 100%; }
.chart-card :deep(.el-card__body) { padding: 6px 10px 2px; }
.toolbar-card {
  background: transparent;
  border: none;
  box-shadow: none;
  padding: 0;
}
/* 工具栏卡片不要 body 内边距，避免顶部多出一行空白 */
.toolbar-card :deep(.el-card__body) { padding: 0; }
.toolbar {
  display: flex;
  align-items: center;
  gap: 10px;
  flex-wrap: wrap;
}
.spacer {
  flex: 1;
}
.gateway {
  display: flex;
  align-items: center;
  gap: 6px;
}
.gateway .gl {
  font-size: 11.5px;
  color: var(--ll-muted);
}
.gateway code {
  background: var(--ll-soft);
  border-radius: 6px;
  padding: 2px 10px;
  color: var(--el-color-primary);
  font-size: 12px;
  max-width: 260px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.stat-card {
  height: 100%;
  margin-bottom: 6px;
}
/* 扁平 KPI：收紧卡片内边距；数值与 today 固定两行，避免宽度不同导致高度参差 */
.stat-card :deep(.el-card__body) {
  padding: 6px 10px;
  height: 100%;
}
.stat-row {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
}
.stat-icon {
  width: 26px;
  height: 26px;
  border-radius: 8px;
  display: flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
}
.stat-meta {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 1px;
  min-width: 0;
  overflow: hidden;
}
.stat-num {
  font-size: 19px;
  font-weight: 700;
  color: var(--ll-ink);
  line-height: 1.1;
  white-space: nowrap;
}
.stat-label {
  color: var(--ll-muted);
  font-size: 11.5px;
  line-height: 1.1;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
  max-width: 100%;
}
.stat-today {
  color: var(--ll-muted);
}
.head {
  display: flex;
  justify-content: space-between;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}
.week-sum {
  font-size: 11.5px;
  color: var(--ll-muted);
}
.rank-item {
  display: flex;
  align-items: flex-start;
  gap: 8px;
  padding: 3px 0;
}
/* 固定最大高度，超出时卡片内部滚动 */
.rank-scroll {
  max-height: 200px;
  overflow-y: auto;
  overscroll-behavior: contain;
}
.rank-divider {
  margin: 6px 0 2px;
  padding-top: 6px;
  border-top: 1px solid var(--ll-border);
  font-size: 10.5px;
  color: var(--ll-muted);
}
.rank-no {
  width: 20px;
  text-align: right;
  font-size: 11.5px;
  color: var(--ll-muted);
  padding-top: 2px;
  flex-shrink: 0;
}
.rank-body {
  flex: 1;
  min-width: 0;
}
.rank-head {
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: 12px;
}
.model-name {
  color: var(--ll-ink);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  flex: 1;
  min-width: 0;
}
.vendor {
  font-size: 10.5px;
  color: var(--ll-muted);
  border: 1px solid var(--ll-soft);
  border-radius: 4px;
  padding: 0 5px;
  white-space: nowrap;
}
.rank-val {
  color: var(--ll-ink);
  white-space: nowrap;
  font-variant-numeric: tabular-nums;
}
.rank-share {
  width: 46px;
  text-align: right;
  color: var(--ll-muted);
  white-space: nowrap;
  font-variant-numeric: tabular-nums;
}
.change {
  width: 54px;
  text-align: right;
  white-space: nowrap;
  font-variant-numeric: tabular-nums;
}
.change.up { color: #6f9a86; }
.change.down { color: #c9808a; }
.change.new { color: var(--el-color-primary); }
.bar {
  height: 5px;
  border-radius: 3px;
  background: var(--ll-soft);
  margin-top: 3px;
  overflow: hidden;
}
.bar-inner {
  height: 100%;
  border-radius: 3px;
  transition: width .3s ease;
}
.mt {
  margin-top: 8px;
}
.ml {
  margin-left: 6px;
}
.err {
  color: #c9808a;
  font-weight: 600;
}
.dim {
  font-weight: normal;
  font-size: 11.5px;
  color: var(--ll-muted);
}
@media (max-width: 640px) {
  .stat-num,
  .stat-label {
    white-space: normal;
  }
  .gateway code {
    max-width: 180px;
  }
}
</style>
