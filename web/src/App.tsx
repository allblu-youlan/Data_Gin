import styles from './App.module.css'
import { ConsoleHeader } from './appShell/ConsoleHeader'
import { ConsoleNavigation } from './appShell/ConsoleNavigation'
import { consoleNavigationClassName } from './appShell/consoleNavigationStyles'
import { LoginScreen } from './appShell/LoginScreen'
import { ResultDrawer } from './appShell/ResultDrawer'
import { navGroupFor } from './appShell/navigation'
import { useConsoleNavigation } from './appShell/useConsoleNavigation'
import { useConsoleSession } from './appShell/useConsoleSession'
import { useWorkspaceData } from './appShell/useWorkspaceData'
import { WorkspaceRouter } from './appShell/WorkspaceRouter'
import { AppShell } from './ui'

const defaultApiBaseURL = import.meta.env.VITE_API_BASE_URL ?? ''

function App() {
  const session = useConsoleSession(defaultApiBaseURL)
  const permissions = session.sessionUser?.permissions ?? []
  const navigation = useConsoleNavigation(session.sessionState, permissions)
  const workspace = useWorkspaceData(navigation.activeNav, session.client, session.token, session.sessionState, permissions)

  function openStepRuns(runID: number) {
    workspace.setStepRunFocusID(runID)
    navigation.navigate('step_runs')
  }

  async function retryDeliveryLog(logID: number) {
    const response = await session.client(`/v1/delivery-logs/${logID}/retry`, { method: 'POST' })
    if (response.ok) await workspace.refresh()
  }

  async function fetchSource(sourceID: number) {
    const response = await session.client(`/v1/sources/${sourceID}/fetch`, { method: 'POST' })
    if (response.ok) await workspace.refresh()
    return response
  }

  async function testSource(sourceID: number) {
    return session.client(`/v1/sources/${sourceID}/test`, { method: 'POST' })
  }

  if (session.sessionState !== 'authenticated') {
    return <LoginScreen onLogin={session.login} checking={session.sessionState === 'checking'} />
  }

  const isSalesSummary = navigation.activeNav === 'sales_summary'
  const isStorePerformance = isSalesSummary || navigation.activeNav === 'business_overview'
  const group = navGroupFor(navigation.activeNav)
  const item = group?.items.find(({ key }) => key === navigation.activeNav)
  // These workspaces refresh through their own calculation, preview, or account controls.
  const refreshFromShell = isStorePerformance || ['table_board', 'backfill', 'access_management'].includes(navigation.activeNav)
    ? undefined : () => void workspace.refresh()
  const shellNavigation = <ConsoleNavigation
    activeNav={navigation.activeNav}
    mobileOpen={navigation.mobileNavOpen}
    permissions={permissions}
    refreshing={workspace.refreshing}
    onLogout={session.logout}
    onNavigate={navigation.navigate}
    onRefresh={refreshFromShell}
    onToggleMobile={() => navigation.setMobileNavOpen((open) => !open)}
  />

  return <AppShell
    data-store-performance={isStorePerformance || undefined}
    navigation={shellNavigation}
    navigationClassName={consoleNavigationClassName}
    navigationRef={navigation.mobileNavRef}
    navigationOpen={navigation.mobileNavOpen}
    onDismissNavigation={() => navigation.setMobileNavOpen(false)}
    flushWorkspace
    context={!isStorePerformance && <nav className={styles.breadcrumb} aria-label="面包屑">{group?.label}<span aria-hidden="true">/</span><span aria-current="page">{item?.label}</span></nav>}
    header={!isSalesSummary && <ConsoleHeader sessionUser={session.sessionUser} onOpenNavigation={() => navigation.setMobileNavOpen(true)} onRefresh={refreshFromShell} onLogout={session.logout} refreshing={workspace.refreshing} mobileNavTriggerRef={navigation.mobileNavTriggerRef} />}
    notices={<>
      {session.sessionValidationError ? <div className={styles.notice} role="status" aria-live="polite">{session.sessionValidationError} <button type="button" onClick={session.retrySessionValidation}>重试校验</button></div> : null}
      {workspace.workspaceError ? <div className={styles.notice} role="alert">{workspace.workspaceError} <button type="button" onClick={() => void workspace.refresh()} disabled={workspace.refreshing}>重试</button></div> : null}
    </>}
    overlay={<ResultDrawer result={session.result} onClose={() => session.setResult(null)} />}
  >
    <WorkspaceRouter
      activeNav={navigation.activeNav}
      actorID={session.actorID}
      username={session.sessionUser?.nickname || session.sessionUser?.account || ''}
      onLogout={session.logout}
      onOpenNavigation={() => navigation.setMobileNavOpen(true)}
      client={session.client}
      deliveryLogs={workspace.deliveryLogs}
      destinations={workspace.destinations}
      downloadFile={session.downloadFile}
      legacyTasks={workspace.legacyTasks}
      loading={session.loading}
      monitoring={workspace.monitoring}
      monitoringStale={workspace.monitoringStale}
      navigate={navigation.navigate}
      onFetchSource={fetchSource}
      onLoadSteps={openStepRuns}
      onRefresh={() => workspace.refresh()}
      onRetryDeliveryLog={retryDeliveryLog}
      onTestSource={testSource}
      overviewTotals={workspace.overviewTotals}
      permissions={permissions}
      pipelines={workspace.pipelines}
      refreshing={workspace.refreshing}
      refreshVersion={workspace.refreshVersion}
      runs={workspace.runs}
      setLoading={session.setLoading}
      setResult={session.setResult}
      setTransformRules={workspace.setTransformRules}
      sources={workspace.sources}
      stepRunFocusID={workspace.stepRunFocusID}
      token={session.token}
      transformRules={workspace.transformRules}
    />
  </AppShell>
}

export default App
