import type { BoardFilter, BoardLayout, BoardParameter, Mapping, Metric } from './types'

export const filterOperators = { EQ: '等于', NE: '不等于', LT: '小于', LTE: '小于等于', GT: '大于', GTE: '大于等于', IS_NULL: '为空', IS_NOT_NULL: '非空' }
export const parameterIdPattern = /^[A-Za-z0-9][A-Za-z0-9_-]{0,79}$/
const tokens = /\{\{([A-Za-z0-9][A-Za-z0-9_-]{0,79})\}\}/g

export function withoutFilterValue(op: BoardFilter['op']) {
  return op === 'IS_NULL' || op === 'IS_NOT_NULL'
}

export const maxParameterOffset = 10000

export function resolvedFilterValue(filter: BoardFilter, parameter?: BoardParameter): { value?: string; error?: string } {
  const offset = filter.parameterOffset
  if (offset === undefined || offset === 0) return { value: parameter?.value ?? filter.value }
  if (!Number.isInteger(offset) || Math.abs(offset) > maxParameterOffset) return { error: '参数偏移须为 −10000 至 10000 之间的整数。' }
  if (!filter.parameterId || withoutFilterValue(filter.op)) return { error: '只有绑定参数的取值条件可设置偏移。' }
  if (!parameter || !/^[+-]?\d+$/.test(parameter.value)) return { error: '偏移需要整数参数值。' }
  const value = BigInt(parameter.value)
  const result = value + BigInt(offset)
  if (BigInt.asIntN(64, value) !== value || BigInt.asIntN(64, result) !== result) return { error: '参数值或偏移结果超出 64 位整数范围。' }
  return { value: String(result) }
}

export function filterOperand(filter: BoardFilter) {
  if (!filter.parameterId) return filter.value
  const token = '{{' + filter.parameterId + '}}'
  const offset = filter.parameterOffset
  return offset ? token + (offset > 0 ? ' + ' : ' − ') + Math.abs(offset) : token
}

export function renderParameterText(text: string, parameters: BoardParameter[] = []) {
  return text.replace(tokens, (token, id: string) => parameters.find(p => p.id === id)?.value ?? token)
}

export function candidateMetric(metric: Metric, field: string): Metric {
  return { ...metric, dimensions: [field], filters: metric.filters?.filter(f => !f.parameterId && f.field !== field) }
}

function sameTable(a: Mapping, b: Mapping) {
  return a.datasourceId === b.datasourceId && a.owner === b.owner && a.tableName === b.tableName &&
    (a.bojunTableId ?? 0) === (b.bojunTableId ?? 0)
}

export function availableParameters(parameters: BoardParameter[], metrics: Metric[], target: Mapping, field: string) {
  return parameters.filter(p => {
    const source = metrics.find(m => m.id === p.metricId)
    return p.field === field && source && sameTable(source, target)
  })
}

export function validateBoardParameters(layout: BoardLayout) {
  if (layout.parameters !== undefined && !Array.isArray(layout.parameters)) throw new Error('看板参数应为数组。')
  const parameters = layout.parameters ?? []
  const metrics = layout.metrics ?? []
  if (parameters.length > 128) throw new Error('看板最多可设置 128 项参数。')
  const ids = new Set<string>()
  for (const p of parameters) {
    if (!p || typeof p.id !== 'string' || !parameterIdPattern.test(p.id) || ids.has(p.id)) throw new Error('参数标识无效或重复。')
    if (typeof p.label !== 'string' || !p.label.trim() || [...p.label].length > 100) throw new Error('请输入最多 100 字的参数名称。')
    if (!metrics.some(m => m.id === p.metricId) || typeof p.field !== 'string' || !p.field.trim()) throw new Error('参数需要有效的来源指标和字段。')
    if (typeof p.value !== 'string' || !p.value || new TextEncoder().encode(p.value).length > 1024) throw new Error('参数需要有效的候选值。')
    ids.add(p.id)
  }
  const byId = new Map(metrics.map(m => [m.id, m]))
  const byParameter = new Map(parameters.map(p => [p.id, p]))
  function validateFilters(filters: BoardFilter[] | undefined, mapping: Mapping) {
    for (const f of filters ?? []) {
      if (withoutFilterValue(f.op) && (f.value || f.parameterId)) throw new Error('空值条件不能设置固定值或绑定参数。')
      const parameter = f.parameterId ? byParameter.get(f.parameterId) : undefined
      const offsetError = resolvedFilterValue(f, parameter).error
      if (offsetError) throw new Error(offsetError)
      if (!f.parameterId) continue
      const source = parameter && byId.get(parameter.metricId)
      if (f.value || !parameter || parameter.field !== f.field || !source || !sameTable(source, mapping)) {
        throw new Error('参数过滤条件必须引用同表同字段的参数，且不能同时设置固定值。')
      }
    }
  }
  for (const metric of metrics) validateFilters(metric.filters, metric)
  for (const section of layout.sections) for (const row of section.cells) for (const cell of row) {
    if (cell.kind === 'text') {
      for (const match of cell.text.matchAll(tokens)) if (!ids.has(match[1])) throw new Error('文字格引用了未定义参数 ' + match[1] + '。')
    } else if (cell.kind === 'formula') {
      const base = byId.get(cell.metricId)
      if (!base) continue
      const effective = { ...base, ...cell.overrides }
      validateFilters(effective.filters, effective)
      validateFilters(cell.filters, effective)
      if (cell.filters?.some(f => f.parameterId && !effective.dimensions?.includes(f.field))) throw new Error('单格参数过滤字段必须属于指标维度。')
    }
  }
}
