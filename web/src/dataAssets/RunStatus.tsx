import { useEffect, useState } from 'react'
import { Button, DataTable, Section } from '../ui'
import { query, useResource } from './api'
import { CursorPager, Notice } from './Common'
import type { Page } from './contracts'
import s from './assets.module.css'

export interface Run {
  id: string
  status: string
  kind: string
  scopeId: string
  errorMessage?: string
}
interface Item {
  id: string
  targetId: string
  type: string
  path?: string
  status: string
  readbackText?: string
  errorMessage?: string
  reason?: string
}
const statusName: Record<string, string> = {
  QUEUED: '等待处理',
  RUNNING: '执行中',
  SUCCEEDED: '成功',
  PARTIAL: '部分成功',
  FAILED: '失败',
  CONFLICT: '冲突',
  APPLIED: '写回成功',
  ALREADY_APPLIED: '读回一致',
  VERIFY_PENDING: '待核验',
}
export default function RunStatus({ id, done, close }: { id: string; done: () => void; close: () => void }) {
  const [rev, setRev] = useState(0),
    [cursors, setCursors] = useState([''])
  const { data, error } = useResource<Run>('/runs/' + id, rev)
  const items = useResource<Page<Item>>(
    '/runs/' + id + '/items' + query({ cursor: cursors[cursors.length - 1], limit: 25 }),
    rev,
  )
  const status = data?.status
  useEffect(() => {
    if (status === 'QUEUED' || status === 'RUNNING') {
      const t = window.setTimeout(() => setRev((x) => x + 1), 1500)
      return () => clearTimeout(t)
    }
    if (status) done()
  }, [status, done, rev])
  return (
    <Section title={'任务 ' + id} actions={<Button onClick={close}>关闭任务结果</Button>}>
      <div className={s.stack}>
        <div role="status">
          {statusName[status || ''] || status || '正在读取'} {data?.errorMessage}
        </div>
        <Notice error={error || items.error} retry={() => setRev(rev + 1)} />
        {items.data && (
          <>
            <DataTable minWidth={400}>
              <thead>
                <tr>
                  <th>对象</th>
                  <th>结果</th>
                  <th>回读值</th>
                  <th>原因</th>
                </tr>
              </thead>
              <tbody>
                {items.data.items?.map((r, i) => (
                  <tr key={r.id || i}>
                    <td>{r.path || r.type + ' ' + r.targetId}</td>
                    <td>{statusName[r.status] || r.status}</td>
                    <td>{r.readbackText ?? '—'}</td>
                    <td>{r.errorMessage || r.reason}</td>
                  </tr>
                ))}
              </tbody>
            </DataTable>
            <CursorPager
              page={cursors.length}
              next={items.data.nextCursor}
              previous={() => setCursors(cursors.slice(0, -1))}
              advance={(c) => setCursors([...cursors, c])}
            />
          </>
        )}
      </div>
    </Section>
  )
}
