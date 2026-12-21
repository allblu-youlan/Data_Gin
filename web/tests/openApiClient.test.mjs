import assert from 'node:assert/strict'
import test from 'node:test'
import { requestData, parseDefinition, loadOpenApiWorkspace, onlineDocumentPath } from '../.test-dist/openApi/api.js'
import { createServer } from 'node:http'

const nativeConfig = { sourceId: 'bojun-orders', title: '现有订单查询', description: '已保存的接口说明', requestFields: [], responseFields: [] }
const nativeDefinition = { id: 9, code: 'native-bojun-orders', lockVersion: 2, origin: 'NATIVE', sourcePermission: 'bojun.orders.read', draft: nativeConfig, publishedVersion: 1, status: 'ACTIVE', invokeURL: '/api/open/bojun/orders/query' }

test('online document links accept native and custom application anchors without accepting external navigation', () => {
  assert.equal(onlineDocumentPath('/?view=api-docs#bojun-orders'), '/?view=api-docs#bojun-orders')
  assert.equal(onlineDocumentPath('/?view=api-docs#custom-orders'), '/?view=api-docs#custom-orders')
  for (const value of ['https://evil.example/', '//evil.example/', 'javascript:alert(1)', '/?view=api-docs#javascript:alert(1)', '/?view=other#bojun-orders']) assert.equal(onlineDocumentPath(value), '')
})

test('native definitions keep the original endpoint and permission while older definitions default to custom', () => {
  const native = parseDefinition(nativeDefinition)
  assert.equal(native.origin, 'NATIVE')
  assert.equal(native.sourcePermission, 'bojun.orders.read')
  assert.equal(native.invokeURL, '/api/open/bojun/orders/query')
  const older = parseDefinition({ ...nativeDefinition, origin: undefined, sourcePermission: undefined })
  assert.equal(older.origin, 'CUSTOM')
  assert.equal(older.sourcePermission, '')
})

async function withWorkspaceServer(handler, run) {
  const server = createServer(handler)
  await new Promise(resolve => server.listen(0, '127.0.0.1', resolve))
  const client = async (path, options) => {
    const response = await fetch(`http://127.0.0.1:${server.address().port}${path}`, { method: options.method, headers: { 'Content-Type': 'application/json' }, body: options.body === undefined ? undefined : JSON.stringify(options.body), signal: options.signal })
    const data = await response.json()
    return { ok: response.ok, status: response.status, data, ...(response.ok ? {} : { error: { message: data.msg } }) }
  }
  try { await run(client) } finally { await new Promise(resolve => server.close(resolve)) }
}

test('initial load and refresh import existing interfaces before reading configurations', async () => {
  let imported = false
  let importCalls = 0
  await withWorkspaceServer(async (request, response) => {
    response.setHeader('Content-Type', 'application/json')
    let data
    if (request.url === '/v1/open-api/import-existing' && request.method === 'POST') {
      let body = ''
      for await (const chunk of request) body += chunk
      assert.deepEqual(JSON.parse(body), {})
      importCalls++
      data = { imported: imported ? 0 : 1, total: 1 }
      imported = true
    } else if (request.url === '/v1/open-api/definitions') {
      if (!imported) { response.writeHead(409); response.end(JSON.stringify({ code: 100409, msg: '请先导入现有接口' })); return }
      data = { items: [nativeDefinition] }
    } else data = { items: [] }
    response.end(JSON.stringify({ code: 0, data }))
  }, async client => {
    const first = await loadOpenApiWorkspace(client)
    assert.equal(first.imported, 1)
    assert.equal(first.definitions[0].draft.description, '已保存的接口说明')
    const refresh = await loadOpenApiWorkspace(client)
    assert.equal(refresh.imported, 0)
    assert.equal(refresh.definitions[0].invokeURL, '/api/open/bojun/orders/query')
    assert.equal(importCalls, 2)
  })
})

test('failed existing-interface import stops the load and preserves the server error', async () => {
  let configurationReads = 0
  await withWorkspaceServer((request, response) => {
    response.setHeader('Content-Type', 'application/json')
    if (request.url === '/v1/open-api/import-existing') { response.writeHead(503); response.end(JSON.stringify({ code: 100503, msg: '现有接口载入失败，请重试。' })); return }
    configurationReads++
    response.end(JSON.stringify({ code: 0, data: { items: [] } }))
  }, async client => {
    await assert.rejects(() => loadOpenApiWorkspace(client), /现有接口载入失败/)
    assert.equal(configurationReads, 0)
  })
})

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
