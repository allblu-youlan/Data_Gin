import { useEffect, useId, useMemo, useState } from 'react'
import { Select } from 'antd'
import { RefreshCw } from 'lucide-react'
import { FeedbackState } from '../ui'
import { ExcelEditorSection } from './ExcelWorkspace'
import { OracleExportFields, OracleExportFilters } from './OracleExportFields'
import { buildOracleExportRequest, parseOracleExportTables, type OracleExportSheetConfig } from './oracleExportConfig'
import { useOracleExportSelection } from './useOracleExportSelection'
import { useOracleImportCatalog } from './useOracleImportCatalog'
import type { ExcelPageClient } from './useExcelUploads'
import styles from './OracleExportPage.module.css'

export type OracleExportSheetSnapshot = { config: OracleExportSheetConfig | null; loading: boolean; issue: string }

export function OracleExportSheetEditor({ id, active, client, initial, sheetName, disabled, refreshVersion, onNameChange, onTableSelected, onSnapshot }: {
  id: number
  active: boolean
  client: ExcelPageClient
  initial?: OracleExportSheetConfig
  sheetName: string
  disabled: boolean
  refreshVersion: number
  onNameChange: (id: number, name: string) => void
  onTableSelected: (id: number, tableName: string) => void
  onSnapshot: (id: number, snapshot: OracleExportSheetSnapshot) => void
}) {
  const [owner, setOwner] = useState(initial?.owner ?? '')
  const [search, setSearch] = useState('')
  const [tableOpen, setTableOpen] = useState(false)
  const tableInputID = useId()
  const params = new URLSearchParams({ owner: owner.trim(), search: search.trim(), limit: '100' })
  const catalog = useOracleImportCatalog(client, active ? `/v1/excel-match-jobs/oracle-tables?${params}` : null, parseOracleExportTables, 'Oracle 表目录加载失败，请重试。', refreshVersion, owner.trim().toUpperCase())
  const { items: tables, loading: tablesLoading, error: tablesError } = catalog
  const selection = useOracleExportSelection(client)
  const { table, columns, filters, loading, error, issues, load } = selection

  useEffect(() => {
    if (initial) void load({ owner: initial.owner, name: initial.tableName }, initial)
  }, [initial, load])

  const snapshot = useMemo<OracleExportSheetSnapshot>(() => {
    if (loading) return { config: null, loading: true, issue: '正在读取字段…' }
    if (!table || error || issues.length) return { config: null, loading: false, issue: error || issues.join('；') || '请选择数据表' }
    try { return { config: { sheetName, ...buildOracleExportRequest(table, columns, filters) }, loading: false, issue: '' } }
    catch (cause) { return { config: null, loading: false, issue: cause instanceof Error ? cause.message : '请完成 Sheet 配置' } }
  }, [columns, error, filters, issues, loading, sheetName, table])

  useEffect(() => { onSnapshot(id, snapshot) }, [id, onSnapshot, snapshot])

  const tableOptions = table && !tables.some((item) => item.owner === table.owner && item.name === table.name) ? [table, ...tables] : tables
  function selectTable(value: string) {
    const next = tableOptions.find((item) => `${item.owner}.${item.name}` === value) ?? null
    void load(next)
    setSearch('')
    if (next) onTableSelected(id, next.name)
  }

  return <div className={styles.sheetEditor} hidden={!active} aria-label={`编辑 Sheet ${sheetName || id}`}>
    <ExcelEditorSection title="选择数据表" description="每个 Sheet 对应一张表。Owner 留空时查询全部可访问 Owner，最多显示 100 张表。">
      <div className={styles.stack}>
        <label>Sheet 名称<input aria-label="Sheet 名称" value={sheetName} placeholder="选择数据表后默认使用表名" maxLength={31} disabled={disabled} onChange={(event) => onNameChange(id, event.currentTarget.value)} /><small className={styles.hint}>最多 31 个字符，名称不能重复，不能包含 []:*?/\ 或控制字符，首尾不能是单引号。</small></label>
        <div className={styles.catalog}>
          <label>Owner（可选）<input name="oracle_owner" value={owner} placeholder="全部可访问 Owner" disabled={disabled} onChange={(event) => setOwner(event.currentTarget.value)} /></label>
          <div className={styles.tablePicker}><label htmlFor={tableInputID}>Oracle 数据表</label><Select id={tableInputID} className={styles.tableSelect} aria-label="Oracle 数据表" showSearch filterOption={false} searchValue={search} open={tableOpen} onOpenChange={setTableOpen} onSearch={next => { if (next || tableOpen) setSearch(next) }} onSelect={() => { setSearch(''); setTableOpen(false) }} loading={tablesLoading} disabled={disabled} value={table ? `${table.owner}.${table.name}` : undefined} placeholder="输入部分表名搜索，再选择数据表" options={tableOptions.map((item) => ({ value: `${item.owner}.${item.name}`, label: `${item.owner}.${item.name}${item.columnCount === undefined ? '' : ` · ${item.columnCount} 个字段`}`, disabled: catalog.stale && !(item.owner === table?.owner && item.name === table?.name) }))} onChange={selectTable} getPopupContainer={(trigger) => trigger.parentElement ?? trigger} notFoundContent={tablesLoading ? '正在读取表目录…' : tablesError || '没有匹配的表，请调整搜索词或 Owner。'} /></div>
          <button type="button" disabled={tablesLoading || disabled} onClick={catalog.retry}><RefreshCw aria-hidden="true" />刷新表目录</button>
        </div>
        {tablesLoading && <p role="status" className={styles.hint}>正在读取表目录，已选表保持不变。{catalog.stale ? '当前显示上次结果，待查询完成后再选择。' : ''}</p>}
        {tablesError && <FeedbackState kind="error" title="表目录加载失败" description={tablesError} action={<button type="button" onClick={catalog.retry} disabled={tablesLoading}>重试</button>} />}
        {!tablesLoading && !tablesError && tables.length === 0 && <FeedbackState kind="empty" title="没有找到数据表" description="请调整 Owner 或表名关键字后重新查询。" />}
      </div>
    </ExcelEditorSection>
    <ExcelEditorSection title="导出字段与列名" description={table ? `${table.owner}.${table.name} · 此 Sheet 的字段、列名和筛选独立保存。` : '先选择数据表，再选择导出字段。'}>
      {loading ? <FeedbackState kind="loading" title="正在读取 Oracle 字段…" /> : error ? <FeedbackState kind="error" title="字段加载失败" description={error} action={<button type="button" onClick={() => void selection.retry()}>重试</button>} /> : columns.length ? <OracleExportFields columns={columns} disabled={disabled} onChange={selection.setColumns} /> : <FeedbackState kind="empty" title={table ? '该表没有可导出的字段' : '尚未选择数据表'} />}
      {issues.length > 0 && <FeedbackState kind="error" title="已保存配置包含失效字段" description={`${issues.join('；')}。当前已暂停保存和导出，请核对字段后明确移除失效引用。`} action={<button type="button" disabled={disabled} onClick={selection.removeInvalidReferences}>移除失效引用并继续配置</button>} />}
    </ExcelEditorSection>
    <ExcelEditorSection title="数据筛选（可选）"><OracleExportFilters columns={columns} filters={filters} disabled={disabled || loading || Boolean(error)} onChange={selection.setFilters} onAdd={selection.addFilter} /></ExcelEditorSection>
  </div>
}
