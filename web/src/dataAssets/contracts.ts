export type AssetSection = 'asset_systems' | 'asset_catalog' | 'asset_tags'
export interface Meaning {
  id: string
  version: number
  effectiveText: string | null
  sourceComment: string | null
  mode?: string
  diffStatus?: string
}
export interface Column extends Meaning {
  columnName: string
  typeSpec?: string
  dataType?: string
  isKey?: boolean
  visibility?: string
  presence?: string
}
export interface AssetTable extends Meaning {
  scopeId: string
  owner: string
  tableName: string
  tagVersion: number
  businessCount?: number
  technicalCount?: number
  filledCount?: number
  tags?: Pick<Tag, 'name' | 'id'>[]
  matchedColumnId?: string
  presence?: string
}
export interface Page<T> {
  items: T[]
  total?: number
  cursor?: string
  nextCursor?: string
  generation?: number
}
export interface Scope {
  id: string
  generation?: number
  lastSuccessAt?: string | null
  tableCount?: number
  columnCount?: number
  owner: string
  readDsId: string
  writeDsId?: string
  accessPath: string
  enabled: boolean
  version: number
  roles?: ScopeRole[]
}
export interface ScopeRole {
  roleId: string
  recordPolicy: unknown
}
export interface Tag {
  id: string
  name: string
  parentId: string
  sort: number
  version: number
}
export interface System {
  id: string
  name: string
  systemCode: string
  enabled: boolean
  version: number
}
export interface SortField {
  columnId: string
  direction: 'ASC' | 'DESC'
}
export interface Member {
  sort: SortField[]
  canBrowse: boolean
  id: string
  tableId: string
  displayName: string
  rowKey: string[]
  displayColumns: string[]
  browseEnabled: boolean
  version: number
}
export interface Pair {
  fromColumnId: string
  toColumnId: string
}
export interface Relation {
  id: string
  name: string
  reverseName: string
  fromMemberId: string
  toMemberId: string
  origin: string
  status: string
  pairs: Pair[]
  version: number
  constraintId?: string
}
export interface Link {
  relationId: string
  columnId: string
  name: string
  direction: 'forward' | 'reverse'
}
export interface Row {
  rowRef: string
  values: Record<string, string | null>
  links: Link[]
}
export interface RecordPage extends Page<Row> {
  sort?: SortField[]
  kind: 'list' | 'record'
  memberId: string
  tableId: string
  owner: string
  tableName: string
  columns: Column[]
}
export interface Filter {
  columnId: string
  value: string
}
export interface Frame {
  path: string
  body: Record<string, unknown>
  label: string
  page: number
  cursors: string[]
  selected?: string
  top?: number
}
export function searchFrame(systemId: string, member: Member, filters: Filter[] = []): Frame {
  return {
    path: `/systems/${systemId}/members/${member.id}/rows/search`,
    body: { filters, limit: 25 },
    label: member.displayName,
    page: 1,
    cursors: [''],
  }
}
export function detailFrame(systemId: string, memberId: string, row: Row, label: string): Frame {
  return {
    path: `/systems/${systemId}/members/${memberId}/rows/detail`,
    body: { rowRef: row.rowRef },
    label,
    page: 1,
    cursors: [''],
  }
}
export function followFrame(systemId: string, row: Row, link: Link): Frame {
  return {
    path: `/systems/${systemId}/relations/${link.relationId}/follow`,
    body: { rowRef: row.rowRef, direction: link.direction, limit: 25 },
    label: link.name,
    page: 1,
    cursors: [''],
  }
}
export function frameRequest(frame: Frame) {
  return { ...frame.body, cursor: frame.cursors[frame.page - 1] || undefined }
}
export function changeListCriteria(frame: Frame, change: { sort?: SortField[]; filters?: Filter[] }): Frame {
  return { ...frame, body: { ...frame.body, ...change }, page: 1, cursors: [''], selected: undefined, top: 0 }
}
export function movePage(frame: Frame, next?: string): Frame {
  if (next)
    return {
      ...frame,
      page: frame.page + 1,
      cursors: [...frame.cursors.slice(0, frame.page), next],
      selected: undefined,
      top: 0,
    }
  return { ...frame, page: Math.max(1, frame.page - 1), selected: undefined, top: 0 }
}
export interface Draft {
  type: 'COLUMN' | 'TABLE'
  id: string
  version: number
  action: 'SET' | 'FOLLOW' | 'KEEP_LOCAL'
  text: string
}
export function draftKey(d: Pick<Draft, 'type' | 'id'>) {
  return d.type + '-' + d.id
}
export function tagPath(tag: Tag, tags: Tag[]): string {
  const path = [tag.name],
    visited = new Set([tag.id])
  let parent = tag.parentId
  while (parent && parent !== '0' && !visited.has(parent)) {
    const node = tags.find((t) => t.id === parent)
    if (!node) break
    path.unshift(node.name)
    visited.add(parent)
    parent = node.parentId
  }
  return path.join(' / ')
}
