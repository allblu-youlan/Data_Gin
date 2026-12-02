import type { ReportCenterClient } from '../reportCenter/api'
import { boardRequest } from './api.js'
import type { BoardParameter, Metric } from './types'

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

  return new Promise((resolve, reject) => {
    function cancelWaiting() {
      waiting.delete(run)
      reject(signal.reason)
    }
    function run() {
      signal.removeEventListener('abort', cancelWaiting)
      void boardRequest<{ values: string[] }>(client, '/dimension-values', 'POST', query, signal)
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
}
