import assert from 'node:assert/strict'
import test from 'node:test'
import { gridRows, resizedSection, setRowsHidden } from '../.test-dist/tableBoard/grid.js'
import { newBoard } from '../.test-dist/tableBoard/types.js'
import { snapshotValues } from '../.test-dist/tableBoard/formula.js'
import { fitScale, hexColor, paintSelection, selectionBounds } from '../.test-dist/tableBoard/selection.js'

test('逆向扩选归一为矩形，调色仅作用于矩形，恢复继承保留内容',()=>{
  const section=newBoard().layout.sections[0]
  const selection={id:section.id,anchor:{row:2,column:2},focus:{row:1,column:1}}
  const range=selectionBounds(selection)
  assert.deepEqual(range,{top:1,bottom:2,left:1,right:2})
  const painted=paintSelection(section,range,{foreground:'#221144'})
  const both=paintSelection(painted,range,{background:'#ffeeaa'})
  assert.deepEqual(both.cells[1][2].style,{foreground:'#221144',background:'#ffeeaa'})
  assert.equal(both.cells[0][2],section.cells[0][2])
  assert.deepEqual(paintSelection(both,range).cells,section.cells)
})

test('仅调色后指标和引用它的格间公式保留本轮数据',()=>{
  const saved=newBoard().layout
  const base=saved.sections[0]
  base.cells[0][0]={kind:'formula',metricId:'m',period:'TODAY'}
  base.cells[0][1]={kind:'expression',expression:'=A1+1'}
  const section=paintSelection(base,{top:0,bottom:0,left:0,right:0},{background:'#112233'})
  const snapshot={cells:['A1','B1'].map(address=>({sectionId:base.id,address,display:'20'}))}
  assert.equal(snapshotValues(saved,{...saved,sections:[section]},snapshot).size,2)
})

test('适合宽度按实际表格像素缩小，短表不放大',()=>{
  assert.ok(fitScale(798,2400)*2400 <= 798)
  assert.ok(fitScale(798,2400) > .32)
  assert.equal(fitScale(1000,400),1)
})

test('键入色值时接受完整的六位十六进制，保留未完成输入直到确认',()=>{
  assert.equal(hexColor(' #FFcc00 '),'#ffcc00')
  assert.equal(hexColor('112233'),'#112233')
  assert.equal(hexColor('#ffcc'),undefined)
  assert.equal(hexColor('hsl(1 2% 3%)'),undefined)
})

test('隐藏合并选区、显示一段或全部后，物理行地址和公式快照保持原值', () => {
  const saved=newBoard().layout
  const section=saved.sections[0]
  section.cells[1][0]={kind:'formula',metricId:'m',period:'TODAY'}
  section.cells[4][0]={kind:'expression',expression:'=SUM(A1:A4)'}
  const first=setRowsHidden(section,2,3,true)
  const more=setRowsHidden(first,3,4,true)
  assert.deepEqual(more.hiddenRows,[2,3,4])
  assert.deepEqual(gridRows(more),[1,{first:2,last:4},5])
  assert.equal(more.cells,section.cells)
  const snapshot={cells:['A2','A5'].map(address=>({sectionId:section.id,address,display:'10'}))}
  assert.equal(snapshotValues(saved,{...saved,sections:[more]},snapshot).size,2)
  const shown=setRowsHidden(more,3,3,false)
  assert.deepEqual(gridRows(shown),[1,{first:2,last:2},3,{first:4,last:4},5])
  const all=setRowsHidden(shown,1,5,true)
  assert.deepEqual(gridRows(all),[{first:1,last:5}])
  assert.equal(setRowsHidden(all,1,5,false).hiddenRows,undefined)
})

test('缩小区块移除越界隐藏行，重新扩展时新行可见', () => {
  const section={...newBoard().layout.sections[0],hiddenRows:[1,4,5]}
  const smaller=resizedSection(section,3,2)
  assert.deepEqual(smaller.hiddenRows,[1])
  assert.equal(smaller.cells.length,3)
  assert.deepEqual(gridRows(resizedSection(smaller,5,2)),[{first:1,last:1},2,3,4,5])
})

test('保存返回的新布局对象复用同口径结果，改指标或报告日期后失效', () => {
  const saved=newBoard().layout
  saved.metrics=[{id:'sales',filters:[{field:'OK',op:'EQ',value:'Y'}]}]
  saved.sections[0].cells[0][0]={kind:'formula',metricId:'sales',period:'TODAY',filters:[{field:'STORE',op:'EQ',value:'A'}]}
  saved.sections[0].cells[0][1]={kind:'expression',expression:'=A1+1'}
  const result={cells:['A1','B1'].map(address=>({sectionId:'first',address,display:'20'}))}
  const next=structuredClone(saved)
  next.sections[0].hiddenRows=[4]
  assert.equal(snapshotValues(saved,next,result).size,2)
  next.metrics[0].filters[0].value='N'
  assert.equal(snapshotValues(saved,next,result).size,0)
  assert.equal(snapshotValues(saved,{...saved,reportDate:'2026-01-01'},result).size,0)
})

test('行号支持以最近锚点连续选择、组合键加减不连续行，配色只改选中行', async () => {
  const { selectBoardRow }=await import('../.test-dist/tableBoard/selection.js')
  const section=newBoard().layout.sections[0]
  let selection=selectBoardRow(section,2,null,false,false)
  selection=selectBoardRow(section,4,selection,true,false)
  assert.deepEqual(selection.rows,[2,3,4])
  selection=selectBoardRow(section,3,selection,false,true)
  assert.deepEqual(selection.rows,[2,4])
  selection=selectBoardRow(section,5,selection,false,true)
  assert.deepEqual(selection.rows,[2,4,5])
  const painted=paintSelection(section,selectionBounds(selection),{background:'#123456'},selection.rows)
  assert.equal(painted.cells[1][4].style.background,'#123456')
  assert.equal(painted.cells[2][0].style,undefined)
  assert.equal(painted.cells[4][2].style.background,'#123456')
})

test('按住行号从手势起点双向拖选，回拖时收缩，并跳过隐藏行', async () => {
  const { selectBoardRow } = await import('../.test-dist/tableBoard/selection.js')
  const section = { ...newBoard().layout.sections[0], hiddenRows: [3] }
  const drag = (from, to, baseline = null, extend = false, toggle = false) =>
    selectBoardRow(section, to, baseline, extend, toggle, from)
  assert.deepEqual(drag(2, 5).rows, [2, 4, 5])
  assert.deepEqual(drag(2, 4).rows, [2, 4])
  assert.deepEqual(drag(5, 2).rows, [2, 4, 5])
  const baseline = selectBoardRow(section, 1, null, false, false)
  assert.deepEqual(drag(4, 5, baseline, false, true).rows, [1, 4, 5])
  assert.deepEqual(drag(4, 5, baseline, true).rows, [1, 2, 4, 5])
})
