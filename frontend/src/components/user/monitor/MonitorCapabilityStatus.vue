<template>
  <div class="mt-4 border-t border-gray-200/80 pt-3 dark:border-dark-700/70" data-testid="capability-status">
    <div class="flex flex-wrap items-center justify-between gap-2">
      <span class="text-xs font-semibold text-gray-800 dark:text-gray-100">{{ t('monitorCapability.title') }}</span>
      <span class="inline-flex items-center gap-1.5 text-[10px] font-medium" :class="stateTextClass">
        <span class="h-1.5 w-1.5 rounded-full" :class="stateDotClass" aria-hidden="true" />
        {{ t(`monitorCapability.states.${state}`) }}
      </span>
    </div>
    <p class="mt-1 truncate text-[10px] text-gray-500 dark:text-gray-400" :title="summary?.model">
      <template v-if="summary">
        {{ summary.model }}<template v-if="state !== 'disabled'"> · {{ t('monitorCapability.interval', { value: intervalLabel }) }}</template> · {{ t('monitorCapability.recent', { count: length }) }}
      </template>
      <template v-else>{{ t('monitorCapability.unbound') }}</template>
    </p>
    <div class="mt-2 flex h-5 items-end gap-[3px]" :aria-label="t('monitorCapability.history')">
      <span
        v-for="(bar, index) in bars"
        :key="index"
        class="min-w-0 flex-1 rounded-[4px]"
        :class="bar.color"
        :style="{ height: bar.height }"
        :title="bar.label"
        :aria-label="bar.label"
        role="img"
        :tabindex="bar.empty ? undefined : 0"
        :data-status="bar.status"
      />
    </div>
    <div class="mt-1.5 flex flex-wrap items-center justify-between gap-x-2 gap-y-1 text-[9px] text-gray-500 dark:text-gray-400">
      <span>{{ t('monitorCapability.legend') }}</span>
      <time v-if="summary?.checked_at" :datetime="summary.checked_at" class="tabular-nums" :title="fullTimestamp(summary.checked_at)">
        {{ timestamp(summary.checked_at) }}
      </time>
      <span v-else>{{ t('monitorCapability.noChecks') }}</span>
    </div>
    <p class="mt-1 text-[9px] leading-relaxed text-gray-400 dark:text-gray-500">{{ t('monitorCapability.screeningOnly') }}</p>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import type { CapabilityState, MonitorCapabilitySummary } from '@/api/monitorCapability'

const props = defineProps<{ summary?: MonitorCapabilitySummary | null }>()
const { t, locale } = useI18n()
const length = 20
const now = ref(Date.now())
let timer: ReturnType<typeof setInterval> | undefined
onMounted(() => { timer = setInterval(() => { now.value = Date.now() }, 15000) })
onBeforeUnmount(() => { if (timer) clearInterval(timer) })

const state = computed<CapabilityState>(() => {
  const summary = props.summary
  if (!summary) return 'unknown'
  if (summary.state === 'disabled') return 'disabled'
  const checked = summary.checked_at ? Date.parse(summary.checked_at) : NaN
  if (!Number.isFinite(checked)) return 'unknown'
  if (now.value - checked > summary.stale_after_seconds * 1000) return 'stale'
  return summary.state
})

const stateTextClass = computed(() => state.value === 'passed'
  ? 'text-emerald-600 dark:text-emerald-400'
  : state.value === 'failed' ? 'text-rose-600 dark:text-rose-400' : 'text-gray-500 dark:text-gray-400')
const stateDotClass = computed(() => state.value === 'passed'
  ? 'bg-emerald-500' : state.value === 'failed' ? 'bg-rose-500' : 'bg-gray-400')
const intervalLabel = computed(() => {
  const seconds = props.summary?.interval_seconds || 0
  if (seconds >= 60 && seconds % 60 === 0) return t('monitorCapability.minutes', { count: seconds / 60 })
  return t('monitorCapability.seconds', { count: seconds })
})

function timestamp(value: string) {
  const date = new Date(value)
  if (!Number.isFinite(date.getTime())) return '—'
  return new Intl.DateTimeFormat(locale.value, { month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', hour12: false }).format(date)
}
function fullTimestamp(value: string) {
  const date = new Date(value)
  return Number.isFinite(date.getTime()) ? date.toLocaleString(locale.value) : '—'
}

const bars = computed(() => {
  const checks = (props.summary?.checks || []).slice(0, length).reverse()
  const empty = {
    status: 'empty', color: 'bg-gray-200 dark:bg-dark-600', height: '20%',
    label: t('monitorCapability.noChecks'), empty: true,
  }
  return [
    ...Array.from({ length: Math.max(0, length - checks.length) }, () => empty),
    ...checks.map(check => ({
      status: check.status,
      color: check.status === 'passed' ? 'bg-emerald-500' : check.status === 'failed' ? 'bg-rose-500' : 'bg-gray-300 dark:bg-dark-500',
      height: check.status === 'passed' ? '100%' : check.status === 'failed' ? '35%' : '20%',
      label: `${timestamp(check.checked_at)} · ${t(`monitorCapability.states.${check.status}`)}`,
      empty: false,
    })),
  ]
})
</script>
