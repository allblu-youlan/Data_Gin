import type { BoardSection, CellStyle } from './types'

export type Point = { row: number; column: number }
export type BoardSelection = { id: string; anchor: Point; focus: Point }
export type Bounds = { top: number; bottom: number; left: number; right: number }
export type Zoom = '100' | '85' | '70' | 'fit'

export function selectionBounds({ anchor, focus }: BoardSelection): Bounds {
  return {
    top: Math.min(anchor.row, focus.row), bottom: Math.max(anchor.row, focus.row),
    left: Math.min(anchor.column, focus.column), right: Math.max(anchor.column, focus.column),
  }
}

export function paintSelection(section: BoardSection, range: Bounds, patch?: CellStyle): BoardSection {
  const cells = section.cells.map((line, row) => {
    if (row < range.top || row > range.bottom) return line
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
