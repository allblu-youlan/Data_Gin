import type { BoardSection } from './types'

export function orderedSections(sections: BoardSection[]): BoardSection[] {
  const ids = new Set(sections.map(section=>section.id))
  const roots = sections.filter(section=>!section.parentId)
  const rootIds = new Set(roots.map(section=>section.id))
  if (ids.size !== sections.length) throw new Error('区块标识重复。')
  if (sections.some(section=>section.parentId && !rootIds.has(section.parentId))) {
    throw new Error('二级标题必须属于当前看板中的一级标题。')
  }
  return roots.flatMap(root=>[root,...sections.filter(section=>section.parentId===root.id)])
}

export function removeSection(sections:BoardSection[], id:string) {
  return orderedSections(sections.filter(section=>section.id!==id).map(section=>{
    if (section.parentId!==id) return section
    const promoted={...section}
    delete promoted.parentId
    return promoted
  }))
}

export function moveSection(sections:BoardSection[], section:BoardSection, offset:number) {
  const siblings=sections.filter(other=>(other.parentId || '')===(section.parentId || ''))
  const target=siblings[siblings.indexOf(section)+offset]
  if (!target) return sections
  return orderedSections(sections.map(item=>item===section ? target : item===target ? section : item))
}
