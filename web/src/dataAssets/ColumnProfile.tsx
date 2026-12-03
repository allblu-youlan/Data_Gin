import { useState } from 'react'
import { Button, Drawer } from '../ui'
import { request, useAssets, useResource } from './api'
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
}
type Attribute = keyof typeof fields
type EnumItem = { code: string; label: string; sortOrder: number; note?: string }
type Profile = Partial<Record<Attribute, string | null>> & { profileVersion: number; enumValues?: EnumItem[] }
type Detail = Column & { profile?: Profile; generationInfo?: unknown; constraints?: unknown; indexes?: unknown }
export default function ColumnProfile({
  tableId,
  column,
  close,
}: {
  tableId: string
  column: Column
  close: () => void
}) {
  const { client, permissions } = useAssets(),
    manage = permissions.includes('asset.manage')
  const path = `/tables/${tableId}/columns/${column.id}`,
    result = useResource<Detail>(path)
  const [changes, setChanges] = useState<Partial<Profile>>({}),
    [error, setError] = useState(''),
    [busy, setBusy] = useState(false)
  const profile = result.data?.profile,
    vals = changes.enumValues ?? profile?.enumValues ?? []
  async function save() {
    setBusy(true)
    try {
      await request(client, path + '/profile', 'PATCH', { profileVersion: profile?.profileVersion || 0, changes })
      close()
    } catch (e) {
      setError((e as Error).message)
    } finally {
      setBusy(false)
    }
  }
  return (
    <Drawer open title={column.columnName + ' · 字段资料'} onClose={close}>
      <Notice error={result.error || error} />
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
            <pre>{JSON.stringify({ ...result.data, profile: undefined }, null, 2)}</pre>
          </details>
          {manage && (
            <Button disabled={busy || !Object.keys(changes).length} type="submit" variant="primary">
              保存业务资料
            </Button>
          )}
        </form>
      )}
    </Drawer>
  )
}
