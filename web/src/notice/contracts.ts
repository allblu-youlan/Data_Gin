import { unwrapOfficeData } from '../officeMessage/contracts.js'
import type { OfficePushRunStatus } from '../officeMessage/types'

export const eventLabels = { NOTICE_RECEIVED: '通用到达', FINANCE_NOTICE: '财务通知', LOGISTICS_NOTICE: '物流通知' }
export const matchLabels = { MATCHED: '已匹配', UNMATCHED: '未匹配', TARGET_UNAVAILABLE: '目标不可用' }
export const pushLabels: Record<OfficePushRunStatus, string> = {
  QUEUED: '排队中', RUNNING: '发送中', SUCCEEDED: '已成功', FAILED: '发送失败', UNKNOWN: '待核实',
}
export type EventType = keyof typeof eventLabels
export type Option = { id: number; name: string }
export type Options = { accounts: Option[]; targets: Option[] }
type Config = Option & { enabled: boolean; lockVersion: number }
export type Device = Config & {
  accountId: number; accountName: string; eventTypes: EventType[]; lastReportedAt?: string | null
}
export type Rule = Config & {
  deviceId: number; deviceName: string; eventType: EventType | ''; priority: number
  isDefault: boolean; targetId: number; targetName: string
}
type Match = {
  matchStatus: keyof typeof matchLabels; ruleId: number; ruleName: string; ruleVersion: number
  targetId: number; targetName: string
}
export type Preview = Match & { reason: string }
export type NoticeEvent = Match & {
  id: number; eventId: string; deviceId: number; deviceName: string; eventType: EventType; acceptedAt: string
  runId: number | null; pushStatus: OfficePushRunStatus | ''; attemptCount: number
  errorCode: string; errorMessage: string; startedAt?: string | null; finishedAt?: string | null
}

export function canManageNotice(permissions: readonly string[]) {
  return ['notice.read', 'notice.manage', 'office_message.push'].every(code => permissions.includes(code))
}

export function availableAccounts(accounts: Option[], devices: Device[], editingId?: number) {
  const bound = new Set(devices.filter(device => device.id !== editingId).map(device => device.accountId))
  return accounts.filter(account => !bound.has(account.id))
}

function known<T extends object>(labels: T, value: unknown): value is keyof T {
  return typeof value === 'string' && Object.prototype.hasOwnProperty.call(labels, value)
}

function configFields(form: FormData, current?: Config) {
  const name = String(form.get('name') ?? '').trim()
  if (!name) throw new Error('请填写名称。')
  return { name, enabled: form.has('enabled'), ...(current ? { expectedLockVersion: current.lockVersion } : {}) }
}

export function devicePayload(form: FormData, device?: Device) {
  const accountId = Number(form.get('accountId'))
  const eventTypes = form.getAll('eventTypes')
  if (!accountId) throw new Error('请选择独立开放账号。')
  if (!eventTypes.length || !eventTypes.every(type => known(eventLabels, type))) throw new Error('请至少选择一项允许上报的事件类别。')
  return { ...configFields(form, device), accountId, eventTypes }
}

export function rulePayload(form: FormData, rule?: Rule) {
  const deviceId = Number(form.get('deviceId'))
  const targetId = Number(form.get('targetId'))
  const isDefault = form.has('isDefault')
  const eventType = isDefault ? '' : form.get('eventType')
  const priority = Number(form.get('priority'))
  if (!targetId) throw new Error('请选择飞书推送目标。')
  if (!isDefault && !known(eventLabels, eventType)) throw new Error('请选择事件类别。')
  if (!Number.isInteger(priority) || priority < 0 || priority > 9999) throw new Error('优先级应为 0 至 9999 的整数。')
  return { ...configFields(form, rule), deviceId, targetId, priority, isDefault, eventType }
}

export function previewPayload(device: Device | undefined, eventType: string) {
  if (!device?.enabled || !known(eventLabels, eventType) || !device.eventTypes.includes(eventType)) {
    throw new Error('请选择已启用的设备和已授权的事件类别。')
  }
  return { deviceId: device.id, eventType }
}

export function eventQuery(form: FormData) {
  const query = new URLSearchParams()
  for (const key of ['deviceId', 'eventType', 'matchStatus', 'pushStatus']) {
    const value = form.get(key)
    if (value) query.set(key, String(value))
  }
  const start = form.get('startAt')
  const end = form.get('endAt')
  if (start && end && start > end) throw new Error('开始时间不能晚于结束时间。')
  if (start) query.set('startAt', String(start) + ':00+08:00')
  if (end) query.set('endAt', String(end) + ':59.999+08:00')
  return query.toString()
}

function invalid(): never { throw new Error('专机通知响应格式无效，请刷新重试。') }

function list<T>(raw: unknown, validate: (item: T) => boolean): T[] {
  if (!Array.isArray(raw) || !raw.every(item => item && Number.isSafeInteger(item.id) && validate(item))) invalid()
  return raw
}

function options(raw: unknown) {
  return list<Option>(raw, item => typeof item.name === 'string')
}

export function parseOptions(payload: unknown): Options {
  const { accounts, targets } = unwrapOfficeData(payload)
  return { accounts: options(accounts), targets: options(targets) }
}

export function parseDevices(payload: unknown) {
  return list<Device>(unwrapOfficeData(payload).items, item => Array.isArray(item.eventTypes)
    && item.eventTypes.every(type => known(eventLabels, type)) && item.lockVersion > 0)
}

export function parseRules(payload: unknown) {
  return list<Rule>(unwrapOfficeData(payload).items, item => (item.isDefault || known(eventLabels, item.eventType)) && item.lockVersion > 0)
}

export function parsePreview(payload: unknown) {
  const data = unwrapOfficeData(payload)
  if (!known(matchLabels, data.matchStatus)) invalid()
  return data as Preview
}

export function parseEvent(payload: unknown) {
  const item = unwrapOfficeData(payload)
  if (!Number.isSafeInteger(item.id) || !known(eventLabels, item.eventType) || !known(matchLabels, item.matchStatus)
    || (item.pushStatus !== '' && !known(pushLabels, item.pushStatus))) invalid()
  return item as NoticeEvent
}

export function parseEvents(payload: unknown) {
  const { items, total, page, pageSize } = unwrapOfficeData(payload)
  if (!Array.isArray(items) || !Number.isSafeInteger(total) || !Number.isSafeInteger(page) || !Number.isSafeInteger(pageSize) || Number(pageSize) <= 0) invalid()
  return { items: items.map(parseEvent), total: Number(total), page: Number(page), pageSize: Number(pageSize) }
}

export function formatTime(value?: string | null) {
  if (!value) return '—'
  return new Date(value).toLocaleString('zh-CN', { hour12: false, timeZone: 'Asia/Shanghai' })
}
