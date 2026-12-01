import { apiClient } from '../client'
import type { PaginatedResponse } from '@/types'

export type QualityMethod = 'number' | 'text' | 'json' | 'manual'
export type QualityVerdict = '' | 'pass' | 'fail' | 'unknown' | 'pending'

export interface QualityQuestion {
  id: number
  name: string
  kind: string
  prompt: string
  instructions: string
  method: QualityMethod
  expected: string
  source: string
  notes: string
  enabled: boolean
  version: number
  updated_at: string
}

export interface QualityRun {
  id: number
  batch_id: string
  account_id: number
  account_name: string
  question_id: number
  question_name: string
  question_version: number
  model: string
  upstream_model: string
  effort: string
  source: 'manual' | 'scheduled'
  state: 'queued' | 'running' | 'completed' | 'failed' | 'cancelled'
  verdict: QualityVerdict
  reason: string
  error_kind: string
  manual_verdict: QualityVerdict
  manual_note: string
  submitted_at: string
  returned_at: string | null
  duration_ms: number | null
}

export interface QualityRunDetail extends QualityRun {
  question: QualityQuestion
  planned_at: string | null
  started_at: string | null
  finished_at: string | null
  answer: string
  output: string
  usage: Record<string, number> | null
  auto_verdict: QualityVerdict
  manual_by: number | null
  manual_name: string
  manual_at: string | null
}

export interface QualityAccount {
  account_id: number
  name: string
  platform: string
  type: string
  groups: string[]
  status: string
  schedulable?: boolean | null
  removed: boolean
  deleted: boolean
  enabled: boolean
  interval_minutes: number
  interval_option: string
  question_ids: number[]
  model: string
  effort: string
  next_at: string | null
  pause_reason: string
  latest: QualityRun | null
}

export interface QualitySchedule {
  account_ids: number[]
  question_ids: number[]
  model: string
  effort: string
  enabled: boolean
  interval_minutes: number
  interval_option: string
}

export interface QualityPreview {
  targets: { account_id: number; name: string; reason?: string; upstream_model?: string; efforts?: string[] }[]
  request_count: number
  next_at?: string
}

interface QualityListParams {
  page: number
  page_size?: number
  search?: string
  scope?: string
  model?: string
  verdict?: string
  source?: string
}

const base = '/admin/account-quality'

export const qualityApi = {
  async info() {
    return (await apiClient.get<{ timezone: string }>(`${base}/info`)).data
  },
  async questions() {
    return (await apiClient.get<QualityQuestion[]>(`${base}/questions`)).data
  },
  async saveQuestion(question: QualityQuestion) {
    return question.id
      ? (await apiClient.put<QualityQuestion>(`${base}/questions/${question.id}`, question)).data
      : (await apiClient.post<QualityQuestion>(`${base}/questions`, question)).data
  },
  async deleteQuestion(id: number) {
    await apiClient.delete(`${base}/questions/${id}`)
  },
  async accounts(params: QualityListParams, results: boolean) {
    return (await apiClient.get<PaginatedResponse<QualityAccount>>(`${base}/${results ? 'results' : 'accounts'}`, { params })).data
  },
  async setAccounts(ids: number[], remove = false) {
    await apiClient.post(`${base}/accounts${remove ? '/remove' : ''}`, { account_ids: ids })
  },
  async models(id: number) {
    return (await apiClient.get<string[]>(`${base}/accounts/${id}/models`)).data || []
  },
  async preview(incoming: QualitySchedule, scheduled: boolean) {
    return (await apiClient.post<QualityPreview>(`${base}/preview`, { ...incoming, scheduled })).data
  },
  async saveSchedule(incoming: QualitySchedule) {
    await apiClient.put(`${base}/schedule`, incoming)
  },
  async submit(incoming: QualitySchedule, batchId: string) {
    return (await apiClient.post<{ id: string; request_count: number }>(`${base}/batches`, { ...incoming, batch_id: batchId })).data
  },
  async cancel(batchId: string) {
    await apiClient.post(`${base}/batches/${batchId}/cancel`)
  },
  async history(id: number, page: number) {
    return (await apiClient.get<PaginatedResponse<QualityRun>>(`${base}/accounts/${id}/history`, { params: { page, page_size: 10 } })).data
  },
  async run(id: number) {
    return (await apiClient.get<QualityRunDetail>(`${base}/runs/${id}`)).data
  },
  async review(id: number, verdict: string, note: string) {
    await apiClient.put(`${base}/runs/${id}/review`, { verdict, note })
  },
}

export const qualityMethods = { number: '数值答案', text: '文本答案', json: 'JSON 答案', manual: '人工判定' }
export const qualityStates = { queued: '排队中', running: '检测中', completed: '已完成', failed: '失败', cancelled: '已取消' }
export const qualityVerdicts = { '': '—', pass: '通过', fail: '未通过（疑似降智）', unknown: '无法判定', pending: '待人工' }
export const qualitySources = { manual: '手动', scheduled: '定时' }

const qualityErrorLabels: Record<string, string> = {
  rate_limit: '上游限流',
  timeout: '检测超时',
  queue_timeout: '排队超时',
  network: '网络或代理异常',
  auth: '鉴权失败',
  configuration: '账号配置异常',
  account: '账号读取失败',
  concurrency: '并发检查失败',
  upstream: '上游服务异常',
  incomplete: '回答不完整',
  truncated: '回答被截断',
  cancelled: '检测取消',
  interrupted: '检测中断',
  storage: '任务状态确认失败',
  invalid_snapshot: '题目快照异常',
}

export function qualityErrorLabel(kind: string) {
  return Object.prototype.hasOwnProperty.call(qualityErrorLabels, kind) ? qualityErrorLabels[kind] : '其他执行异常'
}

export function qualityRunReason(run: QualityRun | null | undefined) {
  if (!run || run.state === 'queued' || run.state === 'running') return ''
  if (run.manual_verdict) {
    const verdict = `人工判定${qualityVerdicts[run.manual_verdict]}`
    return run.manual_note ? `${verdict} · ${run.manual_note}` : verdict
  }
  if (run.error_kind) {
    const label = qualityErrorLabel(run.error_kind)
    return run.reason ? `${label} · ${run.reason}` : label
  }
  return run.reason || ''
}

export function qualityError(err: unknown) {
  const e = err as { message?: string; response?: { data?: { message?: string } } } | null
  return e?.response?.data?.message || e?.message || '操作失败，请重试'
}

export function qualityTime(value: string | null | undefined, timeZone: string) {
  return value ? new Intl.DateTimeFormat('zh-CN', {
    timeZone, year: 'numeric', month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', second: '2-digit', hour12: false
  }).format(new Date(value)) : '—'
}

export function qualityDuration(ms: number | null | undefined) {
  return ms == null ? '—' : ms < 1000 ? `${ms} ms` : `${(ms / 1000).toFixed(2)} s`
}
