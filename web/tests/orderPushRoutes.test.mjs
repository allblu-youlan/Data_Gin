import assert from 'node:assert/strict'
import test from 'node:test'
import {
  buildOrderPushRoutesPayload, parseOrderPushRoutes, selectPushMethod,
} from '../.test-dist/configurationPages/orderPushRouteContracts.js'

const methods = [
  { code: 'henglong', name: '恒隆', sources: ['bojun', 'qimai'], fields: [
    { key: 'mall_store_code', label: '商场店铺编码', required: true },
    { key: 'mall_item_code', label: '商场商品编码', required: true },
  ] },
  { code: 'qiantan', name: '前滩', sources: ['bojun'], fields: [
    { key: 'brand', label: '品牌', required: false },
  ] },
]
const route = {
  code: 'hz_01', name: '杭州一店', source: 'bojun', store_code: 'A001', status: '',
  method: 'henglong', enabled: true, params: { mall_store_code: '001', mall_item_code: '0001' },
}

test('reads the server method catalogue and accepts an intentionally empty list', () => {
  const data = { methods, routes: [route] }
  assert.deepEqual(parseOrderPushRoutes({ code: 200, data }), data)
  assert.deepEqual(parseOrderPushRoutes({ data: { methods, routes: [] } }), { methods, routes: [] })
  assert.deepEqual(buildOrderPushRoutesPayload([], methods), { ok: true, payload: { routes: [] } })
})

test('blocks replacement when a route or method cannot be read safely', () => {
  for (const data of [
    { methods, routes: null },
    { methods, routes: [{ ...route, source: 'unknown' }] },
    { methods, routes: [{ ...route, params: { mall_item_code: 100 } }] },
    { methods: [{ ...methods[0], fields: [{ key: 'a' }] }], routes: [] },
    { methods: [], routes: [route] },
  ]) assert.equal(parseOrderPushRoutes({ data }), null)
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
  assert.equal(save({ source: 'qimai' }).payload.routes[1].status, '70')
})

test('builds a clean method-specific payload without altering other stores', () => {
  const switched = selectPushMethod(route, 'qiantan')
  assert.deepEqual(switched.params, {})
  const second = { ...switched, code: ' q_2 ', name: ' 前滩二店 ', store_code: ' 002 ', status: '70', params: { brand: ' ', mall_item_code: 'stale' } }
  assert.deepEqual(buildOrderPushRoutesPayload([route, second], methods).payload.routes, [
    route, { ...switched, code: 'q_2', name: '前滩二店', store_code: '002' },
  ])
  assert.equal(route.params.mall_item_code, '0001')
})

test('checks required method fields only for active stores and matches the source', () => {
  const save = (extra) => buildOrderPushRoutesPayload([{ ...route, ...extra }], methods)
  assert.match(save({ params: {} }).error, /商场店铺编码/)
  assert.match(save({ store_code: ' ' }).error, /店铺编码/)
  assert.equal(save({ enabled: false, params: {}, store_code: '' }).ok, true)
  assert.match(save({ source: 'qimai', method: 'qiantan' }).error, /推送方法/)
  assert.equal(save({ source: 'qimai', status: ' 90 ' }).payload.routes[0].status, '90')
})

test('explains provider field errors before replacing the stored route list', () => {
  const profile = { code: 'panlong', name: '蟠龙', sources: ['bojun'], fields: [
    { key: 'env_prefix', label: '环境变量前缀', required: false },
  ] }
  const save = (extra) => buildOrderPushRoutesPayload([{ ...route, ...extra }], [...methods, profile])
  assert.match(save({ name: '一'.repeat(101) }).error, /店铺名/)
  assert.match(save({ source: 'qimai', name: '一'.repeat(98) }).error, /店铺名/)
  assert.match(save({ params: { ...route.params, mall_item_code: 'A&B' } }).error, /商场商品编码/)
  assert.match(save({ method: profile.code, params: { env_prefix: 'INVALID' } }).error, /SHANGHAI_/)
  assert.equal(save({ method: profile.code, params: { env_prefix: 'SHANGHAI_PANLONG02' } }).ok, true)
})
