import { useCallback, useState } from 'react'
import { Button, DataTable, Dialog, PageHeader, Section } from '../ui'
import { listAll, query, request, useAssets, useCollection, useResource } from './api'
import { CursorPager, Notice } from './Common'
import { tagPath, type AssetTable, type Member, type Page, type Scope, type System, type Tag } from './contracts'
import TableDetail from './TableDetail'
import Systems from './Systems'
import ScopeConfig from './ScopeConfig'
import RunStatus, { type Run } from './RunStatus'
import s from './assets.module.css'

export default function Catalog() {
  const { client, permissions } = useAssets(),
    admin = permissions.includes('asset.admin'),
    manage = permissions.includes('asset.manage')
  const [filters, setFilters] = useState({
    q: '',
    scopeId: '',
    readDsId: '',
    tagId: '',
    untagged: false,
    missingMeaning: false,
    presence: '',
  })
  const [cursors, setCursors] = useState(['']),
    [gen, setGen] = useState<number | undefined>(),
    [rev, setRev] = useState(0)
  const [detail, setDetail] = useState<AssetTable | null>(null),
    [scopeEdit, setScopeEdit] = useState<Scope | null | undefined>(undefined)
  const [chosen, setChosen] = useState<Record<string, number>>({}),
    [tag, setTag] = useState('')
  const [error, setError] = useState(''),
    [busy, setBusy] = useState(false),
    [run, setRun] = useState(''),
    [history, setHistory] = useState(false)
  const [choices, setChoices] = useState<{ system: System; member: Member }[] | null>(null),
    [entry, setEntry] = useState<{ system: System; member: Member } | null>(null)
  const refresh = useCallback(() => {
    setGen(undefined)
    setRev((v) => v + 1)
  }, [])
  const scopes = useCollection<Scope>('/scopes', rev),
    tags = useCollection<Tag>('/tags', rev)
  const [runPages, setRunPages] = useState([''])
  const runs = useResource<Page<Run>>(
    history ? '/runs' + query({ scopeId: filters.scopeId, cursor: runPages[runPages.length - 1], limit: 25 }) : '',
    rev,
  )
  const tables = useResource<Page<AssetTable>>(
    '/tables' +
      query({
        ...filters,
        untagged: filters.untagged || undefined,
        missingMeaning: filters.missingMeaning || undefined,
        limit: 25,
        cursor: cursors[cursors.length - 1],
        generation: gen,
      }),
    rev,
  )
  const scope = scopes.items.find((i) => i.id === filters.scopeId),
    tagList = tags.items
  function filter(change: Partial<typeof filters>) {
    setFilters({ ...filters, ...change })
    setCursors([''])
    setGen(undefined)
    setChosen({})
    setRunPages([''])
  }
  async function perform(f: () => Promise<void>) {
    setBusy(true)
    setError('')
    try {
      await f()
    } catch (e) {
      setError((e as Error).message)
    } finally {
      setBusy(false)
    }
  }
  async function changeTag(add: boolean) {
    await request(client, '/table-tags', 'PATCH', {
      tableIds: Object.keys(chosen),
      versions: chosen,
      addTagIds: add ? [tag] : [],
      removeTagIds: add ? [] : [tag],
    })
    setChosen({})
    refresh()
  }
  async function browse(t: AssetTable) {
    const systems = await listAll<System>(client, '/systems')
    const result = await Promise.all(
      systems
        .filter((x) => x.enabled)
        .map(async (system) => {
          const members = await listAll<Member>(client, `/systems/${system.id}/members`)
          return members.filter((m) => m.tableId === t.id && m.canBrowse).map((member) => ({ system, member }))
        }),
    )
    const rows = result.flat()
    if (rows.length === 1) setEntry(rows[0])
    else setChoices(rows)
  }
  if (entry)
    return (
      <Systems
        entry={{
          ...entry,
          close: () => {
            setEntry(null)
            setChoices(null)
          },
        }}
      />
    )
  if (detail)
    return (
      <TableDetail
        key={detail.id}
        initial={detail}
        back={() => {
          setDetail(null)
          refresh()
        }}
      />
    )
  return (
    <>
      <PageHeader
        title="资产目录"
        actions={
          <div className={s.actions}>
            {admin && (
              <>
                <Button onClick={() => setScopeEdit(null)}>新增采集范围</Button>
                {scope && <Button onClick={() => setScopeEdit(scope)}>配置当前范围</Button>}
              </>
            )}
            {manage && (
              <Button
                disabled={!scope || busy}
                onClick={() =>
                  void perform(async () => {
                    const r = await request<{ runId: string }>(client, '/pull-runs', 'POST', {
                      scopeId: scope!.id,
                      requestKey: crypto.randomUUID(),
                    })
                    setRun(r.runId)
                  })
                }
              >
                从 Oracle 同步
              </Button>
            )}
            <Button onClick={() => setHistory(!history)}>同步与写回记录</Button>
          </div>
        }
      />
      <Section>
        <div className={s.stack}>
          <div className={s.tools}>
            <input
              type="search"
              aria-label="搜索资产"
              placeholder="表名、字段名或中文含义"
              value={filters.q}
              onChange={(e) => filter({ q: e.target.value })}
            />
            <select
              aria-label="数据源"
              value={filters.readDsId}
              onChange={(e) => filter({ readDsId: e.target.value, scopeId: '' })}
            >
              <option value="">全部数据源</option>
              {Array.from(new Set(scopes.items.map((sc) => sc.readDsId))).map((id) => (
                <option key={id} value={id}>
                  数据源 {id}
                </option>
              ))}
            </select>
            <select aria-label="采集范围" value={filters.scopeId} onChange={(e) => filter({ scopeId: e.target.value })}>
              <option value="">全部 OWNER</option>
              {scopes.items
                .filter((sc) => !filters.readDsId || sc.readDsId === filters.readDsId)
                .map((sc) => (
                  <option key={sc.id} value={sc.id}>
                    {sc.owner} · {sc.readDsId}
                  </option>
                ))}
            </select>
            <select
              aria-label="按标签筛选"
              value={filters.tagId}
              onChange={(e) => filter({ tagId: e.target.value, untagged: false })}
            >
              <option value="">全部标签</option>
              {tagList.map((t) => (
                <option key={t.id} value={t.id}>
                  {tagPath(t, tagList)}
                </option>
              ))}
            </select>
            <label>
              <input
                type="checkbox"
                checked={filters.untagged}
                onChange={(e) => filter({ untagged: e.target.checked, tagId: '' })}
              />{' '}
              未打标
            </label>
            <label>
              <input
                type="checkbox"
                checked={filters.missingMeaning}
                onChange={(e) => filter({ missingMeaning: e.target.checked })}
              />{' '}
              缺少释义
            </label>
            <label>
              <input
                type="checkbox"
                checked={!!filters.presence}
                onChange={(e) => filter({ presence: e.target.checked ? 'MISSING' : '' })}
              />{' '}
              本次未发现
            </label>
          </div>
          {scope && (
            <p className={s.muted}>
              {scope.owner} · {scope.enabled ? '已启用' : '停用'} · 当前代次 {scope.generation ?? 0} · 最近成功同步{' '}
              {scope.lastSuccessAt ? new Date(scope.lastSuccessAt).toLocaleString() : '暂无'}
              {scope.tableCount !== undefined && ` · ${scope.tableCount} 张表`}
              {scope.columnCount !== undefined && ` · ${scope.columnCount} 个字段`}
            </p>
          )}
          <Notice
            error={error || tables.error || scopes.error || tags.error}
            retry={() => {
              setError('')
              setCursors([''])
              refresh()
            }}
          />
          {!!Object.keys(chosen).length && (
            <div className={s.tools}>
              <span>已选 {Object.keys(chosen).length} 张表</span>
              <select aria-label="批量打标" value={tag} onChange={(e) => setTag(e.target.value)}>
                <option value="">选择标签</option>
                {tagList.map((t) => (
                  <option key={t.id} value={t.id}>
                    {tagPath(t, tagList)}
                  </option>
                ))}
              </select>
              <Button disabled={!tag || busy} onClick={() => void perform(() => changeTag(true))}>
                添加标签
              </Button>
              <Button disabled={!tag || busy} onClick={() => void perform(() => changeTag(false))}>
                移除标签
              </Button>
            </div>
          )}
          <DataTable>
            <thead>
              <tr>
                {manage && <th>选择</th>}
                <th>OWNER</th>
                <th>表名</th>
                <th>中文含义</th>
                <th>状态</th>
                {permissions.includes('asset.records.read') && <th>记录</th>}
              </tr>
            </thead>
            <tbody>
              {tables.data?.items.map((t) => (
                <tr key={t.id}>
                  {manage && (
                    <td data-label="选择">
                      <input
                        type="checkbox"
                        aria-label={'选择 ' + t.tableName}
                        checked={t.id in chosen}
                        onChange={(e) => {
                          const next = { ...chosen }
                          if (e.target.checked) next[t.id] = t.tagVersion
                          else delete next[t.id]
                          setChosen(next)
                        }}
                      />
                    </td>
                  )}
                  <td data-label="OWNER">{t.owner}</td>
                  <td data-label="表名">
                    <button className={s.link} onClick={() => setDetail(t)}>
                      {t.tableName}
                    </button>
                  </td>
                  <td data-label="中文含义">{t.effectiveText || '待补充'}</td>
                  <td data-label="状态">{t.presence === 'MISSING' ? '未发现' : '已建档'}</td>
                  {permissions.includes('asset.records.read') && (
                    <td data-label="记录">
                      <button className={s.link} disabled={busy} onClick={() => void perform(() => browse(t))}>
                        查看数据
                      </button>
                    </td>
                  )}
                </tr>
              ))}
            </tbody>
          </DataTable>
          {tables.data && !tables.data.items?.length && <p>当前条件下没有可见表</p>}
          <CursorPager
            page={cursors.length}
            next={tables.data?.nextCursor}
            previous={() => setCursors(cursors.slice(0, -1))}
            advance={(c) => {
              setCursors([...cursors, c])
              setGen(tables.data?.generation)
            }}
          />
        </div>
      </Section>
      {scopeEdit !== undefined && (
        <ScopeConfig scope={scopeEdit || undefined} saved={refresh} close={() => setScopeEdit(undefined)} />
      )}
      {choices && (
        <Dialog open title="选择业务系统" onClose={() => setChoices(null)}>
          {choices.length ? (
            choices.map((c) => (
              <Button key={c.member.id} onClick={() => setEntry(c)}>
                {c.system.name} / {c.member.displayName}
              </Button>
            ))
          ) : (
            <p>此表暂无已授权的记录浏览入口</p>
          )}
        </Dialog>
      )}
      {history && (
        <Section title="同步与写回记录">
          <Notice error={runs.error} />
          {runs.data?.items.map((r) => (
            <div key={r.id}>
              <button className={s.link} onClick={() => setRun(r.id)}>
                任务 {r.id} · {r.kind} · {r.status}
              </button>
            </div>
          ))}
          <CursorPager
            page={runPages.length}
            next={runs.data?.nextCursor}
            previous={() => setRunPages(runPages.slice(0, -1))}
            advance={(c) => setRunPages([...runPages, c])}
          />
        </Section>
      )}
      {run && <RunStatus key={run} id={run} openRun={setRun} done={refresh} close={() => setRun('')} />}
    </>
  )
}
