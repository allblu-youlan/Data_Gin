import { renderParameterText, resolvedFilterValue, withoutFilterValue } from './parameters.js'
import { columnName } from './clipboard.js'
import { checkGridSize, gridWidth } from './grid.js'
import type { BoardCell, BoardLayout, BoardFilter, BoardParameter, BoardSection, DisplayCell, Snapshot, Formula, Mapping, Metric, Period } from './types'

export const periods: Record<Period, string> = { TODAY: '今日累计', MONTH_TO_DATE: '本月累计', YEAR_TO_DATE: '今年累计', LAST_MONTH: '上月全月', WEEK_TO_DATE: '本周累计', QUARTER_TO_DATE: '本季累计', YEAR_TO_WEEK: '年度截至报告周', REPORT_WEEK: '报告周', FILTER_ONLY: '按业务过滤条件' }
export function withPeriod(cell: Formula, period: Period): Formula {
  const next = { ...cell, period }
  if (period === 'FILTER_ONLY') delete next.yearOffset
  return next
}
export const aggregates = { SUM: '金额求和', AVG: '平均值', COUNT: '记录计数', COUNT_DISTINCT: '订单号去重计数' }
export const formats: Record<string,string> = { money_2: '金额 · 两位小数', integer: '整数', number: '原始数值', percent_2: '百分比 · 两位小数' }
export function metricFormat(metric: Metric) {
  if (metric.format) return metric.format
  return metric.aggregate === 'COUNT' || metric.aggregate === 'COUNT_DISTINCT' ? 'integer' : 'money_2'
}
export const addressOf = (r: number, c: number) => columnName(c) + (r + 1)
export function newMetric(): Metric {
  return { id: 'metric-' + (globalThis.crypto?.randomUUID?.() ?? Date.now()), name: 'GMV', aggregate: 'SUM', datasourceId: 0, owner: '', tableName: '', valueField: '', timeField: '', timezone: 'Asia/Shanghai' }
}
const mappingDefaults: Mapping = { datasourceId: 0, owner: '', tableName: '', aggregate: 'SUM', valueField: '', timeField: '', timeFormat: '', timezone: 'Asia/Shanghai', filters: [], dimensions: [], bojunTableId: 0, columnIds: {} }
export function differences(base: Metric, current: Mapping): Partial<Mapping> | undefined {
  const diff = Object.fromEntries((Object.keys(mappingDefaults) as (keyof Mapping)[]).flatMap(key => {
    const original = base[key] ?? mappingDefaults[key]
    const updated = current[key] ?? mappingDefaults[key]
    return JSON.stringify(original) === JSON.stringify(updated) ? [] : [[key, updated]]
  }))
  return Object.keys(diff).length ? diff : undefined
}
export function connectedMapping(metric: Metric, patch: Pick<Mapping, 'owner' | 'tableName' | 'datasourceId' | 'bojunTableId'>): Metric {
  return { ...metric, ...patch, valueField: '', timeField: '', timeFormat: '', filters: [], dimensions: [], columnIds: {} }
}
export function metricReferences(layout: BoardLayout, id: string) {
  return layout.sections.flatMap(section => section.cells.flatMap((line, r) => line.flatMap((cell, c) =>
    cell.kind === 'formula' && cell.metricId === id ? [section.title + ' / ' + addressOf(r, c) + (cell.overrides ? '（部分覆盖）' : '（继承）')] : [])))
}
export function matrix(layout: BoardLayout, section: BoardSection, row: number, col: number, metric: Metric, dimension: string, stores: string[], ranges: Period[], replace: boolean, headers: boolean) {
  if (!stores.length || !ranges.length || !dimension) throw new Error('请选择门店和期间。')
  if (headers && (!row || !col)) throw new Error('写入标题需要在起始格的上方和左侧各留一格。')
  checkGridSize(layout, section.id, Math.max(section.cells.length, row + stores.length), Math.max(gridWidth(section), col + ranges.length))
  const changes: { r: number; c: number; cell: BoardCell; previous?: BoardCell; occupied: boolean; apply: boolean }[] = []
  function add(r: number, c: number, cell: BoardCell) {
    const previous = section.cells[r]?.[c]
    const occupied = !!previous && (previous.kind !== 'text' || !!previous.text)
    changes.push({ r, c, cell:previous?.style ? {...cell,style:previous.style} : cell, previous, occupied, apply: !occupied || replace })
  }
  if (headers) ranges.forEach((range, c) => add(row - 1, col + c, { kind: 'text', text: periods[range] }))
  stores.forEach((store, r) => {
    if (headers) add(row + r, col - 1, { kind: 'text', text: store })
    ranges.forEach((period, c) => {
      const cell: Formula = { kind: 'formula', metricId: metric.id, period, filters: [{ field: dimension, op: 'EQ', value: store }] }
      add(row + r, col + c, cell)
    })
  })
  return changes
}


// Layouts returned from save are new JSON objects, including unchanged query mappings.
function sameConfig(a: unknown, b: unknown): boolean {
  if (a === b) return true
  if (!a || !b || typeof a !== 'object' || typeof b !== 'object' || Array.isArray(a) !== Array.isArray(b)) return false
  const keys = Object.keys(a)
  return keys.length === Object.keys(b).length && keys.every(k => Object.prototype.hasOwnProperty.call(b, k) && sameConfig(Reflect.get(a,k), Reflect.get(b,k)))
}

function sameCellContent(current: BoardCell, previous?: BoardCell) {
  if (current === previous) return true
  if (!previous || current.kind !== previous.kind) return false
  const keys = new Set([...Object.keys(current), ...Object.keys(previous)])
  return [...keys].every(key => key === 'style' || sameConfig(Reflect.get(current, key), Reflect.get(previous, key)))
}

export function snapshotValues(saved: BoardLayout | undefined, draft: BoardLayout, snapshot: Snapshot | null) {
  const values = new Map<string, DisplayCell>()
  if (!snapshot || !saved || draft.reportDate !== saved.reportDate) return values
  for (const cell of snapshot.cells) values.set(cell.sectionId + '/' + cell.address, cell)
  if (saved === draft) return values
  const savedSections = new Map(saved.sections.map(s => [s.id, s]))
  const changedMetrics = new Set((draft.metrics ?? []).filter(m => !sameConfig((saved.metrics ?? []).find(old => old.id === m.id), m)).map(m => m.id))
  const changedSources = new Set(draft.sources.filter(s => !sameConfig(saved.sources.find(old => old.id === s.id), s)).map(s => s.id))
  const oldValues = new Map((saved.parameters ?? []).map(p => [p.id,p.value]))
  const newValues = new Map((draft.parameters ?? []).map(p => [p.id,p.value]))
  const changedParameters = new Set([...oldValues.keys(), ...newValues.keys()].filter(id => oldValues.get(id) !== newValues.get(id)))
  const metrics = new Map((draft.metrics ?? []).map(m => [m.id,m]))
  for (const section of draft.sections) {
    const original = savedSections.get(section.id)
    let dependenciesChanged = !original || section.cells.length !== original.cells.length
    const expressions: string[] = []
    section.cells.forEach((line, row) => {
      if (line.length !== original?.cells[row]?.length) dependenciesChanged = true
      line.forEach((cell, column) => {
        const boundFilters = cell.kind === 'formula' && changedParameters.size
          ? [...(cell.overrides?.filters ?? metrics.get(cell.metricId)?.filters ?? []), ...(cell.filters ?? [])] : []
        const changedText = cell.kind === 'text' && changedParameters.size &&
          renderParameterText(cell.text, saved.parameters) !== renderParameterText(cell.text, draft.parameters)
        const changed = changedText || boundFilters.some(f => f.parameterId && changedParameters.has(f.parameterId)) || !sameCellContent(cell, original?.cells[row]?.[column]) ||
          (cell.kind === 'formula' && changedMetrics.has(cell.metricId)) ||
          (cell.kind === 'field' && changedSources.has(cell.sourceId))
        const key = section.id + '/' + addressOf(row, column)
        if (cell.kind === 'expression') expressions.push(key)
        if (changed) {
          values.delete(key)
          dependenciesChanged = true
        }
      })
    })
    if (dependenciesChanged) expressions.forEach(key => values.delete(key))
  }
  return values
}

export function validFilters(filters: BoardFilter[] = [], parameters: BoardParameter[] = []) {
  return filters.every(f => f.field && !resolvedFilterValue(f, parameters.find(p => p.id === f.parameterId)).error &&
    (withoutFilterValue(f.op) ? !f.value && !f.parameterId : f.parameterId ? !f.value : f.value))
}

export function validMapping(metric: Metric, parameters?: BoardParameter[]) {
  return !!(metric.name.trim() && metric.datasourceId && metric.owner && metric.tableName && metric.timeField &&
    (metric.aggregate === 'COUNT' || metric.valueField) && validFilters(metric.filters, parameters))
}
