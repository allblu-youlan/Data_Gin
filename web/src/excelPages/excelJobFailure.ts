export type ExcelJobFailure = {
  code: string
  reason: string
  stage?: string
  step_index?: number
  step_name?: string
  file?: string
  sheet?: string
  row?: number
  end_file?: string
  end_sheet?: string
  end_row?: number
  field?: string
  header?: string
}

function record(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
}

export function latestExcelJobFailureMessage(logs: unknown[], jobID: number): string | null {
  let latest: Record<string, unknown> | undefined
  for (const log of logs) {
    if (!record(log) || log.job_id !== jobID || typeof log.id !== 'number' || !Number.isSafeInteger(log.id) || !('failure' in log)) continue
    if (!latest || log.id > Number(latest.id)) latest = log
  }
  const failure = latest?.failure
  if (!record(failure) || typeof failure.code !== 'string' || typeof failure.reason !== 'string' || !failure.reason.trim()) return null
  if (!/^(UNCLASSIFIED|IMPORT_INPUT_INVALID|TIMEOUT|CANCELED|ORA-\d{5})$/.test(failure.code)) return null
  for (const key of ['step_index', 'row', 'end_row']) {
    if (failure[key] !== undefined && (typeof failure[key] !== 'number' || !Number.isSafeInteger(failure[key]) || Number(failure[key]) < 0)) return null
  }
  for (const key of ['step_name', 'file', 'sheet', 'end_file', 'end_sheet', 'field', 'header']) {
    if (failure[key] !== undefined && typeof failure[key] !== 'string') return null
  }
  const safe = failure as ExcelJobFailure
  const parts = [`${safe.reason}（${safe.code}）`]
  if (safe.step_index) parts.push(`第 ${safe.step_index} 步${safe.step_name ? `「${safe.step_name}」` : ''}`)
  const location = (file?: string, sheet?: string, row?: number) => [file && `文件 ${file}`, sheet && `工作表 ${sheet}`, row && `第 ${row} 行`].filter(Boolean).join('，')
  const start = location(safe.file, safe.sheet, safe.row)
  if (safe.end_row) {
    parts.push(`批次范围：${start} 至 ${location(safe.end_file || safe.file, safe.end_sheet || safe.sheet, safe.end_row)}`)
  } else if (start) {
    parts.push(start)
  }
  if (safe.field) parts.push(`字段 ${safe.field}`)
  if (safe.header) parts.push(`表头 ${safe.header}`)
  return parts.join('；')
}
