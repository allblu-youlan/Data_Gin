import { useState, type FormEvent } from 'react'
import type { WorkspaceApiClient } from '../appShell/WorkspaceRouter'
import { Button, Dialog, Drawer, FeedbackState } from '../ui'
import { availableAccounts, devicePayload, eventLabels, matchLabels, parseOptions, parsePreview, previewPayload, rulePayload, type Device, type EventType, type Option, type Preview, type Rule } from './contracts'
import { failureMessage, noticeRequest, useNoticeData } from './api'
import office from '../officeMessage/OfficeMessage.module.css'
import styles from './Notice.module.css'

export type Editor = { kind: 'devices'; device?: Device } | { kind: 'rules'; rule?: Rule }
type Props = { client: WorkspaceApiClient; devices: Device[]; close: () => void }

export function NoticeEditor({ client, devices, editor, close, saved }: Props & { editor: Editor; saved: () => void }) {
  const options = useNoticeData(client, 'options', parseOptions)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')
  const current = editor.kind === 'devices' ? editor.device : editor.rule
  const label = editor.kind === 'devices' ? '设备' : '规则'

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (saving || !options.data) return
    setSaving(true)
    try {
      const form = new FormData(event.currentTarget)
      const body = editor.kind === 'devices' ? devicePayload(form, editor.device) : rulePayload(form, editor.rule)
      const path = current ? editor.kind + '/' + current.id : editor.kind
      await noticeRequest(client, path, { method: current ? 'PUT' : 'POST', body })
      saved()
    } catch (cause) {
      setError(failureMessage(cause))
      setSaving(false)
    }
  }

  return <Drawer open title={(current ? '编辑' : '新增') + label} onClose={close} closeDisabled={saving} size="medium"
    description="更改只影响后续上报。停用不会撤回已入队的推送任务。"
    footer={<>
      <Button onClick={close} disabled={saving}>取消</Button>
      <Button variant="primary" type="submit" form="notice-editor" disabled={saving || !options.data}>{saving ? '保存中…' : '保存' + label}</Button>
    </>}>
    {options.error ? <FeedbackState kind="error" title="可用选项加载失败" description={options.error} action={<Button onClick={options.retry}>重试</Button>} />
      : !options.data ? <FeedbackState kind="loading" title="正在加载可用选项" />
      : <form id="notice-editor" onSubmit={submit}>
        <fieldset disabled={saving} className={styles.fields}>
          <label>{label}名称<input name="name" maxLength={128} required autoComplete="off" defaultValue={current?.name} /></label>
          {editor.kind === 'devices'
            ? <DeviceFields device={editor.device} accounts={availableAccounts(options.data.accounts, devices, editor.device?.id)} />
            : <RuleFields rule={editor.rule} targets={options.data.targets} devices={devices} />}
          <label className={office.checkbox}><input name="enabled" type="checkbox" defaultChecked={current?.enabled ?? true} />启用{label}</label>
          {error && <p role="alert" className={office.formError}>{error}</p>}
        </fieldset>
      </form>}
  </Drawer>
}

function DeviceFields({ accounts, device }: { accounts: Option[]; device?: Device }) {
  const stale = device && !accounts.some(account => account.id === device.accountId)
  const allowed = device?.eventTypes ?? ['NOTICE_RECEIVED']
  return <>
    <label>绑定账号
      <select name="accountId" required defaultValue={device?.accountId ?? ''}>
        <option value="" disabled>选择独立开放账号</option>
        {stale && <option value={device.accountId}>{device.accountName}（已失效，仅可停用）</option>}
        {accounts.map(account => <option key={account.id} value={account.id}>{account.name} · #{account.id}</option>)}
      </select>
      <small>{accounts.length ? '一个账号只能绑定一台专机。' : '暂无可用账号，请先在「账号与权限 → 开放 API」开通专机上报权限。'}</small>
    </label>
    <fieldset className={styles.categories}>
      <legend>允许上报的类别</legend>
      {(Object.keys(eventLabels) as EventType[]).map(type => <label key={type} className={office.checkbox}>
        <input type="checkbox" name="eventTypes" value={type} defaultChecked={allowed.includes(type)} />
        {eventLabels[type]} <code>{type}</code>
      </label>)}
    </fieldset>
    <p className={office.contractNote}>通用事件无法区分财务和物流。仅当上游已明确分类且获得授权时，才勾选对应类别。没有稳定来源编号时，每次上报都会单独受理，网络重传可能重复提醒。</p>
  </>
}

function RuleFields({ rule, targets, devices }: { rule?: Rule; targets: Option[]; devices: Device[] }) {
  const [fallback, setFallback] = useState(rule?.isDefault ?? false)
  const stale = rule && !targets.some(target => target.id === rule.targetId)
  return <>
    <label>适用设备
      <select name="deviceId" required defaultValue={rule?.deviceId ?? ''}>
        <option value="" disabled>选择设备范围</option>
        {devices.map(device => <option key={device.id} value={device.id}>{device.name}{!device.enabled && '（已停用）'}</option>)}
        <option value="0">全部设备</option>
      </select>
    </label>
    <label className={office.checkbox}><input name="isDefault" type="checkbox" checked={fallback} onChange={event => setFallback(event.currentTarget.checked)} />作为兜底规则</label>
    {fallback ? <p className={office.contractNote}>同类规则都未命中时，才会匹配兜底规则。未获设备授权的事件不会触发兜底。</p>
      : <label>事件类别<select name="eventType" required defaultValue={rule?.eventType || 'NOTICE_RECEIVED'}>
        {Object.entries(eventLabels).map(([type, label]) => <option key={type} value={type}>{label}</option>)}
      </select></label>}
    <label>优先级<input type="number" min={0} max={9999} step={1} name="priority" required defaultValue={rule?.priority ?? 100} />
      <small>可填 0 至 9999，同一层级内数值越小越优先。</small></label>
    <label>飞书目标
      <select name="targetId" required defaultValue={rule?.targetId ?? ''}>
        <option value="" disabled>选择推送目标</option>
        {stale && <option value={rule.targetId}>{rule.targetName || '原目标'}（不可用，仅可停用）</option>}
        {targets.map(target => <option key={target.id} value={target.id}>{target.name} · #{target.id}</option>)}
      </select>
      <small>{targets.length ? '只展示已启用的飞书自编辑消息目标。目标失效时将保留记录，不会改投其他组。' : '请在「消息内容」创建自编辑消息，再到「消息推送」启用飞书目标。'}</small>
    </label>
  </>
}

export function PreviewDialog({ client, devices, close }: Props) {
  const active = devices.filter(item => item.enabled)
  const [deviceId, setDeviceId] = useState(active[0]?.id)
  const device = active.find(item => item.id === deviceId)
  const [result, setResult] = useState<Preview>()
  const [error, setError] = useState('')
  const [loading, setLoading] = useState(false)

  async function preview(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (loading) return
    setLoading(true)
    setError('')
    setResult(undefined)
    try {
      const body = previewPayload(device, String(new FormData(event.currentTarget).get('eventType')))
      setResult(parsePreview(await noticeRequest(client, 'rules/preview', { method: 'POST', body })))
    } catch (cause) { setError(failureMessage(cause)) }
    finally { setLoading(false) }
  }

  return <Dialog open title="规则预览" description="按已保存的规则模拟匹配，不写入事件，也不发送消息。" onClose={close}>
    {!device ? <FeedbackState kind="empty" title="请先启用一台设备" />
      : <form className={office.form} onSubmit={preview} onChange={() => { setResult(undefined); setError('') }}>
        <label>设备<select value={deviceId} disabled={loading} onChange={event => setDeviceId(Number(event.currentTarget.value))}>
          {active.map(item => <option key={item.id} value={item.id}>{item.name}</option>)}
        </select></label>
        <label>授权类别<select key={device.id} name="eventType" disabled={loading}>
          {device.eventTypes.map(type => <option key={type} value={type}>{eventLabels[type]}</option>)}
        </select></label>
        <Button variant="primary" type="submit" disabled={loading}>{loading ? '匹配中…' : '预览匹配结果'}</Button>
        {error && <p className={office.formError} role="alert">{error}</p>}
        {result && <div className={office.editorBlock} role="status">
          <strong>{matchLabels[result.matchStatus]}</strong>
          {result.ruleName && <span>{result.ruleName} · 版本 {result.ruleVersion}</span>}
          {result.targetName && <span>飞书目标「{result.targetName}」</span>}
          <small>{result.reason}</small>
        </div>}
      </form>}
  </Dialog>
}
