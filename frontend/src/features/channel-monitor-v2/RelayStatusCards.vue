<template>
  <div v-if="rows.length" class="space-y-8">
    <section v-for="group in providerGroups" :key="group.provider" class="space-y-4" :aria-label="group.label">
      <header class="flex items-center gap-3 px-1">
        <span class="grid h-9 w-9 shrink-0 place-items-center rounded-full ring-1 ring-black/5 dark:ring-white/10" :class="[providerGradient(group.provider), providerTintClass(group.provider)]" aria-hidden="true">
          <ProviderIcon :provider="group.provider" :size="18" />
        </span>
        <h2 class="text-base font-semibold text-gray-800 dark:text-gray-100">{{ group.label }}</h2>
        <span class="inline-flex min-w-6 items-center justify-center rounded-full bg-gray-100 px-2 py-0.5 text-xs font-medium tabular-nums text-gray-500 dark:bg-dark-700 dark:text-gray-400">{{ group.rows.length }}</span>
      </header>

      <div class="grid grid-cols-1 gap-5 md:grid-cols-2 xl:grid-cols-3">
        <article v-for="row in group.rows" :key="`${row.platform}:${row.group_id}:${row.model}`" class="rounded-3xl border border-gray-200 bg-white p-5 shadow-sm dark:border-dark-700 dark:bg-dark-800">
          <div class="flex items-start gap-3">
            <span class="grid h-9 w-9 shrink-0 place-items-center rounded-xl" :class="providerGradient(row.platform)">
              <ProviderIcon :provider="row.platform" :size="20" />
            </span>
            <div class="min-w-0 flex-1">
              <h3 class="truncate text-sm font-bold text-gray-900 dark:text-gray-100" :title="row.group_name || providerLabel(row.platform)">{{ row.group_name || providerLabel(row.platform) }}</h3>
              <div class="mt-1 flex min-w-0 items-center gap-1.5 text-[10px]">
                <span class="shrink-0 rounded px-1 py-0.5" :class="providerBadgeClass(row.platform)">{{ providerLabel(row.platform) }}</span>
                <span class="truncate text-gray-500 dark:text-gray-400">{{ row.model === '__other__' ? t('channelMonitorV2.otherModels') : row.model || t('monitorCapability.liveTraffic') }}</span>
              </div>
            </div>
            <span class="shrink-0 rounded-full px-2 py-0.5 text-[10px] font-semibold" :class="healthBadge(row)">{{ t(`monitorCapability.health.${row.health.overall}`) }}</span>
          </div>
          <div class="mt-5 grid grid-cols-3 gap-2">
            <div class="rounded-2xl border border-gray-100 bg-gray-50 p-2.5 dark:border-dark-700 dark:bg-dark-900/30">
              <p class="text-[10px] text-gray-500 dark:text-gray-400">{{ t('channelMonitorV2.metrics.cacheRate') }}</p>
              <p class="mt-1 text-base font-bold tabular-nums text-gray-800 dark:text-gray-100">{{ percent(row.metrics.cache_rate) }}</p>
            </div>
            <div class="rounded-2xl border border-gray-100 bg-gray-50 p-2.5 dark:border-dark-700 dark:bg-dark-900/30">
              <p class="text-[10px] text-gray-500 dark:text-gray-400">{{ t('channelMonitorV2.metrics.successRate') }}</p>
              <p class="mt-1 text-base font-bold tabular-nums" :class="successClass(row)">{{ row.health.error_rate === 'unknown' ? '—' : percent(1 - row.metrics.error_rate) }}</p>
            </div>
            <div class="rounded-2xl border border-gray-100 bg-gray-50 p-2.5 dark:border-dark-700 dark:bg-dark-900/30">
              <p class="text-[10px] text-gray-500 dark:text-gray-400">{{ t('channelMonitorV2.metrics.ttftP50') }}</p>
              <p class="mt-1 text-base font-bold tabular-nums text-gray-800 dark:text-gray-100">{{ formatMs(row.metrics.ttft.p50_ms) }}</p>
            </div>
          </div>
          <div class="mt-4">
            <div class="mb-2 flex justify-between text-[10px] text-gray-500 dark:text-gray-400">
              <span>{{ t('monitorCapability.liveTraffic') }} · {{ bucketLabel }}</span>
              <span>{{ t('monitorCapability.recent', { count: 20 }) }}</span>
            </div>
            <div class="flex h-5 items-end gap-[3px]">
              <span v-for="(bucket, index) in buckets(row)" :key="index" class="min-w-0 flex-1 rounded-[4px]" :class="bucketClass(bucket)" :style="{ height: bucketHeight(bucket) }" :title="bucketTitle(bucket)" />
            </div>
            <div class="mt-1 flex justify-between text-[9px] text-gray-400"><span>{{ t('monitorCommon.past') }}</span><span>{{ t('monitorCommon.now') }}</span></div>
          </div>
          <MonitorCapabilityStatus v-if="showCapability" :summary="row.capability" />
        </article>
      </div>
    </section>
  </div>
  <EmptyState v-else :title="t('channelMonitorV2.empty.title')" :description="t('channelMonitorV2.empty.description')" />
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { MonitorCoverage, MonitorMatrixBucket, MonitorMatrixRow } from '@/api/channelMonitorV2'
import ProviderIcon from '@/components/user/monitor/ProviderIcon.vue'
import MonitorCapabilityStatus from '@/components/user/monitor/MonitorCapabilityStatus.vue'
import EmptyState from '@/components/common/EmptyState.vue'
import { providerGradient, useChannelMonitorFormat } from '@/composables/useChannelMonitorFormat'
import { formatMonitorMs as formatMs, formatMonitorPercent as percent } from './monitorFormat'

const props = defineProps<{ rows: MonitorMatrixRow[]; coverage: MonitorCoverage; showCapability: boolean }>()
const { t, locale } = useI18n()
const { providerLabel, providerBadgeClass } = useChannelMonitorFormat()
const providerGroups = computed(() => {
  const groups = new Map<string, MonitorMatrixRow[]>()
  for (const row of props.rows) {
    const rows = groups.get(row.platform) ?? []
    rows.push(row)
    groups.set(row.platform, rows)
  }
  return Array.from(groups, ([provider, rows]) => ({ provider, label: providerLabel(provider), rows }))
})

function providerTintClass(provider: string): string {
  return providerBadgeClass(provider).split(' ').filter(className =>
    className.startsWith('text-') || className.startsWith('dark:text-')
  ).join(' ')
}

const bucketLabel = computed(() => props.coverage.bucket_seconds >= 3600
  ? t('channelMonitorV2.bucket.hours', { count: props.coverage.bucket_seconds / 3600 })
  : t('channelMonitorV2.bucket.minutes', { count: props.coverage.bucket_seconds / 60 }))

function healthBadge(row: MonitorMatrixRow) {
  return row.health.overall === 'healthy' ? 'bg-emerald-100 text-emerald-700 dark:bg-emerald-500/15 dark:text-emerald-300'
    : row.health.overall === 'critical' ? 'bg-rose-100 text-rose-700 dark:bg-rose-500/15 dark:text-rose-300'
      : row.health.overall === 'warning' ? 'bg-amber-100 text-amber-700 dark:bg-amber-500/15 dark:text-amber-300'
        : 'bg-gray-100 text-gray-500 dark:bg-dark-700 dark:text-gray-400'
}
function successClass(row: MonitorMatrixRow) {
  return row.health.error_rate === 'healthy' ? 'text-emerald-600 dark:text-emerald-400'
    : row.health.error_rate === 'critical' ? 'text-rose-600 dark:text-rose-400'
      : row.health.error_rate === 'warning' ? 'text-amber-600 dark:text-amber-400' : 'text-gray-500 dark:text-gray-400'
}
function buckets(row: MonitorMatrixRow): Array<MonitorMatrixBucket | undefined> {
  const step = Math.max(60, props.coverage.bucket_seconds) * 1000
  const start = Date.parse(props.coverage.requested_start)
  const end = Date.parse(props.coverage.requested_end || props.coverage.data_through)
  if (!Number.isFinite(start) || !Number.isFinite(end)) return Array.from({ length: 20 })
  const index = new Map(row.buckets.map(bucket => [Date.parse(bucket.bucket_start), bucket]))
  const slots: Array<MonitorMatrixBucket | undefined> = []
  for (let cursor = Math.max(Math.floor(start / step) * step, Math.ceil(end / step) * step - 20 * step); cursor < end; cursor += step) slots.push(index.get(cursor))
  return [...Array.from<undefined>({ length: Math.max(0, 20 - slots.length) }), ...slots]
}
function bucketClass(bucket?: MonitorMatrixBucket) {
  return !bucket || bucket.health.overall === 'unknown' ? 'bg-gray-200 dark:bg-dark-600'
    : bucket.health.overall === 'healthy' ? 'bg-emerald-500'
      : bucket.health.overall === 'critical' ? 'bg-rose-500' : 'bg-amber-400'
}
function bucketHeight(bucket?: MonitorMatrixBucket) {
  return !bucket || bucket.health.overall === 'unknown' ? '20%' : bucket.health.overall === 'healthy' ? '100%' : bucket.health.overall === 'critical' ? '35%' : '65%'
}
function bucketTitle(bucket?: MonitorMatrixBucket) {
  if (!bucket) return t('channelMonitorV2.matrix.noTraffic')
  return `${new Date(bucket.bucket_start).toLocaleString(locale.value)} · ${t(`monitorCapability.health.${bucket.health.overall}`)} · ${percent(1 - bucket.metrics.error_rate)}`
}
</script>
