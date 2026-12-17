<template>
  <AppLayout>
    <div class="space-y-6">
      <div class="card flex flex-wrap items-center gap-4 p-4">
        <h1 class="mr-auto text-xl font-semibold text-gray-900 dark:text-white">{{ t('admin.ledger.title') }}</h1>
        <DateRangePicker v-model:start-date="startDate" v-model:end-date="endDate" @change="load" />
        <div class="w-28"><Select v-model="granularity" :options="granularityOptions" @change="load" /></div>
        <div class="w-36"><Select v-model="modelSource" :options="modelSourceOptions" @change="load" /></div>
      </div>

      <p v-if="loading" class="text-sm text-gray-500 dark:text-gray-400">{{ t('common.loading') }}</p>
      <div v-if="error" class="rounded-lg bg-red-50 p-4 text-sm text-red-700 dark:bg-red-900/20 dark:text-red-300">{{ error }}</div>
      <div class="grid grid-cols-2 gap-4 lg:grid-cols-4 xl:grid-cols-8">
        <div v-for="card in summaryCards" :key="card.label" class="card p-4">
          <p class="text-xs text-gray-500 dark:text-gray-400">{{ card.label }}</p>
          <p class="mt-2 text-xl font-semibold" :class="card.value < 0 ? 'text-red-600 dark:text-red-400' : 'text-gray-900 dark:text-white'">{{ card.valueText }}</p>
          <p v-if="card.detail" class="mt-1 text-xs text-gray-500 dark:text-gray-400">{{ card.detail }}</p>
        </div>
      </div>
      <p class="px-1 text-xs text-gray-500 dark:text-gray-400">{{ t('admin.ledger.standardCost') }}: {{ formatCost(summary.standard_cost) }} · {{ t('admin.ledger.requests') }}: {{ formatCompactNumber(summary.requests) }} · {{ t('admin.ledger.tokens') }}: {{ formatCompactNumber(summary.total_tokens) }}</p>
      <p class="-mt-4 px-1 text-xs text-gray-500 dark:text-gray-400">{{ t('admin.ledger.monitorCostNotice') }}</p>

      <section class="card p-5">
        <div class="mb-4 flex flex-wrap items-center gap-4"><h2 class="mr-auto font-semibold text-gray-900 dark:text-white">{{ t('admin.ledger.trend') }}</h2><span class="flex items-center gap-1 text-xs text-blue-500">● {{ t('admin.ledger.revenue') }}</span><span class="flex items-center gap-1 text-xs text-amber-500">● {{ t('admin.ledger.cost') }}</span><span class="flex items-center gap-1 text-xs text-emerald-500">● {{ t('admin.ledger.profit') }}</span><span v-if="granularity === 'day'" class="flex items-center gap-1 text-xs text-violet-500">● {{ t('admin.ledger.monitorCost') }}</span><span class="text-xs text-gray-500">{{ trend.length }} {{ t('admin.ledger.points') }}</span></div>
        <div v-if="trend.length" class="flex h-52 items-end gap-1 overflow-x-auto border-b border-gray-200 pb-1 dark:border-dark-700">
          <div v-for="point in trend" :key="point.date" class="group flex min-w-[34px] flex-1 flex-col items-center justify-end" :title="`${point.date}\n${t('admin.ledger.revenue')}: ${formatCost(point.revenue)}\n${t('admin.ledger.cost')}: ${formatCost(point.cost)}\n${t('admin.ledger.profit')}: ${formatCost(point.profit)}${granularity === 'day' ? `\n${t('admin.ledger.monitorCost')}: ${formatCost(point.monitor_cost)}` : ''}`">
            <div class="flex h-40 w-full items-end gap-px"><div class="flex-1 rounded-t bg-blue-400/70 dark:bg-blue-500/60" :style="{ height: `${barHeight(point.revenue)}%` }"></div><div class="flex-1 rounded-t bg-amber-400/70 dark:bg-amber-500/60" :style="{ height: `${barHeight(point.cost)}%` }"></div><div class="flex-1 rounded-t" :class="point.profit < 0 ? 'bg-red-400/70' : 'bg-emerald-400/70'" :style="{ height: `${barHeight(point.profit)}%` }"></div><div v-if="granularity === 'day'" class="flex-1 rounded-t bg-violet-400/70 dark:bg-violet-500/60" :style="{ height: `${barHeight(point.monitor_cost)}%` }"></div></div>
            <span class="mt-1 origin-top-left rotate-45 whitespace-nowrap text-[9px] text-gray-400">{{ point.date.slice(5) }}</span>
          </div>
        </div>
        <p v-else class="py-16 text-center text-sm text-gray-500">{{ t('common.noData') }}</p>
      </section>

      <div class="grid grid-cols-1 gap-6 xl:grid-cols-2">
        <section class="card overflow-hidden"><div class="flex flex-wrap items-center justify-between gap-3 border-b border-gray-200 p-4 dark:border-dark-700"><h2 class="font-semibold">{{ t('admin.ledger.modelProfit') }}</h2><div class="w-36"><Select v-model="modelProfitSort" :options="modelProfitSortOptions" @change="loadModels" /></div></div><LedgerTable :rows="models" kind="model" /></section>
        <section class="card overflow-hidden"><div class="flex flex-wrap items-center justify-between gap-3 border-b border-gray-200 p-4 dark:border-dark-700"><h2 class="font-semibold">{{ t('admin.ledger.modelUsage') }}</h2><div class="w-36"><Select v-model="modelUsageSort" :options="modelUsageSortOptions" @change="loadModels" /></div></div><LedgerTable :rows="modelsByUsage" kind="model" /></section>
        <section class="card overflow-hidden"><div class="border-b border-gray-200 p-4 dark:border-dark-700"><h2 class="font-semibold">{{ t('admin.ledger.monitorCostRanking') }}</h2></div><div class="overflow-x-auto"><table class="min-w-full text-left text-sm"><thead class="bg-gray-50 text-xs text-gray-500 dark:bg-dark-800"><tr><th class="px-4 py-3">{{ t('admin.ledger.monitor') }}</th><th class="px-4 py-3">{{ t('admin.ledger.provider') }}</th><th class="px-4 py-3">{{ t('admin.ledger.model') }}</th><th class="px-4 py-3 text-right">{{ t('admin.ledger.monitorChecks') }}</th><th class="px-4 py-3 text-right">{{ t('admin.ledger.tokens') }}</th><th class="px-4 py-3 text-right">{{ t('admin.ledger.monitorCost') }}</th></tr></thead><tbody><tr v-for="row in monitorCosts" :key="`${row.monitor_id}-${row.model}`" class="border-t border-gray-100 dark:border-dark-700"><td class="px-4 py-3">{{ row.name }}</td><td class="px-4 py-3">{{ row.provider }}</td><td class="px-4 py-3">{{ row.model }}</td><td class="px-4 py-3 text-right">{{ formatCompactNumber(row.checks) }}</td><td class="px-4 py-3 text-right">{{ formatCompactNumber(row.input_tokens + row.output_tokens) }}</td><td class="px-4 py-3 text-right">{{ formatCost(row.cost) }}</td></tr><tr v-if="!monitorCosts.length"><td colspan="6" class="px-4 py-10 text-center text-sm text-gray-500">{{ t('admin.ledger.monitorCostNotice') }}</td></tr></tbody></table></div></section>
        <section class="card overflow-hidden"><div class="border-b border-gray-200 p-4 dark:border-dark-700"><h2 class="font-semibold">{{ t('admin.ledger.userProfit') }}</h2></div><LedgerTable :rows="users" kind="user" @select="selectUser" /></section>
        <section class="card overflow-hidden"><div class="border-b border-gray-200 p-4 dark:border-dark-700"><h2 class="font-semibold">{{ selectedUser ? `${selectedUserName} · ${t('admin.ledger.userModels')}` : t('admin.ledger.userModels') }}</h2><button v-if="selectedUser" class="text-xs text-primary-600" @click="clearUser">{{ t('common.clear') }}</button></div><LedgerTable :rows="userModels" kind="userModel" /></section>
      </div>
    </div>
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, defineComponent, h, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import AppLayout from '@/components/layout/AppLayout.vue'
import DateRangePicker from '@/components/common/DateRangePicker.vue'
import Select from '@/components/common/Select.vue'
import { ledgerAPI } from '@/api/admin'
import type { ModelLedgerStat, UserLedgerStat, UserModelLedgerStat, LedgerSummary, LedgerTrendPoint, MonitorCostStat } from '@/api/admin/ledger'
import { formatCompactNumber, formatCostFixed } from '@/utils/format'

const { t } = useI18n()
const day = (offset = 0) => { const d = new Date(); d.setDate(d.getDate() + offset); return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}` }
const startDate = ref(day(-29)); const endDate = ref(day()); const granularity = ref<'day' | 'hour'>('day'); const modelSource = ref('requested'); const modelProfitSort = ref('profit'); const modelUsageSort = ref('tokens')
const loading = ref(false); const error = ref(''); const summary = ref<LedgerSummary>({ revenue: 0, cost: 0, standard_cost: 0, profit: 0, margin: 0, requests: 0, total_tokens: 0, recharge_revenue: 0, recharge_orders: 0, monitor_cost: 0, monitor_checks: 0, net_profit: 0 }); const trend = ref<LedgerTrendPoint[]>([]); const models = ref<ModelLedgerStat[]>([]); const modelsByUsage = ref<ModelLedgerStat[]>([]); const users = ref<UserLedgerStat[]>([]); const userModels = ref<UserModelLedgerStat[]>([]); const monitorCosts = ref<MonitorCostStat[]>([]); const selectedUser = ref<number | null>(null)
const granularityOptions = [{ value: 'day', label: t('admin.ledger.day') }, { value: 'hour', label: t('admin.ledger.hour') }]
const modelSourceOptions = [{ value: 'requested', label: t('admin.ledger.requested') }, { value: 'upstream', label: t('admin.ledger.upstream') }, { value: 'mapping', label: t('admin.ledger.mapping') }]
const modelProfitSortOptions = computed(() => [{ value: 'profit', label: t('admin.ledger.profit') }, { value: 'revenue', label: t('admin.ledger.revenue') }, { value: 'margin', label: t('admin.ledger.margin') }])
const modelUsageSortOptions = computed(() => [{ value: 'requests', label: t('admin.ledger.requests') }, { value: 'tokens', label: t('admin.ledger.tokens') }, { value: 'cost', label: t('admin.ledger.cost') }])
const range = computed(() => ({ start_date: startDate.value, end_date: endDate.value, timezone: Intl.DateTimeFormat().resolvedOptions().timeZone }))
const formatCost = (v: number) => formatCostFixed(v, 4)
const summaryCards = computed(() => [
  { label: t('admin.ledger.revenue'), value: summary.value.revenue, valueText: formatCost(summary.value.revenue) },
  { label: t('admin.ledger.cost'), value: summary.value.cost, valueText: formatCost(summary.value.cost) },
  { label: t('admin.ledger.profit'), value: summary.value.profit, valueText: formatCost(summary.value.profit) },
  { label: t('admin.ledger.monitorCost'), value: summary.value.monitor_cost, valueText: formatCost(summary.value.monitor_cost), detail: `${t('admin.ledger.monitorChecks')}: ${formatCompactNumber(summary.value.monitor_checks)}` },
  { label: t('admin.ledger.netProfit'), value: summary.value.net_profit, valueText: formatCost(summary.value.net_profit) },
  { label: t('admin.ledger.margin'), value: summary.value.margin, valueText: `${(summary.value.margin * 100).toFixed(2)}%` },
  { label: t('admin.ledger.recharge'), value: summary.value.recharge_revenue, valueText: formatCost(summary.value.recharge_revenue) },
  { label: t('admin.ledger.orders'), value: summary.value.recharge_orders, valueText: formatCompactNumber(summary.value.recharge_orders) }
])
const selectedUserName = computed(() => { const u = users.value.find(item => item.user_id === selectedUser.value); return u ? (u.username || u.email || String(u.user_id)) : '' })
const barHeight = (amount: number) => { const max = Math.max(...trend.value.flatMap(item => [item.revenue, item.cost, Math.abs(item.profit), item.monitor_cost]), 1); return Math.max(3, Math.round(Math.abs(amount) / max * 100)) }
const selectUser = (id: number) => { selectedUser.value = selectedUser.value === id ? null : id; void loadUserModels() }
const clearUser = () => { selectedUser.value = null; void loadUserModels() }
async function loadModels() {
  try {
    const [profit, usage] = await Promise.all([
      ledgerAPI.getModelLedgerStats({ ...range.value, model_source: modelSource.value, sort_by: modelProfitSort.value, limit: 50 }),
      ledgerAPI.getModelLedgerStats({ ...range.value, model_source: modelSource.value, sort_by: modelUsageSort.value, limit: 50 })
    ])
    models.value = profit.models || []
    modelsByUsage.value = usage.models || []
  } catch (e: any) {
    error.value = e?.message || t('common.loadFailed')
  }
}
async function loadUserModels() { userModels.value = (await ledgerAPI.getUserModelLedgerStats({ ...range.value, model_source: modelSource.value, limit: 50, ...(selectedUser.value ? { user_id: selectedUser.value } : {}) })).user_models || [] }
async function load() { loading.value = true; error.value = ''; try { const params = { ...range.value, granularity: granularity.value, model_source: modelSource.value, limit: 50 }; const [s, tr, us, um, mc] = await Promise.all([ledgerAPI.getLedgerSummary(range.value), ledgerAPI.getLedgerTrend(params), ledgerAPI.getUserLedgerStats({ ...range.value, sort_by: 'profit', limit: 50 }), ledgerAPI.getUserModelLedgerStats({ ...range.value, model_source: modelSource.value, limit: 50, ...(selectedUser.value ? { user_id: selectedUser.value } : {}) }), ledgerAPI.getMonitorCostStats({ ...range.value, limit: 50 })]); summary.value = s; trend.value = tr.trend || []; users.value = us.users || []; userModels.value = um.user_models || []; monitorCosts.value = mc.monitor_costs || []; await loadModels() } catch (e: any) { error.value = e?.message || t('common.loadFailed') } finally { loading.value = false } }
onMounted(() => { void load() })

const LedgerTable = defineComponent({
  props: {
    rows: { type: Array, default: () => [] },
    kind: { type: String, required: true }
  },
  emits: ['select'],
  setup(props, { emit }) {
    return () => h('div', { class: 'overflow-x-auto' }, [
      h('table', { class: 'min-w-full text-left text-sm' }, [
        h('thead', { class: 'bg-gray-50 text-xs text-gray-500 dark:bg-dark-800' }, [
          h('tr', [
            h('th', { class: 'px-4 py-3' }, '#'),
            h('th', { class: 'px-4 py-3' }, props.kind === 'user' ? t('admin.ledger.user') : t('admin.ledger.model')),
            h('th', { class: 'px-4 py-3 text-right' }, t('admin.ledger.requests')),
            h('th', { class: 'px-4 py-3 text-right' }, t('admin.ledger.tokens')),
            h('th', { class: 'px-4 py-3 text-right' }, t('admin.ledger.revenue')),
            h('th', { class: 'px-4 py-3 text-right' }, t('admin.ledger.cost')),
            h('th', { class: 'px-4 py-3 text-right' }, t('admin.ledger.profit')),
            ...(props.kind === 'model' ? [h('th', { class: 'px-4 py-3 text-right' }, t('admin.ledger.margin'))] : [])
          ])
        ]),
        h('tbody', (props.rows as any[]).map((row, index) => h('tr', {
          class: `border-t border-gray-100 dark:border-dark-700 ${props.kind === 'user' ? 'cursor-pointer hover:bg-gray-50 dark:hover:bg-dark-800' : ''}`,
          onClick: () => props.kind === 'user' && emit('select', row.user_id)
        }, [
          h('td', { class: 'px-4 py-3 text-gray-400' }, index + 1),
          h('td', { class: 'max-w-[220px] truncate px-4 py-3 font-medium' }, props.kind === 'user' ? `${row.username || row.email || row.user_id} · ${row.top_model || ''}` : props.kind === 'userModel' ? `${row.email || row.user_id} · ${row.model}` : row.model),
          h('td', { class: 'px-4 py-3 text-right' }, formatCompactNumber(row.requests)),
          h('td', { class: 'px-4 py-3 text-right' }, formatCompactNumber(row.total_tokens)),
          h('td', { class: 'px-4 py-3 text-right' }, formatCost(row.revenue)),
          h('td', { class: 'px-4 py-3 text-right' }, formatCost(row.cost)),
          h('td', { class: `px-4 py-3 text-right ${row.profit < 0 ? 'text-red-500' : ''}` }, formatCost(row.profit)),
          ...(props.kind === 'model' ? [h('td', { class: 'px-4 py-3 text-right' }, `${(row.margin * 100).toFixed(2)}%`)] : [])
        ])))
      ])
    ])
  }
})
</script>
