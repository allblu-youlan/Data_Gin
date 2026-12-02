import { useEffect, useRef, useState } from 'react'
import type { ReportCenterClient } from '../reportCenter/api'
import { boardRequest } from './api'
import type { BoardParameter, Metric } from './types'

export function useDimensionValues(client: ReportCenterClient, metric: Metric | undefined, field: string, search: string,
  parameters?: BoardParameter[], metrics?: Metric[], independentValues = false) {
  const [retry, setRetry] = useState(0)
  const [state, setState] = useState<{ key: string; items: string[]; error: string }>()
  const body = metric && field ? JSON.stringify({ metric, field, search, parameters, metrics }) : ''
  // Parameter pickers query a metric with all parameter conditions removed. Changing a
  // current choice does not change that query. Store the latest full body for retries.
  const latestBody = useRef(body)
  useEffect(() => { latestBody.current = body }, [body])
  const identity = body && independentValues ? JSON.stringify({ metric, field, search, metrics,
    parameters: parameters?.map(({ id, metricId, field }) => ({ id, metricId, field })) }) : body
  const key = identity && retry + '/' + identity
  useEffect(() => {
    if (!key) return
    const ac = new AbortController()
    const timer = setTimeout(() => {
      void boardRequest<{values:string[]}>(client, '/dimension-values', 'POST', JSON.parse(latestBody.current), ac.signal).then(r => {
        if (!ac.signal.aborted) setState({ key, items: r.values ?? [], error: '' })
      }).catch(e => {
        if (!ac.signal.aborted) setState({ key, items: [], error: e instanceof Error ? e.message : '候选值读取失败' })
      })
    }, 160)
    return () => { clearTimeout(timer); ac.abort() }
  }, [client, key])
  const current = state?.key === key && state
  return { items: current ? current.items : [], error: current ? current.error : '',
    loading: !!body && !current, reload: () => setRetry(n => n + 1) }
}
