import type { BoardSection } from './types'
import styles from './BoardCanvas.module.css'

type Props = { sections: BoardSection[]; activeId?: string; onSelect:(id:string)=>void }
export function SectionIndex({sections,activeId,onSelect}:Props) {
  function item(section:BoardSection, number:string) {
    return <button type="button" aria-current={section.id===activeId ? 'location' : undefined} onClick={()=>onSelect(section.id)}>
      <span className={styles.indexNumber}>{number}</span>{section.title}
    </button>
  }
  return <nav className={styles.sectionIndex} aria-label="看板区块">
    <ol>{sections.filter(s=>!s.parentId).map((root,index)=>{
      const children=sections.filter(s=>s.parentId===root.id)
      return <li key={root.id}>{item(root,String(index+1))}
        {!!children.length && <ol>{children.map((child,i)=><li key={child.id}>{item(child,(index+1)+'.'+(i+1))}</li>)}</ol>}
      </li>
    })}</ol>
  </nav>
}
