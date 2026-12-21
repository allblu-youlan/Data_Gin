import type { DefinitionDraft, FieldConfig, SemanticField } from './types'

export function effectiveField(field: FieldConfig, semantics: SemanticField[]) {
  const semantic = semantics.find((item) => item.code === field.semanticCode)
  return {
    name: field.name.trim() || semantic?.name || field.source,
    description: [semantic?.description?.trim(), field.description.trim()].filter(Boolean).join('\n'),
  }
}

export function fieldExample(fields: FieldConfig[], semantics: SemanticField[]): Record<string, unknown> {
  return Object.fromEntries(fields.filter((field) => field.enabled).map((field) => [effectiveField(field, semantics).name, field.children?.length ? fieldExample(field.children, semantics) : '<值>']))
}

export function updateField(fields: FieldConfig[], path: number[], patch: Partial<FieldConfig>): FieldConfig[] {
  const [selected, ...rest] = path
  return fields.map((field, index) => index !== selected ? field : rest.length
    ? { ...field, children: updateField(field.children ?? [], rest, patch) }
    : { ...field, ...patch })
}

export function prepareDraft(draft: DefinitionDraft, semantics: SemanticField[]): DefinitionDraft {
  const code = draft.code.trim()
  if (!/^[a-zA-Z][a-zA-Z0-9_-]*$/.test(code)) throw new Error('接口标识须以字母开头，仅包含字母、数字、下划线或短横线。')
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
