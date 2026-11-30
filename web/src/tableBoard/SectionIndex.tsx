import type { BoardSection } from './types'
import styles from './BoardCanvas.module.css'

type Props = { sections: BoardSection[]; activeId?: string; onSelect: (id: string) => void }

export function SectionIndex({ sections, activeId, onSelect }: Props) {
  function item(section: BoardSection) {
    return <button type="button" aria-current={section.id === activeId ? 'location' : undefined} onClick={() => onSelect(section.id)}>
      {section.title}
    </button>
  }
  return <nav className={styles.sectionIndex} aria-label="看板区块">
    <ol>{sections.filter(s => !s.parentId).map(root => {
      const children = sections.filter(s => s.parentId === root.id)
      return <li key={root.id}>{item(root)}
        {!!children.length && <ol>{children.map(child => <li key={child.id}>{item(child)}</li>)}</ol>}
      </li>
    })}</ol>
  </nav>
}
