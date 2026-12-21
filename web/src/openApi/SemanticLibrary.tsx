import { useState } from 'react'
import { Pencil, Plus } from 'lucide-react'
import { DataTable, Dialog, Drawer, FeedbackState, Section } from '../ui'
import { publishSemantic, saveSemantic, type OpenApiClient } from './api'
import { prepareSemanticField } from './fieldMapping'
import type { AffectedDefinition, SemanticField } from './types'
import styles from './OpenApi.module.css'

type Props = { client: OpenApiClient; semantics: SemanticField[]; onChanged: () => void; onNotice: (text: string, error?: boolean) => void }

export function SemanticLibrary({ client, semantics, onChanged, onNotice }: Props) {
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
    <Section title="业务字段库" description="统一维护默认对外名称和说明。接口字段名留空时继承默认名，本地名称优先；补充说明追加到默认说明后。" actions={<button type="button" onClick={() => { setIsNew(true); setError(''); setDraft({ code: '', name: '', description: '', lockVersion: 0, referenceCount: 0 }) }}><Plus aria-hidden="true" />新增业务字段</button>} flush>
      {!semantics.length ? <FeedbackState kind="empty" title="暂无业务字段" description="为订单号、门店编码等公共字段建立统一命名，再在接口草稿中关联。" /> : <DataTable minWidth={700} scrollLabel="业务字段库"><thead><tr><th scope="col">编码</th><th scope="col">默认对外名称</th><th scope="col">默认说明</th><th scope="col">引用数</th><th scope="col">操作</th></tr></thead><tbody>{semantics.map((field) => <tr key={field.code}><td><code>{field.code}</code></td><td><strong>{field.name}</strong></td><td>{field.description || '—'}</td><td>{field.referenceCount}</td><td><div className={styles.actions}><button type="button" onClick={() => { setIsNew(false); setError(''); setDraft({ ...field }) }}><Pencil aria-hidden="true" />编辑</button><button type="button" disabled={!field.referenceCount} onClick={() => { setError(''); setPublishing(field) }}>发布关联接口</button></div></td></tr>)}</tbody></DataTable>}
    </Section>
    {impact ? <Section title="本次影响范围" description={`业务字段 ${impact.field.code} 已更新。已上线接口需要统一发布后生效；尚未发布的接口保留为草稿。`} actions={<button type="button" className={styles.primary} disabled={!impact.definitions.length} onClick={() => { setError(''); setPublishing(impact.field) }}>统一发布关联接口</button>}><div className={styles.impactList}>{impact.definitions.length ? impact.definitions.map((definition) => <span key={definition.id}>{definition.title} <code>{definition.code}</code></span>) : <span className={styles.hint}>没有需要更新的接口。</span>}</div></Section> : null}
    <Drawer open={Boolean(draft)} title={isNew ? '新增业务字段' : '编辑业务字段'} description="保存只更新关联草稿。统一发布后，继承此字段的线上接口及文档将同时更新。" closeDisabled={saving} onClose={() => setDraft(null)} footer={<><button type="button" disabled={saving} onClick={() => setDraft(null)}>取消</button><button type="button" className={styles.primary} disabled={saving} onClick={() => void save()}>{saving ? '保存中…' : '保存业务字段'}</button></>}>
      {draft ? <form className={styles.form} onSubmit={(event) => { event.preventDefault(); void save() }}><label>业务字段编码<input required maxLength={64} disabled={saving || !isNew} value={draft.code} placeholder="例如 retail.store.code" onChange={(event) => setDraft({ ...draft, code: event.currentTarget.value })} /><small>支持 retail.store.code 这样的分层业务编码，兼容 retail_store_code；每段以小写字母开头。</small></label><label>默认对外字段名<input required maxLength={64} disabled={saving} value={draft.name} placeholder="例如 storeCode" onChange={(event) => setDraft({ ...draft, name: event.currentTarget.value })} /></label><label>默认说明<textarea required rows={4} disabled={saving} value={draft.description} onChange={(event) => setDraft({ ...draft, description: event.currentTarget.value })} /></label>{error ? <p className={styles.error} role="alert">{error}</p> : null}</form> : null}
    </Drawer>
    <Dialog open={Boolean(publishing)} title="统一发布业务字段变更" description="基于当前线上配置，原子发布所有引用此业务字段的接口。此次更新该字段的默认名称与说明，独立编辑的草稿继续保留。" closeDisabled={saving} onClose={() => setPublishing(null)} footer={<><button type="button" disabled={saving} onClick={() => setPublishing(null)}>取消</button><button type="button" className={styles.primary} disabled={saving} onClick={() => void publish()}>{saving ? '发布中…' : '确认统一发布'}</button></>}><p>业务字段：<strong>{publishing?.name}</strong> <code>{publishing?.code}</code></p>{error ? <p className={styles.error} role="alert">{error}</p> : null}</Dialog>
  </>
}
