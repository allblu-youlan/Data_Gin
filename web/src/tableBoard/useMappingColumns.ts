import { useEffect, useState } from 'react'
import { getReportResultTableSchema, type ReportCenterClient } from '../reportCenter/api'
import { getBojunColumns } from '../reportCenter/bojunApi'
import type { Mapping } from './types'

export type Column = { name: string; oracleType: string; id?: number; description?: string }
export const columnLabel = (column: Column) => [column.description, column.name, column.oracleType].filter(Boolean).join(' · ')

export function useMappingColumns(client: ReportCenterClient, metric?: Mapping, retry = 0) {
  const { datasourceId, owner, tableName, bojunTableId } = metric ?? {}
  const [state, setState] = useState<{ key: string; columns: Column[]; error: string }>()
  const key = JSON.stringify([datasourceId, owner, tableName, bojunTableId, retry])
  useEffect(() => {
    if (!datasourceId || !owner || !tableName) return
    const ac = new AbortController()
    async function load() {
      const columns: Column[] = []
      if (bojunTableId) {
        let after = ''
        do {
          const response = await getBojunColumns(client, datasourceId!, String(bojunTableId), { selectableOnly: true, after }, ac.signal)
          if (!response.ok) throw new Error(response.error)
          columns.push(...response.data.items.map(c => ({ name: c.dbName || c.name, oracleType: c.oracleType, description: c.description, id: c.id })))
          after = response.data.hasMore ? response.data.nextAfter : ''
        } while (after && !ac.signal.aborted)
      } else {
        const response = await getReportResultTableSchema(client, datasourceId!, { owner: owner!, name: tableName! }, ac.signal)
        if (!response.ok) throw new Error(response.error)
        columns.push(...response.data.columns)
      }
      if (!ac.signal.aborted) setState({ key, columns, error: '' })
    }
    void load().catch(e => {
      if (!ac.signal.aborted) setState({ key, columns: [], error: e instanceof Error ? e.message : '字段读取失败' })
    })
    return () => ac.abort()
  }, [client, datasourceId, owner, tableName, bojunTableId, key])
  const current = state?.key === key && state
  return { columns: current ? current.columns : [], error: current ? current.error : '', loading: !!tableName && !current }
}
