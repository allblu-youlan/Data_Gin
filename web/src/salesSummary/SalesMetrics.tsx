import { MetricStrip } from '../ui'
import type { SalesSummaryMetrics } from './contracts'

const amount = new Intl.NumberFormat('zh-CN', { minimumFractionDigits: 2, maximumFractionDigits: 2 })

export function SalesMetrics({ metrics }: { metrics?: SalesSummaryMetrics }) {
  return <MetricStrip label="业绩指标" items={[
    { key: 'amount', label: '销售净额（元）', value: metrics ? amount.format(metrics.salesAmount) : '—' },
    { key: 'orders', label: '已推送总笔数', value: metrics?.pushedOrderCount ?? '—' },
    { key: 'sales', label: '销售件数', value: metrics?.salesQuantity ?? '—' },
    { key: 'returns', label: '退货件数', value: metrics ? Math.abs(metrics.returnQuantity) : '—' },
    { key: 'net', label: '净件数', value: metrics?.totalQuantity ?? '—' },
  ]} />
}
