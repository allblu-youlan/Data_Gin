import { Save } from 'lucide-react'
import { useEffect, useRef, useState } from 'react'
import { DataTable, FeedbackState, PageCanvas, PageHeader, Section, StatusTag } from '../../ui'
import { buildOrderPushPolicyDraft, buildOrderPushPolicyPayload, parseOrderPushPolicyEnvelope, parseSavedOrderPushPolicy, policyDeliveryRatio, policyEnabled, type OrderPushPolicyDraft, type OrderPushTargetOption } from '../orderPushPolicyContracts'
import type { ConfigurationClient } from '../types'
import { OrderPushRoutesSection } from './OrderPushRoutesSection'
import styles from './PushPolicyPage.module.css'

export function PushPolicyPage({ client, canManage, refreshVersion }: { client: ConfigurationClient; canManage: boolean; refreshVersion: number }) {
  const [options, setOptions] = useState<OrderPushTargetOption[]>([])
  const [draft, setDraft] = useState<OrderPushPolicyDraft[]>([])
  const [loading, setLoading] = useState(true)
  const [retry, setRetry] = useState(0)
  const [saving, setSaving] = useState(false)
  const [dirty, setDirty] = useState(false)
  const [remoteChanged, setRemoteChanged] = useState(false)
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')
  const requestRef = useRef<AbortController | null>(null)
  const discardRequestRef = useRef<AbortController | null>(null)
  const saveInFlightRef = useRef(false)
  const dirtyRef = useRef(false)

  useEffect(() => { dirtyRef.current = dirty }, [dirty])
  useEffect(() => () => discardRequestRef.current?.abort(), [])
  useEffect(() => {
    requestRef.current?.abort()
    const controller = new AbortController()
    requestRef.current = controller
    async function load() {
      setLoading(true); setError('')
      try {
        const response = await client('/v1/order-push-skip-config', { method: 'GET', signal: controller.signal, showResult: false, silentLoading: true })
        if (controller.signal.aborted) return
        const parsed = response.ok ? parseOrderPushPolicyEnvelope(response.data) : null
        if (!parsed) { setError(response.error?.message || '订单少推送策略暂时不可用。'); return }
        if (dirtyRef.current) { setRemoteChanged(true); setNotice('服务端策略或目标列表已变化，当前草稿已保留，请点击“放弃修改”同步最新配置。'); return }
        setOptions(parsed.options); setDraft(buildOrderPushPolicyDraft(parsed.config, parsed.options)); setDirty(false); setRemoteChanged(false)
      } catch { if (!controller.signal.aborted) setError('订单少推送策略暂时不可用。') } finally { if (!controller.signal.aborted) setLoading(false) }
    }
    void load()
    return () => controller.abort()
  }, [client, refreshVersion, retry])

  async function reloadDiscardingDraft() {
    if (saving) return
    discardRequestRef.current?.abort()
    const controller = new AbortController()
    discardRequestRef.current = controller
    setNotice(''); setError(''); setLoading(true)
    try {
      const response = await client('/v1/order-push-skip-config', { method: 'GET', signal: controller.signal, showResult: false, silentLoading: true })
      if (controller.signal.aborted || discardRequestRef.current !== controller) return
      const parsed = response.ok ? parseOrderPushPolicyEnvelope(response.data) : null
      if (!parsed) { setError(response.error?.message || '订单少推送策略暂时不可用。'); return }
      setOptions(parsed.options); setDraft(buildOrderPushPolicyDraft(parsed.config, parsed.options)); dirtyRef.current = false; setDirty(false); setRemoteChanged(false)
    } catch { if (!controller.signal.aborted) setError('订单少推送策略暂时不可用。') } finally { if (discardRequestRef.current === controller) { discardRequestRef.current = null; setLoading(false) } }
  }

  async function save() {
    if (!canManage || saving || saveInFlightRef.current || remoteChanged) return
    const validation = buildOrderPushPolicyPayload(draft, options)
    if (!validation.ok) { setError(validation.error); return }
    requestRef.current?.abort(); requestRef.current = null
    saveInFlightRef.current = true; setSaving(true); setError(''); setNotice('')
    try {
      const response = await client('/v1/order-push-skip-config', { method: 'PUT', body: validation.payload, showResult: false, silentLoading: true })
      const saved = response.ok ? parseSavedOrderPushPolicy(response.data) : null
      if (!saved) { setError(response.error?.message || '订单少推送策略保存未完成。'); return }
      setDraft(buildOrderPushPolicyDraft(saved, options)); dirtyRef.current = false; setDirty(false); setRemoteChanged(false); setNotice('订单少推送策略已保存。')
    } catch { setError('订单少推送策略保存未完成。') } finally { saveInFlightRef.current = false; setSaving(false) }
  }

  function update(index: number, key: 'cycle' | 'skip', value: string) {
    if (!canManage || saving || !/^\d*$/.test(value)) return
    setDraft((current) => current.map((item, itemIndex) => itemIndex === index ? { ...item, [key]: value } : item))
    dirtyRef.current = true; setDirty(true); setNotice('')
  }

  const pageBusy = loading || saving
  return <PageCanvas>
    <PageHeader title="订单推送策略" actions={!canManage && <StatusTag tone="neutral">只读权限</StatusTag>} />
    <OrderPushRoutesSection client={client} canManage={canManage} refreshVersion={refreshVersion} policyDirty={dirty}
      onSaved={() => {
        setOptions([])
        setDraft([])
        setNotice('')
        setLoading(true)
        setRetry((value) => value + 1)
      }} />
    <Section title="订单少推配置" description="每个循环跳过最后 N 单，0 / 0 关闭少推。保存后应用于全部目标。"
      actions={canManage && <>
        {dirty && <button type="button" disabled={pageBusy} onClick={() => void reloadDiscardingDraft()}>放弃修改</button>}
        <button className={styles.primary} type="button" disabled={pageBusy || !dirty || remoteChanged} onClick={() => void save()}>
          <Save aria-hidden="true" />{saving ? '保存中…' : remoteChanged ? '请先同步' : '保存策略'}
        </button>
      </>}>
      {notice && <p className={styles.notice} role="status">{notice}</p>}
      {error && <FeedbackState kind="error" title="推送策略提示" description={error} action={!dirty ? <button type="button" disabled={pageBusy} onClick={() => setRetry(v => v + 1)}>重试读取</button> : undefined} />}
      {loading && draft.length === 0 ? <FeedbackState kind="loading" title="正在加载推送策略" /> : options.length === 0 ? <FeedbackState kind="empty" title="暂无可配置推送目标" /> : <fieldset className={styles.policyList} disabled={!canManage || pageBusy}>
        <DataTable minWidth={650} aria-label="目标订单策略">
          <thead><tr><th scope="col">推送目标</th><th scope="col" className={styles.number}>循环总单数（单）</th><th scope="col" className={styles.number}>少推单数（单）</th><th scope="col" className={styles.number}>预计推送比例</th><th scope="col">状态</th></tr></thead>
          <tbody>{draft.map((item, index) => <tr key={item.code}>
            <td data-label="推送目标"><span><strong>{item.name}</strong> <code>{item.code}</code></span></td>
            <td data-label="循环总单数（单）" className={styles.number}><input aria-label={item.name + '循环总单数'} inputMode="numeric" value={item.cycle} onChange={event => update(index, 'cycle', event.currentTarget.value)} /></td>
            <td data-label="少推单数（单）" className={styles.number}><input aria-label={item.name + '少推单数'} inputMode="numeric" value={item.skip} onChange={event => update(index, 'skip', event.currentTarget.value)} /></td>
            <td data-label="预计推送比例" className={styles.number}>{policyDeliveryRatio(item)}</td>
            <td data-label="状态"><StatusTag tone={policyEnabled(item) ? 'warning' : 'neutral'}>{policyEnabled(item) ? '已启用' : '不启用'}</StatusTag></td>
          </tr>)}</tbody>
        </DataTable>
      </fieldset>}
      <p className={styles.contractNote}>预计推送比例按（循环总单数 − 少推单数）÷ 循环总单数计算。每次任务最多 100 条，从第 1 条重新计数，任务策略 JSON 中的少推配置优先。</p>
    </Section>
  </PageCanvas>
}
