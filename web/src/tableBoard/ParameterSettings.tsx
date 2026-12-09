import { useState } from 'react'
import type { ReportCenterClient } from '../reportCenter/api'
import { Button, Drawer } from '../ui'
import { ParameterValueSelect } from './ParameterValueSelect'
import { validateBoardParameters } from './parameters'
import { columnLabel, useMappingColumns } from './useMappingColumns'
import type { BoardLayout, BoardParameter } from './types'
import styles from './BoardCanvas.module.css'

type Props = { layout: BoardLayout; client: ReportCenterClient; onChange: (layout: BoardLayout) => void; onClose: () => void }

function blankParameter(layout: BoardLayout): BoardParameter {
  let number = 1
  const ids = new Set(layout.parameters?.map(p => p.id))
  while (ids.has('p' + number)) number++
  return {id:'p' + number,label:'',metricId:layout.metrics?.[0]?.id ?? '',field:'',value:''}
}

export function ParameterSettings({layout, client, onChange, onClose}: Props) {
  const parameters = layout.parameters ?? []
  const metrics = layout.metrics ?? []
  const [originalId, setOriginalId] = useState(parameters[0]?.id ?? '')
  const [entry, setEntry] = useState(() => parameters[0] ?? blankParameter(layout))
  const [retry, setRetry] = useState(0)
  const [error, setError] = useState('')
  const source = metrics.find(m => m.id === entry.metricId)
  const catalog = useMappingColumns(client, source, retry)
  const column = catalog.columns.find(c => c.name === entry.field)
  const metric = source?.bojunTableId && column?.id && source.columnIds?.[entry.field] !== column.id
    ? {...source,columnIds:{...source.columnIds,[entry.field]:column.id}} : source
  function patch(fields: Partial<BoardParameter>) { setEntry({...entry,...fields}); setError('') }
  function select(id: string) {
    setOriginalId(id); setEntry(parameters.find(p => p.id === id) ?? blankParameter(layout)); setError('')
  }
  function apply(remove: boolean) {
    const next = remove ? parameters.filter(p => p.id !== originalId) : originalId ?
      parameters.map(p => p.id === originalId ? entry : p) : [...parameters, entry]
    const updated: BoardLayout = {...layout,parameters:next}
    if (!remove && metric && metric !== source) updated.metrics = metrics.map(m => m.id === metric.id ? metric : m)
    try {
      validateBoardParameters(updated)
      onChange(updated); onClose()
    } catch (e) { setError(e instanceof Error ? e.message : '请检查参数配置。') }
  }
  return <Drawer className={styles.boardDrawer} open title="参数设置" onClose={onClose} footer={<>
    <Button onClick={onClose}>取消</Button><Button variant="primary" disabled={!column || !entry.label.trim() || !entry.value} onClick={() => apply(false)}>应用参数到草稿</Button>
  </>}>
    <div className={styles.editor}>
      <label>编辑参数<select aria-label="编辑参数" value={originalId} onChange={e => select(e.target.value)}>
        <option value="">新增参数</option>{parameters.map(p => <option key={p.id} value={p.id}>{p.label} · {p.id}</option>)}
      </select></label>
      <div className={styles.inputs}>
        <label>参数名称<input maxLength={100} value={entry.label} onChange={e => patch({label:e.target.value})}/></label>
        <label>参数标识<input maxLength={80} value={entry.id} readOnly={!!originalId} onChange={e => patch({id:e.target.value})}/></label>
      </div>
      <label>来源指标<select value={entry.metricId} onChange={e => patch({metricId:e.target.value,field:'',value:''})}>
        {!metrics.length && <option value="">请先在指标管理中定义来源指标</option>}
        {metrics.map(m => <option key={m.id} value={m.id}>{m.name} · {m.owner}.{m.tableName}</option>)}
      </select></label>
      <label>候选字段<select aria-label="候选字段" value={entry.field} disabled={!source || catalog.loading} onChange={e => patch({field:e.target.value,value:''})}>
        <option value="">{catalog.loading ? '正在加载字段…' : '请选择真实字段'}</option>
        {entry.field && !column && <option disabled value={entry.field}>{entry.field}</option>}
        {catalog.columns.map(c => <option key={c.name} value={c.name}>{columnLabel(c)}</option>)}
      </select></label>
      {catalog.error && <p className={styles.error} role="alert">{catalog.error} <Button onClick={() => setRetry(n => n + 1)}>重试字段</Button></p>}
      <ParameterValueSelect key={entry.metricId + '/' + entry.field} client={client} metric={column ? metric : undefined}
        metrics={metrics} parameters={parameters} parameter={entry} label="当前值" onChange={value => patch({value})}/>
      {originalId && <div><Button variant="danger" onClick={() => apply(true)}>移除参数</Button></div>}
      {error && <p role="alert" className={styles.error}>{error}</p>}
    </div>
  </Drawer>
}
