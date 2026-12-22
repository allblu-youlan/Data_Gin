import { useEffect, useState } from 'react'
import { FeedbackState, PageCanvas } from '../ui'
import { getSemantics, type OpenApiClient } from './api'
import { SemanticLibrary } from './SemanticLibrary'
import type { SemanticField } from './types'
import styles from './OpenApi.module.css'

export function SemanticFieldsPage({ client, refreshVersion = 0 }: { client: OpenApiClient; refreshVersion?: number }) {
  const [fields, setFields] = useState<SemanticField[]>([])
  const [loading, setLoading] = useState(true)
  const [loaded, setLoaded] = useState(false)
  const [error, setError] = useState('')
  const [notice, setNotice] = useState<{ text: string; error: boolean } | null>(null)
  const [reload, setReload] = useState(0)
  useEffect(() => {
    const controller = new AbortController()
    setLoading(true)
    setError('')
    void getSemantics(client, controller.signal).then((items) => {
      if (controller.signal.aborted) return
      setFields(items)
      setLoaded(true)
    }).catch((cause: unknown) => { if (!controller.signal.aborted) setError(cause instanceof Error ? cause.message : '业务字段加载失败，请重试。') }).finally(() => { if (!controller.signal.aborted) setLoading(false) })
    return () => controller.abort()
  }, [client, refreshVersion, reload])
  function refresh() { setReload((current) => current + 1) }
  return <PageCanvas>
    {notice ? <p className={notice.error ? styles.errorNotice : styles.notice} role={notice.error ? 'alert' : 'status'}>{notice.text}</p> : null}
    {error ? <FeedbackState kind="error" title="业务字段加载失败" description={error} action={<button type="button" disabled={loading} onClick={refresh}>重试</button>} /> : null}
    {loading && !loaded ? <FeedbackState kind="loading" title="正在加载业务字段…" /> : loaded ? <SemanticLibrary client={client} semantics={fields} onChanged={refresh} onNotice={(text, failed = false) => setNotice({ text, error: failed })} onRefresh={refresh} refreshing={loading} /> : null}
  </PageCanvas>
}
