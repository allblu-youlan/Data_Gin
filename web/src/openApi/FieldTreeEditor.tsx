import { useState, type CSSProperties } from 'react'
import { ChevronDown, ChevronRight, RotateCcw } from 'lucide-react'
import { DataTable } from '../ui'
import { effectiveField, updateField, visibleFieldRows, type FieldVisibility } from './fieldMapping'
import type { FieldConfig, SemanticField } from './types'
import { LongTextEditor } from './LongTextEditor'
import styles from './OpenApi.module.css'

type Props = { title: string; fields: FieldConfig[]; semantics: SemanticField[]; disabled: boolean; request?: boolean; onChange: (fields: FieldConfig[]) => void }
type TreeStyle = CSSProperties & { '--field-depth': number }

export function FieldTreeEditor({ title, fields, semantics, disabled, request = false, onChange }: Props) {
  const [query, setQuery] = useState('')
  const [visibility, setVisibility] = useState<FieldVisibility>('all')
  const [collapsed, setCollapsed] = useState<string[]>([])
  const allRows = visibleFieldRows(fields, [])
  const rows = visibleFieldRows(fields, collapsed, query, semantics, visibility)
  function toggle(path: number[]) {
    const key = path.join('.')
    setCollapsed((current) => current.includes(key) ? current.filter((item) => item !== key) : [...current, key])
  }
  return <div className={styles.fieldWorkspace}>
    <div className={styles.fieldToolbar}>
      <input type="search" aria-label={`筛选${title}`} value={query} placeholder="搜索原始字段、对外名称或说明" disabled={disabled} onChange={(event) => setQuery(event.currentTarget.value)} />
      <select aria-label={`${title}开放状态`} value={visibility} onChange={(event) => setVisibility(event.currentTarget.value as FieldVisibility)} disabled={disabled}><option value="all">全部字段</option><option value="enabled">已开放</option><option value="disabled">未开放</option></select>
      <span className={styles.hint}>开放 {allRows.filter((row) => row.parentEnabled && row.field.enabled).length} / {allRows.length} 个字段</span>
      <div className={styles.actions}><button type="button" disabled={disabled || Boolean(query.trim()) || visibility !== 'all'} onClick={() => setCollapsed([])}>展开全部</button><button type="button" disabled={disabled || Boolean(query.trim()) || visibility !== 'all'} onClick={() => setCollapsed(allRows.filter((row) => row.field.children?.length).map((row) => row.path.join('.')))}>折叠层级</button></div>
    </div>
    <DataTable className={styles.fieldTable} containerClassName={styles.fieldTableScroll} minWidth={1080} density="compact" scrollLabel={`${title}配置表格，可横向滚动`}>
      <colgroup><col className={styles.checkColumn} /><col className={styles.sourceColumn} /><col className={styles.typeColumn} /><col className={styles.nameColumn} /><col className={styles.semanticColumn} /><col /></colgroup>
      <thead><tr><th scope="col">开放</th><th scope="col">原始字段</th><th scope="col">类型 / 必填</th><th scope="col">对外字段名</th><th scope="col">统一业务字段</th><th scope="col">注释</th></tr></thead>
      <tbody>{rows.map(({ field, path, depth, parentEnabled, expanded }) => {
        const effective = effectiveField(field, semantics)
        const semantic = semantics.find((item) => item.code === field.semanticCode)
        const change = (patch: Partial<FieldConfig>) => onChange(updateField(fields, path, patch))
        return <tr key={path.join('.')} data-inactive={!parentEnabled || !field.enabled || undefined}>
          <td><input type="checkbox" aria-label={`开放${title} ${field.source}`} title={request && field.required ? '必填请求字段必须开放' : !parentEnabled ? '上级字段已关闭' : '是否对外开放'} checked={field.enabled} disabled={disabled || !parentEnabled || request && field.required === true} onChange={(event) => change({ enabled: event.currentTarget.checked })} /></td>
          <td><div className={styles.treeCell} style={{ '--field-depth': depth } as TreeStyle}>{field.children?.length ? <button type="button" aria-label={`${expanded ? '收起' : '展开'} ${field.source} 子字段`} aria-expanded={expanded} disabled={disabled || Boolean(query.trim()) || visibility !== 'all'} onClick={() => toggle(path)}>{expanded ? <ChevronDown aria-hidden="true" /> : <ChevronRight aria-hidden="true" />}</button> : <span className={styles.treeSpacer} aria-hidden="true" />}<code title={field.source}>{field.source}</code></div></td>
          <td><span className={styles.fieldType}>{field.type || '—'}</span>{request && field.required ? <small className={styles.required}>必填</small> : null}</td>
          <td><input aria-label={`${title} ${field.source} 对外字段名`} value={field.name} placeholder={effectiveField({ ...field, name: '' }, semantics).name} title={field.name ? `自定义：${effective.name}` : `继承默认：${effective.name}`} disabled={disabled} onChange={(event) => change({ name: event.currentTarget.value })} /></td>
          <td><div className={styles.semanticControl}><select aria-label={`${title} ${field.source} 业务字段`} title={field.semanticCode || '独立配置'} value={field.semanticCode ?? ''} disabled={disabled} onChange={(event) => change({ semanticCode: event.currentTarget.value || undefined })}><option value="">独立配置</option>{semantics.map((item) => <option key={item.code} value={item.code}>{item.name} · {item.code}</option>)}</select><button type="button" aria-label={`${title} ${field.source} 恢复继承`} title="使用业务字段默认名称与说明" disabled={disabled || !semantic || !field.name && !field.description} onClick={() => change({ name: '', description: '' })}><RotateCcw aria-hidden="true" /></button></div></td>
          <td><LongTextEditor compact label={`${title} ${field.source} 字段说明`} value={field.description} inheritedDescription={effectiveField({ ...field, description: '' }, semantics).description} placeholder={effectiveField({ ...field, description: '' }, semantics).description || '留空使用原始说明'} disabled={disabled} onChange={(description) => change({ description })} /></td>
        </tr>
      })}{!rows.length ? <tr><td colSpan={6} className={styles.fieldEmpty}>{query.trim() || visibility !== 'all' ? <>没有匹配字段。<button type="button" onClick={() => { setQuery(''); setVisibility('all') }}>清空筛选</button></> : `基础接口未定义${title}。`}</td></tr> : null}</tbody>
    </DataTable>
    <p className={styles.fieldHelp}>字段名留空时继承默认值；绑定业务字段后的注释会追加到统一说明。关闭父字段后，其子字段不会开放。</p>
  </div>
}
