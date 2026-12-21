import type { ApiRequestOptions, ClientResponse } from '../api/client'
import { parseDataAuthorizationAccounts } from '../dataAuthorization'
import type { AffectedDefinition, DefinitionDraft, FieldConfig, OpenApiConfig, OpenApiDefinition, OpenApiGrant, OpenApiSource, OpenApiVersion, SemanticField } from './types'

export type OpenApiClient = (path: string, options: ApiRequestOptions & { showResult?: boolean; silentLoading?: boolean }) => Promise<ClientResponse>
export function onlineDocumentPath(value: string): string {
  return /^\/\?view=api-docs#[A-Za-z0-9_-]+$/.test(value) ? value : ''
}

export async function requestData<T>(client: OpenApiClient, path: string, options: Partial<ApiRequestOptions> = {}): Promise<T> {
  const response = await client(path, { method: 'GET', ...options, showResult: false, silentLoading: true, acceptSafeErrorMessage: true })
  if (!response.ok) throw new Error(response.error?.message || '开放接口操作失败，请稍后重试。')
  const root = record(response.data)
  const data = root.data ?? root
  if (!data || typeof data !== 'object') throw new Error('开放接口响应格式无效。')
  return data as T
}

function record(value: unknown): Record<string, unknown> {
  if (!value || typeof value !== 'object' || Array.isArray(value)) throw new Error('开放接口响应格式无效。')
  return value as Record<string, unknown>
}
const text = (value: unknown) => value == null ? '' : String(value)
function parseFields(value: unknown): FieldConfig[] {
  if (!Array.isArray(value)) return []
  return value.map((entry) => {
    const field = record(entry)
    return { source: text(field.source), name: text(field.name), description: text(field.description), semanticCode: text(field.semanticCode) || undefined, enabled: field.enabled !== false, ...(typeof field.type === 'string' ? { type: field.type } : {}), ...(typeof field.required === 'boolean' ? { required: field.required } : {}), ...(typeof field.sourceDescription === 'string' ? { sourceDescription: field.sourceDescription } : {}), ...(Array.isArray(field.children) ? { children: parseFields(field.children) } : {}) }
  })
}
function parseConfig(value: unknown): OpenApiConfig {
  const config = record(value)
  return { sourceId: text(config.sourceId), title: text(config.title), description: text(config.description), requestFields: parseFields(config.requestFields), responseFields: parseFields(config.responseFields) }
}
export function parseDefinition(payload: unknown): OpenApiDefinition {
  const value = record(payload)
  const draft = parseConfig(value.draft)
  return { origin: value.origin === 'NATIVE' ? 'NATIVE' : 'CUSTOM', sourcePermission: text(value.sourcePermission), id: Number(value.id), code: text(value.code), lockVersion: Number(value.lockVersion), draft, publishedVersion: Number(value.publishedVersion) || 0, status: text(value.status), title: text(value.title) || draft.title, invokeURL: text(value.invokeURL), documentURL: text(value.documentURL), wordURL: text(value.wordURL), openapiURL: text(value.openapiURL) }
}

const base = '/v1/open-api'
export async function loadOpenApiWorkspace(client: OpenApiClient, signal?: AbortSignal) {
  const result = await requestData<{ imported: number; total: number }>(client, `${base}/import-existing`, { method: 'POST', body: {}, signal })
  const [definitions, sources, semantics] = await Promise.all([getDefinitions(client, signal), getSources(client, signal), getSemantics(client, signal)])
  return { definitions, sources, semantics, imported: result.imported }
}
export async function getSources(client: OpenApiClient, signal?: AbortSignal): Promise<OpenApiSource[]> {
  const data = await requestData<{ items: Record<string, unknown>[] }>(client, `${base}/sources`, { signal })
  return data.items.map((item) => ({ id: text(item.id), title: text(item.title), description: text(item.description), permission: text(item.permission), config: parseConfig(item.config) }))
}
export async function getDefinitions(client: OpenApiClient, signal?: AbortSignal) {
  const data = await requestData<{ items: unknown[] }>(client, `${base}/definitions`, { signal })
  return data.items.map(parseDefinition)
}
export async function getDefinition(client: OpenApiClient, id: number, signal?: AbortSignal) {
  return parseDefinition(await requestData(client, `${base}/definitions/${id}`, { signal }))
}
export async function saveDefinition(client: OpenApiClient, draft: DefinitionDraft) {
  return parseDefinition(await requestData(client, draft.id ? `${base}/definitions/${draft.id}` : `${base}/definitions`, { method: draft.id ? 'PUT' : 'POST', body: draft.id ? { lockVersion: draft.lockVersion, config: draft.config } : { code: draft.code, config: draft.config } }))
}
export async function changeDefinition(client: OpenApiClient, definition: OpenApiDefinition, action: 'publish' | 'rollback' | 'status', body: Record<string, unknown> = {}) {
  return parseDefinition(await requestData(client, `${base}/definitions/${definition.id}/${action}`, { method: action === 'status' ? 'PUT' : 'POST', body: { lockVersion: definition.lockVersion, ...body } }))
}
export async function getVersions(client: OpenApiClient, id: number, signal?: AbortSignal) {
  const data = await requestData<{ items: OpenApiVersion[] }>(client, `${base}/definitions/${id}/versions`, { signal })
  return data.items
}
export async function getSemantics(client: OpenApiClient, signal?: AbortSignal) {
  const data = await requestData<{ items: SemanticField[] }>(client, `${base}/semantics`, { signal })
  return data.items
}
export function saveSemantic(client: OpenApiClient, field: SemanticField) {
  return requestData<{ field: SemanticField; affectedDefinitions: AffectedDefinition[] }>(client, `${base}/semantics/${encodeURIComponent(field.code)}`, { method: 'PUT', body: { name: field.name.trim(), description: field.description.trim(), lockVersion: field.lockVersion } })
}
export function publishSemantic(client: OpenApiClient, field: SemanticField) {
  return requestData<{ published: number }>(client, `${base}/semantics/${encodeURIComponent(field.code)}/publish`, { method: 'POST', body: { lockVersion: field.lockVersion } })
}
export async function getGrants(client: OpenApiClient, id: number, signal?: AbortSignal) {
  const data = await requestData<{ items: OpenApiGrant[] }>(client, `${base}/definitions/${id}/grants`, { signal })
  return data.items
}
export function saveGrants(client: OpenApiClient, id: number, accountIds: number[], expiresAt?: string) {
  return requestData<{ items: OpenApiGrant[] }>(client, `${base}/definitions/${id}/grants`, { method: 'PUT', body: { accountIds, ...(expiresAt ? { expiresAt } : {}) } })
}
export async function queryAccounts(client: OpenApiClient, keyword: string, beforeId = 0, signal?: AbortSignal) {
  const data = await requestData(client, '/v1/data-authorizations/accounts/query', { method: 'POST', body: { keyword, beforeId, pageSize: 20 }, signal })
  return parseDataAuthorizationAccounts({ data })
}
