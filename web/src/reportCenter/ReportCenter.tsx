import type { ReactNode } from 'react'
import { ReportCatalogPage } from './pages/ReportCatalogPage/ReportCatalogPage'
import { ReportConfigurationPage } from './pages/ReportConfigurationPage/ReportConfigurationPage'
import { ReportQueryPage } from './pages/ReportQueryPage/ReportQueryPage'
import { ReportExportsPage } from './pages/ReportExportsPage/ReportExportsPage'
import type { ReportCenterClient } from './api'
import type { ReportCenterSection } from './types'
import { FeedbackState, PageCanvas, PageHeader } from '../ui'
export function ReportCenter({ client, permissions, section, refreshVersion }: {
  client: ReportCenterClient
  permissions: string[]
  refreshVersion: number
  section: ReportCenterSection
}) {
  let content: ReactNode
  if (!hasSectionPermission(permissions, section)) content = <PageCanvas density="compact">
    <PageHeader eyebrow="REPORT CENTER" title="报表中心" description="管理业务报表，查询数据并下载文件。" />
    <FeedbackState kind="error" title="当前账号无权访问此报表模块" description="请从侧栏选择已授权模块，或联系管理员补充报表中心权限。" />
  </PageCanvas>
  else if (section === 'configuration') content = <ReportConfigurationPage refreshVersion={refreshVersion} client={client} />
  else if (section === 'query') content = <ReportQueryPage refreshVersion={refreshVersion} client={client} canExport={permissions.includes('report.export')} />
  else if (section === 'exports') content = <ReportExportsPage refreshVersion={refreshVersion} client={client} />
  else content = <ReportCatalogPage refreshVersion={refreshVersion} client={client} canManage={hasReportPermission(permissions, 'report.manage')} />

  return content
}

function hasReportPermission(permissions: string[], required: string) {
  return permissions.includes(required)
}

function hasSectionPermission(permissions: string[], section: ReportCenterSection) {
  if (!permissions.includes('report.read')) return false
  if (section === 'catalog' || section === 'configuration') return permissions.includes('report.manage')
  if (section === 'query') return permissions.includes('report.execute')
  if (section === 'exports') return permissions.includes('report.export')
  return true
}
