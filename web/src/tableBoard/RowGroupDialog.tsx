import { useRef, useState } from 'react'
import { Button, Dialog } from '../ui'
import { describeRows, groupMembers, hideRowGroup, parseRowNumbers, removeRowGroup, renameRowGroup } from './grid'
import type { BoardSection, RowGroup } from './types'
import styles from './BoardCanvas.module.css'

type Props = {
  section: BoardSection
  selectedRows: number[]
  group?: RowGroup
  onApply: (section: BoardSection) => void
  onClose: () => void
}

export function RowGroupDialog({ section, selectedRows, group, onApply, onClose }: Props) {
  const [name, setName] = useState(group?.name ?? '')
  const [range, setRange] = useState(() => describeRows(group ? groupMembers(group) : selectedRows))
  const [error, setError] = useState('')
  const nameInput = useRef<HTMLInputElement>(null)
  const rangeInput = useRef<HTMLInputElement>(null)

  function apply() {
    try {
      const updated = group ? renameRowGroup(section, group, name)
        : hideRowGroup(section, parseRowNumbers(range, section.cells.length), name)
      onApply(updated)
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : '请检查分组名称与行号。')
    }
  }

  return <Dialog open title={group ? '重命名行分组' : '隐藏行'} onClose={onClose}
    description={section.title + ' · 共 ' + section.cells.length + ' 行'}
    initialFocusRef={selectedRows.length || group ? nameInput : rangeInput}
    footer={<><Button onClick={onClose}>取消</Button><Button variant="primary" type="submit" form="board-row-group">
      {group ? '应用名称' : '隐藏分组'}</Button></>}>
    <form id="board-row-group" className={styles.editor} onSubmit={e => { e.preventDefault(); apply() }}>
      <label>分组名称<input ref={nameInput} value={name} placeholder="可选，留空时以行号显示"
        onChange={e => { setName(e.target.value); setError('') }} /></label>
      <label>行号范围<input ref={rangeInput} value={range} readOnly={!!group} placeholder="例如 2-5, 8, 10-12"
        onChange={e => { setRange(e.target.value); setError('') }} /></label>
      {group && <div className={styles.ungroup}><Button variant="danger" onClick={() => onApply(removeRowGroup(section, group))}>
        取消隐藏</Button><small>显示本组行并移除分组，单元格数据保留。</small></div>}
      {error && <p className={styles.error} role="alert">{error}</p>}
    </form>
  </Dialog>
}
