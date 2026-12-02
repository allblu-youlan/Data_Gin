import { useEffect, useRef, useState } from 'react'
import type { ReportCenterClient } from '../reportCenter/api'
import { BoardRequestError } from './api'
import { dimensionQueryIdentity, dimensionValuesView, requestDimensionValues, type DimensionValuesState } from './dimensionValues'
import type { BoardParameter, Metric } from './types'

export function useDimensionValues(client: ReportCenterClient, metric: Metric | undefined, field: string, search: string,
  parameters?: BoardParameter[], metrics?: Metric[], independentValues = false) {
  const [retry, setRetry] = useState(0)
  const [state, setState] = useState<DimensionValuesState>()
  const body = metric && field ? JSON.stringify({ metric, field, search, parameters, metrics }) : ''
  // Parameter pickers query a metric with all parameter conditions removed. Changing a
  // current choice does not change that query. Store the latest full body for retries.
  const latestBody = useRef(body)
  useEffect(() => { latestBody.current = body }, [body])
  const identity = dimensionQueryIdentity(metric, field, search, parameters, metrics, independentValues)
  const datasourceId = metric?.datasourceId
  useEffect(() => {
    if (!identity || datasourceId === undefined) return
    const ac = new AbortController()
    const timer = setTimeout(() => {
      void requestDimensionValues(client, JSON.parse(latestBody.current), ac.signal).then(result => {
        if (!ac.signal.aborted) setState({ client, identity, attempt: retry, items: result.values ?? [], error: '' })
      }).catch(e => {
        if (!ac.signal.aborted) setState(previous => ({ client, identity, attempt: retry,
          items: e instanceof BoardRequestError && e.status === 429 ? dimensionValuesView(previous, client, identity, retry).items : [],
          error: e instanceof Error ? e.message : '候选值读取失败' }))
      })
    }, 160)
    return () => { clearTimeout(timer); ac.abort() }
  }, [client, datasourceId, identity, retry])
  return { ...dimensionValuesView(state, client, identity, retry), reload: () => setRetry(n => n + 1) }
}
