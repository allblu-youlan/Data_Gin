import { useEffect, useRef, useState } from 'react'
import { DropdownMenu } from 'radix-ui'
import { DataTable, Dialog, FeedbackState, PageCanvas, StatusTag } from '../ui'
import { changeDefinition, getDefinition, loadOpenApiWorkspace, type OpenApiClient } from './api'
import { filterDefinitions } from './fieldMapping'
import { DefinitionEditor } from './DefinitionEditor'
import { DefinitionPreview } from './DefinitionPreview'
import { DocumentLinks } from './DocumentLinks'
import { GrantDrawer } from './GrantDrawer'
import { VersionDrawer } from './VersionDrawer'
import type { DefinitionDraft, OpenApiDefinition, OpenApiSource, SemanticField } from './types'
import styles from './OpenApi.module.css'

type Props = { client: OpenApiClient; refreshVersion?: number }
type PendingAction = { definition: OpenApiDefinition; action: 'publish' | 'rollback' | 'status'; version?: number }

export function OpenApiPage({ client, refreshVersion = 0 }: Props) {
  const [definitions, setDefinitions] = useState<OpenApiDefinition[]>([])
  const [sources, setSources] = useState<OpenApiSource[]>([])
  const [semantics, setSemantics] = useState<SemanticField[]>([])
  const [loading, setLoading] = useState(true)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [actionError, setActionError] = useState('')
  const [notice, setNotice] = useState<{ text: string; error: boolean } | null>(null)
  const [reload, setReload] = useState(0)
  const [query, setQuery] = useState('')
  const [origin, setOrigin] = useState('')
  const [status, setStatus] = useState('')
  const [draft, setDraft] = useState<DefinitionDraft | null>(null)
  const [versions, setVersions] = useState<OpenApiDefinition | null>(null)
  const [grants, setGrants] = useState<OpenApiDefinition | null>(null)
  const [pending, setPending] = useState<PendingAction | null>(null)
  const menuAction = useRef<(() => void) | null>(null)
  useEffect(() => {
    const controller = new AbortController()
    setLoading(true)
    setError('')
    void loadOpenApiWorkspace(client, controller.signal).then((result) => {
      if (controller.signal.aborted) return
      setDefinitions(result.definitions)
      setSources(result.sources)
      setSemantics(result.semantics)
      if (result.imported > 0) setNotice({ text: `已载入 ${result.imported} 个现有接口。`, error: false })
    }).catch((cause: unknown) => { if (!controller.signal.aborted) setError(cause instanceof Error ? cause.message : '现有接口加载失败，请重试。') }).finally(() => { if (!controller.signal.aborted) setLoading(false) })
    return () => controller.abort()
  }, [client, refreshVersion, reload])

  function refresh() { setReload((value) => value + 1) }
  function showNotice(text: string, failed = false) { setNotice({ text, error: failed }) }
  function saved(definition: OpenApiDefinition) {
    setDefinitions((current) => current.some((item) => item.id === definition.id) ? current.map((item) => item.id === definition.id ? definition : item) : [definition, ...current])
    setDraft(null)
    showNotice('接口草稿已保存，发布后会更新对外接口和固定文档。')
  }
  async function edit(definition: OpenApiDefinition) {
    setBusy(true)
    try {
      const latest = await getDefinition(client, definition.id)
      setDraft({ id: latest.id, code: latest.code, lockVersion: latest.lockVersion, config: structuredClone(latest.draft), invokeURL: latest.invokeURL, origin: latest.origin, sourcePermission: latest.sourcePermission })
    } catch (cause) { showNotice(cause instanceof Error ? cause.message : '草稿加载失败。', true) } finally { setBusy(false) }
  }
  function confirm(action: PendingAction) { setActionError(''); setPending(action) }
  function afterMenuClose() { const action = menuAction.current; menuAction.current = null; action?.() }
  async function execute() {
    if (!pending || busy) return
    setBusy(true)
    setActionError('')
    try {
      const body = pending.action === 'rollback' ? { version: pending.version } : pending.action === 'status' ? { enabled: pending.definition.status !== 'ACTIVE' } : {}
      const definition = await changeDefinition(client, pending.definition, pending.action, body)
      setDefinitions((current) => current.map((item) => item.id === definition.id ? definition : item))
      setPending(null)
      setVersions(null)
      showNotice(pending.action === 'status' ? `接口已${definition.status === 'ACTIVE' ? '启用' : '停用'}。` : `接口已发布为 v${definition.publishedVersion}，固定访问链接保持一致。`)
    } catch (cause) { setActionError(cause instanceof Error ? cause.message : '接口操作失败。') } finally { setBusy(false) }
  }
  const filteredDefinitions = filterDefinitions(definitions, query, origin, status)
  function resetFilters() { setQuery(''); setOrigin(''); setStatus('') }
  const pendingTitle = pending?.action === 'publish' ? '发布接口草稿' : pending?.action === 'rollback' ? `回退到 v${pending.version}` : pending?.definition.status === 'ACTIVE' ? '停用开放接口' : '启用开放接口'
  return <PageCanvas>
    <div className={styles.workspaceToolbar}>
      <div className={styles.listFilters}>
        <input type="search" aria-label="搜索接口" placeholder="搜索名称、地址或说明" value={query} onChange={(event) => setQuery(event.currentTarget.value)} />
        <select aria-label="接口来源" value={origin} onChange={(event) => setOrigin(event.currentTarget.value)}><option value="">全部来源</option><option value="NATIVE">现有接口</option><option value="CUSTOM">自定义接口</option></select>
        <select aria-label="接口状态" value={status} onChange={(event) => setStatus(event.currentTarget.value)}><option value="">全部状态</option><option value="ACTIVE">启用</option><option value="DISABLED">停用</option><option value="DRAFT">草稿</option></select>
        {query || origin || status ? <button type="button" className={styles.textButton} onClick={resetFilters}>清空筛选</button> : null}
        <span className={styles.hint} role="status">{filteredDefinitions.length} / {definitions.length} 个接口</span>
      </div>
      <div className={styles.actions}>{loading && definitions.length > 0 ? <span className={styles.hint} role="status">正在同步接口…</span> : null}<button type="button" disabled={loading || busy} onClick={refresh}>刷新</button><button type="button" disabled={loading || busy || Boolean(error) || !sources.length} onClick={() => setDraft({ id: null, code: '', lockVersion: 0, config: structuredClone(sources[0].config), origin: 'CUSTOM' })}>新建自定义接口</button></div>
    </div>
    {notice ? <p className={notice.error ? styles.errorNotice : styles.notice} role={notice.error ? 'alert' : 'status'}>{notice.text}</p> : null}
    {error ? <FeedbackState kind="error" title="现有接口加载失败" description={error} action={<button type="button" disabled={loading} onClick={refresh}>重试</button>} /> : null}
    {loading && !definitions.length ? <FeedbackState kind="loading" title="正在载入现有接口…" /> : !definitions.length ? !error ? <FeedbackState kind="empty" title="暂无可配置接口" description="刷新后会自动载入现有开放接口。" /> : null : <DataTable containerClassName={styles.definitionList} density="compact" minWidth={1040} scrollLabel="开放接口配置列表"><thead><tr><th scope="col">接口 / 调用地址</th><th scope="col">来源 / 权限</th><th scope="col">状态</th><th scope="col">文档</th><th scope="col">操作</th></tr></thead><tbody>{filteredDefinitions.map((definition) => <tr key={definition.id}>
      <td><strong>{definition.title}</strong><code className={styles.invokePath}>{definition.invokeURL || definition.code}</code>{definition.draft.title !== definition.title ? <small className={styles.cellHint}>草稿：{definition.draft.title}</small> : null}</td>
      <td><span>{definition.origin === 'NATIVE' ? '现有接口 · 沿用原权限' : '自定义接口'}</span><small className={styles.cellHint} title={definition.origin === 'NATIVE' ? '账号授权在原账号数据授权中管理。' : undefined}>{definition.sourcePermission || sources.find((source) => source.id === definition.draft.sourceId)?.permission || '—'}</small></td>
      <td><StatusTag tone={definition.status === 'ACTIVE' ? 'success' : 'neutral'}>{definition.status === 'ACTIVE' ? '启用' : definition.status === 'DISABLED' ? '停用' : '草稿'}</StatusTag><small className={styles.cellHint}>{definition.publishedVersion ? `v${definition.publishedVersion}` : '未发布'}</small></td>
      <td><DocumentLinks definition={definition} onNotice={showNotice} /></td>
      <td><div className={styles.actions}><button type="button" className={styles.textButton} disabled={busy || loading} onClick={() => void edit(definition)}>配置</button><DropdownMenu.Root><DropdownMenu.Trigger asChild><button type="button" className={styles.textButton} aria-label={`${definition.title} 更多操作`} disabled={busy || loading}>更多</button></DropdownMenu.Trigger><DropdownMenu.Portal><DropdownMenu.Content className={styles.actionMenu} align="end" sideOffset={4} onCloseAutoFocus={afterMenuClose}><DropdownMenu.Item className={styles.menuItem} onSelect={() => { menuAction.current = () => confirm({ definition, action: 'publish' }) }}>发布草稿</DropdownMenu.Item><DropdownMenu.Item className={styles.menuItem} disabled={!definition.publishedVersion} onSelect={() => { menuAction.current = () => setVersions(definition) }}>版本与下载</DropdownMenu.Item>{definition.origin !== 'NATIVE' ? <DropdownMenu.Item className={styles.menuItem} onSelect={() => { menuAction.current = () => setGrants(definition) }}>账号授权</DropdownMenu.Item> : null}<DropdownMenu.Separator className={styles.menuSeparator} /><DropdownMenu.Item className={styles.menuItem} disabled={!definition.publishedVersion} onSelect={() => { menuAction.current = () => confirm({ definition, action: 'status' }) }}>{definition.status === 'ACTIVE' ? '停用接口' : '启用接口'}</DropdownMenu.Item></DropdownMenu.Content></DropdownMenu.Portal></DropdownMenu.Root></div></td>
    </tr>)}{!filteredDefinitions.length ? <tr><td colSpan={5} className={styles.fieldEmpty}>没有匹配接口。<button type="button" onClick={resetFilters}>清空筛选</button></td></tr> : null}</tbody></DataTable>}
    {draft ? <DefinitionEditor key={draft.id ?? 'new'} client={client} initial={draft} sources={sources} semantics={semantics} onClose={() => setDraft(null)} onSaved={saved} /> : null}
    {versions ? <VersionDrawer client={client} definition={versions} busy={busy} onClose={() => setVersions(null)} onRollback={(version) => confirm({ definition: versions, action: 'rollback', version })} /> : null}
    {grants ? <GrantDrawer key={grants.id} client={client} definition={grants} onClose={() => setGrants(null)} onSaved={() => { setGrants(null); refresh(); showNotice('开放账号授权已保存。') }} /> : null}
    <Dialog open={Boolean(pending)} title={pendingTitle} description={pending?.action === 'status' ? pending.definition.status === 'ACTIVE' ? '停用后将拒绝调用。' : '启用当前线上版本。' : pending?.definition.origin === 'NATIVE' ? '发布后在原调用地址生效，账号权限沿用原配置。' : '发布后立即更新接口与文档。'} closeDisabled={busy} onClose={() => setPending(null)} footer={<><button type="button" disabled={busy} onClick={() => setPending(null)}>取消</button><button type="button" className={styles.primary} disabled={busy} onClick={() => void execute()}>{busy ? '处理中…' : '确认'}</button></>}>
      {pending ? <><p><strong>{pending.definition.draft.title}</strong> <code>{pending.definition.code}</code></p>{pending.action === 'publish' ? <DefinitionPreview config={pending.definition.draft} semantics={semantics} invokeURL={pending.definition.invokeURL} /> : null}</> : null}
      {actionError ? <p className={styles.error} role="alert">{actionError}（如草稿已更新，请取消并刷新列表后重试。）</p> : null}
    </Dialog>
  </PageCanvas>
}
