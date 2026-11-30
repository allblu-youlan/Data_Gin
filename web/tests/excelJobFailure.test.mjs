import assert from 'node:assert/strict'
import test from 'node:test'
import { latestExcelJobFailureMessage } from '../.test-dist/excelPages/excelJobFailure.js'

const duplicateHeader = { code: 'IMPORT_INPUT_INVALID', reason: 'Excel 表头重复', step_index: 1, step_name: '导入汇总表', file: 'source_001.xlsx', sheet: 'Sheet1', row: 1, header: '日期' }
const log = (id, failure = duplicateHeader, jobID = 201) => ({ id, job_id: jobID, failure })

test('shows the latest failure cause and actionable Excel location for the selected job', () => {
  const result = latestExcelJobFailureMessage([log(1, { ...duplicateHeader, reason: '旧原因' }), log(8, duplicateHeader, 202), log(3)], 201)
  for (const part of ['Excel 表头重复', 'IMPORT_INPUT_INVALID', '第 1 步', '导入汇总表', 'source_001.xlsx', 'Sheet1', '第 1 行', '表头 日期']) assert.ok(result.includes(part), result)
  assert.ok(!result.includes('旧原因'))
})

test('shows a batch range without claiming its first row is the exact failing row', () => {
  const result = latestExcelJobFailureMessage([log(1, { code: 'ORA-01400', reason: 'Oracle 必填字段为空，请检查字段映射和单元格', file: 'source_001.xlsx', sheet: 'Sheet1', row: 2, end_file: 'source_001.xlsx', end_sheet: 'Sheet1', end_row: 1001, field: 'ID' })], 201)
  for (const part of ['ORA-01400', '字段 ID', '批次范围', '第 2 行', '第 1001 行']) assert.ok(result.includes(part), result)
})

test('ignores legacy raw detail and does not fall back to older failures when latest is malformed', () => {
  assert.equal(latestExcelJobFailureMessage([{ id: 1, job_id: 201, message: 'private error', detail_json: JSON.stringify({ failure: duplicateHeader }) }], 201), null)
  for (const value of [null, [], {}, { ...duplicateHeader, reason: 1 }, { ...duplicateHeader, row: -1 }, { ...duplicateHeader, code: 'raw SQL' }]) {
    assert.equal(latestExcelJobFailureMessage([log(1), log(2, value)], 201), null)
  }
})
