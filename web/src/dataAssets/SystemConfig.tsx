import { useState } from 'react'
import { Button, Dialog } from '../ui'
import { useCollection, request, useAssets } from './api'
import { Notice } from './Common'
import type { AssetTable, Column, Member, Page, Pair, Relation, System } from './contracts'
import s from './assets.module.css'
import SortFields from './SortFields'

function ColumnsPicker({
  columns,
  ids,
  onChange,
  title,
}: {
  columns: Column[]
  ids: string[]
  onChange: (ids: string[]) => void
  title: string
}) {
  return (
    <fieldset>
      <legend>{title}</legend>
      <ol>
        {ids.map((id) => (
          <li key={id}>
            {columns.find((c) => c.id === id)?.columnName || id} · {id}{' '}
            <button className={s.edit} type="button" onClick={() => onChange(ids.filter((i) => i !== id))}>
              移除
            </button>
          </li>
        ))}
      </ol>
      <select aria-label={'添加' + title} value="" onChange={(e) => onChange([...ids, e.target.value])}>
        <option value="">添加字段</option>
        {columns
          .filter((c) => !ids.includes(c.id))
          .map((c) => (
            <option key={c.id} value={c.id}>
              {c.columnName} · {c.id}
            </option>
          ))}
      </select>
    </fieldset>
  )
}
export type ConfigMode =
  | { kind: 'system'; system?: System }
  | { kind: 'member'; member?: Member }
  | { kind: 'relation'; relation?: Relation }
export default function SystemConfig({
  mode,
  systemId,
  members,
  close,
  saved,
}: {
  mode: ConfigMode
  systemId: string
  members: Member[]
  close: () => void
  saved: () => void
}) {
  const { client } = useAssets()
  const system = mode.kind === 'system' ? mode.system : undefined
  const member = mode.kind === 'member' ? mode.member : undefined
  const relation = mode.kind === 'relation' ? mode.relation : undefined
  const [name, setName] = useState(system?.name ?? member?.displayName ?? relation?.name ?? '')
  const [code, setCode] = useState(system?.systemCode ?? ''),
    [enabled, setEnabled] = useState(
      system?.enabled ?? member?.browseEnabled ?? (relation ? relation.status === 'ACTIVE' : true),
    )
  const [tableId, setTable] = useState(member?.tableId ?? ''),
    [keys, setKeys] = useState(member?.rowKey || []),
    [display, setDisplay] = useState(member?.displayColumns || [])
  const [sort, setSort] = useState(member?.sort || [])
  const [from, setFrom] = useState(relation?.fromMemberId || ''),
    [to, setTo] = useState(relation?.toMemberId || '')
  const [reverse, setReverse] = useState(relation?.reverseName || ''),
    [pairs, setPairs] = useState<Pair[]>(relation?.pairs?.slice() || [])
  const [error, setError] = useState(''),
    [busy, setBusy] = useState(false)
  const tables = useCollection<AssetTable>(mode.kind === 'member' ? '/tables' : '')
  const colPath = (id?: string) => (id ? `/tables/${id}/columns` : '')
  const cols = useCollection<Column>(colPath(tableId))
  const fromCols = useCollection<Column>(colPath(members.find((m) => m.id === from)?.tableId))
  const toCols = useCollection<Column>(colPath(members.find((m) => m.id === to)?.tableId))
  const [fkList, setFKList] = useState<Relation[]>([])
  async function loadFK() {
    try {
      const pg = await request<Page<Relation>>(client, `/systems/${systemId}/relation-candidates`)
      setFKList(pg.items)
      if (!pg.items.length) setError('无可用的外键候选关系')
    } catch (e) {
      setError((e as Error).message)
    }
  }
  const [fk, setFK] = useState<Relation | undefined>(relation?.origin === 'ORACLE_FK' ? relation : undefined)
  function applyFK(r: Relation) {
    setFK(r)
    setFrom(r.fromMemberId)
    setTo(r.toMemberId)
    setPairs(r.pairs)
    setName(r.name)
    setReverse(r.reverseName || '')
  }
  async function save() {
    let path: string, body: unknown, id: string | undefined
    switch (mode.kind) {
      case 'system':
        path = '/systems'
        id = system?.id
        body = { name, systemCode: code, enabled, version: system?.version }
        break
      case 'member':
        path = `/systems/${systemId}/members`
        id = member?.id
        body = {
          tableId,
          displayName: name,
          browseEnabled: enabled,
          rowKey: keys,
          displayColumns: display,
          sort,
          version: member?.version,
        }
        break
      case 'relation':
        path = `/systems/${systemId}/relations`
        id = relation?.id
        body = {
          name,
          fromMemberId: from,
          toMemberId: to,
          reverseName: reverse,
          status: enabled ? 'ACTIVE' : 'DISABLED',
          origin: fk ? 'ORACLE_FK' : 'MANUAL',
          constraintId: fk?.constraintId,
          pairs,
          version: relation?.version,
        }
        break
    }
    setBusy(true)
    setError('')
    try {
      await request(client, path + (id ? '/' + id : ''), id ? 'PATCH' : 'POST', body)
      saved()
      close()
    } catch (e) {
      setError((e as Error).message)
    } finally {
      setBusy(false)
    }
  }
  return (
    <Dialog
      open
      title={{ system: '业务系统配置', member: '成员表配置', relation: '表关系配置' }[mode.kind]}
      onClose={close}
      closeDisabled={busy}
    >
      <form
        className={s.form}
        onSubmit={(e) => {
          e.preventDefault()
          void save()
        }}
      >
        {mode.kind === 'system' && (
          <label>
            系统编码
            <input required value={code} onChange={(e) => setCode(e.target.value)} />
          </label>
        )}
        {mode.kind === 'relation' && (
          <div className={s.tools}>
            <Button onClick={() => void loadFK()}>获取外键候选</Button>
            {fkList.length > 0 && (
              <select
                aria-label="外键候选"
                value={fk?.constraintId || ''}
                onChange={(e) => {
                  const r = fkList.find((r) => r.constraintId === e.target.value)
                  if (r) applyFK(r)
                }}
              >
                <option value="">选择候选关系</option>
                {fkList.map((r) => (
                  <option key={r.constraintId} value={r.constraintId}>
                    {r.name}
                  </option>
                ))}
              </select>
            )}
          </div>
        )}
        <label>
          显示名称
          <input required value={name} onChange={(e) => setName(e.target.value)} />
        </label>
        {mode.kind === 'member' && (
          <>
            <label>
              资产表
              <select
                required
                disabled={!!member}
                value={tableId}
                onChange={(e) => {
                  setTable(e.target.value)
                  setDisplay([])
                  setKeys([])
                  setSort([])
                }}
              >
                <option value="">选择表</option>
                {tables.items.map((t) => (
                  <option key={t.id} value={t.id}>
                    {t.owner}.{t.tableName}
                  </option>
                ))}
              </select>
            </label>
            <ColumnsPicker title="有序行键" columns={cols.items} ids={keys} onChange={setKeys} />
            <ColumnsPicker
              title="可浏览字段"
              columns={cols.items}
              ids={display}
              onChange={(ids) => {
                setDisplay(ids)
                setSort(sort.filter((f) => ids.includes(f.columnId)))
              }}
            />
            <SortFields
              title="默认排序"
              sort={sort}
              columns={cols.items.filter((c) => display.includes(c.id))}
              change={setSort}
            />
          </>
        )}
        {mode.kind === 'relation' && (
          <>
            <label>
              反向显示名称
              <input value={reverse} onChange={(e) => setReverse(e.target.value)} />
            </label>
            {[
              { label: '来源表', v: from, set: setFrom },
              { label: '目标表', v: to, set: setTo },
            ].map((f) => (
              <label key={f.label}>
                {f.label}
                <select
                  required
                  value={f.v}
                  onChange={(e) => {
                    f.set(e.target.value)
                    setPairs([])
                    setFK(undefined)
                  }}
                >
                  <option value="">选择成员表</option>
                  {members.map((m) => (
                    <option key={m.id} value={m.id}>
                      {m.displayName}
                    </option>
                  ))}
                </select>
              </label>
            ))}
            <fieldset>
              <legend>有序字段映射</legend>
              {pairs.map((p, i) => (
                <div key={i} className={s.tools}>
                  {(
                    [
                      { key: 'fromColumnId', cols: fromCols.items, label: '来源字段' },
                      { key: 'toColumnId', cols: toCols.items, label: '目标字段' },
                    ] as const
                  ).map((f) => (
                    <select
                      key={f.key}
                      aria-label={f.label + (i + 1)}
                      required
                      value={p[f.key]}
                      onChange={(e) => {
                        setFK(undefined)
                        setPairs(pairs.map((v, n) => (n === i ? { ...v, [f.key]: e.target.value } : v)))
                      }}
                    >
                      <option value="">{f.label}</option>
                      {f.cols.map((c) => (
                        <option key={c.id} value={c.id}>
                          {c.columnName} · {c.id}
                        </option>
                      ))}
                    </select>
                  ))}
                  <Button
                    onClick={() => {
                      setFK(undefined)
                      setPairs(pairs.filter((_, n) => n !== i))
                    }}
                  >
                    移除
                  </Button>
                </div>
              ))}
              <Button onClick={() => setPairs([...pairs, { fromColumnId: '', toColumnId: '' }])}>添加字段对</Button>
            </fieldset>
          </>
        )}
        <label>
          <span>
            <input type="checkbox" checked={enabled} onChange={(e) => setEnabled(e.target.checked)} />{' '}
            {mode.kind === 'member' ? '允许记录浏览' : '启用'}
          </span>
        </label>
        <Notice error={error || tables.error || cols.error || fromCols.error || toCols.error} />
        <Button variant="primary" type="submit" disabled={busy}>
          保存配置
        </Button>
      </form>
    </Dialog>
  )
}
