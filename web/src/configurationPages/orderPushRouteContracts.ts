export type OrderPushRoute = {
  code: string
  name: string
  source: 'bojun' | 'qimai' | 'youzan'
  store_code: string
  status: string
  method: string
  enabled: boolean
  params: Record<string, string>
}

export type PushMethod = {
  code: string
  name: string
  sources: OrderPushRoute['source'][]
  fields: { key: string; label: string; required: boolean; sources?: OrderPushRoute['source'][] }[]
}

export type OrderPushRoutes = { configured: boolean; routes: OrderPushRoute[]; methods: PushMethod[] }

type SaveResult = { ok: true; payload: { routes: OrderPushRoute[] } } | { ok: false; error: string }

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
}

function isSource(value: unknown): value is OrderPushRoute['source'] {
  return value === 'bojun' || value === 'qimai' || value === 'youzan'
}

function isMethod(value: unknown): value is PushMethod {
  return isRecord(value) && typeof value.code === 'string' && !!value.code.trim()
    && typeof value.name === 'string' && Array.isArray(value.sources) && value.sources.every(isSource)
    && Array.isArray(value.fields) && value.fields.every((field) => isRecord(field)
      && typeof field.key === 'string' && typeof field.label === 'string' && typeof field.required === 'boolean'
      && (field.sources === undefined || (Array.isArray(field.sources) && field.sources.every(isSource))))
}

function isRoute(value: unknown): value is OrderPushRoute {
  return isRecord(value) && typeof value.code === 'string' && typeof value.name === 'string'
    && isSource(value.source) && typeof value.store_code === 'string' && typeof value.status === 'string'
    && typeof value.method === 'string' && typeof value.enabled === 'boolean'
    && isRecord(value.params) && Object.values(value.params).every((param) => typeof param === 'string')
}

export function parseOrderPushRoutes(response: unknown): OrderPushRoutes | null {
  if (!isRecord(response) || !isRecord(response.data)) return null
  const { configured, routes, methods } = response.data
  if (!Array.isArray(methods) || !methods.every(isMethod) || !Array.isArray(routes) || !routes.every(isRoute)) return null
  if (typeof configured !== 'boolean' || (!configured && routes.length > 0)) return null
  if (!routes.every((route) => methods.some((method) => method.code === route.method && method.sources.includes(route.source)))) return null
  return { configured, routes, methods }
}

export function selectPushMethod(route: OrderPushRoute, method: string): OrderPushRoute {
  return { ...route, method, params: {} }
}

export function pushFields(method: PushMethod, source: OrderPushRoute['source']) {
  return method.fields.filter((field) => !field.sources?.length || field.sources.includes(source))
}

export function isBooleanPushField(key: string) {
  return key === 'recover_pending' || key === 'use_completed_at'
}

export function selectPushSource(route: OrderPushRoute, source: OrderPushRoute['source'], methods: PushMethod[]): OrderPushRoute {
  const next = { ...route, source, store_code: '', status: '' }
  const method = methods.find((item) => item.code === route.method && item.sources.includes(source))
  if (!method) return selectPushMethod(next, '')
  const allowed = new Set(pushFields(method, source).map((field) => field.key))
  return { ...next, params: Object.fromEntries(Object.entries(route.params).filter(([key]) => allowed.has(key))) }
}

export function buildOrderPushRoutesPayload(routes: OrderPushRoute[], methods: PushMethod[]): SaveResult {
  const targets = new Set<string>()
  const stores = new Set<string>()
  const normalized: OrderPushRoute[] = []
  for (const route of routes) {
    const code = route.code.trim()
    const name = route.name.trim()
    const storeCode = route.store_code.trim()
    const status = route.source === 'qimai' ? route.status.trim() : ''
    const method = methods.find((item) => item.code === route.method && item.sources.includes(route.source))
    const nameLimit = route.source === 'qimai' ? 97 : 100
    if (!name || [...name].length > nameLimit) return { ok: false, error: `店铺名应为 1 至 ${nameLimit} 个字符。` }
    if (!/^[a-zA-Z0-9_.-]{1,100}$/.test(code)) return { ok: false, error: '目标编码限 1 至 100 位英文字母、数字、下划线、点和短横线。' }
    if (targets.has(code.toLowerCase())) return { ok: false, error: `目标编码 ${code} 已使用，请换一个编码。` }
    if (!method) return { ok: false, error: '请选择适用于当前订单来源的推送方法。' }
    targets.add(code.toLowerCase())
    if (route.enabled) {
      const key = route.source + '/' + storeCode.toUpperCase()
      if (!storeCode) return { ok: false, error: `请填写「${name}」的来源店铺编码。` }
      if (route.source === 'youzan' && (!/^[1-9]\d{0,18}$/.test(storeCode) || BigInt(storeCode) > 9223372036854775807n)) {
        return { ok: false, error: '请填写有效的有赞 node_kdt_id，使用正整数并去掉前导零。' }
      }
      if (route.source === 'qimai' && !status) return { ok: false, error: `请填写「${name}」的企迈订单状态。` }
      if (stores.has(key)) return { ok: false, error: `同一来源的店铺编码 ${storeCode} 只能启用一次。` }
      stores.add(key)
    }
    const params: Record<string, string> = {}
    for (const field of pushFields(method, route.source)) {
      const value = route.params[field.key]?.trim()
      if (route.enabled && field.required && !value) return { ok: false, error: `请填写「${name}」的${field.label}。` }
      if (!value) continue
      if (isBooleanPushField(field.key) && value !== 'true' && value !== 'false') {
        return { ok: false, error: `请为「${name}」的${field.label}选择是或否。` }
      }
      params[field.key] = value
    }
    normalized.push({ code, name, source: route.source, store_code: storeCode, status, method: method.code, enabled: route.enabled, params })
  }
  return { ok: true, payload: { routes: normalized } }
}
