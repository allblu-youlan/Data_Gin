import { createContext, useContext, useEffect, useState } from 'react'
import type { HTTPMethod } from '../api/client'
import type { WorkspaceApiClient } from '../appShell/WorkspaceRouter'
import type { Page } from './contracts'

export const AssetContext = createContext<{ client: WorkspaceApiClient; permissions: string[]; refreshVersion: number } | null>(null)
export function useAssets() {
  const context = useContext(AssetContext)
  if (!context) throw Error('缺少资产工作区')
  return context
}
export class AssetError extends Error {
  constructor(
    public status: number,
    message: string,
  ) {
    super(message)
  }
}
export async function request<T>(
  client: WorkspaceApiClient,
  path: string,
  method: HTTPMethod = 'GET',
  body?: unknown,
  signal?: AbortSignal,
): Promise<T> {
  const response = await client('/v1/data-assets' + path, {
    method,
    body,
    signal,
    acceptSafeErrorMessage: true,
    silentLoading: true,
    showResult: false,
  })
  if (!response.ok) throw new AssetError(response.status, response.error?.message || '请求失败，请重试')
  return (response.data as { data: T }).data
}
export function useResource<T>(path: string, revision = 0, body?: unknown) {
  const { client, refreshVersion } = useAssets()
  const json = JSON.stringify(body)
  const key = JSON.stringify([path, json])
  const [state, set] = useState<{ key: string; data?: T; error?: string; status?: number }>({ key: '' })
  useEffect(() => {
    if (!path) return
    const ctl = new AbortController()
    request<T>(client, path, json ? 'POST' : 'GET', json ? JSON.parse(json) : undefined, ctl.signal)
      .then((data) => {
        if (!ctl.signal.aborted) set({ key, data })
      })
      .catch((e: AssetError) => {
        if (!ctl.signal.aborted) set(previous => ({ key, data: previous.key === key && (e.status >= 500 || !e.status) ? previous.data : undefined, error: e.message, status: e.status }))
      })
    return () => ctl.abort()
  }, [path, client, key, json, revision, refreshVersion])
  return state.key === key ? state : { key }
}
export function query(params: Record<string, string | number | boolean | undefined>) {
  const q = new URLSearchParams()
  Object.entries(params).forEach(([k, v]) => {
    if (v !== undefined && v !== '') q.set(k, String(v))
  })
  return '?' + q.toString()
}
export async function listAll<T>(client: WorkspaceApiClient, path: string, signal?: AbortSignal) {
  const items: T[] = []
  let cursor = '',
    generation: number | undefined
  const seen = new Set<string>()
  do {
    const page: Page<T> = await request(
      client,
      path + query({ limit: 100, cursor, generation }),
      'GET',
      undefined,
      signal,
    )
    items.push(...page.items)
    generation = page.generation
    cursor = page.nextCursor || ''
    if (cursor && seen.has(cursor)) throw Error('目录分页游标重复，请刷新')
    seen.add(cursor)
  } while (cursor)
  return items
}

export function useCollection<T>(path: string, revision = 0) {
  const { client, refreshVersion } = useAssets()
  const key = path
  const [state, set] = useState<{ key: string; items: T[]; error?: string }>({ key: '', items: [] })
  useEffect(() => {
    if (!path) return
    const ctl = new AbortController()
    listAll<T>(client, path, ctl.signal)
      .then((items) => {
        if (!ctl.signal.aborted) set({ key, items })
      })
      .catch((e) => {
        if (!ctl.signal.aborted) set(previous => ({ key, items: previous.key === key && (e.status >= 500 || !e.status) ? previous.items : [], error: e.message }))
      })
    return () => ctl.abort()
  }, [key, client, path, revision, refreshVersion])
  return state.key === key ? state : { items: [], error: undefined }
}
