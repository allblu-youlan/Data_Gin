import assert from 'node:assert/strict'
import test from 'node:test'
import { effectiveField, fieldExample, prepareDraft, updateField } from '../.test-dist/openApi/fieldMapping.js'

const semantics = [{ code: 'order.id', name: 'orderNo', description: '订单编号', lockVersion: 2, referenceCount: 3 }]
const field = { source: 'order_id', name: '', description: '', semanticCode: 'order.id', enabled: true }
const config = { sourceId: 'orders', title: '  订单查询  ', description: ' 查询订单 ', requestFields: [field], responseFields: [] }

test('field inherits business defaults, allows a local name and appends supplemental description', () => {
  assert.deepEqual(effectiveField(field, semantics), { name: 'orderNo', description: '订单编号' })
  assert.deepEqual(effectiveField({ ...field, name: 'externalId', description: '外部订单' }, semantics), { name: 'externalId', description: '订单编号\n外部订单' })
  assert.deepEqual(effectiveField({ ...field, semanticCode: '' }, semantics), { name: 'order_id', description: '' })
})

test('nested field edit preserves parent, siblings and source tree', () => {
  const original = [{ source: 'items', name: '', description: '', enabled: true, children: [field, { ...field, source: 'total', semanticCode: '' }] }]
  const changed = updateField(original, [0, 1], { name: 'amount', enabled: false })
  assert.equal(changed[0].children[1].name, 'amount')
  assert.equal(changed[0].children[1].enabled, false)
  assert.equal(changed[0].children[0].source, 'order_id')
  assert.equal(original[0].children[1].name, '')
})

test('save trims draft without freezing inherited names into local overrides', () => {
  const draft = { id: 8, code: ' orders ', lockVersion: 3, config }
  const payload = prepareDraft(draft, semantics)
  assert.equal(payload.code, 'orders')
  assert.equal(payload.lockVersion, 3)
  assert.equal(payload.config.title, '订单查询')
  assert.equal(payload.config.requestFields[0].name, '')
  assert.equal(draft.config.title, '  订单查询  ')
})

test('save rejects duplicate enabled output names in the same scope', () => {
  assert.throws(() => prepareDraft({ id: 8, code: 'orders', lockVersion: 3, config: { ...config, responseFields: [field, { ...field, source: 'other_id' }] } }, semantics), /重复.*orderNo/)
})

test('disabled output fields do not conflict and separate nested scopes can reuse names', () => {
  const payload = prepareDraft({ id: null, code: 'orders', lockVersion: 0, config: { ...config, responseFields: [{ ...field, enabled: false }, field, { source: 'items', name: '', description: '', enabled: true, children: [field] }] } }, semantics)
  assert.equal(payload.config.responseFields.length, 3)
})

test('save requires a code, source and display title', () => {
  assert.throws(() => prepareDraft({ id: null, code: '', lockVersion: 0, config }, semantics), /标识/)
  assert.throws(() => prepareDraft({ id: null, code: 'orders', lockVersion: 0, config: { ...config, title: '' } }, semantics), /名称/)
})

test('publish preview uses resolved nested field names and omits disabled fields', () => {
  assert.deepEqual(fieldExample([{ source: 'items', name: 'orders', enabled: true, description: '', children: [field, { ...field, source: 'secret', enabled: false }] }], semantics), { orders: { orderNo: '<值>' } })
})
