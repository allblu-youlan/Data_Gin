import { useState, type Dispatch, type SetStateAction } from 'react'
import { DataTable } from '../ui'
import { filterOracleExportColumns, moveOracleExportColumn, oracleExportDefaultColumnTitle, selectOracleExportColumns, type OracleExportColumnDraft } from './oracleExportConfig'
import styles from './OracleExportPage.module.css'

export function OracleExportFields({ columns, disabled, onChange }: { columns: OracleExportColumnDraft[]; disabled: boolean; onChange: Dispatch<SetStateAction<OracleExportColumnDraft[]>> }) {
  const [search, setSearch] = useState('')
  const selected = columns.filter((column) => column.selected)
  const selectedCount = selected.length
  const visible = filterOracleExportColumns(columns, search)
  const visibleSelectedCount = visible.filter((column) => column.selected).length
  const positions = new Map(selected.map((column, index) => [column.name, index + 1]))
  function update(name: string, patch: Partial<Pick<OracleExportColumnDraft, 'selected' | 'title'>>) {
    onChange((current) => current.map((column) => column.name === name ? { ...column, ...patch } : column))
  }
  return <div className={styles.stack}>
    <label>搜索导出字段<input type="search" aria-label="搜索导出字段" value={search} placeholder="输入字段名、字段注释或 Excel 列名" onChange={(event) => setSearch(event.currentTarget.value)} /></label>
    <div className={styles.toolbar}><p>已选择 {selectedCount} / {columns.length} 个字段，当前显示 {visible.length} 个。搜索仅筛选显示；“导出顺序”始终是全部已选字段的顺序，Excel 和已保存方案均使用此顺序。</p><div className={styles.actions}><button type="button" disabled={disabled || !visible.length || visibleSelectedCount === visible.length} onClick={() => onChange((current) => selectOracleExportColumns(current, search, true))}>{search.trim() ? '全选搜索结果' : '全选字段'}</button><button type="button" disabled={disabled || visibleSelectedCount === 0} onClick={() => onChange((current) => selectOracleExportColumns(current, search, false))}>{search.trim() ? '取消选择搜索结果' : '取消全部选择'}</button></div></div>
    <DataTable className={styles.fieldsTable} density="compact" minWidth={800} scrollLabel="Oracle 导出字段、列名与顺序">
      <thead><tr><th scope="col">导出</th><th scope="col">Oracle 字段</th><th scope="col">数据类型</th><th scope="col">Excel 列名</th><th scope="col">导出顺序</th></tr></thead>
      <tbody>{visible.map((column) => <tr key={column.name}>
        <td><input type="checkbox" aria-label={`导出字段 ${column.name}`} checked={column.selected} disabled={disabled} onChange={(event) => update(column.name, { selected: event.currentTarget.checked })} /></td>
        <td><code>{column.name}</code>{column.comment?.trim() && <small className={styles.columnComment}>{column.comment.trim()}</small>}</td><td>{column.dataType}</td>
        <td><input className={styles.titleInput} aria-label={`${column.name} 的 Excel 列名`} value={column.title} placeholder={oracleExportDefaultColumnTitle(column)} maxLength={255} disabled={disabled || !column.selected} onChange={(event) => update(column.name, { title: event.currentTarget.value })} /></td>
        <td><select aria-label={`${column.name} 的导出顺序`} value={positions.get(column.name) ?? ''} disabled={disabled || !column.selected} onChange={(event) => { const position = Number(event.currentTarget.value); onChange((current) => moveOracleExportColumn(current, column.name, position)) }}>{column.selected ? selected.map((_, index) => <option value={index + 1} key={index + 1}>第 {index + 1} 列</option>) : <option value="">不导出</option>}</select></td>
      </tr>)}{!visible.length && <tr><td colSpan={5}>没有匹配的字段，请调整搜索词。已选字段及导出顺序保持不变。</td></tr>}</tbody>
    </DataTable>
  </div>
}

export { OracleExportFilters } from './OracleExportFilters'
