import type { WorkspaceApiClient } from '../appShell/WorkspaceRouter'
import { PageCanvas } from '../ui'
import { AssetContext } from './api'
import type { AssetSection } from './contracts'
import Catalog from './Catalog'
import Systems from './Systems'
import Tags from './Tags'
import s from './assets.module.css'

export default function AssetWorkspace({
  client,
  refreshVersion = 0,
  permissions,
  section,
}: {
  client: WorkspaceApiClient
  refreshVersion?: number
  permissions: string[]
  section: AssetSection
}) {
  return (
    <AssetContext.Provider value={{ client, permissions, refreshVersion }}>
      <PageCanvas density="compact" className={s.page}>
        {section === 'asset_systems' ? <Systems /> : section === 'asset_catalog' ? <Catalog /> : <Tags />}
      </PageCanvas>
    </AssetContext.Provider>
  )
}
