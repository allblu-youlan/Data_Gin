import { useState } from 'react'
import { Drawer } from '../ui'
import { prepareDraft } from './fieldMapping'
import { FieldTreeEditor } from './FieldTreeEditor'
import { DefinitionPreview } from './DefinitionPreview'
import { saveDefinition, type OpenApiClient } from './api'
import type { DefinitionDraft, OpenApiDefinition, OpenApiSource, SemanticField } from './types'
import styles from './OpenApi.module.css'

type Props = { client: OpenApiClient; initial: DefinitionDraft; sources: OpenApiSource[]; semantics: SemanticField[]; onClose: () => void; onSaved: (definition: OpenApiDefinition) => void }

export function DefinitionEditor({ client, initial, sources, semantics, onClose, onSaved }: Props) {
  const [draft, setDraft] = useState(initial)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')
  async function save() {
    if (saving) return
    setError('')
    let prepared: DefinitionDraft
    try { prepared = prepareDraft(draft, semantics) } catch (cause) { setError(cause instanceof Error ? cause.message : '配置无效。'); return }
    setSaving(true)
    try { onSaved(await saveDefinition(client, prepared)) } catch (cause) { setError(cause instanceof Error ? cause.message : '草稿保存失败。') } finally { setSaving(false) }
  }
  const source = sources.find((item) => item.id === draft.config.sourceId)
  return <Drawer open title={draft.id ? '编辑接口草稿' : '新增开放接口'} description="字段配置会用于真实请求与响应。保存草稿后，再发布到固定对外链接。" size="wide" closeDisabled={saving} onClose={onClose} footer={<><button type="button" disabled={saving} onClick={onClose}>取消</button><button type="button" className={styles.primary} disabled={saving} onClick={() => void save()}>{saving ? '保存中…' : '保存草稿'}</button></>}>
    <form className={styles.form} onSubmit={(event) => { event.preventDefault(); void save() }}>
      <div className={styles.twoColumns}>
        <label>接口标识<input required value={draft.code} disabled={saving || Boolean(draft.id)} placeholder="例如 orders_query" onChange={(event) => setDraft({ ...draft, code: event.currentTarget.value })} /><small>创建后固定，用于对外访问地址。</small></label>
        <label>基础接口<select value={draft.config.sourceId} disabled={saving || Boolean(draft.id)} onChange={(event) => { const next = sources.find((item) => item.id === event.currentTarget.value); if (next) setDraft({ ...draft, config: structuredClone(next.config) }) }}><option value="" disabled>请选择基础接口</option>{sources.map((item) => <option key={item.id} value={item.id}>{item.title}</option>)}</select><small>{source?.description || '复用已有数据查询与平台权限。'}</small></label>
      </div>
      <label>接口显示名称<input required maxLength={200} disabled={saving} value={draft.config.title} onChange={(event) => setDraft({ ...draft, config: { ...draft.config, title: event.currentTarget.value } })} /></label>
      <label>接口说明<textarea rows={3} disabled={saving} value={draft.config.description} onChange={(event) => setDraft({ ...draft, config: { ...draft.config, description: event.currentTarget.value } })} /></label>
      <FieldTreeEditor title="请求字段" fields={draft.config.requestFields} semantics={semantics} disabled={saving} onChange={(requestFields) => setDraft({ ...draft, config: { ...draft.config, requestFields } })} />
      <FieldTreeEditor title="响应字段" fields={draft.config.responseFields} semantics={semantics} disabled={saving} onChange={(responseFields) => setDraft({ ...draft, config: { ...draft.config, responseFields } })} />
      <DefinitionPreview config={draft.config} semantics={semantics} invokeURL={draft.invokeURL || (draft.code.trim() ? `/api/open/custom/v1/${draft.code.trim()}` : undefined)} />
      {error ? <p className={styles.error} role="alert">{error}</p> : null}
    </form>
  </Drawer>
}
