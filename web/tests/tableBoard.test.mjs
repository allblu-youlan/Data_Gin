import { pasteRange } from '../.test-dist/tableBoard/grid.js'
import test from 'node:test'
import assert from 'node:assert/strict'
import { newBoard } from '../.test-dist/tableBoard/types.js'
import { differences, connectedMapping, matrix, newMetric, metricReferences, metricFormat, snapshotValues } from '../.test-dist/tableBoard/formula.js'

test('快照保存不可用时继续显示计算值，同时禁止导出', async () => {
  const { canExportSnapshot } = await import('../.test-dist/tableBoard/types.js')
  const { layout } = newBoard()
  const cell = { sectionId: 'first', address: 'A1', status: 'ok', value: '12400', display: '12,400.00' }
  const result = { revision: 2, asOf: '2026-12-09T12:00:00+08:00', calculationId: '', exportUnavailable: true, cells: [cell] }
  assert.deepEqual([...snapshotValues(layout, layout, result).values()], [cell])
  assert.equal(canExportSnapshot(result), false)
})

test('只有已保存的快照可导出，兼容未返回新标志的正常响应', async () => {
  const { canExportSnapshot } = await import('../.test-dist/tableBoard/types.js')
  const result = { revision: 2, asOf: '2026-12-09T12:00:00+08:00', calculationId: 'saved-calculation', cells: [] }
  assert.equal(canExportSnapshot(null), false)
  assert.equal(canExportSnapshot({ ...result, calculationId: '' }), false)
  assert.equal(canExportSnapshot({ ...result, exportUnavailable: true }), false)
  assert.equal(canExportSnapshot(result), true)
  assert.equal(canExportSnapshot({ ...result, exportUnavailable: false }), true)
})

test('后续刷新保存成功后恢复导出，不修改上一轮计算结果', async () => {
  const { canExportSnapshot } = await import('../.test-dist/tableBoard/types.js')
  const degraded = { revision: 2, asOf: '2026-12-09T12:00:00+08:00', calculationId: '', exportUnavailable: true, cells: [] }
  const refreshed = { ...degraded, calculationId: 'new-calculation', exportUnavailable: false }
  assert.equal(canExportSnapshot(degraded), false)
  assert.equal(canExportSnapshot(refreshed), true)
  assert.equal(canExportSnapshot(degraded), false)
})

test('取消全部隐藏会同时移除已展开与部分隐藏分组，保留单元格和当前结果', async () => {
  const {clearRowGroups, gridRows}=await import('../.test-dist/tableBoard/grid.js')
  const layout=newBoard().layout
  const original=layout.sections[0]
  original.cells[0][0]={kind:'expression',expression:'=SUM(B1:B5)',style:{background:'#112233'}}
  const grouped={...original,hiddenRows:[4],rowGroups:[
    {first:1,last:4,rows:[1,4],name:'线上'}, {first:2,last:3,name:'线下'},
  ]}
  const cleared=clearRowGroups(grouped)
  assert.equal(cleared.hiddenRows,undefined)
  assert.equal(cleared.rowGroups,undefined)
  assert.deepEqual(gridRows(cleared,true),[1,2,3,4,5])
  assert.equal(cleared.cells,original.cells)
  assert.deepEqual(grouped.hiddenRows,[4])
  assert.equal(grouped.rowGroups.length,2)
  const snapshot={cells:[{sectionId:original.id,address:'A1',display:'150'}]}
  assert.equal(snapshotValues({...layout,sections:[grouped]},{...layout,sections:[cleared]},snapshot).size,1)
})

test('取消旧布局隐藏后不会再次从 hiddenRows 生成匿名分组', async () => {
  const {clearRowGroups, gridRows, sectionRowGroups}=await import('../.test-dist/tableBoard/grid.js')
  const legacy={...newBoard().layout.sections[0],hiddenRows:[2,3]}
  const reopened=JSON.parse(JSON.stringify(clearRowGroups(legacy)))
  assert.deepEqual(sectionRowGroups(reopened),[])
  assert.deepEqual(gridRows(reopened,true),[1,2,3,4,5])
  assert.deepEqual(legacy.hiddenRows,[2,3])
})

test('取消已展开的单个分组会移除标记，其他不连续分组继续隐藏', async () => {
  const {removeRowGroup, sectionRowGroups}=await import('../.test-dist/tableBoard/grid.js')
  const shown={first:1,last:4,rows:[1,4],name:'已展开'}
  const other={first:2,last:5,rows:[2,5],name:'保留'}
  const section={...newBoard().layout.sections[0],hiddenRows:[2,5],rowGroups:[shown,other]}
  const result=removeRowGroup(section,shown)
  assert.deepEqual(result.hiddenRows,[2,5])
  assert.deepEqual(sectionRowGroups(result),[other])
  assert.equal(result.cells,section.cells)
})

test('单格仅保存归期差异，恢复继承后差异消失', () => {
  const base = { ...newMetric(), timeField: 'PAID_AT', valueField: 'PAID_AMOUNT' }
  assert.deepEqual(differences(base, { ...base, timeField: 'CREATED_AT' }), { timeField: 'CREATED_AT' })
  assert.equal(differences(base, { ...base, filters: [] }), undefined)
  assert.equal(connectedMapping(base, { datasourceId: 8, owner: 'OPS', tableName: 'ITEM' }).valueField, '')
})
test('矩阵先预览、默认跳过已有内容并保留门店前导零', () => {
  const {layout} = newBoard(), section = layout.sections[0], metric = newMetric()
  section.cells[2][1] = { kind: 'text', text: '保留' }
  const apply = (replace) => matrix(layout, section, 2, 1, metric, 'STORE', ['0007','0012'], ['TODAY','MONTH_TO_DATE','YEAR_TO_DATE'], replace, false)
  assert.equal(apply(false).filter(x => x.apply).length, 5)
  assert.equal(apply(true).filter(x => x.apply).length, 6)
  assert.equal(apply(true)[0].cell.filters[0].value, '0007')
  assert.deepEqual(section.cells[2][1], {kind:'text',text:'保留'})
  assert.throws(() => matrix(layout, section, 99, 1, metric, 'STORE', ['a','b'], ['TODAY'], false, false))
  assert.deepEqual(metricReferences(layout, metric.id), [])
})


test('单格草稿隐藏变更格的旧值，其他格保留上一轮时间和结果', () => {
  const original = newBoard().layout
  const metric = newMetric()
  original.metrics = [metric]
  const f = {kind:'formula', metricId:metric.id, period:'MONTH_TO_DATE'}
  original.sections[0].cells[1][1] = f
  original.sections[0].cells[1][2] = f
  const snapshot = {cells:['B2','C2'].map(address=>({sectionId:'first',address,display:'12,400.00'}))}
  const draft = {...original,sections:original.sections.map(section=>({...section,
    cells:section.cells.map((line,r)=>line.map((cell,c)=>r===1 && c===2 ? {...f,overrides:{timeField:'CREATED_AT'}} : cell))}))}
  assert.deepEqual([...snapshotValues(original,draft,snapshot).keys()], ['first/B2'])
  assert.equal(snapshotValues(original,{...draft,metrics:[{...metric,timeField:'CREATED_AT'}]},snapshot).size,0)
})


test('矩阵公式继承指标格式，金额默认两位，计数默认整数', () => {
  const board = newBoard()
  const metric = newMetric()
  assert.equal(metricFormat(metric), 'money_2')
  assert.equal(metricFormat({...metric,aggregate:'AVG'}), 'money_2')
  assert.equal(metricFormat({...metric,aggregate:'COUNT_DISTINCT'}), 'integer')
  const shared = {...metric,aggregate:'COUNT',format:'number'}
  const [entry] = matrix(board.layout,board.layout.sections[0],1,1,shared,'STORE',['0007'],['TODAY'],false,false)
  assert.equal(entry.cell.format, undefined)
  assert.equal(metricFormat(shared), 'number')
})

test('粘贴格间公式时同时处理绝对、相对、混合和区间引用',()=>{
  const {layout}=newBoard(), section=layout.sections[0]
  const source={row:0,column:0,cells:[[
    {kind:'expression',expression:'=B1+$C$1+C$2+$D3'},
    {kind:'expression',expression:'=SUM(B1:B2)'}]]}
  const result=pasteRange(layout,section,1,1,source)
  assert.equal(result.cells[1][1].expression,'=C2+$C$1+D$2+$D4')
  assert.equal(result.cells[1][2].expression,'=SUM(C2:C3)')
  assert.equal(source.cells[0][0].expression,'=B1+$C$1+C$2+$D3')
})
test('引用偏移越界时整块保持原状',()=>{
  const {layout}=newBoard(), section=layout.sections[0]
  const source={row:1,column:1,cells:[[{kind:'text',text:'不应写入'},{kind:'expression',expression:'=A1'}]]}
  assert.throws(()=>pasteRange(layout,section,0,0,source),/引用 A1 超出目标区块/)
  assert.deepEqual(section.cells[0][0],{kind:'text',text:''})
})

test('编辑内容与粘贴纯文本保留目标色，内部复制带走源格的继承设置', async () => {
  const {writeBlock,pasteRange}=await import('../.test-dist/tableBoard/grid.js')
  const {layout}=newBoard(), section=layout.sections[0]
  const style={foreground:'#335577'}
  section.cells[0][0]={kind:'text',text:'旧',style}
  const written=writeBlock(layout,section,0,0,[[{kind:'text',text:'新'}]])
  assert.deepEqual(written.cells[0][0].style,style)
  assert.equal(pasteRange(layout,section,0,0,{cells:[[{kind:'text',text:'继承'}]],row:2,column:2}).cells[0][0].style,undefined)
  assert.deepEqual(pasteRange(layout,section,1,1,{cells:[[section.cells[0][0]]],row:0,column:0}).cells[1][1].style,style)
})

test('移动一级标题带动子标题；删除父级后子标题原地提升', async () => {
  const {moveSection,removeSection}=await import('../.test-dist/tableBoard/sections.js')
  const seed=newBoard().layout.sections[0]
  const sections=[{...seed,id:'one'},{...seed,id:'child',parentId:'one'},{...seed,id:'two'}]
  assert.deepEqual(moveSection(sections,sections[0],1).map(s=>s.id),['two','one','child'])
  const remaining=removeSection(sections,'one')
  assert.deepEqual(remaining.map(s=>s.id),['child','two'])
  assert.equal(remaining[0].parentId,undefined)
})

test('展开后保留原组可再次收起，相邻组独立，覆盖交叠原组时合并', async () => {
  const { setRowsHidden, resizedSection, gridRows } = await import('../.test-dist/tableBoard/grid.js')
  const section = newBoard().layout.sections[0]
  const open = setRowsHidden({...section,hiddenRows:[2,3]},2,3,false)
  assert.deepEqual(open.rowGroups,[{first:2,last:3}])
  const together=setRowsHidden(setRowsHidden(open,2,3,true),4,5,true)
  assert.deepEqual(together.rowGroups,[{first:2,last:3},{first:4,last:5}])
  assert.deepEqual(gridRows(together),[1,{first:2,last:3},{first:4,last:5}])
  const merged=setRowsHidden(together,3,4,true)
  assert.deepEqual(merged.rowGroups,[{first:2,last:5}])
  assert.deepEqual(resizedSection(merged,3,3).rowGroups,[{first:2,last:3}])
  assert.deepEqual(setRowsHidden(merged,1,5,false).rowGroups,[{first:2,last:5}])
})

test('粘贴不连续行号选区按各源行的实际地址平移公式', async () => {
  const {pasteRange}=await import('../.test-dist/tableBoard/grid.js')
  const {layout}=newBoard()
  const section=layout.sections[0]
  const pasted=pasteRange(layout,section,1,1,{
    row:1,column:0,sourceRows:[1,3],cells:[
      [{kind:'expression',expression:'=A2+1'}],
      [{kind:'expression',expression:'=A4+$C$1'}],
    ],
  })
  assert.equal(pasted.cells[1][1].expression,'=B2+1')
  assert.equal(pasted.cells[2][1].expression,'=B3+$C$1')
})

test('候选查询保留固定业务条件和伯俊授权，去除本字段与全部参数限制', async () => {
  const {candidateMetric,availableParameters,renderParameterText}=await import('../.test-dist/tableBoard/parameters.js')
  const metric={...newMetric(),datasourceId:7,id:'s',owner:'OPS',tableName:'DATA',bojunTableId:5,columnIds:{YEAR:3,MONTH:2},dimensions:['STORE'],
    filters:[{field:'STATUS',op:'EQ',value:'有效'},{field:'YEAR',op:'EQ',value:'old'},{field:'MONTH',op:'LTE',value:'',parameterId:'cut'}]}
  const p={id:'yr',label:'年',field:'YEAR',metricId:'s',value:'新年度'}
  const c=candidateMetric(metric,'YEAR')
  assert.deepEqual(c.filters,[metric.filters[0]])
  assert.deepEqual(c.dimensions,['YEAR'])
  assert.deepEqual(c.columnIds,metric.columnIds)
  assert.equal(c.bojunTableId,5)
  assert.deepEqual(availableParameters([p],[metric],{...metric,id:'x'},'YEAR'),[p])
  assert.deepEqual(availableParameters([p],[metric],{...metric,datasourceId:8},'YEAR'),[])
  assert.equal(renderParameterText('{{yr}} · {{yr}} / {{}}',[p]),'新年度 · 新年度 / {{}}')
})

test('切换参数后移除绑定指标及其表达式旧值，保留独立固定指标', async () => {
  const {snapshotValues}=await import('../.test-dist/tableBoard/formula.js')
  const saved=newBoard().layout
  const source={...newMetric(),id:'budget'}
  const p={id:'yr',label:'年',field:'YEAR',metricId:source.id,value:'A'}
  saved.parameters=[p]
  saved.metrics=[source,{...source,id:'dynamic',filters:[{field:'YEAR',op:'EQ',value:'',parameterId:p.id}]}]
  saved.sections[0].cells[0]=[{kind:'formula',metricId:'dynamic',period:'FILTER_ONLY'},{kind:'expression',expression:'=A1*2'},{kind:'formula',metricId:'budget',period:'FILTER_ONLY'}]
  const snapshot={cells:['A1','B1','C1'].map(address=>({sectionId:'first',address,display:'10'}))}
  const values=snapshotValues(saved,{...saved,parameters:[{...p,value:'B'}]},snapshot)
  assert.deepEqual([...values.keys()],['first/C1'])
})

test('命名分组按实际成员一次收起和展开，间隔与相邻行独立', async () => {
  const { hideRowGroup, toggleRowGroup, renameRowGroup, sectionRowGroups, gridRows, resizedSection } = await import('../.test-dist/tableBoard/grid.js')
  const section = resizedSection(newBoard().layout.sections[0], 10, 2)
  const withFirst = hideRowGroup(section, [8, 2, 3], '  经营活动  ')
  const both = hideRowGroup(withFirst, [4, 5], '其他活动')
  const [a,b] = sectionRowGroups(both)
  assert.deepEqual(a, {first:2,last:8,rows:[2,3,8],name:'经营活动'})
  assert.deepEqual(b, {first:4,last:5,name:'其他活动'})
  assert.deepEqual(both.hiddenRows, [2,3,4,5,8])
  assert.equal(both.cells, section.cells)
  assert.deepEqual(gridRows(both, true), [1,a,b,6,7,9,10])
  const opened = toggleRowGroup(both, a, false)
  assert.deepEqual(opened.hiddenRows, [4,5])
  assert.deepEqual(gridRows(opened, true), [1,a,2,3,b,6,7,8,9,10])
  assert.deepEqual(toggleRowGroup(opened, a, true).hiddenRows, both.hiddenRows)
  const renamed = renameRowGroup(opened, a, '周末活动')
  assert.equal(renamed.rowGroups[0].name, '周末活动')
  assert.deepEqual(renamed.hiddenRows, [4,5])
  assert.deepEqual(renamed.rowGroups[1], b)
  assert.throws(() => hideRowGroup(renamed, [1,8], '新组'), /周末活动/)
  assert.deepEqual(resizedSection(renamed, 7, 2).rowGroups, [{first:2,last:3,name:'周末活动'},b])
  assert.deepEqual(resizedSection(renamed, 1, 2).rowGroups, undefined)
})

test('旧隐藏行可直接重命名，行号支持列表和区间并拒绝无效输入', async () => {
  const { renameRowGroup, toggleRowGroup, sectionRowGroups, parseRowNumbers } = await import('../.test-dist/tableBoard/grid.js')
  const section = { ...newBoard().layout.sections[0], hiddenRows:[2,3] }
  const [legacy] = sectionRowGroups(section)
  const named = renameRowGroup(section, legacy, '旧分组')
  assert.deepEqual(named.rowGroups, [{first:2,last:3,name:'旧分组'}])
  assert.deepEqual(named.hiddenRows, [2,3])
  assert.deepEqual(toggleRowGroup(named, legacy, false).hiddenRows, undefined)
  assert.deepEqual(parseRowNumbers(' 10-12， 2–5,8 ', 12), [2,3,4,5,8,10,11,12])
  for (const text of ['', '2--4', '2.5', '0,2', '12-13', '4-2', '2-4,4', '1,,2']) {
    assert.throws(() => parseRowNumbers(text, 12))
  }
  assert.throws(() => renameRowGroup(named, legacy, '😀'.repeat(101)), /100/)
  assert.equal(renameRowGroup(named,legacy,' ').rowGroups[0].name,undefined)
})

test('解除离散分组只恢复该组成员，保留其他组及原数据，恢复行可以重新编组', async () => {
  const { hideRowGroup, removeRowGroup } = await import('../.test-dist/tableBoard/grid.js')
  const base = newBoard().layout.sections[0]
  const first = hideRowGroup(base, [2,5], '旧项目')
  const withOther = hideRowGroup(first, [3,4], '保留组')
  const updated = removeRowGroup(withOther, withOther.rowGroups[0])
  assert.deepEqual(updated.hiddenRows, [3,4])
  assert.deepEqual(updated.rowGroups, [{first:3,last:4,name:'保留组'}])
  assert.equal(updated.cells, base.cells)
  assert.deepEqual(hideRowGroup(updated, [1,2,5], '新项目').hiddenRows, [1,2,3,4,5])
})

test('参数偏移可预览实际筛选值，更改偏移使旧快照与依赖公式失效', async () => {
  const { resolvedFilterValue } = await import('../.test-dist/tableBoard/parameters.js')
  const layout = newBoard().layout, metric = newMetric()
  const p = {id:'pos',metricId:metric.id,field:'POSITION',label:'排序号',value:'0046'}
  const filter = {field:p.field,parameterId:p.id,op:'EQ',value:''}
  assert.equal(resolvedFilterValue(filter,p).value,'0046')
  assert.equal(resolvedFilterValue({...filter,parameterOffset:-1},p).value,'45')
  metric.filters = [filter]
  layout.metrics = [metric]
  layout.parameters = [p]
  layout.sections[0].cells[0] = [{kind:'formula',metricId:metric.id,period:'FILTER_ONLY'},{kind:'expression',expression:'=A1+2'}]
  const result={cells:['A1','B1'].map(address=>({sectionId:'first',address,display:'7'}))}
  for (const change of ['metric','cell','override']) {
    const next=structuredClone(layout)
    const shifted={...filter,parameterOffset:-2}
    if(change==='metric') next.metrics[0].filters=[shifted]
    if(change==='cell') next.sections[0].cells[0][0].filters=[shifted]
    if(change==='override') next.sections[0].cells[0][0].overrides={filters:[shifted]}
    assert.equal(snapshotValues(layout,next,result).size,0)
  }
})
