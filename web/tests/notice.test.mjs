import test from 'node:test'
import assert from 'node:assert/strict'
import { canViewNavigationItem } from '../.test-dist/appShell/navigationPermissions.js'
import * as notice from '../.test-dist/notice/contracts.js'

function form(values) {
  const body = new FormData()
  for (const [key, value] of Object.entries(values)) {
    for (const entry of [value].flat()) body.append(key, String(entry))
  }
  return body
}

const device = { id: 1, name: '专机 01', accountId: 3, accountName: '专机账号', eventTypes: ['NOTICE_RECEIVED'], enabled: true, lockVersion: 4 }

test('notice navigation and editing isolate read, management, delivery and report grants', () => {
  for (const permissions of [[], ['notice.report'], ['notice.manage', 'office_message.push'], ['office_message.read']]) {
    assert.equal(canViewNavigationItem('company_notice', permissions), false)
  }
  assert.equal(canViewNavigationItem('company_notice', ['notice.read']), true)
  assert.equal(notice.canManageNotice(['notice.read', 'notice.manage']), false)
  assert.equal(notice.canManageNotice(['notice.read', 'office_message.push']), false)
  assert.equal(notice.canManageNotice(['notice.read', 'notice.manage', 'office_message.push']), true)
})

test('device editor excludes accounts bound elsewhere and limits event types to the predefined list', () => {
  const accounts = [{ id: 3, name: '专机账号' }, { id: 4, name: '备用账号' }]
  assert.deepEqual(notice.availableAccounts(accounts, [device]), [accounts[1]])
  assert.deepEqual(notice.availableAccounts(accounts, [device], device.id), accounts)
  assert.deepEqual(notice.devicePayload(form({ name: ' 专机 01 ', accountId: 3, eventTypes: ['NOTICE_RECEIVED', 'FINANCE_NOTICE'], extra: 'discard' }), device), {
    name: '专机 01', accountId: 3, eventTypes: ['NOTICE_RECEIVED', 'FINANCE_NOTICE'], enabled: false, expectedLockVersion: 4,
  })
  for (const eventTypes of [[], ['UNKNOWN']]) {
    assert.throws(() => notice.devicePayload(form({ name: '专机', accountId: 3, eventTypes })), /类别/)
  }
})

test('rule write keeps global fallback explicit, excludes derived fields and sends the version on a group change', () => {
  const rule = { id: 20, lockVersion: 6, name: '值班', deviceId: 1, priority: 0, eventType: 'NOTICE_RECEIVED', targetId: 31, enabled: true }
  assert.deepEqual(notice.rulePayload(form({ ...rule, targetId: 32, targetName: '值班组 B' }), rule), {
    name: '值班', deviceId: 1, eventType: 'NOTICE_RECEIVED', priority: 0, targetId: 32, isDefault: false, enabled: true, expectedLockVersion: 6,
  })
  assert.deepEqual(notice.rulePayload(form({ ...rule, deviceId: 0, isDefault: true })), {
    name: '值班', deviceId: 0, eventType: '', priority: 0, targetId: 31, isDefault: true, enabled: true,
  })
  assert.throws(() => notice.rulePayload(form({ ...rule, priority: -1 })), /优先级/)
})

test('preview accepts only a permitted category on an enabled device and never sends target or event data', () => {
  assert.deepEqual(notice.previewPayload(device, 'NOTICE_RECEIVED'), { deviceId: 1, eventType: 'NOTICE_RECEIVED' })
  assert.throws(() => notice.previewPayload(device, 'LOGISTICS_NOTICE'))
  assert.throws(() => notice.previewPayload({ ...device, enabled: false }, 'NOTICE_RECEIVED'))
})

test('event filters use Beijing timestamps and reset to the first page', () => {
  const inputs = { deviceId: 1, eventType: 'FINANCE_NOTICE', matchStatus: 'MATCHED', pushStatus: 'UNKNOWN', startAt: '2026-12-01T08:00', endAt: '2026-12-01T10:00' }
  const query = new URLSearchParams(notice.eventQuery(form({ ...inputs, extra: 'discard' })))
  assert.deepEqual(Object.fromEntries(query), {
    ...inputs, deviceId: '1', startAt: '2026-12-01T08:00:00+08:00', endAt: '2026-12-01T10:00:59.999+08:00',
  })
  assert.throws(() => notice.eventQuery(form({ ...inputs, endAt: '2026-11-30T08:00' })), /开始时间/)
  assert.equal(notice.eventQuery(form({})), '')
  assert.equal(notice.pushLabels.UNKNOWN, '待核实')
})

test('event results distinguish no task from uncertain delivery and reject malformed pages', () => {
  const row = { id: 2, eventId: '165e9a7e-797a-4f3c-b80d-568e17da8129', deviceName: '专机 01', eventType: 'NOTICE_RECEIVED', acceptedAt: '2026-12-01T08:00:00Z', matchStatus: 'UNMATCHED', pushStatus: '', runId: null, attemptCount: 0 }
  const data = { items: [row], total: 1, page: 1, pageSize: 20 }
  assert.deepEqual(notice.parseEvents({ data }).items[0], row)
  assert.throws(() => notice.parseEvents({ data: { ...data, items: null } }))
  assert.throws(() => notice.parseEvents({ data: { ...data, items: [{ ...row, pushStatus: 'SENT' }] } }))
  assert.throws(() => notice.parseEvents({ data: { ...data, items: [{ ...row, eventType: 'UNSUPPORTED' }] } }))
})

test('notice timestamps use the console Shanghai format for reports and missing times', () => {
  assert.equal(notice.formatTime('2026-12-01T01:30:00Z'), '2026-12-01 09:30:00')
  assert.equal(notice.formatTime('2026-12-01 09:30:00'), '2026-12-01 09:30:00')
  assert.equal(notice.formatTime(null), '—')
})
