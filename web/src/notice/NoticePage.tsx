import { useState } from 'react'
import { ClipboardList, Pencil, Plus, ScanSearch, Smartphone, Waypoints } from 'lucide-react'
import type { WorkspaceApiClient } from '../appShell/WorkspaceRouter'
import { Button, DataTable, FeedbackState, PageCanvas, PageHeader, Section, StatusTag } from '../ui'
import { canManageNotice, eventLabels, formatTime, parseDevices, parseRules, type Device, type Rule } from './contracts'
import { useNoticeData } from './api'
import { NoticeEditor, PreviewDialog, type Editor } from './NoticeEditor'
import { NoticeEvents } from './NoticeEvents'
import styles from './Notice.module.css'

const sections = [
  { key: 'devices', title: '设备管理', icon: Smartphone },
  { key: 'rules', title: '通知规则', icon: Waypoints },
  { key: 'events', title: '通知记录', icon: ClipboardList },
] as const

type Props = { client: WorkspaceApiClient; permissions: string[]; refreshVersion: number }

export function NoticePage({ client, permissions, refreshVersion }: Props) {
  const [tab, setTab] = useState<typeof sections[number]['key']>('devices')
  const [editor, setEditor] = useState<Editor>()
  const [preview, setPreview] = useState(false)
  const [saved, setSaved] = useState('')
  const [reload, setReload] = useState(0)
  const revision = refreshVersion + reload
  const devices = useNoticeData(client, 'devices', parseDevices, revision)
  const edit = canManageNotice(permissions) ? setEditor : undefined

  return <PageCanvas density="compact">
    <PageHeader title="专机通知" description="专机只上报已授权的事件类别。值班人员收到固定提醒后，在专机上查看通知。" />
    <nav className={styles.tabs} aria-label="专机通知">
      {sections.map(({ key, title, icon: Icon }) => <Button key={key} aria-current={tab === key ? 'page' : undefined}
        onClick={() => { setSaved(''); setTab(key) }}><Icon aria-hidden />{title}</Button>)}
    </nav>
    {saved && <p role="status" className={styles.success}>{saved}</p>}
    {devices.error && <FeedbackState kind="error" title="设备列表加载失败" description={devices.error} action={<Button onClick={devices.retry}>重试</Button>} />}
    {tab === 'events' ? <NoticeEvents client={client} devices={devices.data ?? []} revision={revision} />
      : !devices.data ? !devices.error && <FeedbackState kind="loading" title="正在加载设备" />
      : tab === 'devices' ? <DeviceList devices={devices.data} edit={edit} />
      : <RuleList client={client} revision={revision} edit={edit} preview={() => setPreview(true)} />}
    {editor && edit && <NoticeEditor client={client} editor={editor} devices={devices.data ?? []}
      close={() => setEditor(undefined)} saved={() => {
        setSaved(editor.kind === 'devices' ? '设备设置已保存。' : '规则已保存，下一条事件按新规则匹配。')
        setEditor(undefined)
        setReload(value => value + 1)
      }} />}
    {preview && <PreviewDialog client={client} devices={devices.data ?? []} close={() => setPreview(false)} />}
  </PageCanvas>
}

type Edit = (editor: Editor) => void

function Enabled({ value }: { value: boolean }) {
  return <StatusTag tone={value ? 'success' : 'neutral'}>{value ? '已启用' : '已停用'}</StatusTag>
}

function DeviceList({ devices, edit }: { devices: Device[]; edit?: Edit }) {
  return <Section flush title="设备管理" description="最后上报时间仅反映服务端受理情况，无法据此判断设备是否在线。"
    actions={edit && <Button variant="primary" onClick={() => edit({ kind: 'devices' })}><Plus aria-hidden />新增设备</Button>}>
    {!devices.length ? <FeedbackState kind="empty" title="暂无设备" description="请先在「账号与权限 → 开放 API」开通仅有专机上报权限的账号。" />
      : <DataTable scrollLabel="已绑定设备" minWidth={790}>
        <thead><tr>{['设备名称', '绑定账号', '授权类别', '启用状态', '最后上报时间（北京）', ...(edit ? ['操作'] : [])].map(label => <th key={label} scope="col">{label}</th>)}</tr></thead>
        <tbody>{devices.map(device => <tr key={device.id}>
          <td><strong>{device.name}</strong></td>
          <td>{device.accountName || '账号不可用'}</td>
          <td>{device.eventTypes.map(type => eventLabels[type]).join('、')}</td>
          <td><Enabled value={device.enabled} /></td>
          <td>{device.lastReportedAt ? formatTime(device.lastReportedAt) : '暂无上报'}</td>
          {edit && <td><Button onClick={() => edit({ kind: 'devices', device })}><Pencil aria-hidden />编辑</Button></td>}
        </tr>)}</tbody>
      </DataTable>}
  </Section>
}

function RuleList({ client, revision, edit, preview }: { client: WorkspaceApiClient; revision: number; edit?: Edit; preview: () => void }) {
  const { data, error, retry } = useNoticeData(client, 'rules', parseRules, revision)
  return <Section flush title="通知规则"
    description="依次匹配指定设备、全局同类、设备兜底、全局兜底。同一层级优先选数值小的规则，相同时选编号小的规则。"
    actions={<>
      <Button onClick={preview}><ScanSearch aria-hidden />规则预览</Button>
      {edit && <Button variant="primary" onClick={() => edit({ kind: 'rules' })}><Plus aria-hidden />新增规则</Button>}
    </>}>
    {error ? <FeedbackState kind="error" title="规则加载失败" description={error} action={<Button onClick={retry}>重试</Button>} />
      : !data ? <FeedbackState kind="loading" title="正在加载规则" />
      : !data.length ? <FeedbackState kind="empty" title="暂无规则" description="没有命中规则的事件会保留记录，不会发送提醒。" />
      : <DataTable scrollLabel="通知规则列表" minWidth={820}>
        <thead><tr>{['规则名称', '适用设备', '类别', '优先级', '飞书目标', '启用状态', ...(edit ? ['操作'] : [])].map(label => <th key={label} scope="col">{label}</th>)}</tr></thead>
        <tbody>{data.map((rule: Rule) => <tr key={rule.id}>
          <td><strong>{rule.name}</strong><small className={styles.hint}>#{rule.id} · 版本 {rule.lockVersion}</small></td>
          <td>{rule.deviceId ? rule.deviceName : '全部设备'}</td>
          <td>{rule.isDefault ? <StatusTag tone="info" showDot={false}>兜底</StatusTag> : rule.eventType && eventLabels[rule.eventType]}</td>
          <td>{rule.priority}</td><td>{rule.targetName || '目标不可用'}</td>
          <td><Enabled value={rule.enabled} /></td>
          {edit && <td><Button onClick={() => edit({ kind: 'rules', rule })}><Pencil aria-hidden />编辑</Button></td>}
        </tr>)}</tbody>
      </DataTable>}
  </Section>
}
