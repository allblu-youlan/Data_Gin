import { effectiveField, updateField } from './fieldMapping'
import type { FieldConfig, SemanticField } from './types'
import styles from './OpenApi.module.css'

type Props = { title: string; fields: FieldConfig[]; semantics: SemanticField[]; disabled: boolean; onChange: (fields: FieldConfig[]) => void }

export function FieldTreeEditor({ title, fields, semantics, disabled, onChange }: Props) {
  function renderFields(items: FieldConfig[], parentPath: number[] = [], parentEnabled = true) {
    return <div className={styles.fieldTree}>{items.map((field, index) => {
      const path = [...parentPath, index]
      const effective = effectiveField(field, semantics)
      const change = (patch: Partial<FieldConfig>) => onChange(updateField(fields, path, patch))
      return <div key={field.source} className={styles.fieldNode}>
        <div className={styles.fieldHeading}>
          <label className={styles.checkbox}><input type="checkbox" checked={field.enabled} disabled={disabled || !parentEnabled} onChange={(event) => change({ enabled: event.currentTarget.checked })} /><code>{field.source}</code></label>
          <span className={styles.hint}>{parentEnabled && field.enabled ? <>对外字段：<code>{effective.name}</code></> : '不对外开放'}</span>
        </div>
        <div className={styles.fieldGrid}>
          <label>业务字段<select aria-label={`${title} ${field.source} 业务字段`} value={field.semanticCode ?? ''} disabled={disabled} onChange={(event) => change({ semanticCode: event.currentTarget.value || undefined })}><option value="">独立配置</option>{semantics.map((semantic) => <option key={semantic.code} value={semantic.code}>{semantic.name} · {semantic.code}</option>)}</select></label>
          <div className={styles.fieldName}><label>对外字段名<input aria-label={`${title} ${field.source} 对外字段名`} value={field.name} placeholder={field.semanticCode ? `继承：${effectiveField({ ...field, name: '' }, semantics).name}` : field.source} disabled={disabled} onChange={(event) => change({ name: event.currentTarget.value })} /></label>{field.semanticCode ? <button type="button" disabled={disabled || !field.name && !field.description} onClick={() => change({ name: '', description: '' })}>使用业务字段默认名称和说明</button> : null}</div>
          <label>{field.semanticCode ? '补充说明' : '字段说明'}<input aria-label={`${title} ${field.source} 字段说明`} value={field.description} placeholder={field.semanticCode ? '追加到业务字段默认说明后' : '留空使用原始说明'} disabled={disabled} onChange={(event) => change({ description: event.currentTarget.value })} />{field.semanticCode ? <small className={styles.hint}>默认说明：{effectiveField({ ...field, description: '' }, semantics).description || '暂无'}</small> : null}</label>
        </div>
        {field.children?.length ? <details open className={styles.children}><summary>{field.children.length} 个子字段</summary>{renderFields(field.children, path, parentEnabled && field.enabled)}</details> : null}
      </div>
    })}</div>
  }
  return <section className={styles.editorSection}><div><h3>{title}</h3><p className={styles.hint}>勾选开放字段。字段名留空时继承业务字段默认名；绑定后的说明作为默认说明的补充。未绑定时使用原始字段名和说明。</p></div>{fields.length ? renderFields(fields) : <p className={styles.hint}>此接口没有可配置的{title}。</p>}</section>
}
