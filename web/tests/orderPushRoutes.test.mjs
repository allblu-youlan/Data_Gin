import assert from 'node:assert/strict'
import test from 'node:test'
import {
  buildOrderPushRoutesPayload, parseOrderPushRoutes, selectPushMethod,
} from '../.test-dist/configurationPages/orderPushRouteContracts.js'

const methods = [
  { code: 'sales_v2', name: '销售接口', sources: ['bojun', 'qimai'], fields: [
    { key: 'mall_store_code', label: '商场店铺编码', required: true },
    { key: 'mall_item_code', label: '商场商品编码', required: true },
  ] },
  { code: 'branch_v1', name: '分店接口', sources: ['bojun'], fields: [
    { key: 'brand', label: '品牌', required: false },
  ] },
]
const route = {
  code: 'hz_01', name: '东区一店', source: 'bojun', store_code: 'A001', status: '',
  method: 'sales_v2', enabled: true, params: { mall_store_code: '001', mall_item_code: '0001' },
}

test('reads the server method catalogue and accepts an intentionally empty list', () => {
  const data = { configured: true, methods, routes: [route] }
  assert.deepEqual(parseOrderPushRoutes({ code: 200, data }), data)
  assert.deepEqual(parseOrderPushRoutes({ data: { configured: true, methods, routes: [] } }), { configured: true, methods, routes: [] })
  assert.deepEqual(buildOrderPushRoutesPayload([], methods), { ok: true, payload: { routes: [] } })
})

test('blocks replacement when a route or method cannot be read safely', () => {
  for (const data of [
    { methods, routes: null },
    { methods, routes: [{ ...route, source: 'unknown' }] },
    { methods, routes: [{ ...route, params: { mall_item_code: 100 } }] },
    { methods: [{ ...methods[0], fields: [{ key: 'a' }] }], routes: [] },
    { methods: [], routes: [route] },
  ]) assert.equal(parseOrderPushRoutes({ data: { configured: true, ...data } }), null)
})

test('validates target identity and prevents two active methods for the same source store', () => {
  const additional = { ...route, code: 'hz_02', store_code: ' a001 ' }
  const save = (extra) => buildOrderPushRoutesPayload([route, { ...additional, ...extra }], methods)
  assert.match(save({}).error, /店铺编码/)
  assert.match(save({ code: 'HZ_01', enabled: false }).error, /目标编码/)
  assert.match(save({ code: '店铺' }).error, /目标编码/)
  assert.match(save({ code: 'a'.repeat(101) }).error, /目标编码/)
  assert.match(save({ name: ' ' }).error, /店铺名/)
  assert.equal(save({ enabled: false }).ok, true)
  assert.match(save({ source: 'qimai' }).error, /订单状态/)
  assert.equal(save({ source: 'qimai', status: '007' }).payload.routes[1].status, '007')
  assert.equal(save({ source: 'qimai', enabled: false }).payload.routes[1].status, '')
})

test('builds a clean method-specific payload without altering other stores', () => {
  const switched = selectPushMethod(route, 'branch_v1')
  assert.deepEqual(switched.params, {})
  const second = { ...switched, code: ' q_2 ', name: ' 东区二店 ', store_code: ' 002 ', status: '70', params: { brand: ' ', mall_item_code: 'stale' } }
  assert.deepEqual(buildOrderPushRoutesPayload([route, second], methods).payload.routes, [
    route, { ...switched, code: 'q_2', name: '东区二店', store_code: '002' },
  ])
  assert.equal(route.params.mall_item_code, '0001')
})

test('checks required method fields only for active stores and matches the source', () => {
  const save = (extra) => buildOrderPushRoutesPayload([{ ...route, ...extra }], methods)
  assert.match(save({ params: {} }).error, /商场店铺编码/)
  assert.match(save({ store_code: ' ' }).error, /店铺编码/)
  assert.equal(save({ enabled: false, params: {}, store_code: '' }).ok, true)
  assert.match(save({ source: 'qimai', method: 'branch_v1' }).error, /推送方法/)
  assert.equal(save({ source: 'qimai', status: ' 90 ' }).payload.routes[0].status, '90')
})

test('rejects overly long names and does not infer method rules from shop names', () => {
  const save = (extra) => buildOrderPushRoutesPayload([{ ...route, ...extra }], methods)
  assert.match(save({ name: '一'.repeat(101) }).error, /店铺名/)
  assert.match(save({ source: 'qimai', name: '一'.repeat(98) }).error, /店铺名/)
})

test('unconfigured and explicitly cleared responses both have zero stores', () => {
  const data = { configured: false, methods, routes: [] }
  assert.deepEqual(parseOrderPushRoutes({ data }), data)
  assert.equal(parseOrderPushRoutes({ data: { ...data, routes: [route] } }), null)
  assert.equal(parseOrderPushRoutes({ data: { ...data, configured: 'false' } }), null)
})

test('only sends fields belonging to the selected source, including refund status', () => {
  const scoped = [{ ...methods[0], fields: [
    { key: 'branch', label: '分店', required: true, sources: [] },
    { key: 'recover_pending', label: '补推', required: false, sources: ['bojun'] },
    { key: 'use_completed_at', label: '使用完成时间', required: false, sources: ['bojun'] },
    { key: 'refund_status', label: '退款状态', required: true, sources: ['qimai'] },
  ] }]
  const params = { branch: '01', recover_pending: 'false', use_completed_at: 'true', refund_status: '89' }
  const save = (extra) => buildOrderPushRoutesPayload([{ ...route, params, ...extra }], scoped)
  assert.deepEqual(save({}).payload.routes[0].params, { branch: '01', recover_pending: 'false', use_completed_at: 'true' })
  assert.deepEqual(save({ source: 'qimai', status: '30' }).payload.routes[0].params, { branch: '01', refund_status: '89' })
  assert.match(save({ source: 'qimai', status: '30', params: { branch: '01' } }).error, /退款状态/)
  assert.match(save({ params: { branch: '01', recover_pending: '1' } }).error, /补推/)
})

test('switching sources clears old source identifiers and unsupported provider fields', async () => {
  const { selectPushSource } = await import('../.test-dist/configurationPages/orderPushRouteContracts.js')
  const shared = { ...methods[0], fields: [
    { key: 'branch', label: '分店', required: false },
    { key: 'recover_pending', label: '补推', required: false, sources: ['bojun'] },
    { key: 'refund_status', label: '退款状态', required: false, sources: ['qimai'] },
  ] }
  const next = selectPushSource({ ...route, params: { branch: '01', recover_pending: 'true' } }, 'qimai', [shared])
  assert.deepEqual(next, { ...route, source: 'qimai', status: '', store_code: '', params: { branch: '01' } })
  assert.equal(selectPushSource({ ...route, method: 'branch_v1' }, 'qimai', methods).method, '')
})

test('uses the API-provided method list for manual Youzan stores and preserves numeric node identifiers', () => {
  const catalogue = [{ ...methods[0], sources: ['bojun', 'qimai', 'youzan'] }, methods[1]]
  const youzan = { ...route, source: 'youzan', store_code: '123456789012345678', status: '' }
  const save = (overrides) => buildOrderPushRoutesPayload([{ ...youzan, ...overrides }], catalogue)
  const data = { configured: true, routes: [youzan], methods: catalogue }
  assert.deepEqual(parseOrderPushRoutes({ data }), data)
  assert.deepEqual(save({ status: '89' }).payload.routes[0], youzan)
  for (const store_code of ['ABC', '0', '0001', '9223372036854775808']) {
    assert.match(save({ store_code }).error, /node_kdt_id/)
  }
  assert.equal(save({ store_code: '9223372036854775807' }).ok, true)
  assert.match(save({ method: 'branch_v1' }).error, /推送方法/)
})
