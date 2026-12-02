import assert from 'node:assert/strict'
import { setImmediate as tick } from 'node:timers/promises'
import test from 'node:test'
import { requestDimensionValues, dimensionQueryIdentity, dimensionValuesView } from '../.test-dist/tableBoard/dimensionValues.js'
import { boardRequest } from '../.test-dist/tableBoard/api.js'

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

const requestCandidateValues = (client, datasourceId, body, signal) => requestDimensionValues(client, { metric: { datasourceId }, field: 'YEAR', search: '', ...body }, signal).then(result => result.values)

const success = (values = ['A']) => ({ ok: true, status: 200, data: { data: { values } } })
const busy = (seconds = 2) => ({ ok: false, status: 429, error: { kind: 'rate_limited', message: '繁忙', retryAfterSeconds: seconds } })
const signal = () => new AbortController().signal

test('same client and datasource run one candidate query at a time without merging responses', async () => {
  const releases = [], started = []
  let active = 0, maximum = 0
  const client = async (_path, options) => {
    started.push(options.body.field); maximum = Math.max(maximum, ++active)
    return new Promise(resolve => releases.push(() => { active--; resolve(success([options.body.field])) }))
  }
  const first = requestCandidateValues(client, 1, { field: 'YEAR' }, signal())
  const second = requestCandidateValues(client, 1, { field: 'MONTH' }, signal())
  await tick()
  const initiallyStarted = [...started]
  while (releases.length) { releases.shift()(); await tick() }
  assert.deepEqual(await Promise.all([first, second]), [['YEAR'], ['MONTH']])
  assert.deepEqual(initiallyStarted, ['YEAR'])
  assert.equal(maximum, 1)
})

test('different sources and clients do not block each other or share results', async () => {
  const releases = []
  const makeClient = name => async () => new Promise(resolve => releases.push(() => resolve(success([name]))))
  const firstClient = makeClient('one'), secondClient = makeClient('two')
  const jobs = [requestCandidateValues(firstClient, 1, {}, signal()), requestCandidateValues(firstClient, 2, {}, signal()), requestCandidateValues(secondClient, 1, {}, signal())]
  await tick()
  assert.equal(releases.length, 3)
  releases.forEach(release => release())
  assert.deepEqual(await Promise.all(jobs), [['one'], ['one'], ['two']])
})

test('candidate POST honors Retry-After and recovers after a busy response', async t => {
  t.mock.timers.enable({ apis: ['setTimeout'] })
  let calls = 0
  const result = requestCandidateValues(async () => ++calls === 1 ? busy() : success(), 1, {}, signal())
  const outcome = result.then(value => ({ value }), error => ({ error }))
  await tick(); assert.equal(calls, 1)
  t.mock.timers.tick(1999); await tick(); assert.equal(calls, 1)
  t.mock.timers.tick(1); await tick()
  assert.deepEqual(await outcome, { value: ['A'] })
  assert.equal(calls, 2)
})

test('busy retries stop after two extra attempts and do not wait past the bound', async t => {
  t.mock.timers.enable({ apis: ['setTimeout'] })
  let calls = 0
  const outcome = requestCandidateValues(async () => { calls++; return busy() }, 1, {}, signal()).catch(error => error)
  await tick(); t.mock.timers.tick(2000); await tick(); t.mock.timers.tick(2000); await tick()
  assert.equal((await outcome).status, 429)
  assert.equal(calls, 3)
  calls = 0
  await assert.rejects(requestCandidateValues(async () => { calls++; return busy(30) }, 1, {}, signal()), { status: 429 })
  assert.equal(calls, 1)
})

test('queued cancellation never sends a request and does not release another active request', async () => {
  let release, calls = 0
  const client = async () => { calls++; return calls === 1 ? new Promise(resolve => { release = () => resolve(success()) }) : success() }
  const first = requestCandidateValues(client, 1, {}, signal())
  const controller = new AbortController()
  let cancelledEarly = false
  const cancelled = requestCandidateValues(client, 1, {}, controller.signal).catch(error => { cancelledEarly = true; return error })
  const third = requestCandidateValues(client, 1, {}, signal())
  await tick(); controller.abort(); await tick()
  const callsBeforeRelease = calls
  assert.equal(cancelledEarly, true)
  release(); await Promise.all([first, third])
  assert.equal((await cancelled).name, 'AbortError')
  assert.equal(callsBeforeRelease, 1)
  assert.equal(calls, 2)
})

test('active cancellation does not free the lane until transport has stopped', async () => {
  let release, calls = 0
  const client = async () => { calls++; return calls === 1 ? new Promise(resolve => { release = () => resolve(success()) }) : success(['next']) }
  const controller = new AbortController()
  const first = requestCandidateValues(client, 1, {}, controller.signal).catch(error => error)
  const second = requestCandidateValues(client, 1, {}, signal())
  await tick(); controller.abort(); await tick()
  assert.equal((await first).name, 'AbortError')
  assert.equal(calls, 1)
  release(); assert.deepEqual(await second, ['next'])
  assert.equal(calls, 2)
})

test('backoff cancellation stops retries and lets the next candidate request run', async t => {
  t.mock.timers.enable({ apis: ['setTimeout'] })
  let calls = 0
  const client = async () => ++calls === 1 ? busy() : success(['next'])
  const controller = new AbortController()
  const cancelled = requestCandidateValues(client, 1, {}, controller.signal).catch(error => error)
  const next = requestCandidateValues(client, 1, {}, signal())
  await tick(); controller.abort(); await tick()
  assert.equal((await cancelled).name, 'AbortError')
  assert.deepEqual(await next, ['next'])
  t.mock.timers.tick(10000); await tick(); assert.equal(calls, 2)
})

test('non-busy failures and generic board POSTs are never replayed', async () => {
  for (const status of [401, 403, 409, 422, 503]) {
    let calls = 0
    await assert.rejects(requestCandidateValues(async () => { calls++; return { ok: false, status } }, 1, {}, signal()), { status })
    assert.equal(calls, 1)
  }
  let calls = 0
  await assert.rejects(boardRequest(async () => { calls++; return busy() }, '/preview', 'POST', {}), { status: 429 })
  assert.equal(calls, 1)
})

test('same-query retries retain successful candidates while changed query and client are isolated', () => {
  const client = async () => success(), other = async () => success()
  const metric = { id: 'gmv', datasourceId: 1, owner: 'OPS', tableName: 'SALES', dimensions: ['YEAR'], filters: [{ field: 'STATUS', op: 'EQ', value: 'paid' }] }
  const parameters = [{ id: 'year', metricId: 'gmv', field: 'YEAR', value: '2025' }]
  const key = dimensionQueryIdentity(metric, 'YEAR', '', parameters, [metric])
  const previous = { client, identity: key, attempt: 0, items: ['2025'], error: '' }
  assert.deepEqual(dimensionValuesView(previous, client, key, 1), { items: ['2025'], error: '', loading: true })
  for (const changed of [
    dimensionQueryIdentity({ ...metric, datasourceId: 2 }, 'YEAR', '', parameters, [metric]),
    dimensionQueryIdentity(metric, 'MONTH', '', parameters, [metric]),
    dimensionQueryIdentity(metric, 'YEAR', '2026', parameters, [metric]),
    dimensionQueryIdentity(metric, 'YEAR', '', [{ ...parameters[0], value: '2026' }], [metric]),
    dimensionQueryIdentity({ ...metric, filters: [] }, 'YEAR', '', parameters, [metric]),
  ]) assert.deepEqual(dimensionValuesView(previous, client, changed, 1).items, [])
  assert.deepEqual(dimensionValuesView(previous, other, key, 1).items, [])
  const independent = value => dimensionQueryIdentity(metric, 'YEAR', '', [{ ...parameters[0], value }], [metric], true)
  assert.equal(independent('2025'), independent('2026'))
})
