import { useId, useState } from 'react'
import { Select } from 'antd'
import { Button } from '@/components/ui/button'
import { Field, FieldLabel } from '@/components/ui/field'
import { TextField } from './OperationField'
import { parseOracleExportTables } from './oracleExportConfig'
import type { ExcelPageClient } from './useExcelUploads'
import { useOracleImportCatalog } from './useOracleImportCatalog'
import styles from './ExcelOperations.module.css'

type Target = { owner: string; tableName: string }

export function OracleImportTarget({ owner, tableName, disabled, client, onChange }: Target & { disabled: boolean; client: ExcelPageClient; onChange: (target: Target) => void }) {
 const id = useId()
 const [manual, setManual] = useState(false)
 const [draft, setDraft] = useState<Target>({ owner, tableName })
 const [open, setOpen] = useState(false)
 const [search, setSearch] = useState('')
 const parts = search.trim().split('.')
 const searchOwner = parts.length > 1 ? parts[0] : ''
 const query = new URLSearchParams({ owner: searchOwner, search: parts[parts.length - 1], limit: '100' })
 const catalog = useOracleImportCatalog(client, open && !manual ? `/v1/excel-match-jobs/oracle-tables?${query}` : null, parseOracleExportTables, '读取目标表目录失败', 0, searchOwner.toUpperCase())
 const selected = owner && tableName ? `${owner}.${tableName}` : undefined
 const options = catalog.items.map(table => ({ value: `${table.owner}.${table.name}`, label: `${table.owner}.${table.name}`, disabled: catalog.stale }))
 if (selected && !options.some(option => option.value === selected)) options.unshift({ value: selected, label: selected, disabled: false })
 function editDraft(next: Target) {
  setDraft(next)
  // Invalidate the committed target while editing; neither schema lookup nor
  // saving the method may use a partially entered name or the previous table.
  onChange({ owner: '', tableName: '' })
 }
 function confirmDraft() {
  onChange({ owner: draft.owner.trim().toUpperCase(), tableName: draft.tableName.trim().toUpperCase() })
  setManual(false)
 }

 return <div className={styles.stack}>
  <div className={styles.toolbar}>
   <FieldLabel htmlFor={manual ? undefined : id}>Oracle 目标表</FieldLabel>
   <Button type="button" variant="ghost" size="sm" disabled={disabled} onClick={() => { setOpen(false); setSearch(''); if (!manual) setDraft({ owner, tableName }); setManual(!manual) }}>{manual ? '从目录选择' : '手动填写表名'}</Button>
  </div>
  {manual ? <div className={styles.fields}>
   <TextField label="Oracle 用户 / Owner" required value={draft.owner} disabled={disabled} spellCheck={false} onChange={e => editDraft({ ...draft, owner: e.target.value.toUpperCase() })} placeholder="例如：ERP" />
   <TextField label="目标表名" required value={draft.tableName} disabled={disabled} spellCheck={false} onChange={e => editDraft({ ...draft, tableName: e.target.value.toUpperCase() })} placeholder="例如：IMPORT_ORDERS" />
   <Button type="button" variant="outline" disabled={disabled || !draft.owner.trim() || !draft.tableName.trim()} onClick={confirmDraft}>确认表名</Button>
  </div> : <Field>
   <Select id={id} className={styles.oracleSelect} aria-label="Oracle 目标表" aria-required="true" showSearch filterOption={false} disabled={disabled} value={selected}
    placeholder="选择或搜索表名，可输入 OWNER.表名" loading={catalog.loading} open={open} searchValue={search}
    // rc-select emits an empty search on close; retain an unfinished query.
    onOpenChange={setOpen} onSearch={next => { if (next || open) setSearch(next) }}
    onSelect={() => { setSearch(''); setOpen(false) }}
    options={options}
    notFoundContent={catalog.loading ? '正在读取目标表…' : catalog.error || '没有匹配的表，请调整搜索条件。'}
    onChange={value => { const [nextOwner, nextTableName] = value.split('.'); onChange({ owner: nextOwner, tableName: nextTableName }) }} />
  </Field>}
  {!manual && selected && <p className={styles.note}>当前目标表：{selected}</p>}
  {!manual && open && catalog.loading && <p role="status" className={styles.note}>正在读取目标表目录，已确认的目标表保持不变。{catalog.stale ? '当前显示上次结果，待本次查询完成后再选择。' : ''}</p>}
  {!manual && catalog.error && <div role="alert" className={styles.sourceError}>{catalog.error}，已确认的目标表保持不变。{catalog.stale ? '上次搜索结果暂不可选，请重试或调整搜索词。' : ''}<Button type="button" variant="outline" size="sm" disabled={disabled || catalog.loading} onClick={() => { setOpen(true); catalog.retry() }}>重试目录</Button></div>}
  <p className={styles.note}>{manual ? '完整填写后确认表名，再读取字段；也可返回目录按关键字搜索选择。' : '点击下拉框即可选择；输入表名片段（如 FIN_ANALYSIS）搜索，无需填写完整名称。'}</p>
 </div>
}
