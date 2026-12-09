import { useState, type ReactNode } from 'react'
import type { ReportCenterClient } from '../reportCenter/api'
import { Button } from '../ui'
import { ParameterSettings } from './ParameterSettings'
import { ParameterValueSelect } from './ParameterValueSelect'
import type { BoardLayout } from './types'
import styles from './BoardCanvas.module.css'

type Props = { children?: ReactNode; client: ReportCenterClient; layout: BoardLayout; busy: boolean; editing: boolean; onChange: (layout: BoardLayout) => void }

export function ParameterBar({client, layout, busy, editing, onChange, children}: Props) {
  const parameters = layout.parameters ?? []
  const metrics = layout.metrics ?? []
  const [settings, setSettings] = useState(false)
  const [expanded, setExpanded] = useState(false)
  return <fieldset disabled={busy} className={styles.parameterBar} aria-label="看板条件">
    {!editing && <span>报告日期 {layout.reportDate || '按计算日期'}</span>}
    {parameters.slice(0, expanded ? undefined : 6).map(p => editing ? <ParameterValueSelect key={p.id}
      client={client} metrics={metrics} metric={metrics.find(m => m.id === p.metricId)} parameters={parameters}
      parameter={p} label={p.label} onChange={value => onChange({...layout,parameters:parameters.map(item => item.id === p.id ? {...p,value} : item)})}/>
      : <span key={p.id}>{p.label} <strong>{p.value}</strong></span>)}
    {parameters.length > 6 && <Button aria-expanded={expanded} onClick={() => setExpanded(v => !v)}>{expanded ? '收起条件' : '更多条件（' + (parameters.length - 6) + '）'}</Button>}
    {editing && <Button onClick={() => setSettings(true)}>参数设置</Button>}
    {children}
    {editing && settings && <ParameterSettings layout={layout} client={client} onChange={onChange} onClose={() => setSettings(false)}/>}
  </fieldset>
}
