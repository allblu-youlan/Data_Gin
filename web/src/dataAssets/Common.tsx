import { useState } from 'react'
import { Button, Dialog } from '../ui'
import { AssetError, request, useAssets } from './api'
import type { Column, Draft, Meaning } from './contracts'
import s from './assets.module.css'

export function Notice({ error, retry }: { error?: string; retry?: () => void }) {
  return error ? (
    <div className={s.error} role="alert">
      {error} {retry && <Button onClick={retry}>重试</Button>}
    </div>
  ) : null
}
export function CursorPager({
  page,
  next,
  previous,
  advance,
}: {
  page: number
  next?: string
  previous: () => void
  advance: (cursor: string) => void
}) {
  return (
    <nav className={s.tools} aria-label="分页">
      <Button disabled={page < 2} onClick={previous}>
        上一页
      </Button>
      <span>第 {page} 页</span>
      <Button disabled={!next} onClick={() => next && advance(next)}>
        下一页
      </Button>
    </nav>
  )
}
export function MeaningEditor({
  tableId,
  scopeName,
  name,
  item,
  type = 'COLUMN',
  draft,
  onDraft,
  onSaved,
  close,
}: {
  tableId: string
  scopeName: string
  name: string
  item: Meaning
  type?: Draft['type']
  draft?: Draft
  onDraft?: (draft: Draft) => void
  onSaved: () => void
  close: () => void
}) {
  const { client } = useAssets()
  const [text, setText] = useState(draft?.text ?? item.effectiveText ?? '')
  const [baseline, setBaseline] = useState(draft?.version ?? item.version)
  const [latest, setLatest] = useState<Meaning | null>(null)
  const [error, setError] = useState(''),
    [busy, setBusy] = useState(false)
  async function submit(action: Draft['action']) {
    const change = { type, id: item.id, action, text, version: baseline }
    if (onDraft) {
      onDraft(change)
      close()
      return
    }
    setBusy(true)
    setError('')
    try {
      await request(client, `/tables/${tableId}/meanings`, 'PATCH', { items: [change] })
      onSaved()
      close()
    } catch (e) {
      setError((e as Error).message)
      if (e instanceof AssetError && e.status === 409) {
        try {
          setLatest(
            await request<Column>(
              client,
              type === 'COLUMN' ? `/tables/${tableId}/columns/${item.id}` : `/tables/${tableId}`,
            ),
          )
        } catch {
          setLatest(null)
        }
      }
    } finally {
      setBusy(false)
    }
  }
  return (
    <Dialog open title="编辑含义" description={scopeName + ' · ' + name} onClose={close} closeDisabled={busy}>
      <div className={s.form}>
        <p>修改将用于{type === 'COLUMN' ? '此字段的整列' : '整张表'}，在目录及所有业务系统中生效。</p>
        <label>
          Oracle 原注释<output>{item.sourceComment || '未填写'}</output>
        </label>
        <label>
          中文含义
          <textarea value={text} onChange={(e) => setText(e.target.value)} />
        </label>
        <Notice error={error} />
        {latest && (
          <div>
            当前释义为「{latest.effectiveText || '待补充'}」。
            <Button
              onClick={() => {
                setBaseline(latest.version)
                setLatest(null)
                setError('')
              }}
            >
              使用最新版本继续编辑
            </Button>
          </div>
        )}
        <div className={s.actions}>
          <Button disabled={busy} variant="primary" onClick={() => void submit('SET')}>
            {onDraft ? '保留草稿' : '保存修改'}
          </Button>
          <Button disabled={busy} onClick={() => void submit('FOLLOW')}>
            恢复跟随 Oracle
          </Button>
          {item.diffStatus === 'CONFLICT' && (
            <Button disabled={busy} onClick={() => void submit('KEEP_LOCAL')}>
              保留本地释义
            </Button>
          )}
        </div>
      </div>
    </Dialog>
  )
}
