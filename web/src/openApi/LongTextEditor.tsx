import { useRef, useState } from 'react'
import { Dialog } from '../ui'
import styles from './OpenApi.module.css'

type Props = { label: string; value: string; onChange: (value: string) => void; disabled?: boolean; placeholder?: string; inheritedDescription?: string; compact?: boolean; required?: boolean }

export function LongTextEditor({ label, value, onChange, disabled = false, placeholder, inheritedDescription, compact = false, required = false }: Props) {
  const [expanded, setExpanded] = useState(false)
  const [editing, setEditing] = useState('')
  const editorRef = useRef<HTMLTextAreaElement>(null)
  return <>
    <div className={styles.longTextControl} data-compact={compact || undefined}>
      <textarea aria-label={label} rows={compact ? 1 : 3} required={required} disabled={disabled} value={value} placeholder={placeholder} title={value || inheritedDescription || placeholder} onChange={(event) => onChange(event.currentTarget.value)} />
      <button type="button" className={styles.textButton} aria-label={`${label} 展开编辑`} disabled={disabled} onClick={() => { setEditing(value); setExpanded(true) }}>展开</button>
    </div>
    <Dialog open={expanded} title={label} className={styles.longTextDialog} initialFocusRef={editorRef} onClose={() => setExpanded(false)} description="确认后应用到当前草稿，保存草稿并发布后对外生效。" footer={<><button type="button" onClick={() => setExpanded(false)}>取消</button><button type="button" className={styles.primary} onClick={() => { onChange(editing); setExpanded(false) }}>应用到草稿</button></>}>
      {inheritedDescription ? <details className={styles.inheritedText} open><summary>默认说明（只读）</summary><p>{inheritedDescription}</p></details> : null}
      <label className={styles.expandedTextLabel}>{inheritedDescription ? '本接口补充或覆盖说明' : '编辑内容'}<textarea ref={editorRef} aria-label={`${label} 完整内容`} rows={12} value={editing} placeholder={placeholder} onChange={(event) => setEditing(event.currentTarget.value)} /></label>
      {inheritedDescription ? <p className={styles.hint}>留空继续使用默认说明。绑定业务字段时，编辑内容追加在统一说明之后。</p> : null}
    </Dialog>
  </>
}
