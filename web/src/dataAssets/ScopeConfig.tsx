import { useState } from 'react'
import { Button, Dialog } from '../ui'
import { request, useAssets } from './api'
import { Notice } from './Common'
import type { Scope, ScopeRole } from './contracts'
import s from './assets.module.css'
export default function ScopeConfig({ scope, close, saved }: { scope?: Scope; close: () => void; saved: () => void }) {
  const { client } = useAssets()
  const [fields, set] = useState({
    owner: scope?.owner || '',
    readDsId: scope?.readDsId || '',
    writeDsId: scope?.writeDsId || '',
    accessPath: scope?.accessPath || 'DIRECT',
    enabled: scope?.enabled ?? true,
  })
  const [roles, setRoles] = useState(JSON.stringify(scope?.roles || [], null, 2)),
    [error, setError] = useState(''),
    [busy, setBusy] = useState(false)
  async function save() {
    setBusy(true)
    setError('')
    try {
      const policy: ScopeRole[] = JSON.parse(roles)
      if (!Array.isArray(policy) || policy.some((r) => !r.roleId || typeof r.recordPolicy !== 'object'))
        throw Error('每项授权须含角色 ID 和记录策略')
      await request(client, scope ? '/scopes/' + scope.id : '/scopes', scope ? 'PATCH' : 'POST', {
        ...fields,
        roles: policy,
        version: scope?.version,
      })
      saved()
      close()
    } catch (e) {
      setError((e as Error).message)
    } finally {
      setBusy(false)
    }
  }
  return (
    <Dialog open title={scope ? '编辑采集范围' : '新增采集范围'} onClose={close} closeDisabled={busy}>
      <form
        className={s.form}
        onSubmit={(e) => {
          e.preventDefault()
          void save()
        }}
      >
        {(
          [
            { key: 'owner', label: 'OWNER' },
            { key: 'readDsId', label: '读数据源 ID' },
            { key: 'writeDsId', label: '写回数据源 ID（可选）' },
            { key: 'accessPath', label: '访问路径' },
          ] as const
        ).map((f) => (
          <label key={f.key}>
            {f.label}
            <input
              value={fields[f.key]}
              required={f.key !== 'writeDsId'}
              disabled={!!scope && f.key !== 'writeDsId'}
              onChange={(e) => set({ ...fields, [f.key]: e.target.value })}
            />
          </label>
        ))}
        <label>
          <span>
            <input
              type="checkbox"
              checked={fields.enabled}
              onChange={(e) => set({ ...fields, enabled: e.target.checked })}
            />{' '}
            启用范围
          </span>
        </label>
        <label>
          角色与记录策略（JSON）
          <textarea rows={8} value={roles} onChange={(e) => setRoles(e.target.value)} spellCheck={false} />
        </label>
        <details>
          <summary>策略格式</summary>
          <p>按角色配置成员表、可读列、关系和精确匹配的行条件。示例中的 ID 需替换为已登记对象。</p>
          <code>
            {JSON.stringify(
              [
                {
                  roleId: '2',
                  recordPolicy: {
                    members: {
                      '11': { columns: ['81', '82'], relations: ['12'], filters: [{ columnId: '81', value: 'ORG_A' }] },
                    },
                  },
                },
              ],
              null,
              2,
            )}
          </code>
        </details>
        <Notice error={error} />
        <Button variant="primary" type="submit" disabled={busy}>
          保存范围
        </Button>
      </form>
    </Dialog>
  )
}
