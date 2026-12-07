import { useCallback, useState } from 'react'
import { Button, DataTable, Dialog, PageHeader, Section } from '../ui'
import { AssetError, query, request, useAssets, useResource } from './api'
import { CursorPager, MeaningEditor, Notice } from './Common'
import { draftKey, type AssetTable, type Column, type Draft, type Meaning, type Page } from './contracts'
import RunStatus from './RunStatus'
import ColumnProfile, { type ProfileDraft } from './ColumnProfile'
import s from './assets.module.css'

interface Preview {
  previewToken: string
  items: {
    itemId: string
    path: string
    oldText: string | null
    targetText: string | null
    writable: boolean
    reason?: string
  }[]
}
type Target = { type: Draft['type']; id: string; version: number; action: 'WRITE' | 'CLEAR'; name: string }
export default function TableDetail({ initial, back }: { initial: AssetTable; back: () => void }) {
  const { client, permissions } = useAssets(),
    manage = permissions.includes('asset.manage'),
    write = permissions.includes('asset.writeback')
  const [rev, setRev] = useState(0),
    [cursors, setCursors] = useState(['']),
    [term, setTerm] = useState(''),
    [focus, setFocus] = useState(initial.matchedColumnId || '')
  const tablePath = '/tables/' + initial.id,
    table = useResource<AssetTable>(tablePath, rev).data || initial
  const [generation, setGen] = useState<number | undefined>(),
    [missing, setMissing] = useState(false)
  const [visibility, setVisibility] = useState('BUSINESS'),
    [presence, setPresence] = useState('PRESENT')
  function resetColumnPage() {
    setCursors([''])
    setFocus('')
    setGen(undefined)
  }
  const cols = useResource<Page<Column>>(
    tablePath +
      '/columns' +
      query({
        q: term,
        visibility,
        presence,
        focusId: focus,
        cursor: cursors[cursors.length - 1],
        limit: 25,
        generation,
        missingMeaning: missing || undefined,
      }),
    rev,
  )
  // The backend resolves focusId to the page containing the matched column.
  const offset = Number(cols.data?.cursor)
  const page = Number.isFinite(offset) ? Math.floor(offset / 25) + 1 : cursors.length
  const [drafts, setDrafts] = useState<Record<string, Draft>>({}),
    [editing, setEditing] = useState<{ type: Draft['type']; item: Meaning; name: string } | null>(null)
  const [targets, setTargets] = useState<Record<string, Target>>({}),
    [pv, setPv] = useState<Preview | null>(null),
    [selected, setSelected] = useState<string[]>([])
  const [profile, setProfile] = useState<Column | null>(null),
    [run, setRun] = useState(''),
    [error, setError] = useState(''),
    [busy, setBusy] = useState(false),
    [conflicts, setConflicts] = useState<(Draft & { latest: Meaning })[]>([])
  const [profileDrafts, setProfileDrafts] = useState<Record<string, ProfileDraft>>({})
  const [requestKey, setRequestKey] = useState('')
  const refresh = useCallback(() => {
    setGen(undefined)
    setRev((v) => v + 1)
  }, [])
  const scopeName = table.owner + '.' + table.tableName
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
  async function save() {
    const items = Object.values(drafts)
    try {
      await request(client, tablePath + '/meanings', 'PATCH', { items })
      setDrafts({})
      setConflicts([])
      refresh()
    } catch (e) {
      if (e instanceof AssetError && e.status === 409) {
        const latest = await Promise.all(
          items.map(async (d) => ({
            ...d,
            latest: await request<Meaning>(client, d.type === 'TABLE' ? tablePath : tablePath + '/columns/' + d.id),
          })),
        )
        setConflicts(latest.filter((d) => d.latest.version !== d.version))
      }
      throw e
    }
  }
  function edit(type: Draft['type'], item: Meaning, name: string) {
    const key = draftKey({ type, id: item.id }),
      d = drafts[key]
    return (
      <>
        <span>
          {d ? (d.action === 'FOLLOW' ? item.sourceComment : d.text) || '待补充' : item.effectiveText || '待补充'}
        </span>
        {manage && (
          <button className={s.edit} aria-label={name + ' 编辑含义'} onClick={() => setEditing({ type, item, name })}>
            {d ? '编辑草稿' : '编辑含义'}
          </button>
        )}
      </>
    )
  }
  function target(type: Draft['type'], item: Meaning, name: string) {
    const key = draftKey({ type, id: item.id }),
      t = targets[key]
    return (
      <select
        aria-label={name + ' 写回选项'}
        value={t?.action || ''}
        onChange={(e) => {
          const copy = { ...targets }
          if (!e.target.value) delete copy[key]
          else
            copy[key] = { type, id: item.id, version: item.version, name, action: e.target.value as Target['action'] }
          setTargets(copy)
        }}
      >
        <option value="">未选择</option>
        <option value="WRITE">写入释义</option>
        <option value="CLEAR">清除源注释</option>
      </select>
    )
  }
  async function preview() {
    const result = await request<Preview>(client, '/writebacks/preview', 'POST', {
      scopeId: table.scopeId,
      items: Object.values(targets).map((t) => ({ type: t.type, id: t.id, version: t.version, action: t.action })),
    })
    setPv(result)
    setSelected(result.items.filter((i) => i.writable).map((i) => i.itemId))
    setRequestKey(crypto.randomUUID())
  }
  async function execute() {
    const r = await request<{ runId: string }>(client, '/writebacks', 'POST', {
      previewToken: pv?.previewToken,
      itemIds: selected,
      requestKey,
    })
    setRun(r.runId)
    setPv(null)
    setTargets({})
  }
  return (
    <>
      <PageHeader title={scopeName} actions={<Button onClick={back}>返回目录</Button>} />
      <div className={s.tools}>
        表含义 {edit('TABLE', table, table.tableName)} {write && target('TABLE', table, table.tableName)}
      </div>
      <Section
        title="字段目录"
        description={
          table.businessCount !== undefined &&
          `业务字段 ${table.businessCount} · 已填写释义 ${table.filledCount} · 填报率 ${table.businessCount && table.filledCount !== undefined ? ((100 * table.filledCount) / table.businessCount).toFixed(1) + '%' : '—'} · 技术字段 ${table.technicalCount} · 标签 ${table.tags?.map((t) => t.name).join('、') || '未打标'}`
        }
        actions={
          <div className={s.actions}>
            {manage && (
              <>
                <Button
                  disabled={busy}
                  onClick={() =>
                    void perform(async () => {
                      const r = await request<{ runId: string }>(client, '/pull-runs', 'POST', {
                        scopeId: table.scopeId,
                        tableId: table.id,
                        requestKey: crypto.randomUUID(),
                      })
                      setRun(r.runId)
                    })
                  }
                >
                  从 Oracle 同步
                </Button>
                <Button
                  variant="primary"
                  disabled={busy || !Object.keys(drafts).length}
                  onClick={() => void perform(save)}
                >
                  保存修改（{Object.keys(drafts).length}）
                </Button>
              </>
            )}
            {write && (
              <Button disabled={busy || !Object.keys(targets).length} onClick={() => void perform(preview)}>
                预览写回
              </Button>
            )}
          </div>
        }
      >
        <div className={s.tools}>
          <input
            aria-label="搜索字段"
            placeholder="字段名或含义"
            value={term}
            onChange={(e) => {
              setTerm(e.target.value)
              setCursors([''])
              setFocus('')
              setGen(undefined)
            }}
          />
          <select
            aria-label="字段可见性"
            value={visibility}
            onChange={(e) => {
              setVisibility(e.target.value)
              resetColumnPage()
            }}
          >
            <option value="BUSINESS">业务字段（含用户不可见列）</option>
            <option value="">全部字段</option>
            <option value="VISIBLE">可见字段</option>
            <option value="INVISIBLE">用户不可见列</option>
            <option value="TECHNICAL">系统隐藏列</option>
          </select>
          <select
            aria-label="字段存在状态"
            value={presence}
            onChange={(e) => {
              setPresence(e.target.value)
              resetColumnPage()
            }}
          >
            <option value="PRESENT">当前字段</option>
            <option value="MISSING">未发现字段</option>
            <option value="">包含历史字段</option>
          </select>
          <label>
            <input
              type="checkbox"
              checked={missing}
              onChange={(e) => {
                setMissing(e.target.checked)
                setFocus('')
                setCursors([''])
                setGen(undefined)
              }}
            />{' '}
            缺少释义
          </label>
        </div>
        <Notice
          error={error || cols.error}
          retry={() => {
            setCursors([''])
            refresh()
          }}
        />
        {conflicts.map((c) => (
          <p key={draftKey(c)} role="alert">
            {c.type === 'COLUMN' ? (
              <button
                className={s.link}
                onClick={() => {
                  setTerm('')
                  setMissing(false)
                  setVisibility('')
                  setPresence('')
                  setFocus(c.id)
                  setGen(undefined)
                  setCursors([''])
                }}
              >
                定位字段 {c.id}
              </button>
            ) : (
              table.tableName
            )}{' '}
            当前释义「{c.latest.effectiveText}」，草稿「{c.text}」。
            <Button
              onClick={() => {
                setDrafts({ ...drafts, [draftKey(c)]: { ...drafts[draftKey(c)], version: c.latest.version } })
                setConflicts(conflicts.filter((v) => v !== c))
                setError('')
                refresh()
              }}
            >
              保留草稿并采用最新版本
            </Button>
          </p>
        ))}
        <DataTable>
          <thead>
            <tr>
              <th>物理字段名</th>
              <th>中文含义</th>
              <th>Oracle 原注释</th>
              <th>数据类型</th>
              <th>状态</th>
              {write && <th>写回</th>}
            </tr>
          </thead>
          <tbody>
            {cols.data?.items.map((c) => (
              <tr key={c.id} className={focus === c.id ? s.selected : undefined}>
                <td>
                  <button className={s.link} onClick={() => setProfile(c)}>
                    {c.columnName}
                    {profileDrafts[c.id] ? ' · 资料草稿' : ''}
                  </button>
                </td>
                <td>{edit('COLUMN', c, c.columnName)}</td>
                <td>{c.sourceComment || '—'}</td>
                <td>{c.typeSpec || c.dataType}</td>
                <td>{c.diffStatus || c.mode}</td>
                {write && <td>{target('COLUMN', c, c.columnName)}</td>}
              </tr>
            ))}
          </tbody>
        </DataTable>
        {cols.data && <p className={s.muted}>当前筛选共 {cols.data.total} 个字段</p>}
        <CursorPager
          page={page}
          next={cols.data?.nextCursor}
          previous={() => {
            setFocus('')
            setCursors(Number.isFinite(offset) ? [String(Math.max(0, offset - 25))] : cursors.slice(0, -1))
          }}
          advance={(c) => {
            setFocus('')
            setGen(cols.data?.generation)
            setCursors([...cursors, c])
          }}
        />
      </Section>
      {editing && (
        <MeaningEditor
          tableId={table.id}
          type={editing.type}
          item={editing.item}
          name={editing.name}
          scopeName={scopeName}
          draft={drafts[draftKey({ type: editing.type, id: editing.item.id })]}
          onDraft={(d) => setDrafts({ ...drafts, [draftKey(d)]: d })}
          onSaved={refresh}
          close={() => setEditing(null)}
        />
      )}
      {profile && (
        <ColumnProfile
          tableId={table.id}
          column={profile}
          draft={profileDrafts[profile.id]}
          onDraft={(d) =>
            setProfileDrafts((all) => {
              const next = { ...all }
              if (d) next[profile.id] = d
              else delete next[profile.id]
              return next
            })
          }
          close={() => setProfile(null)}
        />
      )}
      {pv && (
        <Dialog open title="写回 Oracle 注释" description={scopeName} onClose={() => setPv(null)} closeDisabled={busy}>
          <DataTable minWidth={420}>
            <thead>
              <tr>
                <th>对象</th>
                <th>源注释</th>
                <th>拟写入</th>
                <th>可写状态</th>
              </tr>
            </thead>
            <tbody>
              {pv.items.map((r) => (
                <tr key={r.itemId}>
                  <td>
                    <label>
                      <input
                        type="checkbox"
                        disabled={!r.writable}
                        checked={selected.includes(r.itemId)}
                        onChange={(e) =>
                          setSelected(
                            e.target.checked ? [...selected, r.itemId] : selected.filter((id) => id !== r.itemId),
                          )
                        }
                      />{' '}
                      {r.path}
                    </label>
                  </td>
                  <td>{r.oldText ?? '空'}</td>
                  <td>{r.targetText ?? '清除'}</td>
                  <td>{r.reason || '可写'}</td>
                </tr>
              ))}
            </tbody>
          </DataTable>
          <Notice error={error} />
          <Button variant="primary" disabled={busy || !selected.length} onClick={() => void perform(execute)}>
            确认写回所选项
          </Button>
        </Dialog>
      )}
      {run && <RunStatus key={run} id={run} openRun={setRun} done={refresh} close={() => setRun('')} />}
    </>
  )
}
