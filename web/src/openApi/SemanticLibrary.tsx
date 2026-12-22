import { useState } from 'react'
import { DataTable, Dialog, Drawer, FeedbackState } from '../ui'
import { publishSemantic, saveSemantic, type OpenApiClient } from './api'
import { filterSemanticFields, prepareSemanticField } from './fieldMapping'
import { LongTextEditor } from './LongTextEditor'
import type { AffectedDefinition, SemanticField } from './types'
import styles from './OpenApi.module.css'

type Props = { client: OpenApiClient; semantics: SemanticField[]; onChanged: () => void; onNotice: (text: string, error?: boolean) => void; onRefresh: () => void; refreshing: boolean }

export function SemanticLibrary({ client, semantics, onChanged, onNotice, onRefresh, refreshing }: Props) {
  const [query, setQuery] = useState('')
  const filteredFields = filterSemanticFields(semantics, query)
  const [draft, setDraft] = useState<SemanticField | null>(null)
  const [isNew, setIsNew] = useState(false)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')
  const [impact, setImpact] = useState<{ field: SemanticField; definitions: AffectedDefinition[] } | null>(null)
  const [publishing, setPublishing] = useState<SemanticField | null>(null)

  async function save() {
    if (!draft || saving) return
    let field: SemanticField
    try { field = prepareSemanticField(draft) } catch (cause) { setError(cause instanceof Error ? cause.message : '业务字段配置无效。'); return }
    if (isNew && semantics.some((field) => field.code === draft.code.trim())) { setError('业务字段编码已存在，请在列表中编辑。'); return }
    setSaving(true)
    setError('')
    try {
      const result = await saveSemantic(client, field)
      setImpact({ field: result.field, definitions: result.affectedDefinitions })
      setDraft(null)
      onChanged()
      onNotice(`业务字段已保存，${result.affectedDefinitions.length} 个关联接口的草稿已更新。`)
    } catch (cause) { setError(cause instanceof Error ? cause.message : '业务字段保存失败。') } finally { setSaving(false) }
  }
  async function publish() {
    if (!publishing || saving) return
    setSaving(true)
    setError('')
    try {
      const result = await publishSemantic(client, publishing)
      setPublishing(null)
      setImpact(null)
      onChanged()
      onNotice(`已统一发布 ${result.published} 个关联接口。`)
    } catch (cause) { setError(cause instanceof Error ? cause.message : '关联接口发布失败。') } finally { setSaving(false) }
  }
  return <>
    <div className={styles.subToolbar}><div className={styles.listFilters}><input type="search" aria-label="搜索业务字段" placeholder="搜索编码、名称或说明" value={query} onChange={(event) => setQuery(event.currentTarget.value)} /><span className={styles.hint} role={refreshing ? 'status' : undefined}>{refreshing ? '正在刷新字段…' : `${filteredFields.length} / ${semantics.length} 个业务字段`}</span>{query ? <button type="button" className={styles.textButton} onClick={() => setQuery('')}>清空筛选</button> : null}</div><div className={styles.actions}><button type="button" disabled={refreshing || saving} onClick={onRefresh}>刷新</button><button type="button" onClick={() => { setIsNew(true); setError(''); setDraft({ code: '', name: '', description: '', lockVersion: 0, referenceCount: 0 }) }}>新增字段</button></div></div>
      {!semantics.length ? <FeedbackState kind="empty" title="暂无业务字段" /> : <DataTable density="compact" minWidth={700} scrollLabel="业务字段库"><thead><tr><th scope="col">编码</th><th scope="col">默认名称</th><th scope="col">默认说明</th><th scope="col">引用</th><th scope="col">操作</th></tr></thead><tbody>{filteredFields.map((field) => <tr key={field.code}><td><code>{field.code}</code></td><td><strong>{field.name}</strong></td><td className={styles.libraryDescription}><span title={field.description}>{field.description || '—'}</span></td><td>{field.referenceCount}</td><td><div className={styles.actions}><button type="button" className={styles.textButton} onClick={() => { setIsNew(false); setError(''); setDraft({ ...field }) }}>配置</button><button type="button" className={styles.textButton} disabled={!field.referenceCount} onClick={() => { setError(''); setPublishing(field) }}>发布关联接口</button></div></td></tr>)}{!filteredFields.length ? <tr><td colSpan={5} className={styles.fieldEmpty}>没有匹配业务字段。<button type="button" onClick={() => setQuery('')}>清空筛选</button></td></tr> : null}</tbody></DataTable>}
    {impact ? <div className={styles.impactSummary}><span className={styles.hint} title={impact.definitions.map((definition) => definition.title).join('、')}>已更新 {impact.definitions.length} 个关联草稿</span><button type="button" disabled={!impact.definitions.length} onClick={() => { setError(''); setPublishing(impact.field) }}>发布线上变更</button></div> : null}
    <Drawer open={Boolean(draft)} title={isNew ? '新增业务字段' : '业务字段配置'} description="保存为草稿，发布后生效。" closeDisabled={saving} onClose={() => setDraft(null)} footer={<><button type="button" disabled={saving} onClick={() => setDraft(null)}>取消</button><button type="button" className={styles.primary} disabled={saving} onClick={() => void save()}>{saving ? '保存中…' : '保存草稿'}</button></>}>
      {draft ? <form className={styles.form} onSubmit={(event) => { event.preventDefault(); void save() }}><label>业务字段编码<input required maxLength={64} disabled={saving || !isNew} value={draft.code} placeholder="例如 retail.store.code" onChange={(event) => setDraft({ ...draft, code: event.currentTarget.value })} /><small>支持 retail.store.code 这样的分层业务编码，兼容 retail_store_code；每段以小写字母开头。</small></label><label>默认对外字段名<input required maxLength={64} disabled={saving} value={draft.name} placeholder="例如 storeCode" onChange={(event) => setDraft({ ...draft, name: event.currentTarget.value })} /></label><div className={styles.descriptionField}><span>默认说明</span><LongTextEditor label="业务字段默认说明" required disabled={saving} value={draft.description} onChange={(description) => setDraft({ ...draft, description })} /></div>{error ? <p className={styles.error} role="alert">{error}</p> : null}</form> : null}
    </Drawer>
    <Dialog open={Boolean(publishing)} title="统一发布业务字段变更" description="基于当前线上配置，原子发布所有引用此业务字段的接口。此次更新该字段的默认名称与说明，独立编辑的草稿继续保留。" closeDisabled={saving} onClose={() => setPublishing(null)} footer={<><button type="button" disabled={saving} onClick={() => setPublishing(null)}>取消</button><button type="button" className={styles.primary} disabled={saving} onClick={() => void publish()}>{saving ? '发布中…' : '确认统一发布'}</button></>}><p>业务字段：<strong>{publishing?.name}</strong> <code>{publishing?.code}</code></p>{error ? <p className={styles.error} role="alert">{error}</p> : null}</Dialog>
  </>
}
