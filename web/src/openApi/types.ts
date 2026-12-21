export type FieldConfig = {
  source: string
  name: string
  description: string
  semanticCode?: string
  enabled: boolean
  type?: string
  required?: boolean
  sourceDescription?: string
  children?: FieldConfig[]
}

export type OpenApiConfig = {
  sourceId: string
  title: string
  description: string
  requestFields: FieldConfig[]
  responseFields: FieldConfig[]
}

export type OpenApiSource = { id: string; title: string; description: string; permission: string; config: OpenApiConfig }
export type OpenApiDefinition = {
  origin: 'NATIVE' | 'CUSTOM'
  sourcePermission: string
  id: number
  code: string
  lockVersion: number
  draft: OpenApiConfig
  publishedVersion: number
  status: string
  title: string
  invokeURL: string
  documentURL: string
  wordURL: string
  openapiURL: string
}
export type SemanticField = { code: string; name: string; description: string; lockVersion: number; referenceCount: number }
export type OpenApiVersion = { version: number; title: string; createdAt: string }
export type OpenApiGrant = { accountId: number; accountName: string; expiresAt: string }
export type DefinitionDraft = { id: number | null; code: string; lockVersion: number; config: OpenApiConfig; invokeURL?: string; origin?: 'NATIVE' | 'CUSTOM'; sourcePermission?: string }
export type AffectedDefinition = { id: number; code: string; title: string }
