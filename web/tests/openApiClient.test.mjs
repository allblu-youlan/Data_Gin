import assert from 'node:assert/strict'
import test from 'node:test'
import { requestData, parseDefinition } from '../.test-dist/openApi/api.js'

test('open API response unwraps the envelope used by the shared authenticated client', async () => {
  const data = await requestData(async () => ({ ok: true, status: 200, data: { code: 0, msg: 'ok', data: { items: [{ id: 8 }] } } }), '/v1/open-api/definitions')
  assert.deepEqual(data, { items: [{ id: 8 }] })
})

test('failed publish exposes the shared client conflict message and rejects malformed successful data', async () => {
  await assert.rejects(() => requestData(async () => ({ ok: false, status: 409, data: {}, error: { message: '版本已更新，请重新加载。' } }), '/v1/open-api/definitions/8/publish'), /版本已更新/)
  await assert.rejects(() => requestData(async () => ({ ok: true, status: 200, data: null }), '/v1/open-api/definitions'), /响应格式/)
})

test('definition keeps recursive draft field mappings and published document URLs', () => {
  const definition = parseDefinition({ id: 8, code: 'orders', lockVersion: 3, draft: { sourceId: 'orders', title: '订单查询', requestFields: [{ source: 'order_id', name: '', enabled: true, semanticCode: 'order.id' }], responseFields: [] }, publishedVersion: 2, status: 'ACTIVE', documentURL: '/open-api/orders/docs', wordURL: '/open-api/orders/docs.docx', openapiURL: '/open-api/orders/openapi.json' })
  assert.equal(definition.draft.requestFields[0].name, '')
  assert.equal(definition.draft.requestFields[0].semanticCode, 'order.id')
  assert.equal(definition.title, '订单查询')
  assert.equal(definition.publishedVersion, 2)
  assert.equal(definition.wordURL, '/open-api/orders/docs.docx')
})

test('definition preserves optional source types and required flags without inventing metadata for older configs', () => {
  const definition = parseDefinition({ id: 8, code: 'orders', lockVersion: 3, draft: { sourceId: 'orders', title: '订单查询', requestFields: [{ source: 'store_code', name: '', enabled: true, type: 'string', required: true, sourceDescription: '原始门店编码说明' }], responseFields: [{ source: 'items', name: '', enabled: true, type: 'object[]', required: false }, { source: 'legacy', name: '', enabled: true }] } })
  assert.equal(definition.draft.requestFields[0].type, 'string')
  assert.equal(definition.draft.requestFields[0].required, true)
  assert.equal(definition.draft.requestFields[0].sourceDescription, '原始门店编码说明')
  assert.equal(definition.draft.responseFields[0].type, 'object[]')
  assert.equal(definition.draft.responseFields[0].required, false)
  assert.equal(definition.draft.responseFields[1].type, undefined)
  assert.equal(definition.draft.responseFields[1].required, undefined)
})
