import { useState, type SetStateAction } from 'react'
import { Button } from '@/components/ui/button'
import { OracleFieldSelection } from './OracleFieldSelection'
import { applyOracleImportFieldDrafts, buildOracleImportFieldDrafts, unresolvedOracleImportMappings } from './oracleImportFieldSelection'
import type { OracleImportConfig } from './excelOperations'
import type { OracleExportColumn, OracleExportColumnDraft } from './oracleExportConfig'
import styles from './ExcelOperations.module.css'

type Mappings = OracleImportConfig['mappings']

export function OracleImportFields({ columns, mappings, disabled, onChange }: { columns: OracleExportColumn[]; mappings: Mappings; disabled: boolean; onChange: (mappings: Mappings) => void }) {
  const [titles, setTitles] = useState<Record<string, string>>({})
  const drafts = buildOracleImportFieldDrafts(columns, mappings).map(column => ({ ...column, title: titles[column.name] ?? column.title }))
  const unresolved = unresolvedOracleImportMappings(columns, mappings)
  function update(action: SetStateAction<OracleExportColumnDraft[]>) {
    const next = typeof action === 'function' ? action(drafts) : action
    setTitles(Object.fromEntries(next.map(column => [column.name, column.title])))
    onChange(applyOracleImportFieldDrafts(mappings, next))
  }
  return <div className={styles.stack}>
    <OracleFieldSelection columns={drafts} disabled={disabled} onChange={update} mode="import" />
    {unresolved.length > 0 && <div className={styles.sourceError} role="alert">
      <p>以下已配置映射未匹配当前字段目录，仍保留在方案中。请切换手动填写修正，或明确删除后再保存。</p>
      {unresolved.map(item => <div key={item.index} className={styles.toolbar}>
        <span>{item.field || '未指定 Oracle 字段'} ← {item.excelColumn || '未指定 Excel 表头'}</span>
        <Button type="button" variant="outline" size="sm" disabled={disabled} onClick={() => onChange(mappings.filter((_, index) => index !== item.index))}>删除未匹配映射 {item.field || item.index + 1}</Button>
      </div>)}
    </div>}
  </div>
}
