import { useEffect, useState } from 'react'
import type { WorkspaceApiClient } from '../appShell/WorkspaceRouter'
import { Drawer, FeedbackState, StatusTag, type StatusTagTone } from '../ui'
import { getNotificationDeliveries, resendUnknownDelivery, retryNotificationDelivery } from './api'
import { formatNotificationTime } from './contracts'
import type { NotificationDelivery, NotificationRule } from './types'
import shared from '../officeMessage/OfficeMessage.module.css'
import styles from './TableEmailNotifications.module.css'

type Props = { client: WorkspaceApiClient; rule: NotificationRule | null; canRetry: boolean; onClose: () => void }
const labels: Record<NotificationDelivery['status'], string> = { queued: '等待发送', sending: '发送中', unknown: '发送结果待核对', retrying: '等待重试', sent: '邮件服务器已接受', failed: '发送失败', cancelled: '已取消' }
const tones: Record<NotificationDelivery['status'], StatusTagTone> = { queued: 'info', sending: 'info', unknown: 'warning', retrying: 'warning', sent: 'success', failed: 'danger', cancelled: 'neutral' }

export function NotificationDeliveriesDrawer({ client, rule, canRetry, onClose }: Props) {
  const [deliveries, setDeliveries] = useState<NotificationDelivery[]>([])
  const [loading, setLoading] = useState(true)
  const [retrying, setRetrying] = useState<number | null>(null)
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')
  const [unknownOnly, setUnknownOnly] = useState(!rule)
  const [review, setReview] = useState<NotificationDelivery | null>(null)
  const [reason, setReason] = useState('')
  const [reload, setReload] = useState(0)

  useEffect(() => {
    const controller = new AbortController()
    setLoading(true)
    setError('')
    void getNotificationDeliveries(client, rule?.id ?? 0, controller.signal, unknownOnly).then((result) => {
      if (controller.signal.aborted) return
      if (result.ok) setDeliveries(result.data)
      else setError(result.error)
      setLoading(false)
    })
    return () => controller.abort()
  }, [client, rule?.id, reload, unknownOnly])

  async function retry(id: number, checked?: NotificationDelivery) {
    if (retrying) return
    setRetrying(id)
    setNotice('')
    setError('')
    const result = checked
      ? await resendUnknownDelivery(client, id, checked.retryVersion, reason.trim())
      : await retryNotificationDelivery(client, id)
    setRetrying(null)
    if (!result.ok) setError(result.error)
    else { setReview(null); setReason(''); setNotice('已安排重新发送，请稍后刷新查看结果。'); setReload((value) => value + 1) }
  }

  return <Drawer open title={rule ? `发送记录 · ${rule.name}` : '待核对邮件'} description="展示当前筛选条件下最近 100 条记录。" size="wide" closeDisabled={Boolean(retrying)} onClose={onClose} footer={<button type="button" disabled={loading || Boolean(retrying)} onClick={() => setReload((value) => value + 1)}>{loading ? '刷新中…' : '刷新记录'}</button>}>
    {rule ? <label><input type="checkbox" checked={unknownOnly} disabled={Boolean(retrying)} onChange={(e) => { setUnknownOnly(e.target.checked); setDeliveries([]); setReview(null) }} /> 仅看待核对记录</label> : null}
    {notice ? <p className={shared.notice} role="status">{notice}</p> : null}
    {error ? <p className={shared.formError} role="alert">{error}</p> : null}
    {loading && !deliveries.length ? <FeedbackState kind="loading" title="正在读取邮件发送记录" /> : !deliveries.length && !error ? <FeedbackState kind="empty" title={unknownOnly ? '暂无待核对记录' : '暂无邮件发送记录'} description={unknownOnly ? undefined : '启用后新增的记录会在检查时生成邮件。'} /> : <div className={styles.deliveryList}>{deliveries.map((delivery) => <article key={delivery.id} className={styles.deliveryItem}>
      <div className={styles.deliveryHeading}><StatusTag tone={tones[delivery.status]}>{labels[delivery.status]}</StatusTag>{canRetry && delivery.status === 'failed' ? <button type="button" disabled={Boolean(retrying)} onClick={() => void retry(delivery.id)}>{retrying === delivery.id ? '提交中…' : '重试发送'}</button> : null}
        {canRetry && delivery.status === 'unknown' && review?.id !== delivery.id ? <button type="button" disabled={Boolean(retrying)} onClick={() => { setReview(delivery); setReason('') }}>核对并重发</button> : null}
      </div>
      {canRetry && delivery.status === 'unknown' && review?.id === delivery.id ? <form className={styles.resendForm} onSubmit={(event) => { event.preventDefault(); if (reason.trim()) void retry(delivery.id, review) }}>
        <p>邮件服务器可能已接收这封邮件。请核对服务器记录，确认重发可能导致收件人收到两封邮件。</p>
        <label>核对结果与重发原因<textarea required maxLength={500} value={reason} disabled={Boolean(retrying)} onChange={(event) => setReason(event.target.value)} /></label>
        <div><button type="button" disabled={Boolean(retrying)} onClick={() => setReview(null)}>取消</button>
          <button type="submit" disabled={!reason.trim() || Boolean(retrying)}>确认可能重复并重发</button></div>
      </form> : null}
      <div className={styles.deliveryMeta}><span>记录 #{delivery.id}</span>{!rule ? <span>规则 #{delivery.ruleId}</span> : null}<span>{rule?.cursorColumn || '源记录'} = {delivery.sourceValue}</span><span>已尝试 {delivery.attempts} 次</span></div>
      <h3>{delivery.subject}</h3><p className={styles.cellText}>收件人：{delivery.recipients.join(', ')}</p>
      <div className={styles.deliveryMeta}><span>创建：{formatNotificationTime(delivery.createdAt)}</span>{delivery.sentAt ? <span>发送：{formatNotificationTime(delivery.sentAt)}</span> : null}</div>
      {delivery.lastError ? <p className={shared.formError}>{delivery.lastError}</p> : null}
      <details><summary>查看邮件正文</summary><p className={styles.bodyText}>{delivery.body}</p></details>
    </article>)}</div>}
  </Drawer>
}
