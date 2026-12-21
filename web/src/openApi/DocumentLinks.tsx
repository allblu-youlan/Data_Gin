import { ExternalLink, Link2 } from 'lucide-react'
import type { OpenApiDefinition } from './types'
import styles from './OpenApi.module.css'

function documentHref(value: string) {
  if (/^https?:\/\//i.test(value)) return value
  return value.startsWith('/') && !value.startsWith('//') ? value : ''
}

export function DocumentLinks({ definition, onNotice }: { definition: OpenApiDefinition; onNotice: (text: string, error?: boolean) => void }) {
  if (!definition.publishedVersion) return <span className={styles.hint}>首次发布后生成固定文档链接</span>
  const links = [['在线文档', definition.documentURL], ['Word', definition.wordURL], ['OpenAPI', definition.openapiURL]]
  const documentURL = documentHref(definition.documentURL)
  async function copy() {
    try { await navigator.clipboard.writeText(new URL(documentURL, window.location.href).href); onNotice('在线文档固定链接已复制。') } catch { onNotice('复制失败，请从在线文档地址栏复制链接。', true) }
  }
  return <div className={styles.documentLinks}>{links.map(([label, url]) => { const href = documentHref(url); return href ? <a key={label} href={href} target="_blank" rel="noreferrer">{label}<ExternalLink aria-hidden="true" /></a> : null })}{documentURL ? <button type="button" aria-label={`复制${definition.title}在线文档链接`} onClick={() => void copy()}><Link2 aria-hidden="true" />复制链接</button> : null}</div>
}
