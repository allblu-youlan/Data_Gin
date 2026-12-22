import test from 'node:test'
import assert from 'node:assert/strict'
import { newBoard } from '../.test-dist/tableBoard/types.js'
import { newMetric, withPeriod } from '../.test-dist/tableBoard/formula.js'
import { parseBoardConfig, readBoardConfigFile, importedLayout, boardBindings, currentConnectionChoices, maxImportBytes } from '../.test-dist/tableBoard/importConfig.js'

function example(id) {
  const {layout}=newBoard()
  const metric={...newMetric(),id:'sales',name:'销售额',owner:'SHOP',tableName:'ORDERS',datasourceId:id,timeField:'POSTED_AT',valueField:'AMOUNT'}
  layout.metrics=[metric]
  layout.sections[0].cells[1][1]={kind:'formula',metricId:metric.id,period:'YEAR_TO_DATE'}
  layout.sections[0].cells[1][2]={kind:'expression',expression:'=B2+1',format:'percent_2'}
  return layout
}

test('导入仅取名称和布局，按物理表匹配已有连接并保留表达式',()=>{
  const source=example(0)
  const {layout,name}=parseBoardConfig(JSON.stringify({name:' 示例 ',layout:source,id:999,revision:999}))
  assert.equal(name,'示例')
  assert.equal(layout.metrics[0].datasourceId,0)
  assert.throws(()=>importedLayout(layout,new Map()),/请选择 SHOP.ORDERS/)
  const mapped=importedLayout(layout,currentConnectionChoices(example(7)))
  assert.equal(mapped.metrics[0].datasourceId,7)
  assert.deepEqual(mapped.sections[0].cells[1][2],source.sections[0].cells[1][2])
  assert.equal(layout.metrics[0].datasourceId,0)
})
test('同表多连接不自动选；不同物理表的格覆盖独立绑定',()=>{
  const current=example(7)
  current.metrics.push({...current.metrics[0],id:'other',datasourceId:9})
  assert.equal(currentConnectionChoices(current).has('SHOP.ORDERS'),false)
  const next=example(0)
  next.sections[0].cells[1][1].overrides={owner:'ARCHIVE',tableName:'HISTORY',datasourceId:0}
  assert.equal(boardBindings(next).length,2)
  const mapped=importedLayout(next,new Map([['SHOP.ORDERS',7],['ARCHIVE.HISTORY',9]]))
  assert.equal(mapped.metrics[0].datasourceId,7)
  assert.equal(mapped.sections[0].cells[1][1].overrides.datasourceId,9)
})
test('拒绝超限或无法安全显示的配置',()=>{
  assert.throws(()=>parseBoardConfig('界'.repeat(Math.ceil(maxImportBytes/3))),/8 MiB/)
  assert.throws(()=>parseBoardConfig('null'),/layout/)
  const config={layout:example(0)}
  config.layout.sections[0].cells[1][2]={kind:'custom'}
  assert.throws(()=>parseBoardConfig(JSON.stringify(config)),/单元格类型/)
})


test('按业务过滤条件统计时清除年度偏移并保留筛选；导入拒绝冲突配置',()=>{
  const layout=example(0)
  const previous={...layout.sections[0].cells[1][1],yearOffset:-1,filters:[{field:'STORE',op:'EQ',value:'0007'}]}
  const next=withPeriod(previous,'FILTER_ONLY')
  assert.equal(next.yearOffset,undefined)
  assert.deepEqual(next.filters,previous.filters)
  layout.sections[0].cells[1][1]=next
  assert.equal(parseBoardConfig(JSON.stringify({layout})).layout.sections[0].cells[1][1].period,'FILTER_ONLY')
  layout.sections[0].cells[1][1]={...next,yearOffset:-1}
  assert.throws(()=>parseBoardConfig(JSON.stringify({layout})),/年度偏移/)
})


test('本地 JSON 文件和粘贴文本共用预览，超过上限时不读取内容', async()=>{
  const content=JSON.stringify({layout:example(7)})
  const text=await readBoardConfigFile(new Blob([content]))
  assert.deepEqual(parseBoardConfig(text),parseBoardConfig(content))
  let reads=0
  await assert.rejects(readBoardConfigFile({size:maxImportBytes+1,text:async()=>{reads++;return ''}}),/8 MiB/)
  assert.equal(reads,0)
  await assert.rejects(readBoardConfigFile({size:100,text:async()=>{throw new Error('IO')}}),/无法读取配置文件/)
})

test('完整多区块配置支持四万格及超过旧2MiB的内容，仍拒绝超额',()=>{
  const {layout}=newBoard()
  layout.sections=Array.from({length:13},(_,i)=>({
    id:'part'+i,title:'区块'+i,
    cells:Array.from({length:i===12?50:100},()=>Array.from({length:32},()=>({kind:'text',text:'渠道说明'.repeat(5)}))),
  }))
  const config=JSON.stringify({layout})
  assert.ok(new TextEncoder().encode(config).length>2*1024*1024)
  assert.equal(parseBoardConfig(config).layout.sections.length,13)
  layout.sections[12].cells.push(Array.from({length:32},()=>({kind:'text',text:''})))
  assert.throws(()=>parseBoardConfig(JSON.stringify({layout})),/40000/)
})

test('导入时按服务端白名单及类型校验单格覆盖',()=>{
  const layout=example(7)
  const cell=layout.sections[0].cells[1][1]
  for (const [key,value,message] of [
    ['name',{bad:'type'},/不支持覆盖/], ['id','other',/不支持覆盖/], ['format','integer',/不支持覆盖/],
    ['aggregate',['SUM'],/汇总方式/], ['bojunTableId',-1,/目录表编号/],
    ['bojunTableId','3',/目录表编号/], ['bojunTableId',2**53,/目录表编号/],
  ]) {
    cell.overrides={[key]:value}
    assert.throws(()=>parseBoardConfig(JSON.stringify({layout})),message)
  }
  cell.overrides={timeField:'CREATED_AT',bojunTableId:0,aggregate:'SUM'}
  assert.deepEqual(parseBoardConfig(JSON.stringify({layout})).layout.sections[0].cells[1][1].overrides,cell.overrides)
})

test('导入层级以一级标题为父，排列时保留同级顺序', () => {
  const {layout} = newBoard()
  const section = layout.sections[0]
  layout.sections = [
    {...section, id:'one'}, {...section,id:'two-a',parentId:'two'}, {...section,id:'two'}, {...section,id:'two-b',parentId:'two'},
  ]
  const parse = () => parseBoardConfig(JSON.stringify({layout})).layout.sections
  assert.deepEqual(parse().map(s=>s.id), ['one','two','two-a','two-b'])
  layout.sections[3].parentId = 'two-a'
  assert.throws(parse, /一级/)
  layout.sections[3].parentId = 'missing'
  assert.throws(parse, /一级/)
})

test('导入单元格颜色仅接受六位色值', () => {
  const {layout}=newBoard()
  const cell=layout.sections[0].cells[0][0]
  cell.style={foreground:'#001122',background:'#FAFAFA'}
  const parse=()=>parseBoardConfig(JSON.stringify({layout}))
  assert.deepEqual(parse().layout.sections[0].cells[0][0].style,cell.style)
  cell.style={foreground:'red'}
  assert.throws(parse,/色值/)
})

test('导入隐藏行只接受区块内不重复的一基整数行号，允许全部隐藏', () => {
  const {layout}=newBoard()
  const section=layout.sections[0]
  const parse=()=>parseBoardConfig(JSON.stringify({layout})).layout.sections[0]
  assert.equal(parse().hiddenRows,undefined)
  for (const invalid of [[0], [6], [2,2], ['2'], [1.5], null, true]) {
    section.hiddenRows=invalid
    assert.throws(parse,/隐藏行/)
  }
  section.hiddenRows=[5,4,3,2,1]
  assert.deepEqual([...parse().hiddenRows].sort(),[1,2,3,4,5])
})

test('导入可见分组允许相邻和无序，拒绝超界、冲突与非整数', () => {
  const {layout}=newBoard()
  const section=layout.sections[0]
  const parse=()=>parseBoardConfig(JSON.stringify({layout})).layout.sections[0]
  for(const invalid of [true,null,[{}],[{first:0,last:1}],[{first:2,last:1}],[{first:1,last:6}],
    [{first:1.5,last:3}],[{first:'2',last:3}],[{first:1,last:3},{first:3,last:4}],
    [{first:1,last:1},{first:1,last:1}]]) {
    section.rowGroups=invalid
    assert.throws(parse,/分组/)
  }
  section.rowGroups=[{first:4,last:4},{first:1,last:3}]
  assert.deepEqual(parse().rowGroups,section.rowGroups)
})

test('导入参数绑定允许比较运算符，拒绝未知参数、错字段、跨表和同时写死取值', () => {
  const layout=example(7)
  const metric=layout.metrics[0]
  const p={id:'p_year',label:'年度',value:'R2',metricId:metric.id,field:'FISCAL_YEAR'}
  layout.parameters=[p]
  metric.filters=[{field:p.field,op:'LTE',parameterId:p.id,value:''}]
  layout.sections[0].cells[0][0]={kind:'text',text:'{{p_year}} 年度'}
  const parse=()=>parseBoardConfig(JSON.stringify({layout})).layout
  assert.deepEqual(parse().parameters,[p])
  for (const change of [{parameterId:'missing'},{field:'OTHER'},{value:'stale'},{op:'BAD'}]) {
    metric.filters=[{field:p.field,op:'LTE',parameterId:p.id,value:'',...change}]
    assert.throws(parse)
  }
  metric.filters=[]
  const other={...metric,id:'other',tableName:'OTHER',filters:[{field:p.field,op:'EQ',value:'',parameterId:p.id}]}
  layout.metrics.push(other)
  assert.throws(parse)
  layout.metrics.pop()
  layout.sections[0].cells[0][0].text='{{missing}}'
  assert.throws(parse)
})

test('空值和非空算符不取固定值，也不绑定看板参数', () => {
  const layout=example(7)
  const metric=layout.metrics[0]
  layout.parameters=[{id:'x',label:'门店',value:'店A',field:'STORE',metricId:metric.id}]
  const parse=()=>parseBoardConfig(JSON.stringify({layout}))
  for(const op of ['IS_NULL','IS_NOT_NULL']){
    metric.filters=[{field:'STORE',op,value:''}]
    assert.doesNotThrow(parse)
    metric.filters[0].value='店A'
    assert.throws(parse)
    metric.filters[0]={field:'STORE',op,value:'',parameterId:'x'}
    assert.throws(parse)
  }
})

test('导入命名和离散行分组按实际成员校验名称、边界及冲突', () => {
  const {layout} = newBoard()
  const section = layout.sections[0]
  const parse = () => parseBoardConfig(JSON.stringify({layout})).layout.sections[0]
  section.rowGroups = [{first:2,last:5,rows:[5,2],name:'😀'.repeat(100)}, {first:3,last:4}]
  assert.deepEqual(parse().rowGroups,section.rowGroups)
  section.rowGroups = [{first:1,last:2,name:null,rows:null}]
  assert.deepEqual(parse().rowGroups,[{first:1,last:2}])
  for (const bad of [
    [{first:1,last:3,rows:[]}], [{first:1,last:3,rows:[1,2]}], [{first:1,last:3,rows:[1,3,3]}],
    [{first:1,last:3,rows:[1,2.5,3]}], [{first:1,last:3,rows:[1,3]},{first:2,last:3,rows:[2,3]}],
    [{first:1,last:2,name:12}], [{first:1,last:2,name:'😀'.repeat(101)}],
  ]) {
    section.rowGroups = bad
    assert.throws(parse,/行分组/)
  }
})

test('指标、单格和覆盖筛选仅允许对绑定的整数参数施加合法偏移', () => {
  const layout = example(7)
  const metric = layout.metrics[0]
  const p = { id:'p', label:'排序号', value:'0046', metricId:metric.id, field:'POSITION' }
  layout.parameters = [p]
  metric.dimensions = [p.field]
  const bound = { field:p.field, op:'EQ', parameterId:p.id, value:'', parameterOffset:-1 }
  const cell = { kind:'formula', metricId:metric.id, period:'FILTER_ONLY' }
  layout.sections[0].cells[0][0] = cell
  const parse = () => parseBoardConfig(JSON.stringify({layout})).layout
  for (const mapping of [metric, cell, cell.overrides = {}]) {
    mapping.filters = [bound]
    assert.doesNotThrow(parse)
    for (const offset of [-10001, 10001, 1.25, '-1', null]) {
      mapping.filters = [{...bound,parameterOffset:offset}]
      assert.throws(parse, /偏移|过滤条件/)
    }
    for (const filter of [{...bound,op:'IS_NULL'}, {...bound,parameterId:undefined,value:'7'}]) {
      mapping.filters = [filter]
      assert.throws(parse)
    }
    mapping.filters = [{...bound,parameterId:undefined,value:'7',parameterOffset:0}]
    assert.doesNotThrow(parse)
    delete mapping.filters
  }
  metric.filters = [bound]
  for (const value of ['文本','1.5',' 46','9e2','-9223372036854775808']) {
    p.value = value
    assert.throws(parse, /整数|偏移/)
  }
  metric.filters[0] = {...bound,parameterOffset:0}
  assert.doesNotThrow(parse)
})
