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

test('interface filters combine keyword, origin and status without changing definitions', async () => {
  const { filterDefinitions } = await import('../.test-dist/openApi/fieldMapping.js')
  const definitions = [
    { id: 1, title: '天猫实时订单', code: 'existing-orders', invokeURL: '/api/open/tmall/orders/realtime/query', origin: 'NATIVE', status: 'ACTIVE', draft: { title: '订单新名称', description: '净支付金额', sourceId: 'tmall-orders' } },
    { id: 2, title: '合作方订单', code: 'partner-orders', invokeURL: '/api/open/custom/v1/orders', origin: 'CUSTOM', status: 'DRAFT', draft: { title: '合作方订单', description: '', sourceId: 'tmall-orders' } },
    { id: 3, title: '门店', code: 'stores', invokeURL: '/api/open/stores', origin: 'NATIVE', status: 'DISABLED', draft: { title: '门店', description: '', sourceId: 'stores' } },
  ]
  const before = JSON.stringify(definitions)
  assert.deepEqual(filterDefinitions(definitions, ' REALTIME ', 'NATIVE', 'ACTIVE').map(item => item.id), [1])
  assert.deepEqual(filterDefinitions(definitions, '新名称', '', '').map(item => item.id), [1])
  assert.deepEqual(filterDefinitions(definitions, '净支付', '', '').map(item => item.id), [1])
  assert.deepEqual(filterDefinitions(definitions, '订单', 'CUSTOM', 'ACTIVE'), [])
  assert.deepEqual(filterDefinitions(definitions, '', '', 'DISABLED').map(item => item.id), [3])
  assert.equal(filterDefinitions(definitions, '', '', '').length, 3)
  assert.equal(JSON.stringify(definitions), before)
})

test('business field search covers code, default name and full multiline description', async () => {
  const { filterSemanticFields } = await import('../.test-dist/openApi/fieldMapping.js')
  const fields = [...semantics, { code: 'payment.net', name: 'netPayment', description: '第一行\n减退款后的净实付', lockVersion: 1 }]
  assert.equal(filterSemanticFields(fields, ' PAYMENT.NET ')[0].name, 'netPayment')
  assert.equal(filterSemanticFields(fields, 'orderNo')[0].code, 'order.id')
  assert.equal(filterSemanticFields(fields, '减退款')[0].code, 'payment.net')
  assert.deepEqual(filterSemanticFields(fields, 'missing'), [])
})

test('field visibility filters keep ancestors and use effective availability beneath a disabled parent', () => {
  const fields = [{ source: 'items', name: 'items', enabled: true, description: '', children: [
    { source: 'ID', name: 'id', enabled: false, description: '默认不返回' },
    { source: 'CREATED', name: 'created', enabled: true, description: '订单创建时间' },
    { source: 'details', name: 'details', enabled: false, description: '', children: [{ source: 'amount', name: 'amount', enabled: true, description: '实付' }] },
  ] }]
  assert.deepEqual(visibleFieldRows(fields, ['0'], '', [], 'disabled').map(row => row.field.source), ['items', 'ID', 'details', 'amount'])
  assert.deepEqual(visibleFieldRows(fields, [], '', [], 'enabled').map(row => row.field.source), ['items', 'CREATED'])
  assert.deepEqual(visibleFieldRows(fields, [], '实付', [], 'disabled').map(row => row.path), [[0], [0, 2], [0, 2, 0]])
})
