import test from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { parseApiDocument, filterApiGroups, filterApiFields, buildCurl, buildApiDocsLink, getApiSourceFields, formatApiFieldType, formatApiFieldDescription, formatApiExample, buildApiMarkdown, apiMarkdownFilename } from '../.test-dist/apiDocs.js'
import { apiServerExport, fetchApiDocumentDownload, resolveApiDocumentURL } from '../.test-dist/apiDocs.js'
import { createServer } from 'node:http'

const customDoc = { title: '开放接口文档', version: '1', groups: [{ code: 'custom', name: '自定义接口', children: [{ code: 'orders', name: '订单查询', operations: [{ id: 'custom-orders', title: '合作方订单查询', wordURL: '/api/v1/open-api-documents/orders/current.docx', openapiURL: '/api/v1/open-api-documents/orders/current.openapi.json' }] }] }] }

test('server document URL applies the configured API base exactly once', () => {
  const path = '/api/v1/open-api-documents/orders/current.docx'
  assert.equal(resolveApiDocumentURL(path, ''), path)
  assert.equal(resolveApiDocumentURL(path, 'https://api.example.test/'), 'https://api.example.test'+path)
  assert.equal(resolveApiDocumentURL(path, 'https://api.example.test/api/'), 'https://api.example.test'+path)
  assert.equal(resolveApiDocumentURL(path, '/gateway/api'), '/gateway'+path)
  assert.equal(resolveApiDocumentURL('/v1/open-api-documents/orders/current.openapi.json', 'https://api.example.test/api'), 'https://api.example.test/api/v1/open-api-documents/orders/current.openapi.json')
})

test('historical document links preserve the immutable version and use the same API base policy', () => {
  assert.equal(resolveApiDocumentURL('/api/v1/open-api-documents/orders/versions/3/document.docx', 'https://api.example.test/api/'), 'https://api.example.test/api/v1/open-api-documents/orders/versions/3/document.docx')
  assert.equal(resolveApiDocumentURL('/v1/open-api-documents/orders/versions/12/document.openapi.json', '/gateway/api'), '/gateway/api/v1/open-api-documents/orders/versions/12/document.openapi.json')
  assert.throws(() => resolveApiDocumentURL('/api/v1/open-api-documents/orders/versions/../document.docx', ''), /下载地址/)
})

test('server exports reject external URLs, active schemes and non-document application routes', () => {
  for (const path of ['javascript:alert(1)', 'data:text/plain,hello', 'https://evil.example/current.docx', '//evil.example/current.docx', '/api/v1/open-api-documents/orders/current.docx?token=secret', '/api/v1/open-api-documents/orders/current.docx#fragment', '/api/v1/open-api-documents/../orders/current.docx', '/api/v1/open-api-documents/orders/current.docx/other', '/api/v1/users', '/api\\v1\\open-api-documents\\orders\\current.docx']) assert.throws(() => resolveApiDocumentURL(path, ''), /下载地址/)
})

test('custom current Word and OpenAPI use fixed server files with interface display names', () => {
  assert.deepEqual(apiServerExport(customDoc, 'custom-orders', 'docx', 'https://api.example.test/api'), { url: 'https://api.example.test/api/v1/open-api-documents/orders/current.docx', filename: '合作方订单查询-当前线上版本.docx', title: '合作方订单查询' })
  assert.equal(apiServerExport(customDoc, 'custom-orders', 'openapi', '').filename, '合作方订单查询-当前线上版本.openapi.json')
  assert.equal(apiServerExport(customDoc, undefined, 'docx', ''), null)
  assert.equal(apiServerExport(customDoc, 'custom-orders', 'md', ''), null)
  const native = { ...customDoc, groups: [{ ...customDoc.groups[0], children: [{ code: 'native', name: '基础接口', operations: [{ id: 'native-orders', title: '原有订单查询' }] }] }] }
  assert.equal(apiServerExport(native, 'native-orders', 'docx', ''), null)
  assert.throws(() => apiServerExport(native, 'native-orders', 'openapi', ''), /OpenAPI/)
  assert.throws(() => apiServerExport({ ...native, groups: [{ ...customDoc.groups[0], children: [{ code: 'orders', name: '订单', operations: [{ id: 'custom-orders', title: '订单' }] }] }] }, 'custom-orders', 'docx', ''), /刷新/)
})

test('exporting again from an older online page downloads the latest public server bytes', async () => {
  let version = 1
  const requests = []
  const server = createServer((request, response) => { requests.push({ url: request.url, headers: request.headers }); response.end(`Word 当前版本 ${version}`) })
  await new Promise(resolve => server.listen(0, '127.0.0.1', resolve))
  try {
    const target = apiServerExport(customDoc, 'custom-orders', 'docx', `http://127.0.0.1:${server.address().port}/api`)
    assert.equal(await (await fetchApiDocumentDownload(target)).text(), 'Word 当前版本 1')
    version = 2
    assert.equal(await (await fetchApiDocumentDownload(target)).text(), 'Word 当前版本 2')
    assert.equal(requests.length, 2)
    assert.equal(requests[0].url, '/api/v1/open-api-documents/orders/current.docx')
    assert.equal(requests[0].headers['cache-control'], 'no-cache')
    for (const request of requests) { assert.equal(request.headers.token, undefined); assert.equal(request.headers.authorization, undefined); assert.equal(request.headers.cookie, undefined) }
  } finally { await new Promise(resolve => server.close(resolve)) }
})

test('shows public JSON types without database widths or named object schemas', () => {
  const cases = [
    ['VARCHAR2(32 字节)', 'string'],
    ['decimal(18, 2)', 'number'],
    ['NUMBER(38,18)', 'number'],
    ['bigint unsigned', 'integer'],
    ['integer(int64)', 'integer'],
    ['datetime', 'string'],
    ['boolean', 'boolean'],
    ['WeatherMeta', 'object'],
    ['QualityWarning[]', 'object[]'],
    ['string[]', 'string[]'],
    ['array<object>', 'object[]'],
    ['array<string / integer>', '(string | integer)[]'],
    ['integer / null', 'integer | null'],
    ['object / null', 'object | null'],
  ]
  for (const [source, expected] of cases) assert.equal(formatApiFieldType(source), expected, source)
})

test('removes storage metadata while retaining field meaning, filtering and units', () => {
  const description = 'Oracle源类型：NUMBER(18,2)\n精确filters：否\n含义、关系：商品价格；按源值返回。\n单位/格式与使用说明：人民币元，不换算'
  assert.equal(formatApiFieldDescription(description), '精确筛选：不支持\n商品价格；按源值返回。\n人民币元，不换算')
  assert.equal(formatApiFieldDescription('Oracle源类型：VARCHAR2(32 字节)\n精确filters：是\n含义、关系：主订单编号，不可单独去重。\n单位/格式与使用说明：标识字符串'), '精确筛选：支持\n主订单编号，不可单独去重。')
})

test('keeps missing-value and date semantics without repeating field-presence metadata', () => {
  assert.equal(formatApiFieldDescription('空值 / 可选性：字段必返，不为 null\n开始时间，YYYY-MM-DD HH:mm:ss'), '开始时间，YYYY-MM-DD HH:mm:ss')
  assert.equal(formatApiFieldDescription('空值 / 可选性：源数据库NULL时返回空字符串\n店仓名称'), '为空时返回空字符串\n店仓名称')
  assert.equal(formatApiFieldDescription('空值 / 可选性：值缺失时省略字段，不返回 null\n生效时间'), '值缺失时省略字段，不返回 null\n生效时间')
  assert.equal(formatApiFieldDescription('访客数，跨小时不去重。'), '访客数，跨小时不去重。')
})

const operation = { id: 'orders', method: 'POST', path: '/api/open/orders/query', title: '订单查询', description: '分页查询订单', permission: 'orders.read', authentication: 'token 请求头', requestFields: [], responseFields: [{ name: 'data', type: 'object', required: true, description: '结果', children: [{ name: 'externalOrderNo', type: 'string', required: true, description: '外部订单号' }] }], requestExample: { note: "customer's order" }, responseExample: { code: 0 }, errors: [] }
const document = { title: '接口文档', version: '1', groups: [{ code: 'commerce', name: '业务平台', children: [{ code: 'orders', name: '订单', operations: [operation] }] }] }

test('reads backend-owned groups without a fixed platform or account catalog', () => {
  assert.deepEqual(parseApiDocument({ code: 0, data: { document } }), document)
  assert.throws(() => parseApiDocument({ data: { accounts: [] } }), /文档/)
})

test('searches nested field descriptions and preserves the two-level directory', () => {
  assert.equal(filterApiGroups(document.groups, '外部订单号')[0].children[0].operations[0].id, 'orders')
  assert.equal(filterApiGroups(document.groups, '业务平台')[0].children.length, 1)
  assert.equal(filterApiGroups(document.groups, 'missing').length, 0)
  assert.equal(filterApiGroups(document.groups, ' POST ')[0].children[0].operations.length, 1)
})

test('finds permission codes independently of display names and descriptive text', () => {
  const groups = [{ ...document.groups[0], code: 'commerce.api.read', children: [{ ...document.groups[0].children[0], code: 'orders.category', operations: [{ ...operation, parentPermission: 'orders.api.read' }] }] }]
  for (const query of ['commerce.api.read', 'orders.category', ' ORDERS.READ ', 'orders.api.read']) {
    assert.equal(filterApiGroups(groups, query)[0].children[0].operations[0].id, 'orders')
  }
  assert.equal(filterApiGroups(groups, 'orders.write').length, 0)
})

test('builds permission links for the public docs page without hardcoded operation IDs', () => {
  assert.equal(buildApiDocsLink(), '?view=api-docs')
  assert.equal(buildApiDocsLink('  '), '?view=api-docs')
  const url = new URL(buildApiDocsLink(' monitoring.hourly.read '), 'https://app.example.com/')
  assert.equal(url.searchParams.get('view'), 'api-docs')
  assert.equal(url.searchParams.get('permission'), 'monitoring.hourly.read')
  assert.equal(url.hash, '')
  const encoded = new URL(buildApiDocsLink('example.read&extra=value'), url)
  assert.equal(encoded.searchParams.get('permission'), 'example.read&extra=value')
  assert.equal(encoded.searchParams.has('extra'), false)
})

test('produces usable curl with placeholder credentials and shell-safe example body', () => {
  const curl = buildCurl(operation, 'https://api.example.com/')
  assert.match(curl, /https:\/\/api.example.com\/api\/open\/orders\/query/)
  assert.match(curl, /token: dg_open_REPLACE_WITH_YOUR_TOKEN/)
  assert.ok(curl.includes("customer'\"'\"'s order"))
  assert.doesNotMatch(buildCurl({ ...operation, method: 'GET', permission: '' }, ''), /--data|Authorization/)
})

test('finds inline rules without sending readers to another document', () => {
  const groups = [{ ...document.groups[0], children: [{ ...document.groups[0].children[0], operations: [{ ...operation, notes: [{ title: '金额口径', body: '金额使用人民币元。\n订单与退款通过原订单号关联。' }] }] }] }]
  assert.equal(filterApiGroups(groups, '人民币元')[0].children[0].operations[0].id, 'orders')
  assert.equal(filterApiGroups(groups, '金额口径')[0].children[0].operations.length, 1)
})

test('substitutes documented path and query examples in curl', () => {
  const getOperation = { ...operation, method: 'GET', path: '/api/v1/sources/:id', requestFields: [{ name: 'id', location: 'path', type: 'integer', required: true, description: '数据源 ID', example: 12 }, { name: 'schema', location: 'query', type: 'string', required: false, description: '模式', example: 'sales data' }] }
  const curl = buildCurl(getOperation, 'https://api.example.com/')
  assert.match(curl, /https:\/\/api.example.com\/api\/v1\/sources\/12\?schema=sales\+data/)
  assert.doesNotMatch(curl, /--data-raw/)
  assert.match(buildCurl({ ...getOperation, path: '/api/v1/sources/{id}', requestFields: [] }, 'https://api.example.com'), /sources\/7/)
})

const fields = [
  { name: 'code', type: 'integer', required: true, description: '业务码' },
  { name: 'data', type: 'object | null', required: true, description: '查询结果', children: [
    { name: 'items', type: 'OrderItem[]', required: true, description: '订单明细', children: [
      { name: 'SKU', type: 'string', required: true, description: '商品编码' },
      { name: 'amount', type: 'decimal', required: true, description: '实付人民币金额' },
      { name: 'payments', type: 'array<object>', required: false, description: '支付记录', children: [
        { name: 'paymentId', type: 'string', required: true, description: '支付流水号' },
        { name: 'status', type: 'string', required: true, description: '支付状态' },
      ] },
    ] },
    { name: 'total', type: 'integer', required: true, description: '记录总数' },
    { name: 'summary', type: 'object', required: true, description: '汇总', children: [
      { name: 'SKU', type: 'string', required: true, description: '展示编码' },
    ] },
  ] },
]

test('field search preserves matching ancestors and removes unrelated branches', () => {
  const result = filterApiFields(fields, '实付人民币')
  assert.deepEqual(result.map(field => field.name), ['data'])
  assert.deepEqual(result[0].children.map(field => field.name), ['items'])
  assert.deepEqual(result[0].children[0].children.map(field => field.name), ['amount'])
})

test('field search matches names and types without case or surrounding whitespace', () => {
  const names = filterApiFields(fields, ' sku ')[0].children
  assert.deepEqual(names.map(field => field.name), ['items', 'summary'])
  assert.deepEqual(names[0].children.map(field => field.name), ['SKU'])
  assert.deepEqual(names[1].children.map(field => field.name), ['SKU'])
  assert.equal(filterApiFields(fields, ' DECIMAL ')[0].children[0].children[0].name, 'amount')
})

test('field search accepts full paths through both documented array formats', () => {
  const result = filterApiFields(fields, 'DATA.items[].sku')
  assert.deepEqual(result[0].children.map(field => field.name), ['items'])
  assert.deepEqual(result[0].children[0].children.map(field => field.name), ['SKU'])
  const payment = filterApiFields(fields, 'data.items[].payments[].paymentId')
  assert.deepEqual(payment[0].children[0].children.map(field => field.name), ['payments'])
  assert.deepEqual(payment[0].children[0].children[0].children.map(field => field.name), ['paymentId'])
})

test('matching a parent preserves its entire child tree', () => {
  const result = filterApiFields(fields, '订单明细')
  assert.deepEqual(result[0].children.map(field => field.name), ['items'])
  assert.deepEqual(result[0].children[0], fields[1].children[0])
})

test('field search returns the original array for an empty query and no rows for a missing term', () => {
  assert.equal(filterApiFields(fields, ''), fields)
  assert.equal(filterApiFields(fields, ' \n '), fields)
  assert.deepEqual(filterApiFields(fields, 'missing'), [])
})

test('filtering nested fields leaves the original document intact', () => {
  const before = structuredClone(fields)
  filterApiFields(fields, 'paymentId')
  assert.deepEqual(fields, before)
})

const catalog = JSON.parse(readFileSync(new URL('../../internal/apidoc/catalog.json', import.meta.url), 'utf8'))
const monitoringOperations = catalog.operations.filter(item => item.parentPermission === 'monitoring.api.read')
const monitoringDocument = {
  title: catalog.title,
  version: catalog.version,
  groups: [{ code: 'monitoring.api.read', name: '监控数据', children: monitoringOperations.map(item => ({ code: item.permission, name: item.title, operations: [item] })) }],
}
const operationIDs = groups => groups.flatMap(group => group.children.flatMap(child => child.operations.map(item => item.id)))
const fieldAt = (fields, path) => path.reduce((field, name) => field.children.find(item => item.name === name), { children: fields })
const tmallOperations = catalog.operations.filter(item => item.permission.startsWith('tmall.'))
const tmallDocument = {
  title: catalog.title,
  version: catalog.version,
  groups: [{ code: 'tmall.read', name: '天猫', children: [...new Set(tmallOperations.map(item => item.permission))].map(permission => ({
    code: permission, name: permission, operations: tmallOperations.filter(item => item.permission === permission),
  })) }],
}

test('locates the overview hourly contract before references in shared Tmall notes', () => {
  const parsed = parseApiDocument({ code: 0, data: { document: tmallDocument } })
  for (const query of ['首页概况', '/api/open/tmall/sycm/overview/hourly/query', ' TMALL-SYCM-OVERVIEW-HOURLY ']) {
    assert.deepEqual(operationIDs(filterApiGroups(parsed.groups, query)), ['tmall-sycm-overview-hourly'])
  }
  assert.deepEqual(operationIDs(filterApiGroups(parsed.groups, ' TMALL.SYCM.READ ')), [
    'tmall-sycm', 'tmall-sycm-hourly', 'tmall-sycm-overview-hourly',
  ])
  assert.equal(operationIDs(filterApiGroups(parsed.groups, '天猫')).length, 9)
  for (const query of ['人群推广', 'tmall.rqtg.read']) {
    assert.deepEqual(operationIDs(filterApiGroups(parsed.groups, query)), ['tmall-rqtg', 'tmall-rqtg-hourly'])
  }
  for (const query of ['/api/open/tmall/rqtg/query', 'AUDIENCE_TYPE']) {
    assert.deepEqual(operationIDs(filterApiGroups(parsed.groups, query)), ['tmall-rqtg'])
  }
  for (const query of ['/api/open/tmall/rqtg/hourly/query', 'POSITION_SUCCESS_RATE']) {
    assert.deepEqual(operationIDs(filterApiGroups(parsed.groups, query)), ['tmall-rqtg-hourly'])
  }
  assert.deepEqual(operationIDs(filterApiGroups(parsed.groups, 'PAYMENT_AMOUNT_CHG')), ['tmall-sycm-overview-hourly'])
})

test('exports the daily and hourly source columns in catalog order with concise meanings', () => {
  for (const [id, table, count] of [
    ['tmall-rqtg', 'YL_DBS.ODS_TM_RQTG_PRODUCT_DAY', 91],
    ['tmall-rqtg-hourly', 'YL_DBS.ODS_TM_RQTG_PLAN_HOUR', 119],
  ]) {
    const operation = tmallOperations.find(item => item.id === id)
    const original = fieldAt(operation.responseFields, ['data', 'items']).children
    const source = getApiSourceFields(operation)
    assert.equal(source.sourceTable, table)
    assert.equal(source.fields.length, count)
    assert.deepEqual(source.fields.map(field => field.name), original.map(field => field.name))
    assert.deepEqual(source.fields.map(field => field.description), original.map(field => formatApiFieldDescription(field.description)))
    assert.ok(original[0].description.includes('Oracle源类型'))
    const markdown = buildApiMarkdown(tmallDocument, 'https://api.example.com', id)
    const response = markdown.split('##### 响应字段\n\n')[1].split('\n\n##### 响应 JSON')[0]
    assert.ok(response.includes(table))
    assert.ok(response.includes('data.items[]'))
    const names = response.split('\n').filter(line => line.startsWith('|')).slice(2).map(line => line.split('|')[1].trim())
    assert.deepEqual(names, original.map(field => field.name))
    assert.doesNotMatch(response, /Oracle源类型|单位\/格式与使用说明/)
    assert.ok(markdown.includes(JSON.stringify(operation.responseExample, null, 2)))
  }
  const daily = tmallOperations.find(item => item.id === 'tmall-rqtg')
  assert.equal(getApiSourceFields({ ...daily, notes: [] }), undefined)
  assert.equal(getApiSourceFields({ ...daily, responseFields: [] }), undefined)
  assert.equal(getApiSourceFields(tmallOperations.find(item => item.id === 'tmall-qztg')), undefined)
})

test('finds a flattened daily source field by its full response path', () => {
  const daily = tmallOperations.find(item => item.id === 'tmall-rqtg')
  const { fields } = getApiSourceFields(daily)
  const matches = filterApiFields(fields, 'data.items[].AUDIENCE_TYPE', 'data.items[]')
  assert.deepEqual(matches.map(field => field.name), ['AUDIENCE_TYPE'])
})

test('publishes daily audience filters, timestamps and sourced collection metrics', () => {
  const daily = tmallOperations.find(item => item.id === 'tmall-rqtg')
  const spec = JSON.parse(readFileSync(new URL('../../docs/open_tmall_api.openapi.json', import.meta.url), 'utf8'))
  const { RqtgRow, RqtgFilters, QztgRow, QztgFilters } = spec.components.schemas
  assert.equal(spec.paths[daily.path.slice('/api'.length)].post['x-required-permission'], daily.permission)
  assert.deepEqual(Object.keys(RqtgFilters.properties).sort(), [...Object.keys(QztgFilters.properties), 'AUDIENCE_TYPE'].sort())
  assert.equal(RqtgFilters.properties.AUDIENCE_TYPE['x-max-utf8-bytes'], 20)
  assert.equal(RqtgRow.properties.PAY_DATE['x-oracle-data-type'], 'DATE')
  const row = daily.responseExample.data.items[0]
  assert.match(row.PAY_DATE, /^\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}$/)
  assert.equal(row.AUDIENCE_TYPE, daily.requestExample.filters.AUDIENCE_TYPE)
  assert.equal(row.PRODUCT_ID, daily.requestExample.filters.PRODUCT_ID)
  assert.equal(RqtgRow.properties.FAV_ITEM_CNT.description, '收藏宝贝数')
  assert.equal(RqtgRow.properties.TOTAL_FAV_CNT.description, '总收藏数')
  const sourced = Object.entries(RqtgRow.properties).filter(([, item]) => item['x-description-source'])
  assert.equal(sourced.length, 37)
  for (const [name, item] of sourced) {
    assert.equal(item['x-description-source'], 'YL_DBS.ODS_TM_QZTG_PRODUCT_DAY.' + name)
    assert.equal(item.description, QztgRow.properties[name]['x-oracle-comment'])
    assert.equal(Object.hasOwn(item, 'x-oracle-comment'), false)
  }
})

test('renders overview examples with all 60 source fields and numeric metrics', () => {
  const overview = tmallOperations.find(item => item.id === 'tmall-sycm-overview-hourly')
  const curl = buildCurl(overview, 'https://api.example.com/')
  assert.ok(curl.startsWith("curl --request POST 'https://api.example.com/api/open/tmall/sycm/overview/hourly/query'"))
  assert.match(curl, /--header 'token: dg_open_REPLACE_WITH_YOUR_TOKEN'/)
  assert.ok(curl.includes(`--data-raw '${JSON.stringify(overview.requestExample, null, 2)}'`))
  assert.doesNotMatch(curl, /startDate|endDate|Bearer|Authorization/)
  assert.match(overview.requestExample.batchNo, /^\d{10}00$/)
  const items = fieldAt(overview.responseFields, ['data', 'items'])
  const row = overview.responseExample.data.items[0]
  assert.equal(items.children.length, 60)
  assert.equal(Object.keys(row).length, 60)
  assert.equal(row.PAY_CONVERSION_RATE, 0.0605)
  assert.equal(row.PAYMENT_AMOUNT_CHG, -0.2998)
  assert.equal(typeof row.AVG_ORDER_VALUE, 'number')
  assert.equal(row.DATE_RANGE, '')
})

test('discovers attendance permissions, field search and executable examples from the backend catalog', () => {
  const operations = catalog.operations.filter(item => item.parentPermission === 'feishu_attendance.read')
  const ids = ['feishu-attendance-daily', 'feishu-attendance-punch', 'feishu-attendance-item']
  assert.deepEqual(operations.map(item => item.id), ids)
  const attendance = parseApiDocument({ code: 0, data: { document: { ...document, groups: [{ code: 'feishu_attendance.read', name: '飞书工时', children: operations.map(item => ({ code: item.permission, name: item.title, operations: [item] })) }] } } })
  assert.deepEqual(operationIDs(filterApiGroups(attendance.groups, '飞书工时')), ids)
  assert.deepEqual(operationIDs(filterApiGroups(attendance.groups, 'ACTUAL_MINUTES')), [ids[0]])
  assert.deepEqual(operationIDs(filterApiGroups(attendance.groups, 'PUNCH_TIME_TEXT')), [ids[1]])
  assert.deepEqual(operationIDs(filterApiGroups(attendance.groups, 'DURATION_HALF_HOUR')), [ids[2]])
  for (const item of operations) {
    const link = new URL(buildApiDocsLink(item.permission), 'https://app.example.com/')
    assert.deepEqual(operationIDs(filterApiGroups(attendance.groups, link.searchParams.get('permission'))), [item.id])
    const curl = buildCurl(item, 'https://api.example.com/')
    assert.ok(curl.startsWith(`curl --request POST 'https://api.example.com${item.path}'`))
    assert.match(curl, /--header 'token: dg_open_REPLACE_WITH_YOUR_TOKEN'/)
    assert.match(curl, /--header 'Content-Type: application\/json'/)
    assert.deepEqual(Object.keys(item.requestExample.filters).sort(), ['DEPARTMENT_NAME', 'USER_NAME'])
    assert.equal(item.requestExample.filters.USER_NAME, '张三')
    assert.equal(item.requestExample.filters.DEPARTMENT_NAME, '零售事业部/上海一区')
    assert.equal(item.requestFields.some(field => field.location === 'query'), false)
    assert.notEqual(fieldAt(item.responseFields, ['data', 'items', 'USER_ID']).nullable, true)
    assert.equal(item.responseExample.data.pagination.hasMore, false)
    assert.equal('total' in item.responseExample.data, false)
  }
})

test('reads and searches all three monitoring contracts from the backend catalog', () => {
  const parsed = parseApiDocument({ code: 0, data: { document: monitoringDocument } })
  const ids = ['monitoring-hourly', 'monitoring-daily', 'monitoring-areas']
  assert.equal(parsed.version, catalog.version)
  assert.deepEqual(operationIDs(parsed.groups), ids)
  assert.deepEqual(operationIDs(filterApiGroups(parsed.groups, 'monitoring.api.read')), ids)
  assert.deepEqual(operationIDs(filterApiGroups(parsed.groups, '监控数据')), ids)
  for (const item of monitoringOperations) {
    assert.deepEqual(operationIDs(filterApiGroups(parsed.groups, item.permission)), [item.id])
    assert.deepEqual(operationIDs(filterApiGroups(parsed.groups, item.path)), [item.id])
  }
  assert.deepEqual(operationIDs(filterApiGroups(parsed.groups, 'avgStayTime')), ['monitoring-areas'])
  assert.deepEqual(operationIDs(filterApiGroups(parsed.groups, 'avgVisitDuration')), ['monitoring-hourly'])
  assert.deepEqual(operationIDs(filterApiGroups(parsed.groups, 'mall_code')), ids)
})

test('keeps monitoring examples as JSON bodies with the documented open token', () => {
  for (const item of monitoringOperations) {
    const curl = buildCurl(item, 'https://api.example.com/')
    assert.ok(curl.startsWith(`curl --request POST 'https://api.example.com${item.path}'`))
    assert.match(curl, /--header 'token: dg_open_REPLACE_WITH_YOUR_TOKEN'/)
    assert.match(curl, /--header 'Content-Type: application\/json'/)
    assert.ok(curl.includes(`--data-raw '${JSON.stringify(item.requestExample, null, 2)}'`))
    assert.doesNotMatch(curl, /Bearer|Authorization|\?shopCode=/)
    assert.equal(item.requestFields.some(field => field.location === 'query'), false)
    assert.equal(item.requestExample.shopCode, 'SH001')
    if (item.id === 'monitoring-areas') {
      assert.equal(item.requestExample.date, '2026-11-01')
      assert.equal(item.requestExample.regionName, '入口区')
    } else {
      assert.deepEqual(item.requestExample.dates, ['2026-11-01', '2026-11-03'])
      assert.ok(item.requestFields.some(field => field.name === 'startDate'))
      assert.ok(item.requestFields.some(field => field.name === 'endDate'))
    }
  }
})

test('retains nested monitoring field units, coverage and partial-result examples', () => {
  const [hourly, daily, areas] = monitoringOperations
  assert.match(fieldAt(hourly.responseFields, ['data', 'items', 'avgVisitDuration']).description, /秒/)
  assert.match(fieldAt(hourly.responseFields, ['data', 'items', 'netSales']).description, /分/)
  assert.match(fieldAt(hourly.responseFields, ['data', 'items', 'captureRate']).description, /0\.25表示25%/)
  assert.equal(hourly.responseExample.data.coverage[0].complete, false)
  assert.deepEqual(hourly.responseExample.data.missingDates, ['2026-11-03'])
  assert.match(fieldAt(daily.responseFields, ['data', 'items', 'trafficCount']).description, /跨小时不去重/)
  assert.equal(daily.responseExample.data.items[0].complete, false)
  assert.match(fieldAt(areas.responseFields, ['data', 'items', 'avgStayTime']).description, /秒/)
  assert.match(fieldAt(areas.responseFields, ['data', 'items', 'stayRate']).description, /0\.25表示25%/)
  assert.equal(areas.responseExample.data.hasData, true)
})

const exportOperation = {
  ...operation,
  path: '/api/open/orders/:id',
  parentPermission: 'commerce.read',
  requestFields: [
    { name: 'TOKEN', type: 'string', required: true, location: 'header', description: '公共凭证' },
    { name: 'Content-Type', type: 'string', required: true, location: 'header', description: 'application/json' },
    { name: 'X-Trace', type: 'string', required: false, location: 'header', description: '跟踪标识' },
    { name: 'id', type: 'integer(int64)', required: true, nullable: false, location: 'path', description: '订单编号', example: 12 },
    { name: 'keyword', type: 'string', required: false, nullable: true, location: 'query', description: 'A | B\r\n筛选值 < 10', example: 'red bag' },
    { name: 'token', type: 'string', required: false, location: 'body', description: '业务令牌字段，非请求头' },
  ],
  responseFields: [{ name: 'data', type: 'object', required: true, description: '结果', children: [{ name: 'items', type: 'object[]', required: true, description: '订单项', children: [{ name: 'amount', type: 'decimal(18, 2)', required: true, nullable: false, description: 'Oracle源类型：NUMBER(18,2)\n含义、关系：实付金额\n单位/格式与使用说明：元' }] }] }],
  errors: [{ status: 422, code: 'A|B', description: '请求失败\n请修正参数' }],
  notes: [{ title: '金额与 <范围>', body: '完整补充说明。\n\n- 金额按元返回。\n- 不做汇率换算。' }],
}
const exportDocument = { ...document, groups: [{ ...document.groups[0], children: [{ ...document.groups[0].children[0], operations: [exportOperation, { ...operation, id: 'refunds', title: '退款查询', path: '/api/open/refunds/query' }] }] }, { code: 'weather', name: '天气服务', children: [{ code: 'current', name: '当前天气', operations: [{ ...operation, id: 'weather', title: '天气查询', path: '/api/open/weather/query' }] }] }] }

test('exports all groups with one shared authorization section and complete operation examples', () => {
  const markdown = buildApiMarkdown(exportDocument, 'https://api.example.com/')
  assert.equal(markdown.split('## 授权说明').length - 1, 1)
  assert.ok(markdown.includes('token: dg_open_REPLACE_WITH_YOUR_TOKEN'))
  for (const heading of ['## 业务平台', '### 订单', '#### 订单查询', '#### 退款查询', '## 天气服务', '### 当前天气', '#### 天气查询']) assert.ok(markdown.includes(heading), heading)
  assert.ok(markdown.includes('orders.read'))
  assert.ok(markdown.includes('commerce.read'))
  assert.ok(markdown.includes(buildCurl(exportOperation, 'https://api.example.com/')))
  assert.ok(markdown.includes(JSON.stringify(exportOperation.requestExample, null, 2)))
  assert.ok(markdown.includes(JSON.stringify(exportOperation.responseExample, null, 2)))
  assert.ok(markdown.includes(exportOperation.notes[0].body))
})

test('exports complete field paths and preserves input locations and nullability', () => {
  const markdown = buildApiMarkdown(exportDocument, 'https://api.example.com', 'orders')
  assert.ok(markdown.includes('| 字段 | 类型 | 含义 |'))
  assert.ok(markdown.includes('| data.items[].amount | number | 实付金额<br>元 |'))
  assert.ok(markdown.includes('| id | integer | 必填 · path 参数。订单编号 |'))
  assert.ok(markdown.includes('| keyword | string \\| null | query 参数。A \\| B<br>筛选值 &lt; 10 |'))
  assert.ok(markdown.includes('| X-Trace | string | header 参数。跟踪标识 |'))
  assert.ok(markdown.includes('| token | string | 业务令牌字段，非请求头 |'))
  assert.doesNotMatch(markdown, /\| TOKEN \||\| Content-Type \||Oracle源类型|NUMBER\(18,2\)/)
  assert.ok(markdown.includes('| 422 | A\\|B | 请求失败<br>请修正参数 |'))
  assert.ok(markdown.includes('<summary>金额与 &lt;范围&gt;</summary>'))
})

test('keeps optional response semantics and omits request JSON when there is no request body', () => {
  const noBody = { ...operation, method: 'GET', requestExample: {}, responseFields: [{ name: 'discount', type: 'number / null', required: false, nullable: true, description: '优惠金额' }] }
  const noBodyDocument = { ...document, groups: [{ ...document.groups[0], children: [{ ...document.groups[0].children[0], operations: [noBody] }] }] }
  const markdown = buildApiMarkdown(noBodyDocument, 'https://api.example.com')
  assert.doesNotMatch(markdown, /##### 请求 JSON|--data-raw/)
  assert.ok(markdown.includes('| discount | number \\| null | 可能省略。优惠金额 |'))
  assert.ok(markdown.includes('##### cURL 示例'))
  assert.ok(markdown.includes('##### 响应 JSON'))
})

test('exports only the requested operation and rejects unknown IDs', () => {
  const markdown = buildApiMarkdown(exportDocument, 'https://api.example.com', 'orders')
  assert.ok(markdown.includes('#### 订单查询'))
  assert.doesNotMatch(markdown, /退款查询|天气服务|天气查询/)
  assert.equal(markdown.split('## 授权说明').length - 1, 1)
  assert.throws(() => buildApiMarkdown(exportDocument, '', 'missing'), /接口不存在/)
  assert.throws(() => buildApiMarkdown(exportDocument, '', ''), /接口不存在/)
  assert.equal(exportDocument.groups[0].children[0].operations.length, 2)
})

test('names full and single Markdown downloads without filesystem separators', () => {
  assert.equal(apiMarkdownFilename(document), '接口文档-v1.md')
  assert.equal(apiMarkdownFilename(document, 'orders'), '接口文档-orders-v1.md')
  assert.doesNotMatch(apiMarkdownFilename({ ...document, title: '开放/接口:文档?', version: '2/1' }), /[\\/:*?"<>|]/)
  assert.throws(() => apiMarkdownFilename(document, 'missing'), /接口不存在/)
})

test('exports the entire real catalog without truncating deeply nested fields or notes', () => {
  const fullDocument = { title: catalog.title, version: catalog.version, groups: [{ code: 'all', name: '全部接口', children: [{ code: 'catalog', name: '公开目录', operations: catalog.operations }] }] }
  const markdown = buildApiMarkdown(fullDocument, 'https://api.example.com')
  assert.equal((markdown.match(/^#### /gm) ?? []).length, catalog.operations.length)
  assert.equal((markdown.match(/^##### 请求参数$/gm) ?? []).length, catalog.operations.length)
  assert.equal((markdown.match(/^##### 响应字段$/gm) ?? []).length, catalog.operations.length)
  const fieldCount = fields => fields.reduce((total, field) => total + 1 + fieldCount(field.children ?? []), 0)
  const responseTables = [...markdown.matchAll(/##### 响应字段\n\n([\s\S]*?)\n\n##### 响应 JSON/g)]
  for (const [index, item] of catalog.operations.entries()) {
    const rows = responseTables[index][1].split('\n').filter(line => line.startsWith('|')).length - 2
    const sourceCount = { 'tmall-rqtg': 91, 'tmall-rqtg-hourly': 119 }[item.id]
    assert.equal(rows, sourceCount ?? fieldCount(item.responseFields), item.id)
  }
  for (const item of catalog.operations) {
    assert.ok(markdown.includes(item.path), item.id)
    assert.ok(markdown.includes(JSON.stringify(item.responseExample, null, 2)), item.id)
    for (const note of item.notes ?? []) assert.ok(markdown.includes(note.body), `${item.id}: ${note.title}`)
  }
  assert.ok(markdown.includes('data.items[].avgVisitDuration'))
  assert.ok(markdown.includes('data.items[].captureRate'))
})

test('uses exact catalog literals for displayed JSON, copied cURL and Markdown', () => {
  const req = '{"id":9007199254740993,"code":"000123"}'
  const res = '{"amount":123456789012345678.000010,"key":"123"}'
  const example = { ...operation, requestExample: JSON.parse(req), responseExample: JSON.parse(res),
    requestExampleText: req, responseExampleText: res }
  assert.equal(formatApiExample(example, 'request'), req)
  assert.equal(formatApiExample(example, 'response'), res)
  assert.ok(buildCurl(example, '').includes(req))
  const grouped = { ...document, groups: [{ ...document.groups[0], children: [{ ...document.groups[0].children[0], operations: [example] }] }] }
  const markdown = buildApiMarkdown(grouped, '')
  assert.ok(markdown.includes(req))
  assert.ok(markdown.includes(res))
})

test('standalone notice reporting is discoverable without a duplicate permission level or free-form input', () => {
  const report = catalog.operations.find(item => item.id === 'notice-events')
  assert.equal(report.permission, 'notice.report')
  assert.deepEqual(report.requestFields.filter(field => field.location !== 'header').map(field => field.name), ['eventType', 'sourceEventId'])
  assert.deepEqual(report.requestExample, { eventType: 'NOTICE_RECEIVED' })
  const standalone = { code: report.permission, name: '专机事件上报' }
  const groups = [{ ...standalone, children: [{ ...standalone, operations: [report] }] }]
  const query = new URLSearchParams(buildApiDocsLink(report.permission)).get('permission')
  assert.deepEqual(filterApiGroups(groups, query), groups)
  const markdown = buildApiMarkdown({ ...document, groups }, 'https://api.example.com', report.id)
  assert.match(markdown, /^## 专机事件上报$/m)
  assert.doesNotMatch(markdown, /^### 专机事件上报$/m)
  assert.ok(markdown.includes('POST /api/open/notice-events'))
  assert.ok(markdown.includes('data.eventId'))
})
