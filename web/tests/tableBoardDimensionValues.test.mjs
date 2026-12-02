import assert from 'node:assert/strict'
import { setImmediate as tick } from 'node:timers/promises'
import test from 'node:test'
import { requestDimensionValues } from '../.test-dist/tableBoard/dimensionValues.js'

function fakeClient() {
  const calls = []
  const client = (_path, { body, signal }) => new Promise((resolve, reject) => {
    calls.push({ field: body.field,
      succeed: () => resolve({ ok: true, data: { data: { values: [body.field] } } }),
      fail: () => resolve({ ok: false, status: 503, error: { message: '来源暂不可用' } }) })
    signal.addEventListener('abort', () => reject(signal.reason), { once: true })
  })
  return { calls, client }
}

function query(client, field, datasourceId = 1, signal = new AbortController().signal) {
  return requestDimensionValues(client, { metric: { datasourceId }, field, search: '' }, signal)
}

test('同一连接的八个候选查询依序发出，返回各自字段的候选值', async () => {
  const { client, calls } = fakeClient()
  const fields = Array.from({ length: 8 }, (_, i) => 'FIELD_' + i)
  const all = Promise.all(fields.map(field => query(client, field)))
  for (const [i, field] of fields.entries()) {
    await tick()
    assert.deepEqual(calls.map(c => c.field), fields.slice(0, i + 1))
    calls[i].succeed()
    assert.equal(calls[i].field, field)
  }
  assert.deepEqual((await all).map(item => item.values[0]), fields)
})

test('不同连接和不同客户端的候选查询可同时执行', async () => {
  const a = fakeClient(), b = fakeClient()
  const all = Promise.all([query(a.client, 'A', 1), query(a.client, 'B', 2), query(b.client, 'C', 1)])
  await tick()
  assert.deepEqual(a.calls.map(c => c.field), ['A','B'])
  assert.deepEqual(b.calls.map(c => c.field), ['C'])
  for (const call of [...a.calls, ...b.calls]) call.succeed()
  await all
})

test('取消等待中的查询能立即结束且不访问来源，取消活动查询后继续下一项', async () => {
  const { client, calls } = fakeClient()
  const active = new AbortController(), queued = new AbortController()
  const first = assert.rejects(query(client, 'A', 1, active.signal), { name: 'AbortError' })
  const second = assert.rejects(query(client, 'B', 1, queued.signal), { name: 'AbortError' })
  const last = query(client, 'C')
  await tick()
  queued.abort()
  await second
  assert.deepEqual(calls.map(c => c.field), ['A'])
  active.abort()
  await first
  await tick()
  assert.deepEqual(calls.map(c => c.field), ['A','C'])
  calls[1].succeed()
  assert.deepEqual((await last).values, ['C'])
})

test('一次查询失败不阻塞后续字段，失败字段可独立重试', async () => {
  const { client, calls } = fakeClient()
  const failure = assert.rejects(query(client, 'A'), /来源暂不可用/)
  const next = query(client, 'B')
  await tick()
  assert.equal(calls.length, 1)
  calls[0].fail()
  await failure
  const retry = query(client, 'A')
  await tick()
  assert.deepEqual(calls.map(c => c.field), ['A','B'])
  calls[1].succeed()
  assert.deepEqual((await next).values, ['B'])
  await tick()
  assert.deepEqual(calls.map(c => c.field), ['A','B','A'])
  calls[2].succeed()
  assert.deepEqual((await retry).values, ['A'])
})
