import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { formatShanghaiDateTime } from '../dateTime'
import { Button, Dialog } from '../ui'
import type { ReportCenterClient } from '../reportCenter/api'
import { snapshotValues } from './formula'
import { ImportBoardConfig } from './ImportBoardConfig'
import { BoardCanvas, type BoardView } from './BoardCanvas'
import { BoardRequestError, boardRequest, saveDownload } from './api'
import { canExportSnapshot, newBoard, type BoardLayout, type Snapshot, type TableBoard } from './types'
import styles from './BoardCanvas.module.css'

type Summary = Pick<TableBoard, 'id' | 'name' | 'revision'>
const errorText = (e: unknown) => e instanceof Error ? e.message : '操作失败，请重试。'

export function TableBoardPage({ client }: { client: ReportCenterClient }) {
  const [boards, setBoards] = useState<Summary[]>([])
  const [draft, setDraft] = useState<TableBoard>(newBoard)
  const [saved, setSaved] = useState<TableBoard | null>(null)
  const [snapshot, setSnapshot] = useState<(Snapshot & { boardId: number; layout: BoardLayout }) | null>(null)
  const [importOpen,setImportOpen]=useState(false)
  const [importVersion,setImportVersion]=useState(0)
  const [busy, setBusy] = useState(false)
  const [refreshing, setRefreshing] = useState(false)
  const [large, setLarge] = useState(false)
  const [view, setView] = useState<BoardView>({ single: false, zoom: '100', activeId: '' })
  const [timed, setTimed] = useState(false)
  const screen = useRef<HTMLDialogElement>(null)
  const screenButton = useRef<HTMLButtonElement>(null)
  const wasLarge = useRef(false)
  useEffect(() => {
    if (large) {
      screen.current?.showModal()
      wasLarge.current = true
    } else if (wasLarge.current) {
      screenButton.current?.focus()
      wasLarge.current = false
    }
  }, [large])
  const [conflict, setConflict] = useState(false)
  const [error, setError] = useState('')
  const [edited, setEdited] = useState(false)
  const [listRevision, setListRevision] = useState(0)
  const [leave,setLeave] = useState<{enter:()=>void; discard:()=>void} | null>(null)
  const [remoteRevision,setRemoteRevision] = useState<number | null>(null)
  const dirty = edited
  const generation = useRef(0)
  const calculation = useRef<AbortController | null>(null)
  const cancelCalculation = useCallback(() => {
    calculation.current?.abort()
    calculation.current = null
    setRefreshing(false)
  }, [])
  useEffect(() => () => { generation.current++; calculation.current?.abort() }, [])
  useEffect(() => {
    const abort = new AbortController()
    async function load() {
      const items: Summary[] = []
      let cursor = 0
      do {
        const page = await boardRequest<{items: Summary[]; nextAfterId: number}>(client, cursor ? '?afterId=' + cursor : '', 'GET', undefined, abort.signal)
        items.push(...page.items)
        cursor = page.nextAfterId
      } while (cursor && !abort.signal.aborted)
      if (!abort.signal.aborted) setBoards(items)
    }
    void load().catch(e => { if (!abort.signal.aborted) setError(errorText(e)) })
    return () => abort.abort()
  }, [client, listRevision])
  useEffect(() => {
    if (!dirty) return
    function beforeUnload(e: BeforeUnloadEvent) { e.preventDefault(); e.returnValue = '' }
    window.addEventListener('beforeunload', beforeUnload)
    function beforeNavigate(e: Event) {
      e.preventDefault()
      const enter = (e as CustomEvent<{enter:()=>void}>).detail.enter
      setLeave({enter,discard:enter})
    }
    window.addEventListener('console-before-navigate',beforeNavigate)
    return () => {
      window.removeEventListener('beforeunload',beforeUnload)
      window.removeEventListener('console-before-navigate',beforeNavigate)
    }
  }, [dirty])
  const refresh = useCallback(async (board: TableBoard) => {
    if (calculation.current || !board.id) return
    const controller = new AbortController()
    calculation.current = controller
    setRefreshing(true)
    setError('')
    try {
      const result = await boardRequest<Snapshot>(client, '/' + board.id + '/evaluate', 'POST', { revision: board.revision }, controller.signal)
      if (!controller.signal.aborted && result.revision === board.revision) setSnapshot({ ...result, boardId: board.id, layout: board.layout })
    } catch (e) {
      if (!controller.signal.aborted) {
        setError(errorText(e))
        if (e instanceof BoardRequestError && [401, 403, 404].includes(e.status)) setSnapshot(null)
        if (e instanceof BoardRequestError && e.status === 409) setConflict(true)
      }
    } finally {
      if (calculation.current === controller) { calculation.current = null; setRefreshing(false) }
    }
  }, [client])
  useEffect(() => {
    if (!large || !timed || !saved || dirty) return
    const timer = window.setInterval(() => void refresh(saved), 60000)
    return () => clearInterval(timer)
  }, [large, timed, saved, dirty, refresh])
  useEffect(() => {
    if (!conflict || !draft.id) { setRemoteRevision(null); return }
    const ac=new AbortController()
    void boardRequest<TableBoard>(client,'/'+draft.id,'GET',undefined,ac.signal).then(b=>{
      if (!ac.signal.aborted) setRemoteRevision(b.revision)
    }).catch(()=>{})
    return ()=>ac.abort()
  },[client,conflict,draft.id])
  function accept(board: TableBoard) {
    cancelCalculation()
    setSaved(board); setDraft(board); setEdited(false); setError(''); setConflict(false)
    setSnapshot(previous => previous?.boardId === board.id ? previous : null)
    void refresh(board)
  }
  function open(id: number) {
    const next = () => void loadBoard(id)
    if (dirty) setLeave({enter:next,discard:next})
    else next()
  }
  async function loadBoard(id: number) {
    const sequence = ++generation.current
    cancelCalculation()
    setBusy(true); setError('')
    try {
      if (id) {
        const board = await boardRequest<TableBoard>(client, '/' + id)
        if (sequence === generation.current) accept(board)
      } else {
        setSaved(null); setDraft(newBoard()); setEdited(false); setSnapshot(null); setConflict(false)
      }
    } catch (e) { if (sequence === generation.current) setError(errorText(e)) }
    finally { if (sequence === generation.current) setBusy(false) }
  }
  function edit(next: TableBoard) { setDraft(next); setEdited(true); cancelCalculation() }
  async function save(copy = false) {
    setBusy(true); setError('')
    const id = copy ? 0 : draft.id
    try {
      const board = await boardRequest<TableBoard>(client, id ? '/' + id : '', id ? 'PUT' : 'POST', { name: draft.name, layout: draft.layout, revision: copy ? 0 : draft.revision })
      accept(board)
      setBoards(items => [board, ...items.filter(b => b.id !== board.id)])
      return true
    } catch (e) {
      setError(errorText(e))
      if (e instanceof BoardRequestError && e.status === 409) setConflict(true)
      if (e instanceof BoardRequestError && [401, 403].includes(e.status)) setSnapshot(null)
      return false
    } finally { setBusy(false) }
  }
  async function remove() {
    if (!draft.id || !window.confirm('删除此看板？')) return
    setBusy(true)
    try {
      await boardRequest(client, '/' + draft.id + '?revision=' + draft.revision, 'DELETE')
      cancelCalculation(); setBoards(items => items.filter(b => b.id !== draft.id)); setSaved(null); setDraft(newBoard()); setEdited(false); setSnapshot(null); setConflict(false); setError('')
    } catch (e) { setError(errorText(e)); if (e instanceof BoardRequestError && e.status === 409) setConflict(true) }
    finally { setBusy(false) }
  }
  const currentSnapshot = snapshot && snapshot.boardId === saved?.id && snapshot.revision === saved.revision ? snapshot : null
  async function download(format: 'csv' | 'xlsx') {
    if (!saved || !currentSnapshot || !canExportSnapshot(currentSnapshot) || dirty || busy || refreshing || conflict) return
    const seq = generation.current
    try {
      const reply = await boardRequest<{ content: string }>(client, '/' + saved.id + '/export', 'POST', { calculationId: currentSnapshot.calculationId, revision: currentSnapshot.revision, format })
      if (generation.current === seq) saveDownload(reply.content, saved.name, format)
    } catch (e) {
      if (generation.current !== seq) return
      setError(errorText(e))
      if (e instanceof BoardRequestError && [401,403].includes(e.status)) setSnapshot(null)
      if (e instanceof BoardRequestError && [409,410].includes(e.status)) {
        setSnapshot(previous => previous && { ...previous, exportUnavailable: true })
      }
    }
  }
  const display = useMemo(() => snapshotValues(snapshot?.layout,draft.layout,snapshot), [draft.layout,snapshot])
  const canDownload = canExportSnapshot(currentSnapshot) && !dirty && !busy && !refreshing && !conflict
  const boardStatus = saved ? (dirty ? '草稿待保存' : '已保存') + ' · 版本 ' + saved.revision : '新建草稿'
  const calculationTime = snapshot ? formatShanghaiDateTime(snapshot.asOf, snapshot.asOf) : ''
  const status = <div className={styles.statusLine} role="status">
    {boardStatus}　/　{refreshing ? '正在计算' : snapshot ? '' : '尚未计算'}
    {snapshot && ((dirty || refreshing || snapshot.revision !== saved?.revision || error) ? '上轮计算截至 ' : '计算截至 ')}{calculationTime}
  </div>
  const content = <>
    <header className={styles.pageHeader}>
      <h1>{large ? draft.name : '表格看板'}</h1>
      <div className={styles.actions}>
        {!large && <><label>打开<select aria-label="打开看板" value={draft.id} disabled={busy} onChange={e => open(Number(e.target.value))}>
          <option value={0}>新建草稿</option>{boards.map(b => <option key={b.id} value={b.id}>{b.name}</option>)}</select></label>
          <Button disabled={busy} onClick={() => open(0)}>新建看板</Button>
          <Button disabled={busy} onClick={() => setImportOpen(true)}>导入配置</Button></>}
        <Button disabled={!saved || busy || dirty || refreshing} onClick={() => saved && void refresh(saved)}>{refreshing ? '刷新中' : '刷新'}</Button>
        {(['xlsx','csv'] as const).map(format => <Button key={format} disabled={!canDownload} onClick={() => void download(format)}>{format.toUpperCase()}</Button>)}
        <button ref={screenButton} type="button" disabled={busy} onClick={async () => {
          const enter = () => { setLarge(!large); setTimed(false) }
          if (!large && dirty) {
            setLeave({enter, discard: () => {
              if (saved) { accept(saved); enter() } else { setDraft(newBoard()); setEdited(false); enter() }
            }})
          } else if (large || saved || await save()) enter()
        }}>{large ? '退出大屏' : '进入大屏'}</button>
      </div>
    </header>
    {!large && <div className={styles.actions}>
      <label>名称<input aria-label="看板名称" maxLength={100} value={draft.name} disabled={busy} onChange={e => edit({...draft, name:e.target.value})}/></label>
      <label>报告日期<input type="date" value={draft.layout.reportDate ?? ''} disabled={busy} onChange={e => edit({...draft,layout:{...draft.layout,reportDate:e.target.value || undefined}})}/></label>
      <Button className={styles.save} variant="primary" disabled={busy || !draft.name.trim()} onClick={() => void save()}>保存看板</Button>
      <Button disabled={!draft.id || busy} onClick={() => void remove()}>删除看板</Button>
    </div>}
    {error && <div role="alert" className={styles.error}>{error} <Button onClick={() => { setError(''); setListRevision(v => v + 1); if (saved && !dirty) void refresh(saved) }}>重试</Button></div>}
    {conflict && <div role="alert">打开时为版本 {draft.revision}，服务器版本{remoteRevision ?? '已变化'}。<Button disabled={busy} onClick={() => void save(true)}>复制为新看板</Button><Button disabled={busy} onClick={() => open(draft.id)}>重新载入</Button></div>}
    {currentSnapshot?.exportUnavailable && <div role="status" className={styles.statusLine}>导出暂不可用，请稍后刷新后再导出。</div>}
    <fieldset className={styles.boardFieldset} disabled={busy}>
      <BoardCanvas view={view} onView={setView} client={client} key={draft.id + '-' + importVersion} layout={draft.layout} onChange={(layout: BoardLayout) => edit({...draft, layout})}
        editing={!large} values={{}} asOf={calculationTime} display={display} status={status} busy={busy}
        screenOptions={large && <label className={styles.autoRefresh}><input type="checkbox" checked={timed} onChange={e => setTimed(e.target.checked)}/>每 60 秒刷新</label>} />
    </fieldset>
    {importOpen && <ImportBoardConfig client={client} current={draft.layout} onClose={()=>setImportOpen(false)} onApply={config=>{
      edit({...draft,name:config.name ?? draft.name,layout:config.layout})
      setSnapshot(null);setError('');setImportVersion(v=>v+1);setImportOpen(false)
    }}/>}
    {leave && <Dialog open title="有未保存更改" onClose={()=>setLeave(null)}
      footer={<><Button disabled={busy} onClick={()=>setLeave(null)}>留在编辑页</Button><Button disabled={busy} onClick={()=>{setLeave(null);leave.discard()}}>放弃这次修改</Button><Button variant="primary" disabled={busy || !draft.name.trim()} onClick={async()=>{if(await save()){setLeave(null);leave.enter()}else setLeave(null)}}>保存并继续</Button></>}>
      <p>看板「{draft.name}」的草稿尚未保存。</p>
    </Dialog>}
  </>
  return large
    ? <dialog ref={screen} className={styles.largeScreen} aria-label={draft.name} onCancel={event => {
        event.preventDefault()
        setLarge(false)
        setTimed(false)
      }}>{content}</dialog>
    : <section className={styles.workspace} aria-label="表格看板">{content}</section>
}
