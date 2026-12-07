import { useState } from 'react'
import { Button, Drawer } from '../ui'
import { AssetError, request, useAssets, useResource } from './api'
import { Notice } from './Common'
import type { Column } from './contracts'
import s from './assets.module.css'
const fields = {
  shortName: '业务短名',
  businessDefinition: '业务口径',
  unit: '业务单位',
  formatHint: '显示格式',
  nullMeaning: '空值说明',
  valueRule: '取值规则',
  sourceNote: '资料来源',
  exampleText: '示例',
  stewardId: '责任人账号 ID',
}
type Attribute = keyof typeof fields
type EnumItem = { code: string; label: string; sortOrder: number; note?: string }
type Profile = Partial<Record<Attribute, string | null>> & { profileVersion: number; enumValues?: EnumItem[] }
export type ProfileDraft = { baseline: number; changes: Partial<Profile> }
interface KeyMember {
  columnId?: string
  columnName: string
  position: number
  direction?: string
  expression?: string
  tableName?: string
}
interface KeyAttribute {
  members?: KeyMember[]
  parentMembers?: KeyMember[]
  parentOwner?: string
  parentConstraint?: string
  uniqueness?: string
  name: string
  type?: string
  position: number
  direction?: string
  expression?: string
  status?: string
}
type Detail = Column & {
  profile?: Profile
  constraints?: KeyAttribute[]
  indexes?: KeyAttribute[]
  partitionKeys?: { level: string; position: number; name: string }[]
}
const technicalFields = {
  typeSpec: '类型签名',
  dataType: '物理类型',
  dataLength: '字节长度',
  charLength: '字符长度',
  charUsed: '长度语义',
  dataPrecision: '精度',
  dataScale: '小数位',
  nullable: '允许空值',
  visibility: '可见性',
  position: '列顺序',
  internalPosition: '内部列顺序',
  segmentPosition: '存储顺序',
  collation: '排序规则',
  characterSetName: '字符集',
  defaultExpression: '默认表达式',
  defaultOnNull: '空值使用默认值',
  virtualColumn: '虚拟列',
  virtualExpression: '虚拟表达式',
  identityColumn: '标识列',
  identityGenerationType: '生成方式',
  identitySequenceName: '序列',
  identityOptions: '序列选项',
  readState: '表达式读取状态',
}
function renderProperty(value: unknown) {
  if (value === null || value === undefined) return '未声明'
  if (typeof value === 'boolean') return value ? '是' : '否'
  return String(value)
}
export default function ColumnProfile({
  tableId,
  column,
  draft,
  onDraft,
  close,
}: {
  tableId: string
  column: Column
  draft?: ProfileDraft
  onDraft: (next?: ProfileDraft) => void
  close: () => void
}) {
  const { client, permissions } = useAssets(),
    manage = permissions.includes('asset.manage')
  const path = `/tables/${tableId}/columns/${column.id}`,
    [revision, setRevision] = useState(0),
    result = useResource<Detail>(path, revision)
  const changes = draft?.changes ?? {},
    [conflict, setConflict] = useState(false),
    [error, setError] = useState(''),
    [busy, setBusy] = useState(false)
  const profile = result.data?.profile,
    vals = changes.enumValues ?? profile?.enumValues ?? []
  function setChanges(next: Partial<Profile>) {
    onDraft({ baseline: draft?.baseline ?? profile?.profileVersion ?? 0, changes: next })
  }
  async function save() {
    setBusy(true)
    try {
      await request(client, path + '/profile', 'PATCH', {
        profileVersion: draft?.baseline ?? profile?.profileVersion ?? 0,
        changes,
      })
      onDraft()
      close()
    } catch (e) {
      setError((e as Error).message)
      if (e instanceof AssetError && e.status === 409) {
        setConflict(true)
        setRevision((v) => v + 1)
      }
    } finally {
      setBusy(false)
    }
  }
  return (
    <Drawer open closeDisabled={busy} title={column.columnName + ' · 字段资料'} onClose={close}>
      <Notice error={result.error || error} />
      {conflict && result.data && (
        <div className={s.form}>
          <p>下列已修改项仍使用您的草稿。核对当前资料后可合并保存。</p>
          <dl>
            {Object.keys(changes).map((key) => (
              <div key={key}>
                <dt>{fields[key as Attribute] || '枚举'}</dt>
                <dd>{JSON.stringify(profile?.[key as keyof Profile] ?? null)}</dd>
              </div>
            ))}
          </dl>
          <Button
            onClick={() => {
              onDraft({ baseline: profile?.profileVersion ?? 0, changes })
              setConflict(false)
              setError('')
            }}
          >
            使用当前版本继续编辑
          </Button>
        </div>
      )}
      {result.data && (
        <form
          className={s.form}
          onSubmit={(e) => {
            e.preventDefault()
            void save()
          }}
        >
          {Object.entries(fields).map(([key, label]) => {
            const k = key as Attribute
            return (
              <label key={k}>
                {label}
                <textarea
                  disabled={!manage}
                  value={k in changes ? changes[k] || '' : profile?.[k] || ''}
                  onChange={(e) => setChanges({ ...changes, [k]: e.target.value || null })}
                />
              </label>
            )
          })}
          <fieldset>
            <legend>枚举</legend>
            {vals.map((v, i) => (
              <div className={s.tools} key={i}>
                {(['code', 'label', 'note'] as const).map((k, n) => (
                  <input
                    key={k}
                    disabled={!manage}
                    aria-label={['代码', '标签', '备注'][n] + (i + 1)}
                    placeholder={['代码', '标签', '备注'][n]}
                    value={v[k] ?? ''}
                    onChange={(e) =>
                      setChanges({
                        ...changes,
                        enumValues: vals.map((old, j) => (i === j ? { ...old, [k]: e.target.value } : old)),
                      })
                    }
                  />
                ))}
                {manage && (
                  <Button onClick={() => setChanges({ ...changes, enumValues: vals.filter((_, j) => i !== j) })}>
                    移除
                  </Button>
                )}
              </div>
            ))}
            {manage && (
              <Button
                onClick={() =>
                  setChanges({ ...changes, enumValues: [...vals, { code: '', label: '', sortOrder: vals.length }] })
                }
              >
                添加枚举项
              </Button>
            )}
          </fieldset>
          <details>
            <summary>物理属性与键</summary>
            <dl className={s.details}>
              {Object.entries(technicalFields).map(([key, label]) => (
                <div className={s.property} key={key}>
                  <dt>{label}</dt>
                  <dd>{renderProperty((result.data as unknown as Record<string, unknown>)[key])}</dd>
                </div>
              ))}
            </dl>
            {(['constraints', 'indexes'] as const).map((kind) => (
              <div key={kind}>
                <strong>{kind === 'constraints' ? '约束' : '索引'}</strong>
                <ul>
                  {result.data?.[kind]?.map((v, i) => (
                    <li key={i}>
                      <strong>{v.name}</strong> · {v.type} {v.uniqueness} {v.status} {v.expression}
                      <ol>
                        {v.members?.map((m, n) => (
                          <li key={n}>
                            {m.expression || m.columnName} {m.direction}
                            {v.parentMembers
                              ?.filter((parent) => parent.position === m.position)
                              .map((parent) => (
                                <span key={parent.columnId}>
                                  {' '}
                                  → {v.parentOwner}.{parent.tableName}.{parent.columnName}
                                </span>
                              ))}
                          </li>
                        ))}
                      </ol>
                      {v.parentConstraint && (
                        <small>
                          引用约束 {v.parentOwner}.{v.parentConstraint}
                        </small>
                      )}
                    </li>
                  ))}
                </ul>
              </div>
            ))}
            {!!result.data.partitionKeys?.length && (
              <div>
                <strong>分区键</strong>
                <ul>
                  {result.data.partitionKeys.map((v, i) => (
                    <li key={i}>
                      {v.level} · 第 {v.position} 列 · {v.name}
                    </li>
                  ))}
                </ul>
              </div>
            )}
          </details>
          {draft && (
            <Button
              onClick={() => {
                onDraft()
                setConflict(false)
                setError('')
              }}
            >
              丢弃资料草稿
            </Button>
          )}
          {manage && (
            <Button disabled={conflict || busy || !Object.keys(changes).length} type="submit" variant="primary">
              保存业务资料
            </Button>
          )}
        </form>
      )}
    </Drawer>
  )
}
