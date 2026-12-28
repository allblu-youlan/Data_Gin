import assert from 'node:assert/strict'
import test from 'node:test'
import { setImmediate } from 'node:timers/promises'
import { uploadExcelChunks } from '../.test-dist/excelPages/excelUploadChunks.js'

const success = { ok: true, status: 200, data: {} }
const error = (status, kind, message) => ({ ok: false, status, data: {}, error: { kind, message } })

function deferred() {
  let resolve
  const promise = new Promise(done => { resolve = done })
  return { promise, resolve }
}

test('caps requests in flight at three and counts completed chunks out of order', async t => {
  const requests = Array.from({ length: 4 }, deferred)
  t.after(() => requests.forEach(request => request.resolve(success)))
  const started = []
  const progress = []
  const upload = uploadExcelChunks(requests.length, 9, index => {
    started.push(index)
    return requests[index].promise
  }, completed => progress.push(completed))

  assert.deepEqual(started, [0, 1, 2])
  requests[2].resolve(success)
  await setImmediate()
  assert.deepEqual(started, [0, 1, 2, 3])
  assert.deepEqual(progress, [1])

  requests[3].resolve(success)
  requests[1].resolve(success)
  requests[0].resolve(success)
  await upload
  assert.deepEqual(progress, [1, 2, 3, 4])
})

test('uses serial requests when the server omits the chunk concurrency capability', async t => {
  const first = deferred()
  t.after(() => first.resolve(success))
  const started = []
  const upload = uploadExcelChunks(2, undefined, index => {
    started.push(index)
    return index === 0 ? first.promise : Promise.resolve(success)
  }, () => {})

  assert.deepEqual(started, [0])
  first.resolve(success)
  await upload
  assert.deepEqual(started, [0, 1])
})

test('stops scheduling on a terminal failure and waits for requests in flight', async t => {
  const pending = deferred()
  t.after(() => pending.resolve(success))
  const started = []
  const upload = uploadExcelChunks(3, 2, index => {
    started.push(index)
    return index === 0 ? pending.promise : Promise.resolve(error(403, 'forbidden', '没有执行权限'))
  }, () => {})
  let settled = false
  void upload.then(() => { settled = true }, () => { settled = true })
  await setImmediate()
  assert.equal(settled, false)
  assert.deepEqual(started, [0, 1])

  pending.resolve(success)
  await assert.rejects(upload, /没有执行权限/)
  assert.deepEqual(started, [0, 1])
})

test('retries the same chunk once for a transient response and reports one success', async () => {
  const sent = []
  const progress = []
  await uploadExcelChunks(1, 3, async index => {
    sent.push(index)
    return sent.length === 1 ? error(0, 'timeout', '请求超时') : success
  }, completed => progress.push(completed))
  assert.deepEqual(sent, [0, 0])
  assert.deepEqual(progress, [1])
})

test('does not retry persistent gateway failures more than once or replay legacy saves', async () => {
  for (const [capability, expectedAttempts] of [[3, 2], [undefined, 1]]) {
    let attempts = 0
    await assert.rejects(uploadExcelChunks(1, capability, async () => {
      attempts++
      return error(503, 'server', '服务暂时不可用')
    }, () => {}), /服务暂时不可用/)
    assert.equal(attempts, expectedAttempts)
  }
})
