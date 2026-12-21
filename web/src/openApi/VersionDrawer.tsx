import { useEffect, useState } from 'react'
import { DataTable, Drawer, FeedbackState } from '../ui'
import { resolveApiDocumentURL } from '../apiDocs'
import { formatShanghaiDateTime } from '../dateTime'
import { getVersions, type OpenApiClient } from './api'
import type { OpenApiDefinition, OpenApiVersion } from './types'
import styles from './OpenApi.module.css'

type Props = { client: OpenApiClient; definition: OpenApiDefinition; busy: boolean; onClose: () => void; onRollback: (version: number) => void }

export function VersionDrawer({ client, definition, busy, onClose, onRollback }: Props) {
  const [versions, setVersions] = useState<OpenApiVersion[]>([])
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')
  const [reload, setReload] = useState(0)
  useEffect(() => {
    const controller = new AbortController()
    setLoading(true)
    setError('')
    void getVersions(client, definition.id, controller.signal).then((items) => { if (!controller.signal.aborted) setVersions(items) }).catch((cause: unknown) => { if (!controller.signal.aborted) setError(cause instanceof Error ? cause.message : '版本加载失败。') }).finally(() => { if (!controller.signal.aborted) setLoading(false) })
    return () => controller.abort()
  }, [client, definition.id, reload])
  return <Drawer open title={`${definition.title} · 历史版本`} description="回退会将历史配置发布为新的线上版本，固定访问链接保持一致。" size="medium" closeDisabled={busy} onClose={onClose}>
    {loading ? <FeedbackState kind="loading" title="正在加载历史版本" /> : error ? <FeedbackState kind="error" title="历史版本加载失败" description={error} action={<button type="button" onClick={() => setReload((value) => value + 1)}>重试</button>} /> : !versions.length ? <FeedbackState kind="empty" title="暂无已发布版本" description="首次发布后可在此查看和回退。" /> : <DataTable minWidth={600} scrollLabel="接口历史版本"><thead><tr><th scope="col">版本</th><th scope="col">名称 / 发布时间</th><th scope="col">下载 / 回退</th></tr></thead><tbody>{versions.map((item) => <tr key={item.version}><td><code>v{item.version}</code>{item.version === definition.publishedVersion ? <small className={styles.hint}>当前线上</small> : null}</td><td>{item.title}<small className={styles.cellHint}>{formatShanghaiDateTime(item.createdAt)}</small></td><td><div className={styles.documentLinks}>{(['docx', 'openapi.json'] as const).map((format) => <a key={format} href={resolveApiDocumentURL(`/api/v1/open-api-documents/${definition.code}/versions/${item.version}/document.${format}`, import.meta.env.VITE_API_BASE_URL ?? '')} target="_blank" rel="noreferrer" aria-label={`下载 v${item.version} ${format === 'docx' ? 'Word' : 'OpenAPI'} 文档`}>{format === 'docx' ? 'Word' : 'OpenAPI'}</a>)}<button type="button" disabled={busy || item.version === definition.publishedVersion} onClick={() => onRollback(item.version)}>回退到此版本</button></div></td></tr>)}</tbody></DataTable>}
  </Drawer>
}
