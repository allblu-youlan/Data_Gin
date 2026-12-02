import { useState } from 'react'
import type { ReportCenterClient } from '../reportCenter/api'
import { Button } from '../ui'
import { useDimensionValues } from './useDimensionValues'
import type { BoardParameter, Metric } from './types'
import styles from './BoardCanvas.module.css'

export function DimensionPicker({ client, metric, field, values, onChange, multiple = false, parameters, metrics }: {
  client: ReportCenterClient; parameters?: BoardParameter[]; metrics?: Metric[]; metric: Metric; field: string; values: string[]; onChange:(values:string[])=>void; multiple?: boolean
}) {
  const [search, setSearch] = useState('')
  const { items, error, reload } = useDimensionValues(client, metric, field, search, parameters, metrics)
  if (!field) return <label>门店范围<select defaultValue=""><option value="">全部门店</option></select></label>
  return <div className={styles.editor}><label>搜索门店<input value={search} onChange={e => setSearch(e.target.value)}/></label>
    {multiple ? <fieldset className={styles.choices}><legend>选择门店</legend>{Array.from(new Set([...values,...items])).map(item =>
      <label key={item}><input type="checkbox" checked={values.includes(item)} onChange={e => onChange(e.target.checked ? [...values,item] : values.filter(v=>v!==item))}/>{item}</label>)}</fieldset>
      : <label>门店范围<select value={values[0] ?? ''} onChange={e => onChange(e.target.value ? [e.target.value] : [])}><option value="">全部门店</option>
        {Array.from(new Set([...values,...items])).map(item => <option key={item} value={item}>{item}</option>)}</select></label>}
    {error && <div role="alert">{error}<Button onClick={reload}>重试</Button></div>}</div>
}
