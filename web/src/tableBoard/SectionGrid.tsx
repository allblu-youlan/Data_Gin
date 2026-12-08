import { useLayoutEffect, useRef, useState, type ClipboardEvent, type KeyboardEvent, type PointerEvent } from 'react'
import { renderParameterText } from './parameters'
import { Link2 } from 'lucide-react'
import { Button } from '../ui'
import { addressOf, periods } from './formula'
import { columnName } from './clipboard'
import { describeRows, gridRows, gridWidth, groupMembers } from './grid'
import { fitScale, selectBoardRow, selectionBounds, type BoardSelection, type Point, type Zoom } from './selection'
import { resolveCell, type BoardParameter, type BoardCell, type Period, type RowGroup, type BoardSection, type BoardValues, type DisplayCell } from './types'
import styles from './BoardCanvas.module.css'

type Drag =
  | { kind: 'cells'; id: number; origin: Point; last: Point }
  | { kind: 'rows'; id: number; origin: number; last: number; baseline: BoardSelection | null; extend: boolean; toggle: boolean }

type Props = {
  parameters?: BoardParameter[]
  section: BoardSection
  display?: Map<string, DisplayCell>
  values: BoardValues
  editing: boolean
  zoom: Zoom
  selection?: BoardSelection
  onSelectRows: (next: BoardSelection | null) => void
  onToggleGroup: (group: RowGroup, hide: boolean) => void
  onRemoveGroup: (group: RowGroup) => void
  onRenameGroup: (group: RowGroup) => void
  onSelect: (point: Point, extend: boolean, origin?: Point) => void
  onEdit: (row: number, column: number) => void
  onPaste: (row: number, column: number, text: string, token?: string) => void
  onCopy: (block: BoardCell[][], row: number, column: number, sourceRows?: number[]) => string
  onChangePeriods: (top: number, left: number, bottom: number, right: number, period: Period, rows?: number[]) => void
}

export function SectionGrid({ section, parameters, values, display, editing, zoom, selection, onSelectRows, onToggleGroup, onRemoveGroup, onRenameGroup, onSelect, onEdit, onPaste, onCopy, onChangePeriods }: Props) {
  const width = gridWidth(section)
  const rows = gridRows(section, editing)
  const visibleRows = rows.filter((item): item is number => typeof item === 'number')
  const hidden = new Set(section.hiddenRows)
  const drag = useRef<Drag | null>(null)
  const suppressClick = useRef(false)
  const viewport = useRef<HTMLDivElement>(null)
  const table = useRef<HTMLTableElement>(null)
  const [fit, setFit] = useState(1)
  const [lastFocus, setLastFocus] = useState<Point>({ row: 0, column: 0 })
  const [period, setPeriod] = useState<Period>('MONTH_TO_DATE')
  const focus = selection?.focus ?? lastFocus
  const tabRowNumber = visibleRows.find(number => number >= focus.row + 1) ?? visibleRows[visibleRows.length - 1] ?? 0
  const row = tabRowNumber - 1
  const column = Math.min(focus.column, width - 1)
  const { top, bottom, left, right } = selection ? selectionBounds(selection) : { top: row, bottom: row, left: column, right: column }

  useLayoutEffect(() => {
    if (zoom !== 'fit' || !viewport.current || !table.current) return
    const box = viewport.current
    const grid = table.current
    let measuredWidth = 0
    function measure() {
      const available = box.clientWidth
      if (!available) return
      measuredWidth = available
      const previousZoom = grid.style.zoom
      grid.style.zoom = '1'
      let scale = fitScale(available, grid.getBoundingClientRect().width)
      grid.style.zoom = String(scale)
      const scaledWidth = grid.getBoundingClientRect().width
      if (scaledWidth > available) scale *= fitScale(available, scaledWidth)
      grid.style.zoom = previousZoom
      setFit(scale)
    }
    measure()
    const observer = new ResizeObserver(() => {
      if (box.clientWidth !== measuredWidth) measure()
    })
    observer.observe(box)
    document.fonts.addEventListener('loadingdone', measure)
    return () => {
      observer.disconnect()
      document.fonts.removeEventListener('loadingdone', measure)
    }
  }, [zoom, section, display, editing, parameters])

  function hitCell(element: Element | null): Point | null {
    const cell = element?.closest<HTMLElement>('[data-column]')
    if (!cell || !table.current?.contains(cell)) return null
    const number = cell.closest<HTMLTableRowElement>('tr')?.dataset.rowNumber
    return number ? { row: Number(number) - 1, column: Number(cell.dataset.column) } : null
  }

  function startDrag(event: PointerEvent<HTMLTableElement>) {
    suppressClick.current = false
    if (!editing || event.pointerType !== 'mouse' || event.button !== 0) return
    const target = event.target as Element
    const rowHeader = target.closest<HTMLButtonElement>('th[scope="row"] button')
    if (rowHeader) {
      const origin = Number(rowHeader.closest('tr')?.dataset.rowNumber)
      drag.current = { kind: 'rows', id: event.pointerId, origin, last: origin, baseline: selection ?? null,
        extend: event.shiftKey, toggle: event.ctrlKey || event.metaKey }
      suppressClick.current = true
      rowHeader.setPointerCapture(event.pointerId)
      onSelectRows(selectBoardRow(section, origin, selection ?? null, event.shiftKey, event.ctrlKey || event.metaKey))
      return
    }
    const point = hitCell(target)
    if (!point) return
    drag.current = { kind: 'cells', id: event.pointerId, origin: point, last: point }
    target.closest('button')?.setPointerCapture(event.pointerId)
    onSelect(point, event.shiftKey)
  }

  function extendDrag(event: PointerEvent<HTMLTableElement>) {
    const gesture = drag.current
    if (!gesture || gesture.id !== event.pointerId || !(event.buttons & 1)) return
    const hit = document.elementFromPoint(event.clientX, event.clientY)
    if (gesture.kind === 'rows') {
      const line = hit?.closest<HTMLTableRowElement>('tr[data-row-number]')
      if (!line || !table.current?.contains(line)) return
      const target = Number(line.dataset.rowNumber)
      if (gesture.last === target) return
      gesture.last = target
      suppressClick.current = true
      onSelectRows(selectBoardRow(section, target, gesture.baseline, gesture.extend, gesture.toggle, gesture.origin))
      return
    }
    const point = hitCell(hit)
    if (!point || (gesture.last.row === point.row && gesture.last.column === point.column)) return
    gesture.last = point
    suppressClick.current = true
    onSelect(point, true, gesture.origin)
  }

  const chosenRows = selection?.rows?.map(number => number - 1) ?? Array.from({ length: bottom - top + 1 }, (_, i) => top + i)
  function copy(event: ClipboardEvent<HTMLButtonElement>) {
    event.preventDefault()
    const range = chosenRows.map(r => section.cells[r].slice(left, right + 1))
    event.clipboardData.setData('application/x-table-board', onCopy(range, top, left, chosenRows))
    const text = range.map((line, r) => line.map((cell, c) => {
      const result = display?.get(section.id + '/' + addressOf(chosenRows[r], left + c))
      const content = result?.display ?? (cell.kind === 'text' ? renderParameterText(cell.text, parameters) : '')
      return /["\t\n]/.test(content) ? '"' + content.replace(/"/g, '""') + '"' : content
    }).join('\t')).join('\n')
    event.clipboardData.setData('text/plain', text)
  }

  function cellButton(number: number, column: number) {
    const line = table.current?.querySelector<HTMLTableRowElement>(`tbody tr[data-row-number="${number}"]`)
    return column < 0 ? undefined : line?.cells[column + 1]?.querySelector('button')
  }

  function navigate(event: KeyboardEvent<HTMLButtonElement>, row: number, column: number) {
    let r = row
    let c = column
    switch (event.key) {
      case 'Enter':
        event.preventDefault()
        onSelect({ row, column }, false)
        onEdit(row, column)
        return
      case 'ArrowUp':
      case 'ArrowDown': {
        const index = visibleRows.indexOf(row + 1)
        const neighbor = visibleRows[index + (event.key === 'ArrowUp' ? -1 : 1)]
        event.preventDefault()
        if (neighbor === undefined) return
        r = neighbor - 1
        break
      }
      case 'ArrowLeft': c -= 1; break
      case 'ArrowRight': c += 1; break
      case 'Home': c = 0; break
      case 'End': c = width - 1; break
      default: return
    }
    event.preventDefault()
    const next = cellButton(r + 1, c)
    if (!next) return
    onSelect({ row: r, column: c }, event.shiftKey, { row, column })
    next.focus()
  }

  function paste(event: ClipboardEvent<HTMLButtonElement>, row: number, column: number) {
    const text = event.clipboardData.getData('text/plain')
    const token = event.clipboardData.getData('application/x-table-board')
    if (!text && !token) return
    event.preventDefault()
    onPaste(row, column, text, token)
  }

  return <>
    <div className={styles.tableScroll} data-fit={zoom === 'fit' || undefined} ref={viewport}>
      <table ref={table} className={styles.grid} aria-label={section.title} data-editing={editing || undefined}
        onPointerDown={startDrag} onPointerMove={extendDrag}
        onPointerUp={() => {
          const gesture = drag.current
          if (gesture?.kind === 'cells' && suppressClick.current) cellButton(gesture.last.row + 1, gesture.last.column)?.focus({ preventScroll: true })
          drag.current = null
        }} onPointerCancel={() => { drag.current = null }}
        style={{ zoom: zoom === 'fit' ? fit : Number(zoom) / 100 }}>
        {editing && <thead><tr><th aria-label="行号" />{Array.from({ length: width }, (_, c) =>
          <th scope="col" key={c}>{columnName(c)}</th>)}</tr></thead>}
        <tbody>{rows.map(item => {
          if (typeof item !== 'number') {
            if (!editing) return null
            const members = groupMembers(item)
            const range = '第' + describeRows(members) + '行'
            const label = item.name || range
            const hiddenCount = members.filter(n => hidden.has(n)).length
            const action = hiddenCount ? '展开查看' : '再次收起'
            const state = hiddenCount === members.length ? '已隐藏' : hiddenCount ? '部分隐藏' : '已展开'
            return <tr key={'group-' + item.first} className={styles.hiddenRows}><td colSpan={width + 1}>
              <div><strong title={label}>{label}</strong>{item.name && <span title={range}>{range}</span>}
                <span>{members.length} 行 · {state}</span>
                <Button aria-label={action + label} onClick={() => {
                  onToggleGroup(item, !hiddenCount)
                  if (hiddenCount) requestAnimationFrame(() => cellButton(item.first, 0)?.focus({ preventScroll: true }))
                }}>{action}</Button>
                <Button aria-label={'取消隐藏' + label} title="显示本组行并移除分组" onClick={() => {
                  onRemoveGroup(item)
                  requestAnimationFrame(() => cellButton(item.first, 0)?.focus({ preventScroll: true }))
                }}>取消隐藏</Button>
                <Button aria-label={'重命名' + label} onClick={() => onRenameGroup(item)}>重命名</Button>
              </div>
            </td></tr>
          }
          const r = item - 1
          return <tr key={item} data-row-number={item} data-first-visible={item === visibleRows[0] || undefined}>
            {editing && <th scope="row"><button type="button" className={styles.rowNumber} aria-label={`选择第${item}行`}
              tabIndex={r === row ? 0 : -1} aria-pressed={selection?.rows?.includes(item) ?? false}
              onClick={event => {
                if (!suppressClick.current || !event.detail) onSelectRows(selectBoardRow(section, item, selection ?? null, event.shiftKey, event.ctrlKey || event.metaKey))
                suppressClick.current = false
              }}
              onContextMenu={event => { if (event.ctrlKey && event.button === 0) event.preventDefault() }}
              onCopy={selection?.rows ? copy : undefined}>{item}</button></th>}
            {section.cells[r].map((cell, c) => {
              const address = addressOf(r, c)
              const result = display?.get(section.id + '/' + address)
              const value = result?.display ?? (cell.kind === 'text' ? renderParameterText(cell.text, parameters) :
                (cell.kind === 'formula' || cell.kind === 'expression') ? '待计算' : resolveCell(cell, values))
              const selected = selection && r >= top && r <= bottom && c >= left && c <= right && (!selection.rows || selection.rows.includes(item))
              const numeric = cell.kind === 'formula' || cell.kind === 'expression' || /^[+-]?[\d,]+(?:\.\d+)?%?$/.test(value)
              return <td key={c} title={result?.message}
                style={{ color: cell.style?.foreground, backgroundColor: cell.style?.background }}
                data-numeric={numeric || undefined} data-range={editing && selected || undefined}>
                {editing ? <button type="button" data-column={c} className={styles.cell}
                  aria-label={`${address}，${value || (cell.kind === 'field' ? cell.field : '空单元格')}`}
                  aria-pressed={!!selected} tabIndex={r === row && c === column ? 0 : -1}
                  onFocus={() => setLastFocus({ row: r, column: c })} onKeyDown={event => navigate(event, r, c)}
                  onClick={event => {
                    if (!suppressClick.current || !event.detail) onSelect({ row: r, column: c }, event.shiftKey)
                    suppressClick.current = false
                  }} onDoubleClick={() => onEdit(r, c)}
                  onCopy={copy} onPaste={event => paste(event, r, c)}>
                  {cell.kind === 'field' && <Link2 aria-hidden="true" />}
                  <span>{value || (cell.kind === 'field' ? cell.field : '')}</span>
                </button> : <span className={styles.value}>{value}</span>}
              </td>
            })}
          </tr>
        })}</tbody>
      </table>
    </div>
    {editing && selection && (top !== bottom || left !== right) && <div className={styles.rangeActions}>
      <label>只改期间 <select value={period} onChange={e => setPeriod(e.target.value as Period)}>{Object.entries(periods).map(([id, name]) => <option key={id} value={id}>{name}</option>)}</select></label>
      <Button disabled={!chosenRows.some(row => section.cells[row].slice(left, right + 1).some(c => c.kind === 'formula'))}
        onClick={() => onChangePeriods(top, left, bottom, right, period, selection.rows)}>应用到选区公式</Button>
    </div>}
  </>
}
