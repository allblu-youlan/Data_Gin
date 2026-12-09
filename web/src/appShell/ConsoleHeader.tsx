import type { RefObject } from 'react'
import { LogOut, RefreshCcw } from 'lucide-react'
import type { SessionUser } from '../api/auth'
import { Brand } from '../components/Brand'
import { WorkspaceHeader } from '../ui'
import styles from './ConsoleHeader.module.css'

interface ConsoleHeaderProps {
  mobileNavTriggerRef: RefObject<HTMLButtonElement>
  refreshing: boolean
  sessionUser: SessionUser | null
  onLogout: () => void
  onOpenNavigation: () => void
  onRefresh?: () => void
}

export function ConsoleHeader({ mobileNavTriggerRef, refreshing, sessionUser, onLogout, onOpenNavigation, onRefresh }: ConsoleHeaderProps) {
  return <WorkspaceHeader
    context={<span className={styles.identity}><Brand size="large" /><span>幼岚数据控制台</span></span>}
    menuButtonRef={mobileNavTriggerRef}
    onOpenNavigation={onOpenNavigation}
    actions={<div className={styles.session}>
      <a href="?view=api-docs" target="_blank" rel="noreferrer">接口文档</a>
      {onRefresh && <button type="button" onClick={onRefresh} disabled={refreshing} aria-label="刷新数据"><RefreshCcw aria-hidden="true" /><span>刷新</span></button>}
      <button type="button" onClick={onLogout} title={sessionUser?.nickname || sessionUser?.account} aria-label="退出登录"><LogOut aria-hidden="true" /><span>退出登录</span></button>
    </div>}
  />
}
