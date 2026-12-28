import type { ClientResponse } from '../api/client'

const maxExcelChunkConcurrency = 3
const excelChunkRetryDelayMs = 250

function canRetryExcelChunk(response: ClientResponse) {
  return !response.ok && (
    response.error?.kind === 'network'
    || response.error?.kind === 'timeout'
    || [502, 503, 504].includes(response.status)
  )
}

export async function uploadExcelChunks(
  totalChunks: number,
  chunkConcurrency: number | undefined,
  sendChunk: (index: number) => Promise<ClientResponse>,
  reportProgress: (completed: number) => void,
) {
  const workers = typeof chunkConcurrency === 'number' && Number.isInteger(chunkConcurrency) && chunkConcurrency > 0
    ? Math.min(chunkConcurrency, maxExcelChunkConcurrency)
    : undefined
  let nextIndex = 0
  let completed = 0
  let failure: { reason: unknown } | undefined

  async function sendAvailableChunks() {
    while (!failure && nextIndex < totalChunks) {
      const index = nextIndex++
      try {
        let result = await sendChunk(index)
        if (workers !== undefined && canRetryExcelChunk(result) && !failure) {
          await new Promise<void>(resolve => globalThis.setTimeout(resolve, excelChunkRetryDelayMs))
          if (failure) return
          result = await sendChunk(index)
        }
        if (!result.ok) throw new Error(result.error?.message || `上传分片 ${index + 1} 失败`)
        reportProgress(++completed)
      } catch (reason) {
        failure ??= { reason }
      }
    }
  }

  await Promise.all(Array.from({ length: Math.min(workers ?? 1, totalChunks) }, sendAvailableChunks))
  if (failure) throw failure.reason
}
