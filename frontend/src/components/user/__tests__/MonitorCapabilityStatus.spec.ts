import { mount, type VueWrapper } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createI18n } from 'vue-i18n'
import zh from '@/i18n/locales/zh/monitorCapability'
import type { MonitorCapabilitySummary } from '@/api/monitorCapability'
import MonitorCapabilityStatus from '../monitor/MonitorCapabilityStatus.vue'

let wrapper: VueWrapper | undefined
const checked = '2026-11-30T04:00:00Z'
function render(overrides: Partial<MonitorCapabilitySummary> = {}) {
  wrapper = mount(MonitorCapabilityStatus, {
    props: { summary: {
      model: 'target', state: 'passed', interval_seconds: 600, stale_after_seconds: 1800, checked_at: checked,
      checks: [{ status: 'passed', checked_at: checked }, { status: 'failed', checked_at: '2026-11-30T03:50:00Z' }], ...overrides,
    } },
    global: { plugins: [createI18n({ legacy: false, locale: 'zh', messages: { zh } })] },
  })
  return wrapper
}
beforeEach(() => { vi.useFakeTimers(); vi.setSystemTime(new Date(checked)) })
afterEach(() => { wrapper?.unmount(); vi.useRealTimers() })

describe('capability status history', () => {
  it('pads 20 bars and puts the latest check on the right', () => {
    const view = render()
    const bars = view.findAll('[data-status]')
    expect(bars).toHaveLength(20)
    expect(bars[0].attributes('data-status')).toBe('empty')
    expect(bars[18].attributes('data-status')).toBe('failed')
    expect(bars[19].attributes('data-status')).toBe('passed')
    expect(view.text()).toContain('检测通过')
    expect(view.text()).toContain('不代表模型身份或业务准确率')
  })
  it('expires a passing result without requiring a page refresh', async () => {
    const view = render()
    await vi.advanceTimersByTimeAsync(31 * 60 * 1000)
    expect(view.text()).toContain('检测已过期')
  })
  it('keeps a transport failure unknown instead of reusing a previous pass', () => {
    const view = render({ state: 'unknown', checks: [{ status: 'unknown', checked_at: checked }] })
    expect(view.text()).toContain('结果未知')
    expect(view.findAll('[data-status="failed"]')).toHaveLength(0)
  })
  it('does not render passing bars for a channel without saved checks', () => {
    const view = render({ state: 'disabled', checked_at: undefined, checks: [] })
    expect(view.text()).toContain('未开启检测')
    expect(view.findAll('[data-status="passed"]')).toHaveLength(0)
  })
  it('shows an unbound V2 channel as unknown', async () => {
    const view = render()
    await view.setProps({ summary: undefined })
    expect(view.text()).toContain('尚无可用检测源')
    expect(view.text()).toContain('结果未知')
  })
})
