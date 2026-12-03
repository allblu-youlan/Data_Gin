import { Fragment, useLayoutEffect, useRef, useState } from 'react'
import { Button, DataTable, Dialog, PageHeader, Section } from '../ui'
import { useAssets, useResource } from './api'
import { CursorPager, MeaningEditor, Notice } from './Common'
import { changeListCriteria, detailFrame, followFrame, frameRequest, movePage, searchFrame } from './contracts'
import SortFields from './SortFields'
import type { SortField, Column, Frame, Link, Member, RecordPage, Row, System } from './contracts'
import s from './assets.module.css'

export default function Records({ system, member, close }: { system: System; member: Member; close: () => void }) {
  const { permissions } = useAssets()
  const [frames, setFrames] = useState<Frame[]>(() => [searchFrame(system.id, member)])
  const [sortDraft, setSortDraft] = useState<SortField[] | null>(null)
  const [revision, setRevision] = useState(0)
  const [editing, setEditing] = useState<Column | null>(null)
  const [filterCol, setFilterCol] = useState(''),
    [value, setValue] = useState('')
  const frame = frames[frames.length - 1]
  const { data, error } = useResource<RecordPage>(frame.path, revision, frameRequest(frame))
  const container = useRef<HTMLDivElement>(null)
  const backTo = useRef<Frame | null>(null)
  useLayoutEffect(() => {
    if (!data || !backTo.current) return
    const selected = container.current?.querySelector<HTMLElement>('tr[aria-selected=true] button')
    selected?.focus({ preventScroll: true })
    window.scrollTo(0, backTo.current.top ?? 0)
    backTo.current = null
  }, [data])
  const updateFrame = (f: Frame) => setFrames((arr) => [...arr.slice(0, -1), f])
  function push(f: Frame, row: Row) {
    const id = JSON.stringify(data?.columns.filter((c) => c.isKey).map((c) => row.values[c.id]))
    setFrames([...frames.slice(0, -1), { ...frame, selected: id, top: window.scrollY }, f])
  }
  function back(i: number) {
    if (i < 0) {
      close()
      return
    }
    backTo.current = frames[i]
    setEditing(null)
    setFrames(frames.slice(0, i + 1))
    const prior = frames[i].body.filters as { columnId: string; value: string }[] | undefined
    setFilterCol(prior?.[0]?.columnId || '')
    setValue(prior?.[0]?.value || '')
  }
  function follow(row: Row, link: Link) {
    push(followFrame(system.id, row, link), row)
  }
  function detail(row: Row) {
    if (!data) return
    const keys = data.columns.filter((c) => c.isKey).map((c) => row.values[c.id])
    push(detailFrame(system.id, data.memberId, row, keys.join(' / ') || '记录详情'), row)
  }
  function heading(col: Column) {
    return (
      <>
        {col.effectiveText || col.columnName}
        <span className={s.detailName}>{col.columnName}</span>
        {permissions.includes('asset.manage') && (
          <button
            type="button"
            aria-label={col.columnName + ' 编辑含义'}
            className={s.edit}
            onClick={() => setEditing(col)}
          >
            编辑含义
          </button>
        )}
      </>
    )
  }
  function cell(row: Row, col: Column) {
    if (!(col.id in row.values)) return '—'
    const v = row.values[col.id]
    if (v === null) return <span className={s.muted}>空值</span>
    const links = row.links?.filter((l) => l.direction === 'forward' && l.columnId === col.id) || []
    if (data?.kind === 'list' && col.isKey && row.rowRef)
      return (
        <button type="button" className={s.link} onClick={() => detail(row)}>
          {v}
        </button>
      )
    if (!links.length) return v
    return links.map((l) => (
      <button type="button" className={s.link} key={l.relationId} title={l.name} onClick={() => follow(row, l)}>
        {v}
        {links.length > 1 ? ' · ' + l.name : ''}
      </button>
    ))
  }
  const row = data?.items?.[0]
  return (
    <>
      <nav className={s.crumbs} aria-label="记录浏览路径">
        <button className={s.link} onClick={close}>
          {system.name}
        </button>
        {frames.map((f, i) => (
          <Fragment key={i}>
            <span>/</span>
            {i === frames.length - 1 ? (
              <strong>{f.label}</strong>
            ) : (
              <button className={s.link} onClick={() => back(i)}>
                {f.label}
              </button>
            )}
          </Fragment>
        ))}
      </nav>
      <PageHeader
        title={frame.label}
        description={data && data.owner + '.' + data.tableName}
        actions={
          <div className={s.actions}>
            <Button onClick={() => setRevision(revision + 1)}>刷新记录</Button>
            <Button onClick={() => back(frames.length - 2)}>返回上一级</Button>
          </div>
        }
      />
      <Notice error={error} retry={() => setRevision(revision + 1)} />
      {!data && !error && <p role="status">读取记录中…</p>}
      {data && (
        <Section>
          {frame.path.endsWith('/rows/search') && (
            <form
              className={s.tools}
              onSubmit={(e) => {
                e.preventDefault()
                updateFrame(
                  changeListCriteria(frame, { filters: filterCol && value ? [{ columnId: filterCol, value }] : [] }),
                )
              }}
            >
              <select aria-label="筛选字段" value={filterCol} onChange={(e) => setFilterCol(e.target.value)}>
                <option value="">选择字段</option>
                {data.columns.map((c) => (
                  <option key={c.id} value={c.id}>
                    {c.effectiveText || c.columnName}
                  </option>
                ))}
              </select>
              <input
                aria-label="筛选值"
                value={value}
                onChange={(e) => setValue(e.target.value)}
                placeholder="精确匹配"
              />
              <Button type="submit">查询</Button>
            </form>
          )}
          {data.kind === 'list' && (
            <div className={s.tools}>
              <Button onClick={() => setSortDraft((frame.body.sort as SortField[] | undefined) ?? [])}>设置排序</Button>
              {(data.sort || []).map((f, i) => (
                <small className={s.muted} key={f.columnId}>
                  {i + 1}. {data.columns.find((c) => c.id === f.columnId)?.columnName}{' '}
                  {f.direction === 'ASC' ? '升序' : '降序'}
                </small>
              ))}
            </div>
          )}
          {sortDraft !== null && (
            <Dialog open title="记录排序" onClose={() => setSortDraft(null)}>
              <div className={s.form}>
                <SortFields title="按优先级排序" columns={data.columns} sort={sortDraft} change={setSortDraft} />
                <div className={s.actions}>
                  <Button
                    variant="primary"
                    onClick={() => {
                      updateFrame(changeListCriteria(frame, { sort: sortDraft.length ? sortDraft : undefined }))
                      setSortDraft(null)
                    }}
                  >
                    应用排序
                  </Button>
                  <Button
                    onClick={() => {
                      updateFrame(changeListCriteria(frame, { sort: undefined }))
                      setSortDraft(null)
                    }}
                  >
                    恢复成员表默认排序
                  </Button>
                </div>
              </div>
            </Dialog>
          )}
          {!row ? (
            <p>无可查看记录</p>
          ) : data.kind === 'record' ? (
            <>
              <dl className={s.details}>
                {data.columns
                  .filter((c) => c.id in row.values)
                  .map((c) => (
                    <Fragment key={c.id}>
                      <dt>{heading(c)}</dt>
                      <dd>{cell(row, c)}</dd>
                    </Fragment>
                  ))}
              </dl>
              <div className={s.actions}>
                {row.links
                  ?.filter((l) => l.direction === 'reverse')
                  .map((l) => (
                    <Button key={l.relationId} onClick={() => follow(row, l)}>
                      {l.name}
                    </Button>
                  ))}
              </div>
            </>
          ) : (
            <div ref={container}>
              <DataTable>
                <thead>
                  <tr>
                    {data.columns.map((c) => (
                      <th key={c.id}>{heading(c)}</th>
                    ))}
                    <th>记录</th>
                  </tr>
                </thead>
                <tbody>
                  {data.items.map((r, i) => {
                    const selected =
                      JSON.stringify(data.columns.filter((c) => c.isKey).map((c) => r.values[c.id])) === frame.selected
                    return (
                      <tr key={r.rowRef || i} aria-selected={selected} className={selected ? s.selected : ''}>
                        {data.columns.map((c) => (
                          <td key={c.id}>{cell(r, c)}</td>
                        ))}
                        <td>
                          {r.rowRef && (
                            <button className={s.link} onClick={() => detail(r)}>
                              查看详情
                            </button>
                          )}
                        </td>
                      </tr>
                    )
                  })}
                </tbody>
              </DataTable>
            </div>
          )}
          {data.kind === 'list' && (
            <CursorPager
              page={frame.page}
              next={data.nextCursor}
              previous={() => updateFrame(movePage(frame))}
              advance={(cursor) => updateFrame(movePage(frame, cursor))}
            />
          )}
        </Section>
      )}
      {editing && data && (
        <MeaningEditor
          item={editing}
          name={editing.columnName}
          scopeName={data.owner + '.' + data.tableName}
          tableId={data.tableId}
          onSaved={() => setRevision(revision + 1)}
          close={() => setEditing(null)}
        />
      )}
    </>
  )
}
