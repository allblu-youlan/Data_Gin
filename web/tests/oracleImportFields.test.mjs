import assert from 'node:assert/strict'
import test from 'node:test'
import { buildOracleImportFieldDrafts, applyOracleImportFieldDrafts, unresolvedOracleImportMappings } from '../.test-dist/excelPages/oracleImportFieldSelection.js'
const columns = [
 { name: 'ID', position: 1, dataType: 'NUMBER', nullable: false, comment: '编号' },
 { name: 'AMOUNT', position: 2, dataType: 'NUMBER', nullable: true, comment: '金额' },
 { name: 'NOTE', position: 3, dataType: 'VARCHAR2', nullable: true },
]
test('restores selected fields and exact Excel headers while showing all metadata columns', () => {
 const mappings = [{ field: 'AMOUNT', excelColumn: '实际成交金额' }, { field: 'id', excelColumn: '原始 ID' }]
 const draft = buildOracleImportFieldDrafts(columns, mappings)
 assert.deepEqual(draft.map(({name,selected,title}) => ({name,selected,title})), [
  {name:'ID',selected:true,title:'原始 ID'}, {name:'AMOUNT',selected:true,title:'实际成交金额'}, {name:'NOTE',selected:false,title:'NOTE'}
 ])
 assert.deepEqual(applyOracleImportFieldDrafts(mappings,draft),mappings)
})
test('only explicit selections become mappings and blank new-form placeholders are discarded', () => {
 const mappings=[{field:'',excelColumn:''}]
 const draft=buildOracleImportFieldDrafts(columns,mappings)
 assert.equal(draft.some(item=>item.selected),false)
 draft[1].selected=true
 assert.deepEqual(applyOracleImportFieldDrafts(mappings,draft),[{field:'AMOUNT',excelColumn:'金额'}])
})
test('editing selection preserves unknown and incomplete saved mappings until explicitly removed',()=>{
 const mappings=[{field:'OLD',excelColumn:'旧列'},{field:'AMOUNT',excelColumn:'原金额'},{field:'',excelColumn:'未选字段列'}]
 const draft=buildOracleImportFieldDrafts(columns,mappings)
 draft[0].selected=true;draft[0].title='主键'
 draft[1].selected=false
 assert.deepEqual(applyOracleImportFieldDrafts(mappings,draft),[{field:'OLD',excelColumn:'旧列'},{field:'',excelColumn:'未选字段列'},{field:'ID',excelColumn:'主键'}])
 assert.deepEqual(unresolvedOracleImportMappings(columns,mappings).map(item=>item.index),[0,2])
})
test('unselected hidden fields remain selected when applying a visible subset edit',()=>{
 const mappings=[{field:'ID',excelColumn:'编号'},{field:'AMOUNT',excelColumn:'毛销金额'}]
 const draft=buildOracleImportFieldDrafts(columns,mappings)
 draft[1].title='净销金额'
 assert.deepEqual(applyOracleImportFieldDrafts(mappings,draft),[{field:'ID',excelColumn:'编号'},{field:'AMOUNT',excelColumn:'净销金额'}])
})
