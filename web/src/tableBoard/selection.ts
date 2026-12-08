import { gridWidth } from './grid.js'
import type { BoardSection, CellStyle } from './types'

export type Point = { row: number; column: number }
export type BoardSelection = { id: string; anchor: Point; focus: Point; rows?: number[] }
export type Bounds = { top: number; bottom: number; left: number; right: number }
export type Zoom = '100' | '85' | '70' | 'fit'

export function selectBoardRow(section: BoardSection, number: number, previous: BoardSelection | null, extend: boolean, toggle: boolean, origin = number): BoardSelection | null {
  const prior = previous?.id === section.id ? previous : null
  const anchor = extend && prior ? prior.anchor.row + 1 : origin
  const rows = new Set(toggle ? prior?.rows : [])
  const remove = toggle && !extend && rows.has(origin)
  for (let n = Math.min(number, anchor); n <= Math.max(number, anchor); n++) {
    if (section.hiddenRows?.includes(n)) continue
    if (remove) rows.delete(n)
    else rows.add(n)
  }
  if (!rows.size) return null
  const selected = [...rows].sort((a,b) => a-b)
  const focus = rows.has(number) ? number : selected[selected.length - 1]
  return { id: section.id, rows: selected,
    anchor: { row: anchor - 1, column: 0 }, focus: { row: focus - 1, column: gridWidth(section) - 1 } }
}

export function selectionBounds({ anchor, focus, rows }: BoardSelection): Bounds {
  if (rows?.length) return { top: rows[0] - 1, bottom: rows[rows.length - 1] - 1, left: 0, right: focus.column }
  return {
    top: Math.min(anchor.row, focus.row), bottom: Math.max(anchor.row, focus.row),
    left: Math.min(anchor.column, focus.column), right: Math.max(anchor.column, focus.column),
  }
}

export function paintSelection(section: BoardSection, range: Bounds, patch?: CellStyle, selectedRows?: number[]): BoardSection {
  const cells = section.cells.map((line, row) => {
    if (row < range.top || row > range.bottom || (selectedRows && !selectedRows.includes(row + 1))) return line
    return line.map((cell, column) => {
      if (column < range.left || column > range.right) return cell
      if (patch) return { ...cell, style: { ...cell.style, ...patch } }
      if (!cell.style) return cell
      const next = { ...cell }
      delete next.style
      return next
    })
  })
  return { ...section, cells }
}

export function fitScale(available: number, intrinsic: number) {
  if (!available || !intrinsic) return 1
  return Math.min(1, Math.floor(10000 * (available - 1) / intrinsic) / 10000)
}

export function hexColor(input: string): string | undefined {
  const match = /^#?([0-9a-f]{6})$/i.exec(input.trim())
  return match ? '#' + match[1].toLowerCase() : undefined
}
