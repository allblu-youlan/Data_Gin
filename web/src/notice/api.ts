import { useEffect, useState } from 'react'
import type { WorkspaceApiClient, WorkspaceApiClientOptions } from '../appShell/WorkspaceRouter'

export async function noticeRequest(client: WorkspaceApiClient, path: string, options: WorkspaceApiClientOptions) {
  const response = await client('/v1/notice/' + path, {
    ...options, showResult: false, silentLoading: true, acceptSafeErrorMessage: true,
  })
  if (!response.ok) throw new Error(response.error?.message || '专机通知服务暂时不可用，请重试。')
  return response.data
}

export function failureMessage(error: unknown) {
  return error instanceof Error ? error.message : '操作失败，请重试。'
}

export function useNoticeData<T>(client: WorkspaceApiClient, path: string, parse: (value: unknown) => T, revision = 0) {
  const [state, setState] = useState<{ data?: T; error?: string }>({})
  const [attempt, setAttempt] = useState(0)
  useEffect(() => {
    const controller = new AbortController()
    const { signal } = controller
    setState({})
    noticeRequest(client, path, { method: 'GET', signal }).then(parse)
      .then(data => { if (!signal.aborted) setState({ data }) })
      .catch(error => { if (!signal.aborted) setState({ error: failureMessage(error) }) })
    return () => controller.abort()
  }, [client, path, parse, revision, attempt])
  return { ...state, retry: () => setAttempt(value => value + 1) }
}
