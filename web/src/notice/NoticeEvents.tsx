import { useState, type FormEvent } from 'react'
import { RefreshCw, Search } from 'lucide-react'
import type { WorkspaceApiClient } from '../appShell/WorkspaceRouter'
import { Button, DataTable, Drawer, FeedbackState, FilterToolbar, PaginationControls, Section, StatusTag } from '../ui'
import { eventLabels, eventQuery, formatTime, matchLabels, parseEvent, parseEvents, pushLabels, type Device, type NoticeEvent } from './contracts'
import { failureMessage, useNoticeData } from './api'
import office from '../officeMessage/OfficeMessage.module.css'
import styles from './Notice.module.css'

type Props = { client: WorkspaceApiClient; devices: Device[]; revision: number }

export function NoticeEvents({ client, devices, revision }: Props) {
  const [page, setPage] = useState(1)
  const [filters, setFilters] = useState('')
  const [invalid, setInvalid] = useState('')
  const [selected, setSelected] = useState<number>()
  const path = 'events?page=' + page + '&pageSize=20' + (filters ? '&' + filters : '')
  const { data, error, retry } = useNoticeData(client, path, parseEvents, revision)

  function apply(next: string) {
    setInvalid('')
    setFilters(next)
    setPage(1)
    if (next === filters && page === 1) retry()
  }
  function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    try { apply(eventQuery(new FormData(event.currentTarget))) }
    catch (cause) { setInvalid(failureMessage(cause)) }
  }

  return <Section flush title={data ? '通知记录 · ' + data.total + ' 条' : '通知记录'} description="只显示服务端已受理的事件。时间均为北京时间，投递结果以推送任务为准。"
    actions={<Button onClick={retry}><RefreshCw aria-hidden />刷新记录</Button>}>
    <FilterToolbar label="通知记录筛选">
      <form className={styles.filters} onSubmit={submit} onReset={() => apply('')}>
        <label>设备<select name="deviceId"><option value="">全部设备</option>
          {devices.map(device => <option key={device.id} value={device.id}>{device.name}</option>)}
        </select></label>
        <Filter label="事件类别" name="eventType" options={eventLabels} />
        <Filter label="匹配结果" name="matchStatus" options={matchLabels} />
        <Filter label="推送结果" name="pushStatus" options={pushLabels} />
        <label>开始时间<input type="datetime-local" name="startAt" /></label>
        <label>结束时间<input type="datetime-local" name="endAt" /></label>
        <div className={office.actions}>
          <Button type="submit" variant="primary"><Search aria-hidden />查询</Button>
          <Button type="reset">重置</Button>
        </div>
      </form>
    </FilterToolbar>
    {invalid && <p role="alert" className={office.formError}>{invalid}</p>}
    {error ? <FeedbackState kind="error" title="通知记录加载失败" description={error} action={<Button onClick={retry}>重试</Button>} />
      : !data ? <FeedbackState kind="loading" title="正在加载通知记录" />
      : !data.items.length ? <FeedbackState kind="empty" title={filters ? '没有符合条件的通知记录' : '暂无通知记录'} />
      : <>
        <DataTable scrollLabel="通知记录列表" minWidth={940} containerClassName={styles.events}>
          <thead><tr>{['受理时间 / 事件编号', '设备 / 类别', '规则 / 版本', '飞书目标', '匹配结果', '推送结果', '尝试次数', '操作'].map(label => <th scope="col" key={label}>{label}</th>)}</tr></thead>
          <tbody>{data.items.map(row => <tr key={row.id}>
            <td>{formatTime(row.acceptedAt)}<code className={styles.hint} title={row.eventId}>{row.eventId.slice(0, 8)}…</code></td>
            <td><strong>{row.deviceName}</strong><small className={styles.hint}>{eventLabels[row.eventType]}</small></td>
            <td>{row.ruleName || '—'}{row.ruleVersion > 0 && <small className={styles.hint}>版本 {row.ruleVersion}</small>}</td>
            <td>{row.targetName || '—'}</td><td>{matchLabels[row.matchStatus]}</td>
            <td><Delivery row={row} /></td><td>{row.attemptCount}</td>
            <td><Button onClick={() => setSelected(row.id)}>详情</Button></td>
          </tr>)}</tbody>
        </DataTable>
        <PaginationControls page={data.page} totalPages={Math.ceil(data.total / data.pageSize)}
          onPrevious={() => setPage(page - 1)} onNext={() => setPage(page + 1)} />
      </>}
    {selected && <EventDrawer client={client} id={selected} close={() => setSelected(undefined)} />}
  </Section>
}

function Filter({ label, name, options }: { label: string; name: string; options: Record<string, string> }) {
  return <label>{label}<select name={name}><option value="">全部</option>
    {Object.entries(options).map(([key, title]) => <option key={key} value={key}>{title}</option>)}
  </select></label>
}

function Delivery({ row }: { row: NoticeEvent }) {
  const tones = { QUEUED: 'info', RUNNING: 'running', SUCCEEDED: 'success', FAILED: 'danger', UNKNOWN: 'warning' } as const
  return row.pushStatus ? <StatusTag tone={tones[row.pushStatus]}>{pushLabels[row.pushStatus]}</StatusTag> : <>未创建任务</>
}

function EventDrawer({ client, id, close }: { client: WorkspaceApiClient; id: number; close: () => void }) {
  const { data: row, error, retry } = useNoticeData(client, 'events/' + id, parseEvent)
  return <Drawer open title="通知详情" size="narrow" onClose={close}
    footer={<><Button onClick={retry}><RefreshCw aria-hidden />刷新结果</Button><Button onClick={close}>关闭</Button></>}>
    {error ? <FeedbackState kind="error" title="通知详情加载失败" description={error} />
      : !row ? <FeedbackState kind="loading" title="正在加载通知详情" />
      : <>
        <dl className={styles.details}>
          <dt>事件编号</dt><dd><code>{row.eventId}</code></dd>
          <dt>受理时间</dt><dd>{formatTime(row.acceptedAt)}</dd>
          <dt>设备</dt><dd>{row.deviceName}</dd>
          <dt>事件类别</dt><dd>{eventLabels[row.eventType]}</dd>
          <dt>匹配结果</dt><dd>{matchLabels[row.matchStatus]}</dd>
          <dt>命中规则</dt><dd>{row.ruleName ? row.ruleName + ' · 版本 ' + row.ruleVersion : '—'}</dd>
          <dt>飞书目标</dt><dd>{row.targetName || '—'}</dd>
          <dt>推送结果</dt><dd><Delivery row={row} /></dd>
          {row.runId && <>
            <dt>推送任务</dt><dd>#{row.runId}</dd>
            <dt>尝试次数</dt><dd>{row.attemptCount}</dd>
            <dt>开始时间</dt><dd>{formatTime(row.startedAt)}</dd>
            <dt>结束时间</dt><dd>{formatTime(row.finishedAt)}</dd>
          </>}
          {(row.errorMessage || row.errorCode) && <><dt>结果说明</dt><dd>{row.errorMessage || row.errorCode}</dd></>}
        </dl>
        {row.pushStatus === 'UNKNOWN' && <p className={office.contractNote}>请先向值班组核实是否已收到提醒，避免重复发送。</p>}
      </>}
  </Drawer>
}
