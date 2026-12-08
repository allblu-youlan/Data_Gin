import { columnName } from './clipboard.js'
import type { BoardCell, BoardLayout, BoardSection, RowGroup } from './types'

export const maxSections = 20
export const maxRows = 100
export const maxColumns = 32
export const maxCells = 10000
export const maxTextLength = 2000
export const blankCell = (): BoardCell => ({ kind: 'text', text: '' })

export function gridWidth(section: BoardSection) {
  return section.cells.reduce((max, row) => Math.max(max, row.length), 0)
}

export function resizedCells(section: BoardSection, rows: number, columns: number): BoardCell[][] {
  return Array.from({ length: rows }, (_, r) =>
    Array.from({ length: columns }, (_, c) => section.cells[r]?.[c] ?? blankCell()),
  )
}

export function resizedSection(section: BoardSection, rows: number, columns: number): BoardSection {
  const hiddenRows = section.hiddenRows?.filter(number => number <= rows)
  const rowGroups = section.rowGroups?.filter(group => group.first <= rows)
    .map(group => makeRowGroup(groupMembers(group).filter(n => n <= rows), group.name))
  return { ...section, cells: resizedCells(section, rows, columns),
    hiddenRows: hiddenRows?.length ? hiddenRows : undefined, rowGroups: rowGroups?.length ? rowGroups : undefined }
}

export function rowRanges(numbers: Iterable<number>): RowGroup[] {
  const ranges: RowGroup[] = []
  for (const number of [...new Set(numbers)].sort((a, b) => a - b)) {
    const previous = ranges[ranges.length - 1]
    if (previous && previous.last + 1 === number) previous.last = number
    else ranges.push({ first: number, last: number })
  }
  return ranges
}


export function groupMembers(group: RowGroup): number[] {
  return group.rows ? [...group.rows].sort((a, b) => a - b)
    : Array.from({ length: group.last - group.first + 1 }, (_, i) => group.first + i)
}

export function describeRows(numbers: number[]) {
  return rowRanges(numbers).map(({ first, last }) => first === last ? String(first) : first + '–' + last).join(', ')
}

export function parseRowNumbers(input: string, height: number): number[] {
  const rows = new Set<number>()
  for (const part of input.split(/[,，、]/)) {
    const match = /^(\d+)\s*([-–—]\s*(\d+))?$/.exec(part.trim())
    if (!match) throw new Error('请输入行号或区间，例如 2-5, 8, 10-12。')
    const first = Number(match[1]), last = Number(match[3] ?? match[1])
    if (first < 1 || last < first || last > height) throw new Error(`行号须在 1 至 ${height} 之间，区间从小到大填写。`)
    for (let n = first; n <= last; n++) {
      if (rows.has(n)) throw new Error('重复选择了第 ' + n + ' 行。')
      rows.add(n)
    }
  }
  return [...rows].sort((a, b) => a - b)
}

function makeRowGroup(rows: number[], name?: string): RowGroup {
  const first = rows[0], last = rows[rows.length - 1]
  const label = name?.trim()
  if (label && [...label].length > 100) throw new Error('行分组名称最多 100 个字符。')
  return { first, last, ...(rows.length === last - first + 1 ? {} : { rows }), ...(label ? { name: label } : {}) }
}

export function hideRowGroup(section: BoardSection, members: number[], name?: string): BoardSection {
  const rows = [...new Set(members)].sort((a, b) => a - b)
  if (!rows.length || rows.some(n => !Number.isInteger(n) || n < 1 || n > section.cells.length)) throw new Error('请选择区块范围内的行号。')
  const groups = sectionRowGroups(section)
  const selected = new Set(rows)
  const conflict = groups.find(group => groupMembers(group).some(row => selected.has(row)))
  if (conflict) throw new Error('所选行已属于「' + (conflict.name || '第' + describeRows(groupMembers(conflict)) + '行') + '」。请先点击该组的“取消隐藏”，再重新选择。')
  const group = makeRowGroup(rows, name)
  return toggleRowGroup({ ...section, rowGroups: [...groups, group] }, group, true)
}

export function toggleRowGroup(section: BoardSection, group: RowGroup, hide: boolean): BoardSection {
  const hidden = new Set(section.hiddenRows)
  for (const row of groupMembers(group)) {
    if (hide) hidden.add(row)
    else hidden.delete(row)
  }
  return { ...section, hiddenRows: hidden.size ? [...hidden].sort((a, b) => a - b) : undefined,
    rowGroups: sectionRowGroups(section) }
}

export function removeRowGroup(section: BoardSection, group: RowGroup): BoardSection {
  const shown = toggleRowGroup(section, group, false)
  const remaining = shown.rowGroups?.filter(item => item.first !== group.first)
  return { ...shown, rowGroups: remaining?.length ? remaining : undefined }
}

export function clearRowGroups(section: BoardSection): BoardSection {
  return { ...section, hiddenRows: undefined, rowGroups: undefined }
}

export function renameRowGroup(section: BoardSection, group: RowGroup, name: string): BoardSection {
  const groups = sectionRowGroups(section).map(item => item.first === group.first ? makeRowGroup(groupMembers(item), name) : item)
  return { ...section, rowGroups: groups }
}

// Older layouts only have hiddenRows. Keep adjacent explicit groups independent.
export function sectionRowGroups(section: BoardSection): RowGroup[] {
  const saved = section.rowGroups ?? []
  const members = new Set(saved.flatMap(groupMembers))
  const ungrouped = (section.hiddenRows ?? []).filter(number => !members.has(number))
  return [...saved, ...rowRanges(ungrouped)].sort((a, b) => a.first - b.first)
}

// Row numbers in saved layouts and in visibility controls are one-based.
export function setRowsHidden(section: BoardSection, first: number, last: number, hide: boolean): BoardSection {
  const hidden = new Set(section.hiddenRows)
  for (let number = first; number <= last; number++) {
    if (hide) hidden.add(number)
    else hidden.delete(number)
  }
  let groups = sectionRowGroups(section)
  if (hide) {
    const overlap = groups.filter(group => groupMembers(group).some(row => first <= row && row <= last))
    if (overlap.some(group => group.name || group.rows)) throw new Error('请通过已有行分组收起这些行。')
    const merged = { first: Math.min(first, ...overlap.map(g => g.first)), last: Math.max(last, ...overlap.map(g => g.last)) }
    groups = [...groups.filter(group => !overlap.includes(group)), merged].sort((a, b) => a.first - b.first)
  }
  return { ...section, hiddenRows: hidden.size ? [...hidden].sort((a, b) => a - b) : undefined,
    rowGroups: groups.length ? groups : undefined }
}

export function gridRows(section: BoardSection, includeExpandedGroups = false): (number | RowGroup)[] {
  const hidden = new Set(section.hiddenRows)
  const groups = sectionRowGroups(section)
  const markers = includeExpandedGroups ? groups : groups.flatMap(group => rowRanges(groupMembers(group).filter(n => hidden.has(n))))
  const starts = new Map(markers.map(group => [group.first, group]))
  const rows: (number | RowGroup)[] = []
  for (let number = 1; number <= section.cells.length; number++) {
    const marker = starts.get(number)
    if (marker) rows.push(marker)
    if (!hidden.has(number)) rows.push(number)
  }
  return rows
}

export function checkGridSize(layout: BoardLayout, sectionId: string, rows: number, columns: number) {
  if (!Number.isInteger(rows) || rows < 1 || rows > maxRows || !Number.isInteger(columns) || columns < 1 || columns > maxColumns) {
    throw new Error(`单个区块最多容纳 ${maxRows} 行、${maxColumns} 列。`)
  }
  const otherCells = layout.sections.filter(section => section.id !== sectionId)
    .reduce((sum, section) => sum + section.cells.reduce((size, row) => size + row.length, 0), 0)
  if (otherCells + rows * columns > maxCells) throw new Error(`单个看板最多容纳 ${maxCells} 个单元格。`)
}

// Growing the block preserves all surrounding cells. Validation precedes mutation.
export function writeBlock(layout: BoardLayout, section: BoardSection, row: number, column: number, block: BoardCell[][], copyStyle = false): BoardSection {
  if (!block.length || !block.some(line => line.length)) throw new Error('请先输入单元格内容。')
  const rows = Math.max(section.cells.length, row + block.length)
  const columns = block.reduce((max, line) => Math.max(max, column + line.length), gridWidth(section))
  checkGridSize(layout, section.id, rows, columns)
  if (block.some(line => line.some(cell => cell.kind === 'text' && Array.from(cell.text).length > maxTextLength))) {
    throw new Error(`每格文本最多 ${maxTextLength} 个字符。`)
  }
  const cells = resizedCells(section, rows, columns)
  block.forEach((line, r) => line.forEach((cell, c) => {
    const style=cells[row+r][column+c].style
    cells[row+r][column+c] = !copyStyle && style && !cell.style ? {...cell,style} : cell
  }))
  return { ...section, cells }
}

export type CopiedRange = { cells: BoardCell[][]; row: number; column: number; sourceRows?: number[] }

// Shift Excel-style relative coordinates before writing any part of the copied range.
export function pasteRange(layout: BoardLayout, section: BoardSection, row: number, column: number, source: CopiedRange) {
  const rows = Math.max(section.cells.length, row + source.cells.length)
  const columns = Math.max(gridWidth(section), ...source.cells.map(line => column + line.length))
  checkGridSize(layout, section.id, rows, columns)
  const columnDelta = column - source.column
  const block = source.cells.map((line, r) => line.map((cell, c) => {
    if (cell.kind !== 'expression') return cell
    const rowDelta = row + r - (source.sourceRows?.[r] ?? source.row + r)
    const expression = cell.expression.replace(/"[^"]*"|(?<![A-Z0-9_])(\$?)([A-Z]+)(\$?)(\d+)/gi,
      (reference: string, fixedColumn: string, letters: string, fixedRow: string, digits: string) => {
        if (reference.startsWith('"')) return reference
        let x = 0
        for (const letter of letters.toUpperCase()) x = x * 26 + letter.charCodeAt(0) - 64
        x += fixedColumn ? 0 : columnDelta
        const y = Number(digits) + (fixedRow ? 0 : rowDelta)
        if (x < 1 || x > columns || y < 1 || y > rows) {
          throw new Error('粘贴到 ' + columnName(column+c) + (row+r+1) + ' 后，引用 ' + reference + ' 超出目标区块。')
        }
        return fixedColumn + columnName(x-1) + fixedRow + y
      })
    return { ...cell, expression }
  }))
  return writeBlock(layout, section, row, column, block, true)
}
