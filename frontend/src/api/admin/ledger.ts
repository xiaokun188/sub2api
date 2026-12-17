import { apiClient } from '../client'

export interface LedgerRangeParams {
  start_date?: string
  end_date?: string
  timezone?: string
}
export interface LedgerSummary {
  revenue: number
  cost: number
  standard_cost: number
  profit: number
  margin: number
  requests: number
  total_tokens: number
  recharge_revenue: number
  recharge_orders: number
  monitor_cost: number
  monitor_checks: number
  net_profit: number
}
export interface LedgerTrendPoint { date: string; revenue: number; cost: number; profit: number; requests: number; monitor_cost: number }
export interface MonitorCostStat { monitor_id: number; name: string; provider: string; model: string; checks: number; input_tokens: number; output_tokens: number; cost: number }
export interface ModelLedgerStat { model: string; requests: number; total_tokens: number; revenue: number; cost: number; profit: number; margin: number }
export interface UserLedgerStat { user_id: number; email: string; username: string; requests: number; total_tokens: number; revenue: number; cost: number; profit: number; top_model: string }
export interface UserModelLedgerStat { user_id: number; email: string; model: string; requests: number; total_tokens: number; revenue: number; cost: number; profit: number }

export async function getLedgerSummary(params: LedgerRangeParams): Promise<LedgerSummary> {
  const { data } = await apiClient.get<LedgerSummary>('/admin/ledger/summary', { params })
  return data
}
export async function getLedgerTrend(params: LedgerRangeParams & { granularity?: 'day' | 'hour' }) {
  const { data } = await apiClient.get<{ trend: LedgerTrendPoint[] }>('/admin/ledger/trend', { params })
  return data
}
export async function getModelLedgerStats(params: LedgerRangeParams & { model_source?: string; sort_by?: string; limit?: number }) {
  const { data } = await apiClient.get<{ models: ModelLedgerStat[] }>('/admin/ledger/models', { params })
  return data
}
export async function getUserLedgerStats(params: LedgerRangeParams & { sort_by?: string; limit?: number }) {
  const { data } = await apiClient.get<{ users: UserLedgerStat[] }>('/admin/ledger/users', { params })
  return data
}
export async function getUserModelLedgerStats(params: LedgerRangeParams & { model_source?: string; limit?: number; user_id?: number }) {
  const { data } = await apiClient.get<{ user_models: UserModelLedgerStat[] }>('/admin/ledger/user-models', { params })
  return data
}

export async function getMonitorCostStats(params: LedgerRangeParams & { limit?: number }) {
  const { data } = await apiClient.get<{ monitor_costs: MonitorCostStat[] }>('/admin/ledger/monitor-costs', { params })
  return data
}

export const ledgerAPI = { getLedgerSummary, getLedgerTrend, getModelLedgerStats, getUserLedgerStats, getUserModelLedgerStats, getMonitorCostStats }
export default ledgerAPI
