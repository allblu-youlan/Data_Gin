import type { ReportCenterClient } from '../reportCenter/api'
import { BoardRequestError, boardRequest } from './api.js'
import type { BoardParameter, Metric } from './types'

export function dimensionQueryIdentity(metric: Metric | undefined, field: string, search: string,
  parameters?: BoardParameter[], metrics?: Metric[], independentValues = false) {
  return metric && field ? JSON.stringify({ metric, field, search, metrics,
    parameters: independentValues ? parameters?.map(({ id, metricId, field }) => ({ id, metricId, field })) : parameters }) : ''
}

export type DimensionValuesState = {
  client: ReportCenterClient; identity: string; attempt: number; items: string[]; error: string
}

export function dimensionValuesView(state: DimensionValuesState | undefined, client: ReportCenterClient, identity: string, attempt: number) {
  const current = state?.client === client && state.identity === identity ? state : undefined
  const settled = current?.attempt === attempt
  return { items: current?.items ?? [], error: settled ? current.error : '', loading: !!identity && !settled }
}

type DimensionQuery = { metric: Metric; field: string; search: string; parameters?: BoardParameter[]; metrics?: Metric[] }
type Waiting = Set<() => void>
const queues = new WeakMap<ReportCenterClient, Map<number, Waiting>>()

export function requestDimensionValues(client: ReportCenterClient, query: DimensionQuery, signal: AbortSignal): Promise<{ values: string[] }> {
  if (signal.aborted) return Promise.reject(signal.reason)
  const source = query.metric.datasourceId
  const sources = queues.get(client) ?? new Map<number, Waiting>()
  queues.set(client, sources)
  const active = sources.get(source)
  const waiting = active ?? new Set<() => void>()

  const request = new Promise<{ values: string[] }>((resolve, reject) => {
    function cancelWaiting() {
      waiting.delete(run)
      reject(signal.reason)
    }
    function run() {
      signal.removeEventListener('abort', cancelWaiting)
      void readDimensionValues(client, query, signal)
        .then(resolve, reject).finally(() => {
          const next = waiting.values().next().value
          if (next) {
            waiting.delete(next)
            next()
          } else {
            sources.delete(source)
          }
        })
    }
    if (active) {
      waiting.add(run)
      signal.addEventListener('abort', cancelWaiting, { once: true })
    } else {
      sources.set(source, waiting)
      run()
    }
  })
  // Cancel the caller immediately, but keep the source occupied until its
  // transport has actually stopped. Only queued work can be removed early.
  return abortable(request, signal)
}

async function readDimensionValues(client: ReportCenterClient, body: DimensionQuery, signal: AbortSignal): Promise<{ values: string[] }> {
  for (let attempt = 0; ; attempt++) {
    signal.throwIfAborted()
    try {
      const reply = await boardRequest<{ values: string[] }>(client, '/dimension-values', 'POST', body, signal)
      signal.throwIfAborted()
      return { values: reply.values ?? [] }
    } catch (error) {
      signal.throwIfAborted()
      if (!(error instanceof BoardRequestError) || error.status !== 429) throw error
      error.message = '候选值查询繁忙，请稍后重试。'
      const seconds = error.retryAfterSeconds
      const delay = seconds !== undefined && Number.isFinite(seconds) && seconds >= 0 ? seconds * 1000 : 2000
      // Never retry earlier than Retry-After. Longer server cooldowns remain a
      // manual retry instead of keeping this picker and its lane waiting.
      if (attempt >= 2 || delay > 5000) throw error
      await waitForCandidateRetry(delay, signal)
    }
  }
}

function abortable<T>(operation: Promise<T>, signal: AbortSignal): Promise<T> {
  return new Promise((resolve, reject) => {
    const aborted = () => reject(new DOMException('请求已取消。', 'AbortError'))
    signal.addEventListener('abort', aborted, { once: true })
    if (signal.aborted) aborted()
    void operation.then(resolve, reject).finally(() => signal.removeEventListener('abort', aborted))
  })
}

function waitForCandidateRetry(milliseconds: number, signal: AbortSignal): Promise<void> {
  return new Promise((resolve, reject) => {
    const aborted = () => {
      clearTimeout(timer)
      signal.removeEventListener('abort', aborted)
      reject(new DOMException('请求已取消。', 'AbortError'))
    }
    const timer = setTimeout(() => {
      signal.removeEventListener('abort', aborted)
      resolve()
    }, milliseconds)
    signal.addEventListener('abort', aborted, { once: true })
    if (signal.aborted) aborted()
  })
}
