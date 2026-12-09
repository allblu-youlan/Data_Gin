import { useEffect, useRef, useState } from 'react'
import { PageCanvas, PageHeader, FilterToolbar, Section, Button, DataTable } from '../ui'
import { SalesMetrics } from './SalesMetrics'
import { businessOverviewMallsPath, parseBusinessOverviewMalls, type BusinessOverviewMall } from '../businessOverview'
import { mallWeatherSkyconLabel } from '../mallWeather'
import type { WorkspaceApiClient } from '../appShell/WorkspaceRouter'
import {
  salesBasis, isSalesDate, parseSalesSummary, salesPeriodRange, salesSummaryPath,
  type SalesDateRange, type SalesPeriod, type SalesSummary, type SalesSummaryMetrics,
} from './contracts'
import styles from './SalesSummaryPage.module.css'

export type SalesSummaryPageProps = {
  refreshVersion?: number
  client: WorkspaceApiClient
  username: string
  onNavigate?: (target: 'business-overview' | 'store-info' | 'report-center') => void
  onLogout?: () => void
  onOpenNavigation?: () => void
}

type MetricDefinition = { key: keyof SalesSummaryMetrics; label: string; format?: 'money' | 'percent' | 'ratio' }
const metrics: MetricDefinition[] = [
  { key: 'salesAmount', label: '销售金额（元）', format: 'money' },
  { key: 'salesTarget', label: '销售指标' },
  { key: 'salesAchievementRate', label: '销售达成率', format: 'percent' },
  { key: 'averageOrderValue', label: '客单价（元）', format: 'money' },
  { key: 'itemsPerOrder', label: '连带率', format: 'ratio' },
  { key: 'quantityTarget', label: '销量指标' },
  { key: 'conversionRate', label: '转化率' },
  { key: 'memberSalesRatio', label: '会员销售占比', format: 'percent' },
  { key: 'totalQuantity', label: '总件数' },
  { key: 'salesQuantity', label: '销售件数' },
  { key: 'returnQuantity', label: '退货件数' },
  { key: 'orderCount', label: '销售笔数' },
  { key: 'averageItemPrice', label: '件单价（元）', format: 'money' },
  { key: 'discountRate', label: '销售折扣率', format: 'percent' },
]

function formatMetric(value: number, format: MetricDefinition['format']) {
  if (format === 'money') return value.toLocaleString('en-US', { maximumFractionDigits: 2 })
  if (format === 'percent') return `${Number(value.toFixed(2))}%`
  if (format === 'ratio') return Number(value.toFixed(2)).toString()
  return Math.round(value).toString()
}

export function SalesSummaryPage({ client, refreshVersion: workspaceRevision = 0 }: SalesSummaryPageProps) {
  const surface = useRef<HTMLDivElement>(null)
  const [malls, setMalls] = useState<BusinessOverviewMall[]>([])
  const [mallCode, setMallCode] = useState('')
  const [period, setPeriod] = useState<SalesPeriod>('today')
  const [range, setRange] = useState<SalesDateRange>(() => salesPeriodRange('today'))
  const [draftRange, setDraftRange] = useState(range)
  const [datePickerOpen, setDatePickerOpen] = useState(false)
  const [dateError, setDateError] = useState('')
  const [summary, setSummary] = useState<SalesSummary | null>(null)
  const [loading, setLoading] = useState(true)
  const [mallLoading, setMallLoading] = useState(true)
  const [mallError, setMallError] = useState('')
  const [summaryError, setSummaryError] = useState('')
  const [systemMessage, setSystemMessage] = useState('')
  const [refreshVersion, setRefreshVersion] = useState(0)
  const [mallRefreshVersion, setMallRefreshVersion] = useState(0)

  useEffect(() => {
    const controller = new AbortController()
    async function loadMalls() {
      setMallLoading(true)
      setMallError('')
      try {
        let afterID = 0
        const items: BusinessOverviewMall[] = []
        while (!controller.signal.aborted) {
          const response = await client(businessOverviewMallsPath(afterID, 200), { method: 'GET', showResult: false, silentLoading: true, signal: controller.signal })
          if (controller.signal.aborted) return
          if (!response.ok) throw new Error(response.status === 403 ? '当前账号无权读取商场列表。' : '商场列表加载失败，请点击刷新重试。')
          const page = parseBusinessOverviewMalls(response.data)
          if (!page) throw new Error('商场列表响应异常，请点击刷新重试。')
          items.push(...page.items)
          if (page.items.length < 200 || page.nextAfterId <= afterID) break
          afterID = page.nextAfterId
        }
        if (controller.signal.aborted) return
        setMalls(items)
        setMallCode((current) => items.some((mall) => mall.mallCode === current) ? current : items[0]?.mallCode ?? '')
        if (!items.length) setSystemMessage('当前账号暂无可访问的商场。')
      } catch (error) {
        if (!controller.signal.aborted) setMallError(error instanceof Error ? error.message : '商场列表加载失败，请点击刷新重试。')
      } finally {
        if (!controller.signal.aborted) setMallLoading(false)
      }
    }
    void loadMalls()
    return () => controller.abort()
  }, [client, mallRefreshVersion, workspaceRevision])

  useEffect(() => {
    if (!mallCode) { setSummary(null); setLoading(false); return }
    const controller = new AbortController()
    async function loadSummary() {
      setLoading(true)
      setSummary((previous) => previous?.mall.mallCode === mallCode && previous.startDate === range.startDate && previous.endDate === range.endDate ? previous : null)
      setSummaryError('')
      try {
        const response = await client(salesSummaryPath(mallCode, range), { method: 'GET', showResult: false, silentLoading: true, signal: controller.signal })
        if (controller.signal.aborted) return
        if (!response.ok) {
          if (response.status === 403 || response.status === 401) setSummary(null)
          throw new Error(response.status === 403 ? '当前账号无权查询该商场销售数据。' : '销售数据加载失败，请点击刷新重试。')
        }
        const parsed = parseSalesSummary(response.data, mallCode, range)
        if (!parsed) throw new Error('销售数据响应异常，请点击刷新重试。')
        setSummary(parsed)
      } catch (error) {
        if (!controller.signal.aborted) setSummaryError(error instanceof Error ? error.message : '销售数据加载失败，请点击刷新重试。')
      } finally {
        if (!controller.signal.aborted) setLoading(false)
      }
    }
    void loadSummary()
    return () => controller.abort()
  }, [client, mallCode, range, refreshVersion, workspaceRevision])

  function refresh() {
    setSystemMessage('')
    if (mallError || !malls.length) setMallRefreshVersion((value) => value + 1)
    setRefreshVersion((value) => value + 1)
  }

  function selectPeriod(next: Exclude<SalesPeriod, 'custom'>) {
    setPeriod(next)
    setRange(salesPeriodRange(next))
    setDatePickerOpen(false)
    setSystemMessage('')
  }

  function applyDateRange() {
    if (!isSalesDate(draftRange.startDate) || !isSalesDate(draftRange.endDate) || draftRange.startDate > draftRange.endDate) {
      setDateError('请选择有效日期，开始日期不能晚于结束日期。')
      return
    }
    setPeriod('custom')
    setRange(draftRange)
    setDatePickerOpen(false)
    setDateError('')
  }

  async function toggleFullscreen() {
    try {
      if (document.fullscreenElement) await document.exitFullscreen()
      else await surface.current?.requestFullscreen()
    } catch {
      setSystemMessage('当前浏览器暂不支持全屏显示。')
    }
  }

  const weather = summary?.weather
  const weatherText = weather
    ? `${weather.temperatureMinC === null ? '—' : Math.round(weather.temperatureMinC)}°C ～ ${weather.temperatureMaxC === null ? '—' : Math.round(weather.temperatureMaxC)}°C ${mallWeatherSkyconLabel(weather.skycon).replace(/（.*）/, '')}`
    : '暂无天气数据'
  const message = mallError || summaryError || systemMessage
  const busy = loading || mallLoading

  return <div className={styles.surface} ref={surface}>
    <PageCanvas>
      <PageHeader title="已推送业绩汇总" />
      <FilterToolbar label="汇总查询条件">
        <label>商场<select value={mallCode} onChange={(event) => setMallCode(event.target.value)} disabled={!malls.length}>
          {!malls.length && <option value="">{mallLoading ? '加载中…' : '暂无商场'}</option>}
          {malls.map((mall) => <option key={mall.id} value={mall.mallCode}>{mall.nameCn}</option>)}
        </select></label>
        <div className={styles.buttons}>{([['today', '今日'], ['week', '本周'], ['month', '本月']] as const).map(([key, label]) =>
          <Button key={key} aria-pressed={period === key} onClick={() => selectPeriod(key)}>{label}</Button>)}
          <Button aria-expanded={datePickerOpen} onClick={() => { setDraftRange(range); setDateError(''); setDatePickerOpen(!datePickerOpen) }}>{range.startDate} 至 {range.endDate}</Button>
          <Button onClick={refresh} disabled={busy}>{busy ? '加载中…' : '刷新'}</Button>
          <Button onClick={() => void toggleFullscreen()}>全屏</Button>
        </div>
      </FilterToolbar>
      {datePickerOpen && <form className={styles.buttons} onSubmit={(event) => { event.preventDefault(); applyDateRange() }}>
        <label>开始日期<input type="date" required value={draftRange.startDate} onChange={(e) => setDraftRange({ ...draftRange, startDate: e.target.value })} /></label>
        <label>结束日期<input type="date" required value={draftRange.endDate} onChange={(e) => setDraftRange({ ...draftRange, endDate: e.target.value })} /></label>
        <Button type="submit">确定</Button><Button onClick={() => setDatePickerOpen(false)}>取消</Button>
        {dateError && <p role="alert">{dateError}</p>}
      </form>}
      {message && <p role="status">{message} {(mallError || summaryError) && <Button disabled={busy} onClick={refresh}>重试</Button>}</p>}
      <SalesMetrics metrics={summary?.metrics} />
      <Section title="统计口径"><p>{salesBasis}</p></Section>
      <details className={styles.details}><summary>其他销售指标与天气</summary>
        <p>{weather?.date} · {weatherText}</p>
        <DataTable minWidth={200} scrollLabel="其他销售指标"><thead><tr><th>指标</th><th>数值</th></tr></thead><tbody>{metrics.map((m) =>
          <tr key={m.key}><td>{m.label}</td><td>{summary ? formatMetric(summary.metrics[m.key], m.format) : '—'}</td></tr>)}</tbody></DataTable>
      </details>
    </PageCanvas>
  </div>
}
