import { useEffect, useState } from 'react'
import { Drawer, FeedbackState } from '../ui'
import type { DataAuthorizationAccount } from '../dataAuthorization'
import { getGrants, queryAccounts, saveGrants, type OpenApiClient } from './api'
import type { OpenApiDefinition, OpenApiGrant } from './types'
import styles from './OpenApi.module.css'

type Props = { client: OpenApiClient; definition: OpenApiDefinition; onClose: () => void; onSaved: () => void }

function localDateTime(value: string) {
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return ''
  return new Date(date.getTime() - date.getTimezoneOffset() * 60_000).toISOString().slice(0, 16)
}

export function GrantDrawer({ client, definition, onClose, onSaved }: Props) {
  const [accounts, setAccounts] = useState<DataAuthorizationAccount[]>([])
  const [grants, setGrants] = useState<OpenApiGrant[]>([])
  const [selected, setSelected] = useState<number[]>([])
  const [keyword, setKeyword] = useState('')
  const [pagination, setPagination] = useState({ hasMore: false, nextBeforeId: 0 })
  const [loading, setLoading] = useState(true)
  const [saving, setSaving] = useState(false)
  const [initialized, setInitialized] = useState(false)
  const [error, setError] = useState('')
  const [expiryMode, setExpiryMode] = useState('permanent')
  const [expiresAt, setExpiresAt] = useState('')
  const [reload, setReload] = useState(0)
  useEffect(() => {
    const controller = new AbortController()
    setLoading(true)
    setError('')
    void Promise.all([getGrants(client, definition.id, controller.signal), queryAccounts(client, '', 0, controller.signal)]).then(([items, data]) => {
      if (controller.signal.aborted) return
      setGrants(items)
      setSelected(items.map((item) => item.accountId))
      setAccounts(data.accounts)
      setPagination(data.pagination)
      const expiry = items[0]?.expiresAt || ''
      setExpiryMode(items.every((item) => (item.expiresAt || '') === expiry) ? expiry ? 'date' : 'permanent' : '')
      setExpiresAt(expiry ? localDateTime(expiry) : '')
      setInitialized(true)
    }).catch((cause: unknown) => { if (!controller.signal.aborted) setError(cause instanceof Error ? cause.message : '账号授权加载失败。') }).finally(() => { if (!controller.signal.aborted) setLoading(false) })
    return () => controller.abort()
  }, [client, definition.id, reload])

  async function search(append = false) {
    if (loading || saving) return
    setLoading(true)
    setError('')
    try {
      const data = await queryAccounts(client, keyword, append ? pagination.nextBeforeId : 0)
      setAccounts((current) => append ? Array.from(new Map([...current, ...data.accounts].map((account) => [account.id, account])).values()) : data.accounts)
      setPagination(data.pagination)
    } catch (cause) { setError(cause instanceof Error ? cause.message : '账号查询失败。') } finally { setLoading(false) }
  }
  async function save() {
    if (saving || !initialized) return
    setError('')
    if (!expiryMode) { setError('请选择本次保存的统一有效期。'); return }
    const expiry = expiryMode === 'date' ? new Date(expiresAt) : null
    if (expiry && (Number.isNaN(expiry.getTime()) || expiry.getTime() <= Date.now())) { setError('有效期须晚于当前时间。'); return }
    setSaving(true)
    try { await saveGrants(client, definition.id, selected, expiry?.toISOString()); onSaved() } catch (cause) { setError(cause instanceof Error ? cause.message : '授权保存失败。') } finally { setSaving(false) }
  }
  const hiddenSelections = selected.filter((id) => !accounts.some((account) => account.id === id))
  function toggle(id: number, checked: boolean) { setSelected((current) => checked ? [...current, id] : current.filter((value) => value !== id)) }

  return <Drawer open title={`${definition.title} · 开放账号授权`} description="从已有开放接口账号中选择。账号还需具备基础接口对应的平台数据权限。" size="medium" closeDisabled={saving} onClose={onClose} footer={<><button type="button" disabled={saving} onClick={onClose}>取消</button><button type="button" className={styles.primary} disabled={saving || loading || !initialized} onClick={() => void save()}>{saving ? '保存中…' : `保存授权（${selected.length}）`}</button></>}>
    <div className={styles.form}>
      <form className={styles.search} onSubmit={(event) => { event.preventDefault(); void search() }}><label>搜索开放接口账号<input value={keyword} disabled={saving} placeholder="账号、邮箱或名称" onChange={(event) => setKeyword(event.currentTarget.value)} /></label><button type="submit" disabled={loading || saving}>查询</button></form>
      {error ? <p className={styles.error} role="alert">{error}{!initialized ? <button type="button" onClick={() => setReload((value) => value + 1)}>重试</button> : null}</p> : null}
      {loading ? <FeedbackState kind="loading" title="正在加载开放接口账号" /> : null}
      {initialized ? <>
        <p className={styles.hint}>已选 {selected.length} 个账号。取消勾选并保存会移除该账号对此接口的授权。</p>
        <div className={styles.accountList}>{accounts.map((account) => <label className={styles.account} key={account.id}><input type="checkbox" checked={selected.includes(account.id)} disabled={saving || account.credentialStatus === 'REVOKED' && !selected.includes(account.id)} onChange={(event) => toggle(account.id, event.currentTarget.checked)} /><span><strong>{account.nickname || account.account}</strong><small>{account.account} · #{account.id}{account.credentialStatus === 'REVOKED' ? ' · 凭证已撤销' : ''}</small></span></label>)}{hiddenSelections.map((id) => <label className={styles.account} key={id}><input type="checkbox" checked disabled={saving} onChange={() => toggle(id, false)} /><span>{grants.find((grant) => grant.accountId === id)?.accountName || `已选账号 #${id}`}<small>保留在当前选择中</small></span></label>)}</div>
        {!accounts.length && !loading ? <FeedbackState kind="empty" title="没有匹配的账号" description="可更换关键字，或前往账号与权限开通开放接口账号。" /> : null}
        {pagination.hasMore ? <button type="button" disabled={loading || saving} onClick={() => void search(true)}>加载更多账号</button> : null}
        <div className={styles.twoColumns}><label>统一有效期<select value={expiryMode} disabled={saving} onChange={(event) => setExpiryMode(event.currentTarget.value)}><option value="" disabled>原授权有效期不同，请选择</option><option value="permanent">永久有效</option><option value="date">指定截止时间</option></select></label>{expiryMode === 'date' ? <label>截止时间<input type="datetime-local" required value={expiresAt} disabled={saving} onChange={(event) => setExpiresAt(event.currentTarget.value)} /></label> : null}</div>
        <p className={styles.hint}>保存后，所选账号统一使用上述有效期。</p>
      </> : null}
    </div>
  </Drawer>
}
