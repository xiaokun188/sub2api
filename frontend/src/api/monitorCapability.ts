export type CapabilityCheckStatus = 'passed' | 'failed' | 'unknown'
export type CapabilityState = CapabilityCheckStatus | 'disabled' | 'stale'

export interface MonitorCapabilitySummary {
  model: string
  state: CapabilityState
  interval_seconds: number
  stale_after_seconds: number
  checked_at?: string
  /** Newest first. These are capability outcomes, not authenticity scores. */
  checks: Array<{ status: CapabilityCheckStatus; checked_at: string }>
}
