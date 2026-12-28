import { useEffect, useState } from 'react'
import type { ExcelPageClient } from './useExcelUploads'

type Catalog<T> = { path: string; contextKey: string | null; items: T[] }
type CatalogOutcome = { path: string; contextKey: string | null; error: string }

export function useOracleImportCatalog<T>(client: ExcelPageClient, path: string | null, parse: (payload: unknown) => T[], failureMessage: string, refreshVersion = 0, contextKey: string | null = path) {
 const [result, setResult] = useState<Catalog<T> | null>(null)
 const [outcome, setOutcome] = useState<CatalogOutcome | null>(null)
 const [attempt, setAttempt] = useState(0)

 useEffect(() => {
  if (!path) return
  const controller = new AbortController()
  setOutcome(null)
  // Keep one successful page in this catalog context while the next query loads.
  // Field catalogs default to the full path, so another table never reuses them.
  const timer = window.setTimeout(async () => {
   try {
    const response = await client(path, { method: 'GET', signal: controller.signal, retry: false, showResult: false, silentLoading: true, acceptSafeErrorMessage: true })
    if (controller.signal.aborted) return
    if (!response.ok) throw new Error(response.error?.message || failureMessage)
    setResult({ path, contextKey, items: parse(response.data) })
    setOutcome({ path, contextKey, error: '' })
   } catch (cause) {
    if (!controller.signal.aborted) setOutcome({ path, contextKey, error: cause instanceof Error ? cause.message : failureMessage })
   }
  }, 300)
  return () => { window.clearTimeout(timer); controller.abort() }
 }, [attempt, client, contextKey, failureMessage, parse, path, refreshVersion])

 const available = result?.contextKey === contextKey ? result : null
 const current = outcome?.contextKey === contextKey && (!path || outcome.path === path) ? outcome : null
 function retry() { setOutcome(null); setAttempt(value => value + 1) }
 return { items: available?.items ?? [], error: current?.error ?? '', loading: Boolean(path && !current), stale: Boolean(path && available && available.path !== path), retry }
}
