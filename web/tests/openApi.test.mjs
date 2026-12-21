import assert from 'node:assert/strict'
import test from 'node:test'
import { effectiveField, fieldExample, prepareDraft, prepareSemanticField, updateField, visibleFieldRows } from '../.test-dist/openApi/fieldMapping.js'

const semantics = [{ code: 'order.id', name: 'orderNo', description: '订单编号', lockVersion: 2, referenceCount: 3 }]
const field = { source: 'order_id', name: '', description: '', semanticCode: 'order.id', enabled: true }
const config = { sourceId: 'orders', title: '  订单查询  ', description: ' 查询订单 ', requestFields: [field], responseFields: [] }

test('semantic draft accepts dotted business domains and legacy underscore codes', () => {
  assert.equal(prepareSemanticField({ ...semantics[0], code: ' retail.store.code ', name: ' storeCode ', description: ' 统一店仓编码 ' }).code, 'retail.store.code')
  assert.equal(prepareSemanticField({ ...semantics[0], code: 'retail_store_code' }).code, 'retail_store_code')
  for (const code of ['retail..code', '.retail', 'retail.', 'Retail.code', 'retail-store']) assert.throws(() => prepareSemanticField({ ...semantics[0], code }), /业务字段编码/)
  assert.throws(() => prepareSemanticField({ ...semantics[0], name: 'store-code' }), /默认名称/)
  assert.throws(() => prepareSemanticField({ ...semantics[0], description: '' }), /说明/)
})

test('field inherits business defaults, allows a local name and appends supplemental description', () => {
  assert.deepEqual(effectiveField(field, semantics), { name: 'orderNo', description: '订单编号' })
  assert.deepEqual(effectiveField({ ...field, name: 'externalId', description: '外部订单' }, semantics), { name: 'externalId', description: '订单编号\n外部订单' })
  assert.deepEqual(effectiveField({ ...field, semanticCode: '' }, semantics), { name: 'order_id', description: '' })
  assert.equal(effectiveField({ ...field, semanticCode: '', sourceDescription: '原始订单编号说明' }, semantics).description, '原始订单编号说明')
  assert.equal(effectiveField({ ...field, semanticCode: '', sourceDescription: '原始说明', description: '人工备注' }, semantics).description, '人工备注')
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
  for (const code of ['Orders', 'orders_query', 'a']) assert.throws(() => prepareDraft({ id: null, code, lockVersion: 0, config }, semantics), /标识/)
})

test('publish preview uses resolved nested field names and omits disabled fields', () => {
  assert.deepEqual(fieldExample([{ source: 'items', name: 'orders', enabled: true, description: '', children: [field, { ...field, source: 'secret', enabled: false }] }], semantics), { orders: { orderNo: '<值>' } })
})

test('publish preview preserves object arrays and primitive arrays from source schema metadata', () => {
  assert.deepEqual(fieldExample([{ source: 'items', name: 'orders', type: 'object[]', enabled: true, description: '', children: [field] }, { source: 'tags', name: '', type: 'array<string>', enabled: true, description: '' }], semantics), { orders: [{ orderNo: '<值>' }], tags: ['<值>'] })
})

test('field table collapse hides descendants while preserving stable edit paths and disabled ancestry', () => {
  const fields = [{ source: 'items', name: '', description: '', enabled: false, children: [field] }, { ...field, source: 'summary' }]
  assert.deepEqual(visibleFieldRows(fields, ['0']).map(row => row.path), [[0], [1]])
  const expanded = visibleFieldRows(fields, [])
  assert.deepEqual(expanded.map(row => row.path), [[0], [0, 0], [1]])
  assert.equal(expanded[1].depth, 1)
  assert.equal(expanded[1].parentEnabled, false)
  assert.equal(expanded[1].field.enabled, true)
})

test('field table search finds semantic names through collapsed parents without changing field selection', () => {
  const fields = [{ source: 'items', name: '', description: '', enabled: true, children: [field, { ...field, source: 'amount', semanticCode: '' }] }]
  const rows = visibleFieldRows(fields, ['0'], 'orderNo', semantics)
  assert.deepEqual(rows.map(row => row.path), [[0], [0, 0]])
  assert.equal(rows[0].expanded, true)
  assert.equal(fields[0].children.length, 2)
  assert.deepEqual(visibleFieldRows(fields, [], 'unmatched', semantics), [])
})
