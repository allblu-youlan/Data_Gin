import type { DefinitionDraft, FieldConfig, OpenApiDefinition, SemanticField } from './types'

export type FieldRow = { field: FieldConfig; path: number[]; depth: number; parentEnabled: boolean; expanded: boolean }
export type FieldVisibility = 'all' | 'enabled' | 'disabled'
export function visibleFieldRows(fields: FieldConfig[], collapsed: string[], query = '', semantics: SemanticField[] = [], visibility: FieldVisibility = 'all'): FieldRow[] {
  const term = query.trim().toLocaleLowerCase()
  const rows: FieldRow[] = []
  const filtering = Boolean(term) || visibility !== 'all'
  const matches = (field: FieldConfig): boolean => {
    const effective = effectiveField(field, semantics)
    return `${field.source} ${effective.name} ${effective.description} ${field.semanticCode ?? ''}`.toLocaleLowerCase().includes(term)
  }
  const descendantMatches = (field: FieldConfig, parentEnabled: boolean, inheritedMatch: boolean): boolean => {
    const textMatches = inheritedMatch || matches(field)
    const enabled = parentEnabled && field.enabled
    const stateMatches = visibility === 'all' || enabled === (visibility === 'enabled')
    return textMatches && stateMatches || Boolean(field.children?.some((child) => descendantMatches(child, enabled, inheritedMatch || Boolean(term) && matches(field))))
  }
  function visit(items: FieldConfig[], parent: number[] = [], parentEnabled = true, inheritedMatch = false) {
    items.forEach((field, index) => {
      if (filtering && !descendantMatches(field, parentEnabled, inheritedMatch)) return
      const path = [...parent, index]
      const expanded = Boolean(field.children?.length) && (filtering || !collapsed.includes(path.join('.')))
      rows.push({ field, path, depth: parent.length, parentEnabled, expanded })
      if (expanded) visit(field.children ?? [], path, parentEnabled && field.enabled, inheritedMatch || Boolean(term) && matches(field))
    })
  }
  visit(fields)
  return rows
}

export function filterDefinitions(definitions: OpenApiDefinition[], query: string, origin: string, status: string): OpenApiDefinition[] {
  const term = query.trim().toLocaleLowerCase()
  return definitions.filter((item) => (!origin || item.origin === origin) && (!status || item.status === status) && (!term || `${item.title} ${item.code} ${item.invokeURL} ${item.sourcePermission} ${item.draft.title} ${item.draft.description} ${item.draft.sourceId}`.toLocaleLowerCase().includes(term)))
}

export function filterSemanticFields(fields: SemanticField[], query: string): SemanticField[] {
  const term = query.trim().toLocaleLowerCase()
  return fields.filter((field) => !term || `${field.code} ${field.name} ${field.description}`.toLocaleLowerCase().includes(term))
}

export function effectiveField(field: FieldConfig, semantics: SemanticField[]) {
  const semantic = semantics.find((item) => item.code === field.semanticCode)
  return {
    name: field.name.trim() || semantic?.name || field.source,
    description: semantic ? [semantic.description.trim(), field.description.trim()].filter(Boolean).join('\n') : field.description.trim() || field.sourceDescription?.trim() || '',
  }
}

export function fieldExample(fields: FieldConfig[], semantics: SemanticField[]): Record<string, unknown> {
  return Object.fromEntries(fields.filter((field) => field.enabled).map((field) => {
    const value = field.children?.length ? fieldExample(field.children, semantics) : '<值>'
    const array = /\[\]|^array(?:<|$)/i.test(field.type?.trim() ?? '')
    return [effectiveField(field, semantics).name, array ? [value] : value]
  }))
}

export function prepareSemanticField(field: SemanticField): SemanticField {
  const code = field.code.trim()
  const name = field.name.trim()
  const description = field.description.trim()
  if (code.length > 64 || !/^[a-z][a-z0-9_]*(\.[a-z][a-z0-9_]*)*$/.test(code)) throw new Error('业务字段编码最长64位，使用小写字母、数字和下划线；可用点分隔业务域，每段以小写字母开头。')
  if (!/^[A-Za-z_][A-Za-z0-9_]{0,63}$/.test(name)) throw new Error('默认名称最长64位，以字母或下划线开头，仅包含字母、数字和下划线。')
  if (!description) throw new Error('请填写业务字段默认说明。')
  return { ...field, code, name, description }
}

export function updateField(fields: FieldConfig[], path: number[], patch: Partial<FieldConfig>): FieldConfig[] {
  const [selected, ...rest] = path
  return fields.map((field, index) => index !== selected ? field : rest.length
    ? { ...field, children: updateField(field.children ?? [], rest, patch) }
    : { ...field, ...patch })
}

export function prepareDraft(draft: DefinitionDraft, semantics: SemanticField[]): DefinitionDraft {
  const code = draft.code.trim()
  if (!/^[a-z][a-z0-9-]{1,63}$/.test(code)) throw new Error('接口标识为2至64位小写字母、数字或连字符，且以字母开头。')
  if (!draft.config.sourceId) throw new Error('请选择基础接口。')
  if (!draft.config.title.trim()) throw new Error('请填写接口显示名称。')
  const normalizeFields = (fields: FieldConfig[], active = true): FieldConfig[] => {
    const names = new Set<string>()
    return fields.map((field) => {
      const next = { ...field, name: field.name.trim(), description: field.description.trim(), semanticCode: field.semanticCode?.trim() || undefined }
      if (active && next.enabled) {
        const name = effectiveField(next, semantics).name
        if (names.has(name)) throw new Error(`同层字段名称重复：${name}`)
        names.add(name)
      }
      if (field.children) next.children = normalizeFields(field.children, active && next.enabled)
      return next
    })
  }
  return { ...draft, code, config: {
    ...draft.config,
    title: draft.config.title.trim(),
    description: draft.config.description.trim(),
    requestFields: normalizeFields(draft.config.requestFields),
    responseFields: normalizeFields(draft.config.responseFields),
  } }
}
