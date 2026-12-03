import { useEffect, useState } from 'react'
import { Button, DataTable, Dialog, Section } from '../ui'
import { query, request, useAssets, useResource } from './api'
import { CursorPager, Notice } from './Common'
import type { Page } from './contracts'
import s from './assets.module.css'

export interface Run {
  id: string
  status: string
  kind: string
  tableId?: string
  errorCode?: string
  scopeId: string
  errorMessage?: string
}
interface Item {
  id: string
  targetId: string
  type: string
  path?: string
  status: string
  oldText?: string
  targetText?: string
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
export default function RunStatus({
  id,
  done,
  close,
  openRun,
}: {
  id: string
  done: () => void
  close: () => void
  openRun: (id: string) => void
}) {
  const [rev, setRev] = useState(0),
    [cursors, setCursors] = useState([''])
  const { data, error } = useResource<Run>('/runs/' + id, rev)
  const items = useResource<Page<Item>>(
    '/runs/' + id + '/items' + query({ cursor: cursors[cursors.length - 1], limit: 25 }),
    rev,
  )
  const { client, permissions } = useAssets()
  const [confirm, setConfirm] = useState(false),
    [busy, setBusy] = useState(false),
    [actionError, setActionError] = useState('')
  const [selected, setSelected] = useState<string[]>([])
  const canRetryWrite =
    data?.kind === 'WRITEBACK' &&
    (data.status === 'FAILED' || data.status === 'PARTIAL') &&
    permissions.includes('asset.writeback')
  const canRetryPull = data?.kind === 'PULL' && data.status === 'FAILED' && permissions.includes('asset.manage')
  const canConfirm =
    canRetryPull &&
    !data?.tableId &&
    permissions.includes('asset.admin') &&
    data?.errorCode==='EMPTY_REVIEW'
  async function rerun(confirmEmpty = false) {
    setBusy(true)
    setActionError('')
    try {
      const path = confirmEmpty ? '/pull-runs' : '/runs/' + id + '/retry'
      const body = confirmEmpty ? { scopeId: data?.scopeId, confirmEmpty: true } : { itemIds: selected }
      const next = await request<{ runId: string }>(client, path, 'POST', { ...body, requestKey: crypto.randomUUID() })
      openRun(next.runId)
    } catch (e) {
      setActionError((e as Error).message)
    } finally {
      setBusy(false)
    }
  }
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
        <div className={s.actions}>
          {canRetryPull && (
            <Button disabled={busy} onClick={() => void rerun()}>
              重新采集
            </Button>
          )}
          {canRetryWrite && (
            <Button disabled={busy || !selected.length} onClick={() => void rerun()}>
              重试所选失败项
            </Button>
          )}
          {canConfirm && <Button onClick={() => setConfirm(true)}>复核空范围</Button>}
        </div>
        {confirm && (
          <Dialog open title="确认发布空范围" onClose={() => setConfirm(false)} closeDisabled={busy}>
            <p>
              请先核实范围 {data?.scopeId} 的 OWNER 和源账号权限。重新采集仍为空时，上次目录中的表和字段将标记为未发现。
            </p>
            <Notice error={actionError} />
            <Button variant="danger" disabled={busy} onClick={() => void rerun(true)}>
              已核实，发布空范围
            </Button>
          </Dialog>
        )}
        <Notice error={actionError || error || items.error} retry={() => setRev(rev + 1)} />
        {items.data && (
          <>
            <DataTable minWidth={400}>
              <thead>
                <tr>
                  <th>对象</th>
                  <th>结果</th>
                  <th>原注释</th>
                  <th>拟写入</th>
                  <th>回读值</th>
                  <th>原因</th>
                </tr>
              </thead>
              <tbody>
                {items.data.items?.map((r, i) => (
                  <tr key={r.id || i}>
                    <td>
                      {canRetryWrite && r.status === 'FAILED' && (
                        <input
                          type="checkbox"
                          aria-label={'重试 ' + (r.path || r.targetId)}
                          checked={selected.includes(r.id)}
                          onChange={(e) =>
                            setSelected(e.target.checked ? [...selected, r.id] : selected.filter((id) => id !== r.id))
                          }
                        />
                      )}{' '}
                      {r.path || r.type + ' ' + r.targetId}
                    </td>
                    <td>{statusName[r.status] || r.status}</td>
                    <td>{r.oldText ?? '—'}</td>
                    <td>{r.targetText ?? '—'}</td>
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
