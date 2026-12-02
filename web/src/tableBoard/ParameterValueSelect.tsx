import { useState } from 'react'
import type { ReportCenterClient } from '../reportCenter/api'
import { Button } from '../ui'
import { candidateMetric } from './parameters'
import type { BoardParameter, Metric } from './types'
import { useDimensionValues } from './useDimensionValues'
import styles from './BoardCanvas.module.css'

type Props = { client: ReportCenterClient; parameter: BoardParameter; metric?: Metric
  parameters?: BoardParameter[]; metrics: Metric[]; label: string; onChange: (value: string) => void }

export function ParameterValueSelect({client, parameter, metric, parameters, metrics, label, onChange}: Props) {
  const [search, setSearch] = useState('')
  const { items, loading, error, reload } = useDimensionValues(client, metric && candidateMetric(metric, parameter.field),
    parameter.field, search, parameters, metrics, true)
  const missing = !!parameter.value && !items.includes(parameter.value)
  return <div className={styles.parameterControl}>
    <label>{label}<select aria-label={label} value={parameter.value} disabled={!metric || !parameter.field} onChange={e => onChange(e.target.value)}>
      <option disabled value="">{loading ? '正在加载…' : '请选择'}</option>
      {missing && <option value={parameter.value}>{parameter.value}</option>}
      {items.map(v => <option key={v} value={v}>{v}</option>)}
    </select></label>
    {(items.length >= 200 || search) && <input type="search" aria-label={'搜索' + label} placeholder="搜索候选值" value={search} onChange={e => setSearch(e.target.value)}/>}
    {loading && <small role="status">{items.length ? '正在更新候选值，已保留上次结果…' : '正在读取候选值…'}</small>}
    {error ? <span className={styles.error} role="alert">{error} <Button onClick={reload}>重试</Button></span>
      : metric && parameter.field && !loading && (missing || !items.length) && <small>{missing ? '当前值未在本次候选中' : '当前没有可用值'}</small>}
  </div>
}
