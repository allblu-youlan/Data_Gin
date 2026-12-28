import { useState, type Dispatch, type SetStateAction } from 'react'
import { Button } from '@/components/ui/button'
import { DataTable } from '../ui'
import { filterOracleExportColumns, moveOracleExportColumn, oracleExportDefaultColumnTitle, selectOracleExportColumns, type OracleExportColumnDraft } from './oracleExportConfig'
import styles from './OracleExportPage.module.css'

export function OracleFieldSelection({ columns, disabled, onChange, mode }: { columns: OracleExportColumnDraft[]; disabled: boolean; onChange: Dispatch<SetStateAction<OracleExportColumnDraft[]>>; mode: 'import' | 'export' }) {
  const action = mode === 'import' ? '导入' : '导出'
  const [search, setSearch] = useState('')
  const selected = columns.filter((column) => column.selected)
  const selectedCount = selected.length
  const visible = filterOracleExportColumns(columns, search)
  const visibleSelectedCount = visible.filter((column) => column.selected).length
  const positions = new Map(selected.map((column, index) => [column.name, index + 1]))
  function update(name: string, patch: Partial<Pick<OracleExportColumnDraft, 'selected' | 'title'>>) {
    onChange((current) => current.map((column) => column.name === name ? { ...column, ...patch } : column))
  }
  return <div className={`${styles.stack} ${styles.fieldSelection}`}>
    <label>搜索{action}字段<input type="search" aria-label={`搜索${action}字段`} value={search} placeholder="输入字段名、字段注释或 Excel 列名" onChange={(event) => setSearch(event.currentTarget.value)} /></label>
    <div className={styles.toolbar}><p>已选择 {selectedCount} / {columns.length} 个字段，当前显示 {visible.length} 个。{mode === 'export' ? '搜索仅筛选显示；导出顺序始终是全部已选字段的顺序。' : '勾选需要导入的字段，并填写对应的 Excel 表头；未勾选字段不写入。'}</p><div className={styles.actions}><Button type="button" variant="outline" size="sm" disabled={disabled || !visible.length || visibleSelectedCount === visible.length} onClick={() => onChange((current) => selectOracleExportColumns(current, search, true))}>{search.trim() ? '全选搜索结果' : '全选字段'}</Button><Button type="button" variant="outline" size="sm" disabled={disabled || visibleSelectedCount === 0} onClick={() => onChange((current) => selectOracleExportColumns(current, search, false))}>{search.trim() ? '取消选择搜索结果' : '取消全部选择'}</Button></div></div>
    <DataTable containerClassName={styles.fieldScroll} className={styles.fieldsTable} density="compact" minWidth={800} scrollLabel={`Oracle ${action}字段与 Excel 列名`}>
      <thead><tr><th scope="col">{action}</th><th scope="col">Oracle 字段</th><th scope="col">数据类型</th><th scope="col">Excel 列名</th>{mode === 'export' && <th scope="col">导出顺序</th>}</tr></thead>
      <tbody>{visible.map((column) => <tr key={column.name}>
        <td><input type="checkbox" aria-label={`${action}字段 ${column.name}`} checked={column.selected} disabled={disabled} onChange={(event) => update(column.name, { selected: event.currentTarget.checked })} /></td>
        <td><code>{column.name}</code>{column.comment?.trim() && <small className={styles.columnComment}>{column.comment.trim()}</small>}</td><td>{column.dataType}</td>
        <td><input className={styles.titleInput} aria-label={`${column.name} 的 Excel 列名`} value={column.title} required={mode === 'import' && column.selected} placeholder={oracleExportDefaultColumnTitle(column)} maxLength={255} disabled={disabled || !column.selected} onChange={(event) => update(column.name, { title: event.currentTarget.value })} /></td>
        {mode === 'export' && <td><select aria-label={`${column.name} 的导出顺序`} value={positions.get(column.name) ?? ''} disabled={disabled || !column.selected} onChange={(event) => { const position = Number(event.currentTarget.value); onChange((current) => moveOracleExportColumn(current, column.name, position)) }}>{column.selected ? selected.map((_, index) => <option value={index + 1} key={index + 1}>第 {index + 1} 列</option>) : <option value="">不导出</option>}</select></td>}
      </tr>)}{!visible.length && <tr><td colSpan={mode === 'export' ? 5 : 4}>没有匹配的字段，请调整搜索词。已选字段和配置保持不变。</td></tr>}</tbody>
    </DataTable>
  </div>
}
