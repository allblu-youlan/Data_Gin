import { Link2 } from 'lucide-react'
import { resolveApiDocumentURL } from '../apiDocs'
import { onlineDocumentPath } from './api'
import type { OpenApiDefinition } from './types'
import styles from './OpenApi.module.css'

function downloadHref(value: string) {
  try { return resolveApiDocumentURL(value, import.meta.env.VITE_API_BASE_URL ?? '') } catch { return '' }
}

export function DocumentLinks({ definition, onNotice }: { definition: OpenApiDefinition; onNotice: (text: string, error?: boolean) => void }) {
  if (!definition.publishedVersion) return <span className={styles.hint}>发布后可查看</span>
  const documentURL = onlineDocumentPath(definition.documentURL)
  const links = [['在线', documentURL], ['Word', downloadHref(definition.wordURL)], ['OpenAPI', downloadHref(definition.openapiURL)]]
  async function copy() {
    try { await navigator.clipboard.writeText(new URL(documentURL, window.location.href).href); onNotice('在线文档固定链接已复制。') } catch { onNotice('复制失败，请从在线文档地址栏复制链接。', true) }
  }
  return <div className={styles.documentLinks}>{links.map(([label, href]) => href ? <a key={label} href={href} target="_blank" rel="noreferrer">{label}</a> : null)}{documentURL ? <button type="button" className={styles.copyLink} title="复制在线文档链接" aria-label={`复制${definition.title}在线文档链接`} onClick={() => void copy()}><Link2 aria-hidden="true" /></button> : null}</div>
}
