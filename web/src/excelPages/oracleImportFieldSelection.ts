import type { OracleImportConfig } from './excelOperations'
import { oracleExportDefaultColumnTitle, type OracleExportColumn, type OracleExportColumnDraft } from './oracleExportConfig.js'

type Mapping = OracleImportConfig['mappings'][number]
const fieldKey = (field: string) => field.trim().toUpperCase()

export function buildOracleImportFieldDrafts(columns: OracleExportColumn[], mappings: Mapping[]): OracleExportColumnDraft[] {
  return columns.map(column => {
    const mapping = mappings.find(item => fieldKey(item.field) === column.name)
    return { ...column, selected: Boolean(mapping), title: mapping?.excelColumn ?? oracleExportDefaultColumnTitle(column) }
  })
}

export function unresolvedOracleImportMappings(columns: OracleExportColumn[], mappings: Mapping[]) {
  const fields = new Set(columns.map(column => column.name))
  return mappings.map((mapping, index) => ({ ...mapping, index }))
    .filter(item => (item.field.trim() || item.excelColumn.trim()) && !fields.has(fieldKey(item.field)))
}

export function applyOracleImportFieldDrafts(mappings: Mapping[], columns: OracleExportColumnDraft[]): Mapping[] {
  const fields = new Map(columns.map(column => [column.name, column]))
  const included = new Set<string>()
  // Preserve saved mapping order and unresolved entries. Only an explicit
  // checkbox change removes a known field; metadata refresh never writes config.
  const result = mappings.flatMap(mapping => {
    if (!mapping.field.trim() && !mapping.excelColumn.trim()) return []
    const key = fieldKey(mapping.field)
    const column = fields.get(key)
    if (!column) return [mapping]
    if (!column.selected) return []
    included.add(key)
    return [{ ...mapping, excelColumn: column.title }]
  })
  for (const column of columns) {
    if (column.selected && !included.has(column.name)) result.push({ field: column.name, excelColumn: column.title })
  }
  return result
}
