import { useLayoutEffect, useRef, useState, type ClipboardEvent, type KeyboardEvent } from 'react'
import { Link2 } from 'lucide-react'
import { Button } from '../ui'
import { addressOf, periods } from './formula'
import { columnName } from './clipboard'
import { gridWidth } from './grid'
import { fitScale, selectionBounds, type BoardSelection, type Point, type Zoom } from './selection'
import { resolveCell, type BoardCell, type Period, type BoardSection, type BoardValues, type DisplayCell } from './types'
import styles from './BoardCanvas.module.css'

type Props = {
  section: BoardSection
  display?: Map<string, DisplayCell>
  values: BoardValues
  editing: boolean
  zoom: Zoom
  selection?: BoardSelection
  onSelect: (point: Point, extend: boolean, origin?: Point) => void
  onEdit: (row: number, column: number) => void
  onPaste: (row: number, column: number, text: string, token?: string) => void
  onCopy: (block: BoardCell[][], row: number, column: number) => string
  onChangePeriods: (top: number, left: number, bottom: number, right: number, period: Period) => void
}

export function SectionGrid({ section, values, display, editing, zoom, selection, onSelect, onEdit, onPaste, onCopy, onChangePeriods }: Props) {
  const width = gridWidth(section)
  const viewport = useRef<HTMLDivElement>(null)
  const table = useRef<HTMLTableElement>(null)
  const [fit, setFit] = useState(1)
  const [lastFocus, setLastFocus] = useState<Point>({ row: 0, column: 0 })
  const [period, setPeriod] = useState<Period>('MONTH_TO_DATE')
  const focus = selection?.focus ?? lastFocus
  const row = Math.min(focus.row, section.cells.length - 1)
  const column = Math.min(focus.column, width - 1)
  const { top, bottom, left, right } = selection ? selectionBounds(selection) : { top: row, bottom: row, left: column, right: column }

  useLayoutEffect(() => {
    if (zoom !== 'fit' || !viewport.current || !table.current) return
    const box = viewport.current
    const grid = table.current
    const measure = () => {
      const computedZoom = Number(getComputedStyle(grid).zoom) || 1
      const intrinsic = grid.getBoundingClientRect().width / computedZoom
      setFit(fitScale(box.clientWidth, intrinsic))
    }
    measure()
    const observer = new ResizeObserver(measure)
    observer.observe(box)
    observer.observe(grid)
    return () => observer.disconnect()
  }, [zoom])

  function copy(event: ClipboardEvent<HTMLButtonElement>) {
    event.preventDefault()
    const range = section.cells.slice(top, bottom + 1).map(line => line.slice(left, right + 1))
    event.clipboardData.setData('application/x-table-board', onCopy(range, top, left))
    const text = range.map((line, r) => line.map((cell, c) => {
      const result = display?.get(section.id + '/' + addressOf(top + r, left + c))
      const content = cell.kind === 'text' ? cell.text : result?.display ?? ''
      return /["\t\n]/.test(content) ? '"' + content.replace(/"/g, '""') + '"' : content
    }).join('\t')).join('\n')
    event.clipboardData.setData('text/plain', text)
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
      case 'ArrowUp': r -= 1; break
      case 'ArrowDown': r += 1; break
      case 'ArrowLeft': c -= 1; break
      case 'ArrowRight': c += 1; break
      case 'Home': c = 0; break
      case 'End': c = width - 1; break
      default: return
    }
    event.preventDefault()
    const next = event.currentTarget.closest('tbody')?.rows[r]?.cells[c + 1]?.querySelector('button')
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
    {editing && selection && (top !== bottom || left !== right) && <div className={styles.rangeActions}>
      <label>只改期间 <select value={period} onChange={e => setPeriod(e.target.value as Period)}>{Object.entries(periods).map(([id, name]) => <option key={id} value={id}>{name}</option>)}</select></label>
      <Button disabled={!section.cells.slice(top, bottom + 1).some(line => line.slice(left, right + 1).some(c => c.kind === 'formula'))}
        onClick={() => onChangePeriods(top, left, bottom, right, period)}>应用到选区公式</Button>
    </div>}
    <div className={styles.tableScroll} ref={viewport}>
      <table ref={table} className={styles.grid} aria-label={section.title} data-editing={editing || undefined}
        style={{ zoom: zoom === 'fit' ? fit : Number(zoom) / 100 }}>
        {editing && <thead><tr><th aria-label="行号" />{Array.from({ length: width }, (_, c) =>
          <th scope="col" key={c}>{columnName(c)}</th>)}</tr></thead>}
        <tbody>{section.cells.map((line, r) => <tr key={r}>
          {editing && <th scope="row">{r + 1}</th>}
          {line.map((cell, c) => {
            const address = addressOf(r, c)
            const result = display?.get(section.id + '/' + address)
            const value = (cell.kind !== 'text' ? result?.display : undefined) ?? ((cell.kind === 'formula' || cell.kind === 'expression') ? '待计算' : resolveCell(cell, values))
            const selected = selection && r >= top && r <= bottom && c >= left && c <= right
            const numeric = cell.kind === 'formula' || cell.kind === 'expression' || /^[+-]?[\d,]+(?:\.\d+)?%?$/.test(value)
            return <td key={c} title={result?.message}
              style={{ color: cell.style?.foreground, backgroundColor: cell.style?.background }}
              data-numeric={numeric || undefined} data-range={editing && selected || undefined}>
              {editing ? <button type="button" className={styles.cell}
                aria-label={`${address}，${value || (cell.kind === 'field' ? cell.field : '空单元格')}`}
                aria-pressed={!!selected} tabIndex={r === row && c === column ? 0 : -1}
                onFocus={() => setLastFocus({ row: r, column: c })} onKeyDown={event => navigate(event, r, c)}
                onClick={event => onSelect({ row: r, column: c }, event.shiftKey)} onDoubleClick={() => onEdit(r, c)}
                onCopy={copy} onPaste={event => paste(event, r, c)}>
                {cell.kind === 'field' && <Link2 aria-hidden="true" />}
                <span>{value || (cell.kind === 'field' ? cell.field : '')}</span>
              </button> : <span className={styles.value}>{value}</span>}
            </td>
          })}
        </tr>)}</tbody>
      </table>
    </div>
  </>
}
