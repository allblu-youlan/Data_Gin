import assert from 'node:assert/strict'
import test from 'node:test'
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
