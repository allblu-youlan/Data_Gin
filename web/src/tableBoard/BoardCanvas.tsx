import { useRef, useState, type ReactNode, type CSSProperties } from 'react'
import { ArrowDown, ArrowUp, Settings2 } from 'lucide-react'
import { Button } from '../ui'
import controls from '../ui/Controls/Controls.module.css'
import type { ReportCenterClient } from '../reportCenter/api'
import { ParameterBar } from './ParameterBar'
import { MetricManager } from './MetricManager'
import { MatrixEditor } from './MatrixEditor'
import { addressOf, withPeriod } from './formula'
import { ColorControl } from './ColorControl'
import { CellEditor } from './CellEditor'
import { SectionEditor } from './SectionEditor'
import { SectionIndex } from './SectionIndex'
import { moveSection, orderedSections, removeSection } from './sections'
import { paintSelection, selectionBounds, type BoardSelection, type Point, type Zoom } from './selection'
import { RowGroupDialog } from './RowGroupDialog'
import { SectionGrid } from './SectionGrid'
import { parseClipboardTable } from './clipboard'
import { clearRowGroups, describeRows, gridWidth, groupMembers, maxSections, pasteRange, removeRowGroup, setRowsHidden, toggleRowGroup, writeBlock, type CopiedRange } from './grid'
import type { BoardCell, BoardLayout, BoardSection, BoardValues, CellStyle, DisplayCell, RowGroup } from './types'
import styles from './BoardCanvas.module.css'

export type BoardView = { single: boolean; zoom: Zoom; activeId: string }
type Props = { view: BoardView; onView: (view: BoardView) => void; status: ReactNode; screenOptions: ReactNode; busy: boolean; asOf?: string; client: ReportCenterClient; display?: Map<string, DisplayCell>; layout: BoardLayout; onChange: (layout: BoardLayout) => void; values: BoardValues; editing: boolean }
type Cursor = { formula?:boolean; id: string; row: number; column: number }

export function BoardCanvas({ client, asOf, layout, onChange, values, display, editing, status, screenOptions, busy, view, onView }: Props) {
  const { single, zoom, activeId } = view
  const setActiveId = (id: string) => onView({...view, activeId: id})
  const [selection, setSelection] = useState<BoardSelection | null>(null)
  const [colorScope, setColorScope] = useState<'selection' | 'board'>('selection')
  const [cursor, setCursor] = useState<Cursor | null>(null)
  const [sectionDraft, setSectionDraft] = useState<{ id?: string } | null>(null)
  const [rowDialog, setRowDialog] = useState<{ id: string; selected: number[]; group?: RowGroup } | null>(null)
  const rowDialogSection = rowDialog && layout.sections.find(section => section.id === rowDialog.id)
  const [manage,setManage] = useState(false)
  const [batch,setBatch] = useState(false)
  const [undo,setUndo] = useState<{previous:BoardSection;applied:BoardSection} | null>(null)
  const [error, setError] = useState('')
  const copiedBlock = useRef<(CopiedRange & {token:string}) | null>(null)
  const nodes = useRef(new Map<string, HTMLElement>())
  const active = layout.sections.find(section => section.id === activeId) ?? layout.sections[0]
  const current = layout.sections.find(section => section.id === cursor?.id)
  const ordered = orderedSections(layout.sections)
  const visible = single && active ? [active] : ordered

  const target = visible.find(s => s.id === selection?.id)
  const focus = selection?.focus
  const validSelection = target && selection && target.cells[selection.anchor.row]?.[selection.anchor.column] &&
    focus && target.cells[focus.row]?.[focus.column] && selection.rows?.some(n => n > target.cells.length || target.hiddenRows?.includes(n)) !== true ? selection : undefined
  const range = validSelection && selectionBounds(validSelection)
  const rowSelection = validSelection?.rows
  const selectedRows = rowSelection ?? (range ? Array.from({ length: range.bottom - range.top + 1 }, (_, i) => range.top + 1 + i)
    .filter(row => !target?.hiddenRows?.includes(row)) : [])
  const rowLabel = rowSelection && describeRows(rowSelection)
  const focusStyle = validSelection && target?.cells[validSelection.focus.row]?.[validSelection.focus.column]?.style
  const paletteDisabled = colorScope === 'selection' && !range

  function selectCell(id: string, point: Point, extend: boolean, origin?: Point) {
    setActiveId(id)
    setSelection(previous => ({
      id, focus: point, anchor: extend && previous?.id === id && !previous.rows ? previous.anchor : extend && origin ? origin : point,
    }))
  }
  function color(patch?: CellStyle) {
    if (colorScope === 'board') {
      onChange({ ...layout, ...(patch ?? { foreground: '#171717', background: '#ffffff' }) })
    } else if (target && range) {
      replace(paintSelection(target, range, patch, rowSelection))
    }
  }
  function select(id: string) {
    if (selection?.id !== id) setSelection(null)
    setActiveId(id)
    if (!single) nodes.current.get(id)?.scrollIntoView({ block: 'start', behavior: 'auto' })
  }
  function replace(section: BoardSection) {
    onChange({ ...layout, sections: layout.sections.map(item => item.id === section.id ? section : item) })
  }
  function write(section: BoardSection, row: number, column: number, block: BoardCell[][]) {
    replace(writeBlock(layout, section, row, column, block))
    setError('')
  }
  function paste(section: BoardSection, row: number, column: number, text: string, token?: string) {
    try {
      if (token && copiedBlock.current?.token === token) {
        replace(pasteRange(layout,section,row,column,copiedBlock.current))
        setError('')
        return
      }
      if (!text) return
      const block: BoardCell[][] = parseClipboardTable(text).map(line => line.map(value => ({ kind: 'text', text: value })))
      write(section, row, column, block)
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : '粘贴失败。')
    }
  }
  const palette = { '--board-ink': layout.foreground, '--board-paper': layout.background } as CSSProperties

  const viewControls = <>
      <div className={styles.segment} role="group" aria-label="展示方式">
        <button type="button" aria-pressed={!single} onClick={() => onView({...view,single:false})}>纵向排列</button>
        <button type="button" aria-pressed={single} onClick={() => onView({...view,single:true})}>单块展示</button>
      </div>
      <label>缩放<select value={zoom} onChange={event => onView({...view, zoom:event.target.value as Zoom})}>
        <option value="100">100%</option><option value="85">85%</option><option value="70">70%</option><option value="fit">适合宽度</option>
      </select></label>
  </>
  return <div className={`${styles.canvas} ${controls.surface}`} style={palette}>
    <ParameterBar client={client} layout={layout} editing={editing} busy={busy} onChange={onChange}>
      {editing && <>
        <Button onClick={() => setManage(true)}>指标管理</Button>
        <Button disabled={!validSelection || !!rowSelection} onClick={() => {
          if (validSelection) setCursor({ id: validSelection.id, ...validSelection.focus })
        }}>编辑单元格</Button>
      </>}
      {screenOptions}
    </ParameterBar>
    {status}
    {!editing && <details className={styles.extraTools}><summary>展示设置</summary><div className={styles.tools}>{viewControls}</div></details>}
    {editing && <div className={styles.tools}>
      {viewControls}
      <Button disabled={layout.sections.length >= maxSections} onClick={() => setSectionDraft({})}>添加区块</Button>
      <Button disabled={!active} onClick={() => {
        const section = target ?? active
        if (section) setRowDialog({ id: section.id, selected: selectedRows })
      }}>行分组</Button>
      {layout.sections.some(section => section.hiddenRows?.length) && <Button onClick={() => {
        const sections = layout.sections.map(section => section.hiddenRows?.length
          ? setRowsHidden(section, 1, section.cells.length, false) : section)
        onChange({ ...layout, sections })
      }} title="展开所有区块的隐藏行，保留分组">展开全部分组</Button>}
      {layout.sections.some(section => section.hiddenRows?.length || section.rowGroups?.length) && <Button
        title="显示所有区块的隐藏行并移除分组" onClick={() => onChange({ ...layout, sections: layout.sections.map(clearRowGroups) })}>
        取消全部隐藏</Button>}
      {undo && layout.sections.includes(undo.applied) && <Button onClick={() => { replace(undo.previous); setUndo(null) }}>撤销批量操作</Button>}
      <details className={styles.extraTools}><summary>配色与区块导航</summary>
        <div className={styles.palette} role="group" aria-label="选区配色">
          <output className={styles.rangeLabel}>{rowSelection ? `第${rowLabel}行` : range ? addressOf(range.top, range.left) +
            (range.top !== range.bottom || range.left !== range.right ? '–' + addressOf(range.bottom,range.right) : '') : '请选择单元格'}</output>
      <label>配色范围<select value={colorScope} onChange={event => setColorScope(event.target.value === 'board' ? 'board' : 'selection')}>
        <option value="selection">当前选区</option><option value="board">全看板</option>
      </select></label>
      <ColorControl label="文字颜色" disabled={paletteDisabled} value={(colorScope === 'selection' && focusStyle?.foreground) || layout.foreground}
        onColor={foreground => color({ foreground })} />
      <ColorControl label="底色" disabled={paletteDisabled} value={(colorScope === 'selection' && focusStyle?.background) || layout.background}
        onColor={background => color({ background })} />
      <Button disabled={paletteDisabled} onClick={() => color()}>{colorScope === 'board' ? '恢复黑白' : '恢复继承'}</Button>
        </div>
        {!single && <SectionIndex sections={ordered} activeId={active?.id} onSelect={select}/>}
      </details>
    </div>}
    {single && <SectionIndex sections={ordered} activeId={active?.id} onSelect={select}/>}
    {error && <p className={styles.error} role="alert">{error}</p>}
    <div className={styles.stack}>{visible.map(section => {
      const siblings=ordered.filter(s=>(s.parentId || '')===(section.parentId || ''))
      const index = siblings.indexOf(section)
      const parent = section.parentId ? ordered.find(s=>s.id===section.parentId) : undefined
      const Title = parent ? 'h3' : 'h2'
      return <section key={section.id} className={styles.section} aria-label={section.title}
        ref={node => { if (node) nodes.current.set(section.id, node); else nodes.current.delete(section.id) }}>
        <header className={styles.sectionTitle}>
          <Title>{parent && <small>{parent.title} / </small>}{section.title}</Title>
          {editing && <div className={styles.sectionActions}>
            <span className={styles.size}>{section.cells.length} 行 × {gridWidth(section)} 列</span>
            <Button disabled={!index} aria-label={`上移${section.title}`} title="上移区块" onClick={() => onChange({...layout,sections:moveSection(ordered,section,-1)})}><ArrowUp /></Button>
            <Button disabled={index === siblings.length - 1} aria-label={`下移${section.title}`} title="下移区块" onClick={() => onChange({...layout,sections:moveSection(ordered,section,1)})}><ArrowDown /></Button>
            <Button onClick={() => setSectionDraft({ id: section.id })}><Settings2 />区块设置</Button>
          </div>}
        </header>
        <SectionGrid parameters={layout.parameters} onSelectRows={next => {
          setActiveId(section.id)
          setSelection(next)
        }} onToggleGroup={(group, hide) => {
          replace(toggleRowGroup(section, group, hide))
          setActiveId(section.id)
          setSelection(hide ? null : { id: section.id, rows: groupMembers(group),
            anchor: { row: group.first - 1, column: 0 }, focus: { row: group.first - 1, column: gridWidth(section) - 1 } })
        }} onRemoveGroup={group => replace(removeRowGroup(section, group))} onRenameGroup={group => setRowDialog({ id: section.id, selected: [], group })}
          zoom={zoom} selection={validSelection?.id === section.id ? validSelection : undefined}
          onSelect={(point, extend, origin) => selectCell(section.id, point, extend, origin)} display={display} editing={editing} section={section} values={values}
          onPaste={(r, c, text, token) => paste(section, r, c, text, token)}
          onCopy={(cells,row,column,sourceRows)=>{
            const token=globalThis.crypto?.randomUUID?.() ?? String(Date.now())
            copiedBlock.current={token,cells,row,column,sourceRows}
            return token
          }}
          onChangePeriods={(top,left,bottom,right,period,rows)=>{
            const cells=section.cells.map((line,r)=>line.map((cell,c)=>
              r>=top && r<=bottom && (!rows || rows.includes(r+1)) && c>=left && c<=right && cell.kind==='formula' ? withPeriod(cell,period) : cell))
            const applied={...section,cells}
            setUndo({previous:section,applied});replace(applied)
          }}
          onEdit={(row, column) => { setActiveId(section.id); setCursor({ id: section.id, row, column }) }} />
      </section>
    })}</div>
    {editing && rowDialog && rowDialogSection && <RowGroupDialog section={rowDialogSection} selectedRows={rowDialog.selected}
      group={rowDialog.group} onClose={() => setRowDialog(null)} onApply={section => {
        replace(section)
        if (!rowDialog.group) setSelection(null)
        setRowDialog(null)
      }}/>}
    {editing && !manage && !batch && cursor && current && <CellEditor parameters={layout.parameters} reportDate={layout.reportDate} startFormula={cursor.formula} result={display?.get(cursor.id + '/' + addressOf(cursor.row,cursor.column))} asOf={asOf} client={client} metrics={layout.metrics ?? []} onManage={()=>{setCursor({...cursor,formula:true});setManage(true)}} onBatch={()=>setBatch(true)} key={`${cursor.id}-${cursor.row}-${cursor.column}`} section={current}
      sources={layout.sources} values={values} row={cursor.row} column={cursor.column} onClose={() => setCursor(null)}
      onWrite={block => write(current, cursor.row, cursor.column, block)} />}
    {editing && manage && <MetricManager layout={layout} client={client} onClose={()=>setManage(false)} onSave={m=>{
      const metrics=layout.metrics ?? []
      onChange({...layout,metrics:metrics.some(item=>item.id===m.id) ? metrics.map(item=>item.id===m.id ? m : item) : [...metrics,m]})
    }}/>}
    {editing && batch && cursor && current && <MatrixEditor client={client} layout={layout} section={current} row={cursor.row} column={cursor.column} onClose={()=>{setBatch(false);setCursor(null)}} onSave={section=>{setUndo({previous:current,applied:section});replace(section)}}/>}
    {editing && sectionDraft && <SectionEditor layout={layout} section={layout.sections.find(item => item.id === sectionDraft.id)}
      onClose={() => setSectionDraft(null)} onRemove={() => onChange({ ...layout, sections: removeSection(ordered,sectionDraft.id!) })}
      onSave={section => {
        if (sectionDraft.id) onChange({...layout,sections:orderedSections(ordered.map(item=>item.id===section.id ? section : item))})
        else {
          onChange({ ...layout, sections: orderedSections([...ordered, section]) })
          setActiveId(section.id)
          if (!single) requestAnimationFrame(() => nodes.current.get(section.id)?.scrollIntoView({ block: 'start' }))
        }
      }} />}
  </div>
}
