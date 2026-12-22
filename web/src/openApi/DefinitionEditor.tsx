import { useState } from 'react'
import { Tabs } from 'radix-ui'
import { Drawer } from '../ui'
import { prepareDraft, visibleFieldRows } from './fieldMapping'
import { FieldTreeEditor } from './FieldTreeEditor'
import { DefinitionPreview } from './DefinitionPreview'
import { LongTextEditor } from './LongTextEditor'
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
  return <Drawer open className={styles.definitionDrawer} title={draft.id ? '接口配置' : '新建自定义接口'} size="wide" closeDisabled={saving} onClose={onClose} footer={<><button type="button" disabled={saving} onClick={onClose}>取消</button><button type="button" className={styles.primary} disabled={saving} onClick={() => void save()}>{saving ? '保存中…' : '保存草稿'}</button></>}>
    <form className={styles.definitionForm} onSubmit={(event) => { event.preventDefault(); void save() }}>
      {draft.origin === 'NATIVE' ? <p className={styles.editorContext}><code>{draft.invokeURL}</code><span>沿用原权限 · {draft.sourcePermission}</span></p> : null}
      <div className={styles.definitionBasics}>
        {draft.origin !== 'NATIVE' ? <><label>接口标识<input required maxLength={64} value={draft.code} disabled={saving || Boolean(draft.id)} placeholder="例如 orders-query（创建后固定）" onChange={(event) => setDraft({ ...draft, code: event.currentTarget.value })} /></label>
        <label>基础接口<select value={draft.config.sourceId} disabled={saving || Boolean(draft.id)} onChange={(event) => { const next = sources.find((item) => item.id === event.currentTarget.value); if (next) setDraft({ ...draft, config: structuredClone(next.config) }) }}><option value="" disabled>请选择基础接口</option>{sources.map((item) => <option key={item.id} value={item.id}>{item.title}</option>)}</select></label></> : null}
        <label>显示名称<input required maxLength={200} aria-label="接口显示名称" disabled={saving} value={draft.config.title} onChange={(event) => setDraft({ ...draft, config: { ...draft.config, title: event.currentTarget.value } })} /></label>
        <div className={styles.descriptionField}><span>接口说明</span><LongTextEditor label="接口说明" disabled={saving} value={draft.config.description} placeholder="填写对外接口说明" onChange={(description) => setDraft({ ...draft, config: { ...draft.config, description } })} /></div>
      </div>
      <Tabs.Root defaultValue="response" className={styles.fieldTabs}>
        <Tabs.List className={styles.fieldTabList} aria-label="配置字段类型"><Tabs.Trigger value="request" className={styles.fieldTab}>请求字段 <span>{visibleFieldRows(draft.config.requestFields, []).length}</span></Tabs.Trigger><Tabs.Trigger value="response" className={styles.fieldTab}>响应字段 <span>{visibleFieldRows(draft.config.responseFields, []).length}</span></Tabs.Trigger></Tabs.List>
        <Tabs.Content value="request"><FieldTreeEditor title="请求字段" fields={draft.config.requestFields} semantics={semantics} disabled={saving} request onChange={(requestFields) => setDraft({ ...draft, config: { ...draft.config, requestFields } })} /></Tabs.Content>
        <Tabs.Content value="response"><FieldTreeEditor title="响应字段" fields={draft.config.responseFields} semantics={semantics} disabled={saving} onChange={(responseFields) => setDraft({ ...draft, config: { ...draft.config, responseFields } })} /></Tabs.Content>
      </Tabs.Root>
      <details className={styles.previewDisclosure}><summary>查看发布预览与调用地址</summary><DefinitionPreview config={draft.config} semantics={semantics} invokeURL={draft.invokeURL || (draft.code.trim() ? `/api/open/custom/v1/${draft.code.trim()}` : undefined)} /></details>
      {error ? <p className={styles.error} role="alert">{error}</p> : null}
    </form>
  </Drawer>
}
