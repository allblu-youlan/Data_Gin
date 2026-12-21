import { useEffect, useState } from 'react'
import { History, Pencil, Plus, RefreshCcw, ShieldCheck } from 'lucide-react'
import { DataTable, Dialog, FeedbackState, PageCanvas, PageHeader, Section, StatusTag } from '../ui'
import { changeDefinition, getDefinition, getDefinitions, getSemantics, getSources, type OpenApiClient } from './api'
import { DefinitionEditor } from './DefinitionEditor'
import { DefinitionPreview } from './DefinitionPreview'
import { DocumentLinks } from './DocumentLinks'
import { GrantDrawer } from './GrantDrawer'
import { SemanticLibrary } from './SemanticLibrary'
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
  const [section, setSection] = useState('definitions')
  const [draft, setDraft] = useState<DefinitionDraft | null>(null)
  const [versions, setVersions] = useState<OpenApiDefinition | null>(null)
  const [grants, setGrants] = useState<OpenApiDefinition | null>(null)
  const [pending, setPending] = useState<PendingAction | null>(null)
  useEffect(() => {
    const controller = new AbortController()
    setLoading(true)
    setError('')
    void Promise.all([getDefinitions(client, controller.signal), getSources(client, controller.signal), getSemantics(client, controller.signal)]).then(([items, availableSources, fields]) => {
      if (controller.signal.aborted) return
      setDefinitions(items)
      setSources(availableSources)
      setSemantics(fields)
    }).catch((cause: unknown) => { if (!controller.signal.aborted) setError(cause instanceof Error ? cause.message : '开放接口配置加载失败。') }).finally(() => { if (!controller.signal.aborted) setLoading(false) })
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
      setDraft({ id: latest.id, code: latest.code, lockVersion: latest.lockVersion, config: structuredClone(latest.draft), invokeURL: latest.invokeURL })
    } catch (cause) { showNotice(cause instanceof Error ? cause.message : '草稿加载失败。', true) } finally { setBusy(false) }
  }
  function confirm(action: PendingAction) { setActionError(''); setPending(action) }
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
  const pendingTitle = pending?.action === 'publish' ? '发布接口草稿' : pending?.action === 'rollback' ? `回退到 v${pending.version}` : pending?.definition.status === 'ACTIVE' ? '停用开放接口' : '启用开放接口'
  return <PageCanvas>
    <PageHeader eyebrow="OPEN API" title="开放接口配置" description="配置真实对外字段与文档，统一维护业务命名、发布版本和开放账号授权。" actions={<><button type="button" disabled={loading || busy} onClick={refresh}><RefreshCcw aria-hidden="true" />刷新</button><button type="button" className={styles.primary} disabled={loading || busy || !sources.length} onClick={() => setDraft({ id: null, code: '', lockVersion: 0, config: structuredClone(sources[0].config) })}><Plus aria-hidden="true" />新增接口</button></>} />
    <div className={styles.tabs} aria-label="开放接口管理内容"><button type="button" aria-pressed={section === 'definitions'} onClick={() => setSection('definitions')}>接口配置 <span>{definitions.length}</span></button><button type="button" aria-pressed={section === 'semantics'} onClick={() => setSection('semantics')}>业务字段库 <span>{semantics.length}</span></button></div>
    {notice ? <p className={notice.error ? styles.errorNotice : styles.notice} role={notice.error ? 'alert' : 'status'}>{notice.text}</p> : null}
    {error ? <FeedbackState kind="error" title="开放接口配置加载失败" description={error} action={<button type="button" disabled={loading} onClick={refresh}>重试</button>} /> : null}
    {loading && !definitions.length && !sources.length ? <FeedbackState kind="loading" title="正在加载接口和业务字段" /> : section === 'semantics' ? <SemanticLibrary client={client} semantics={semantics} onChanged={refresh} onNotice={showNotice} /> : <Section title="接口目录" description="草稿保存后可预览字段；发布、回退和停用均立即作用于真实对外接口。文档固定链接自动跟随当前线上版本。" flush>
      {!definitions.length ? <FeedbackState kind="empty" title="暂无开放接口配置" description={sources.length ? '选择基础接口，配置显示名称、说明和开放字段后发布。' : '当前没有可用的基础接口。'} /> : <DataTable minWidth={980} scrollLabel="开放接口配置列表"><thead><tr><th scope="col">接口 / 标识</th><th scope="col">基础接口</th><th scope="col">线上状态</th><th scope="col">固定文档链接</th><th scope="col">操作</th></tr></thead><tbody>{definitions.map((definition) => <tr key={definition.id}><td><strong>{definition.title}</strong><code className={styles.cellHint}>{definition.code}</code>{definition.draft.title !== definition.title ? <small className={styles.cellHint}>草稿名称：{definition.draft.title}</small> : null}</td><td>{sources.find((source) => source.id === definition.draft.sourceId)?.title || definition.draft.sourceId}</td><td><StatusTag tone={definition.status === 'ACTIVE' ? 'success' : 'neutral'}>{definition.status === 'ACTIVE' ? '已启用' : definition.status === 'DISABLED' ? '已停用' : '未发布'}</StatusTag><small className={styles.cellHint}>{definition.publishedVersion ? `线上 v${definition.publishedVersion}` : '草稿'}</small></td><td><DocumentLinks definition={definition} onNotice={showNotice} /></td><td><div className={styles.rowActions}><button type="button" disabled={busy || loading} onClick={() => void edit(definition)}><Pencil aria-hidden="true" />编辑</button><button type="button" disabled={busy || loading} onClick={() => confirm({ definition, action: 'publish' })}>发布</button><button type="button" disabled={busy || !definition.publishedVersion} onClick={() => setVersions(definition)}><History aria-hidden="true" />版本</button><button type="button" disabled={busy} onClick={() => setGrants(definition)}><ShieldCheck aria-hidden="true" />授权</button><button type="button" disabled={busy || !definition.publishedVersion} onClick={() => confirm({ definition, action: 'status' })}>{definition.status === 'ACTIVE' ? '停用' : '启用'}</button></div></td></tr>)}</tbody></DataTable>}
    </Section>}
    {draft ? <DefinitionEditor key={draft.id ?? 'new'} client={client} initial={draft} sources={sources} semantics={semantics} onClose={() => setDraft(null)} onSaved={saved} /> : null}
    {versions ? <VersionDrawer client={client} definition={versions} busy={busy} onClose={() => setVersions(null)} onRollback={(version) => confirm({ definition: versions, action: 'rollback', version })} /> : null}
    {grants ? <GrantDrawer key={grants.id} client={client} definition={grants} onClose={() => setGrants(null)} onSaved={() => { setGrants(null); refresh(); showNotice('开放账号授权已保存。') }} /> : null}
    <Dialog open={Boolean(pending)} title={pendingTitle} description={pending?.action === 'status' ? pending.definition.status === 'ACTIVE' ? '停用后，开放账号无法调用此接口；历史版本与授权会保留。' : '启用后，已授权账号可调用当前线上版本。' : '确认后立即更新线上接口和固定文档链接，请核对字段配置。'} closeDisabled={busy} onClose={() => setPending(null)} footer={<><button type="button" disabled={busy} onClick={() => setPending(null)}>取消</button><button type="button" className={styles.primary} disabled={busy} onClick={() => void execute()}>{busy ? '处理中…' : '确认'}</button></>}>
      {pending ? <><p><strong>{pending.definition.draft.title}</strong> <code>{pending.definition.code}</code></p>{pending.action === 'publish' ? <DefinitionPreview config={pending.definition.draft} semantics={semantics} invokeURL={pending.definition.invokeURL} /> : null}</> : null}
      {actionError ? <p className={styles.error} role="alert">{actionError}（如草稿已更新，请取消并刷新列表后重试。）</p> : null}
    </Dialog>
  </PageCanvas>
}
