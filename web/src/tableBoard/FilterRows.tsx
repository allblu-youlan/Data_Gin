import { useId } from 'react'
import { Button } from '../ui'
import { availableParameters, filterOperators, maxParameterOffset, resolvedFilterValue, withoutFilterValue } from './parameters'
import type { BoardFilter, BoardParameter, Mapping, Metric } from './types'
import styles from './BoardCanvas.module.css'

type Props = { filters: BoardFilter[]; mapping: Mapping; metrics: Metric[]; parameters: BoardParameter[]
  fields: {name: string; label: string}[]; onChange: (filters: BoardFilter[]) => void }

export function FilterRows({filters, mapping, metrics, parameters, fields, onChange}: Props) {
  const controlsId = useId()
  function update(index: number, patch: Partial<BoardFilter>) {
    onChange(filters.map((filter, i) => i === index ? { ...filter, ...patch } : filter))
  }
  return <>{filters.map((filter, i) => {
    const choices = availableParameters(parameters, metrics, mapping, filter.field)
    const bound = !!filter.parameterId
    const parameter = choices.find(p => p.id === filter.parameterId)
    const resolved = resolvedFilterValue(filter, parameter)
    const offsetHint = controlsId + '-offset-' + i
    return <div key={i} className={styles.filterRow} data-bound={bound || undefined}>
      <select aria-label={'过滤字段 ' + (i + 1)} value={filter.field} onChange={e => update(i, {field:e.target.value,value:'',parameterId:undefined,parameterOffset:undefined})}>
        <option value="">请选择字段</option>
        {filter.field && !fields.some(f => f.name === filter.field) && <option value={filter.field}>{filter.field}</option>}
        {fields.map(f => <option key={f.name} value={f.name}>{f.label}</option>)}
      </select>
      <select aria-label="比较方式" value={filter.op} onChange={e => {
        const op = e.target.value as BoardFilter['op']
        update(i, withoutFilterValue(op) ? {op,value:'',parameterId:undefined,parameterOffset:undefined} : {op})
      }}>
        {Object.entries(filterOperators).map(([key,label]) => <option key={key} value={key}>{label}</option>)}
      </select>
      {!withoutFilterValue(filter.op) && <><select aria-label="取值方式" value={bound ? 'parameter' : 'literal'} onChange={e => update(i, {parameterId:e.target.value === 'parameter' ? choices[0]?.id : undefined,value:'',parameterOffset:undefined})}>
        <option value="literal">固定值</option><option value="parameter" disabled={!choices.length && !bound}>看板参数</option>
      </select>
      {bound ? <><select aria-label="绑定参数" value={filter.parameterId} onChange={e => update(i, {parameterId:e.target.value,value:'',parameterOffset:undefined})}>
        {!parameter && <option disabled value={filter.parameterId}>{filter.parameterId} · 来源不匹配</option>}
        {choices.map(p => <option key={p.id} value={p.id}>{p.label} · {p.value}</option>)}
      </select>
      <label className={styles.filterOffset}>参数偏移<input type="number" step={1} min={-maxParameterOffset} max={maxParameterOffset}
        aria-label="参数偏移" aria-describedby={offsetHint} placeholder="0" value={Number.isNaN(filter.parameterOffset) ? '' : filter.parameterOffset ?? ''} aria-invalid={!!resolved.error}
        onChange={e => update(i, { parameterOffset: e.target.validity.badInput ? NaN : e.target.value ? e.target.valueAsNumber : undefined })}/>
        <small id={offsetHint}>{resolved.error ? <span role="alert">{resolved.error}</span> : filter.parameterOffset ? '实际取值 ' + resolved.value : '0 使用原值，−1 减一'}</small>
      </label></> : <input aria-label="条件值" value={filter.value} onChange={e => update(i, {value:e.target.value})}/>}</>}
      <Button onClick={() => onChange(filters.filter((_,j) => j !== i))}>移除</Button>
    </div>
  })}<Button onClick={() => onChange([...filters,{field:fields.length === 1 ? fields[0].name : '',op:'EQ',value:''}])}>添加条件</Button></>
}
