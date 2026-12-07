import assert from 'node:assert/strict'
import test from 'node:test'
import {detailFrame, draftKey, followFrame, frameRequest, movePage, searchFrame, tagPath} from '../.test-dist/dataAssets/contracts.js'

test('反向订单翻到第二页，打开订单后返回仍使用客户引用和该页游标',()=>{
  const filter = [{columnId:'19',value:'01'}]
  const list = searchFrame('7',{id:'23',displayName:'订单'},filter)
  const customer = {rowRef:'customerRef'}
  const reverse = followFrame('7',customer,{relationId:'8',direction:'reverse',name:'该客户的订单'})
  const second = movePage(reverse,'cursor2')
  const order = detailFrame('7','23',{rowRef:'order26'},'订单26')
  assert.equal(second.page,2)
  assert.deepEqual(frameRequest(second),{rowRef:'customerRef',direction:'reverse',limit:25,cursor:'cursor2'})
  assert.equal(frameRequest(order).rowRef,'order26')
  assert.deepEqual(frameRequest(list).filters,filter)
  assert.equal(frameRequest(movePage(second)).cursor,undefined)
})
test('同一成员表上的上下级区域可以连续导航',()=>{
  const relation={relationId:'9',direction:'forward',name:'上级区域'}
  const first=followFrame('1',{rowRef:'r03'},relation)
  const next=followFrame('1',{rowRef:'r01'},relation)
  assert.equal(first.path,next.path)
  assert.notEqual(frameRequest(first).rowRef,frameRequest(next).rowRef)
})
test('释义草稿按对象类型和稳定资产 ID 区分，标签路径支持多级',()=>{
  assert.notEqual(draftKey({type:'COLUMN',id:'86'}),draftKey({type:'TABLE',id:'86'}))
  const tags=[{id:'1',name:'销售',parentId:'0'},{id:'2',name:'零售',parentId:'1'},{id:'3',name:'订单',parentId:'2'}]
  assert.equal(tagPath(tags[2],tags),'销售 / 零售 / 订单')
})
test('反向列表改排序保留来源引用，回到第一页获取新的游标',async()=>{
  const {changeListCriteria}=await import('../.test-dist/dataAssets/contracts.js')
  const reverse=followFrame('1',{rowRef:'C07'},{relationId:'5',name:'订单',direction:'reverse'})
  const sort=[{columnId:'42',direction:'DESC'}]
  const changed=changeListCriteria(movePage(reverse,'older'),{sort})
  assert.equal(changed.page,1)
  assert.deepEqual(frameRequest(changed),{rowRef:'C07',direction:'reverse',limit:25,cursor:undefined,sort})
  assert.deepEqual(frameRequest(movePage(changed,'latest')).sort,sort)
  assert.equal(frameRequest(changeListCriteria(changed,{sort:undefined})).sort,undefined)
})
