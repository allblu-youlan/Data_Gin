import { formatShanghaiDateTime } from '../../dateTime.js'
import { deliveryFailed, deliveryStatusLabels, monitoringStatusTone, pipelineRunStatusLabel } from '../contracts'
import type { DataStatisticsSummary, HealthSummary, MallWeatherMetricsSummary } from '../../monitoring'
import { DataTable, FeedbackState, MetricStrip, PageCanvas, PageHeader, Section, StatusTag } from '../../ui'
import styles from './RunOverviewPage.module.css'
import type { DeliveryStatus, PipelineRun } from '../types'

export type OverviewPipelineRun = Pick<PipelineRun, 'id' | 'trace_id' | 'run_type' | 'trigger_type' | 'status' | 'total_count' | 'success_count' | 'failed_count' | 'started_at'>

export interface OverviewDeliveryLog {
  id: number
  destination_name: string
  destination_code: string
  destination_id: number
  http_status: number
  status: DeliveryStatus
  sent_at: string | null
}

export interface RunOverviewPageProps {
  runs: OverviewPipelineRun[]
  deliveryLogs: OverviewDeliveryLog[]
  monitoring: {
    statistics: DataStatisticsSummary | null
    weather: MallWeatherMetricsSummary | null
    health: HealthSummary | null
  }
  stale: boolean
  overviewTotals: { runs: number | null; deliveryLogs: number | null }
  onRefresh?: () => void
  onLoadSteps: (runId: number) => void
}

export function RunOverviewPage({ runs, deliveryLogs, monitoring, stale, overviewTotals, onLoadSteps, onRefresh }: RunOverviewPageProps) {
  const failedLogs = deliveryLogs.filter((log) => deliveryFailed(log.status))
  const needsReview = deliveryLogs.filter((log) => log.status === 'unknown')
  const recentIssues = deliveryLogs.filter((log) => deliveryFailed(log.status) || log.status === 'unknown')
  const runningRuns = runs.filter((run) => run.status === 'running')
  const loadedRunTotal = sum(runs, 'success_count') + sum(runs, 'failed_count')
  const successRate = loadedRunTotal > 0 ? sum(runs, 'success_count') / loadedRunTotal : null
  const delivered = deliveryLogs.filter((log) => log.status === 'success').length
  const confirmedCount = delivered + failedLogs.length
  const deliveryRate = confirmedCount > 0 ? delivered / confirmedCount : null
  const hasRuns = overviewTotals.runs !== null || runs.length > 0
  const hasLogs = overviewTotals.deliveryLogs !== null || deliveryLogs.length > 0

  return (
    <PageCanvas className={styles.page}>
      <PageHeader title="运行概览" actions={onRefresh && <button type="button" onClick={onRefresh}>刷新</button>} />
      <MetricStrip className={styles.metrics} label="今日运行关键指标" items={[
        { key: 'runs', label: '今日运行', value: overviewTotals.runs ?? (hasRuns ? runs.length : '—'), detail: '北京时间今日' },
        { key: 'rate', label: '运行成功率', value: successRate === null ? '—' : `${(successRate * 100).toFixed(1)}%`, detail: '已加载成功量 / 已处理量' },
        { key: 'running', label: '待处理运行', value: hasRuns ? runningRuns.length : '—', detail: '已加载记录中运行中的任务' },
        { key: 'failed', label: '已加载失败交付 / 今日总量', value: hasLogs ? `${failedLogs.length} / ${overviewTotals.deliveryLogs ?? '—'}` : '—' },
      ]} />
      {stale && <div className={styles.stale} role="status">部分数据更新失败，以下显示最近可用结果。{onRefresh && <button type="button" onClick={onRefresh}>重试</button>}</div>}
      <Section title="最近流水线运行" flush>
        <OverviewRunTable runs={runs} onLoadSteps={onLoadSteps} />
      </Section>
      <aside className={styles.monitoring} aria-label="交付健康度与最近异常">
        <section><h2>交付健康度</h2>
          <p>{hasLogs ? `已加载 ${deliveryLogs.length} 条交付记录` : '暂无可用交付数据'}</p>
          {hasLogs && <p>推送成功 {delivered} · 推送失败 {failedLogs.length} · 待核对 {needsReview.length} · 已知结果成功率 {deliveryRate === null ? '—' : `${(deliveryRate * 100).toFixed(1)}%`}</p>}
        </section>
        <section><h2>最近异常</h2>
          {recentIssues.slice(0, 4).map((log) => <p key={log.id}>{formatDate(log.sent_at)} · {log.destination_name || log.destination_code || `目标 #${log.destination_id}`} · {deliveryStatusLabels[log.status]} · HTTP {log.http_status || '—'}</p>)}
          {!!monitoring.weather?.firingAlerts && <p>天气服务告警 {monitoring.weather.firingAlerts} 条</p>}
          {!recentIssues.length && !monitoring.weather?.firingAlerts && <p>{hasLogs ? '已加载记录中暂无异常' : '暂无可用异常数据'}</p>}
        </section>
      </aside>
      <section className={styles.service}><h2>服务摘要</h2>
        <p>{monitoring.health?.healthy ? '服务正常' : '状态未知'} · 接收 {monitoring.statistics?.totalCount ?? '—'} · 已处理 {monitoring.statistics?.processedCount ?? '—'} · 处理失败 {monitoring.statistics?.errorCount ?? '—'}</p>
      </section>
    </PageCanvas>
  )
}

const runNames: Record<string, string> = { fetch: '拉取', ingest: '接收', transform: '清洗', delivery: '推送' }
const triggerNames: Record<string, string> = { manual: '手动', schedule: '定时', cron: '定时', api: '接口' }

function OverviewRunTable({ runs, onLoadSteps }: { runs: OverviewPipelineRun[]; onLoadSteps: (runId: number) => void }) {
  if (!runs.length) return <FeedbackState kind="empty" title="暂无已加载运行记录" />
  return <DataTable containerClassName={styles.table} density="compact" minWidth={580} scrollLabel="最近流水线运行记录">
    <thead><tr><th>运行任务</th><th>触发方式</th><th>状态</th><th className={styles.number}>成功 / 失败 / 总数</th><th>开始时间</th><th>操作</th></tr></thead>
    <tbody>{runs.slice(0, 12).map((run) => <tr key={run.id}>
      <td title={run.trace_id}>#{run.id} {runNames[run.run_type] ?? run.run_type}</td>
      <td data-label="触发方式">{triggerNames[run.trigger_type] ?? (run.trigger_type || '—')}</td>
      <td data-label="状态"><StatusTag tone={monitoringStatusTone(run.status)}>{pipelineRunStatusLabel(run.status)}</StatusTag></td>
      <td data-label="成功 / 失败 / 总数" className={styles.number}>{run.success_count} / {run.failed_count} / {run.total_count}</td>
      <td data-label="开始时间">{formatDate(run.started_at)}</td>
      <td data-label="操作"><button type="button" onClick={() => onLoadSteps(run.id)}>查看步骤</button></td>
    </tr>)}</tbody>
  </DataTable>
}

function formatDate(value: string | null) {
  return formatShanghaiDateTime(value, '-')
}

function sum(items: OverviewPipelineRun[], key: 'success_count' | 'failed_count') {
  return items.reduce((total, item) => total + (Number(item[key]) || 0), 0)
}
