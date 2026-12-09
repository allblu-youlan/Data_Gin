import { useState } from 'react'
import { Button, DataTable, PageHeader, Section } from '../ui'
import { useAssets, useResource } from './api'
import { Notice } from './Common'
import Records from './Records'
import SystemConfig, { type ConfigMode } from './SystemConfig'
import type { Member, Page, Relation, System } from './contracts'
import s from './assets.module.css'

export default function Systems({ entry }: { entry?: { system: System; member: Member; close: () => void } }) {
  const { permissions } = useAssets(),
    admin = permissions.includes('asset.admin')
  const [selected, setSelected] = useState<System | null>(entry?.system ?? null),
    [record, setRecord] = useState<Member | null>(entry?.member ?? null)
  const [mode, setMode] = useState<ConfigMode | null>(null),
    [revision, setRevision] = useState(0)
  const systems = useResource<Page<System>>('/systems', revision)
  const base = selected ? `/systems/${selected.id}` : ''
  const members = useResource<Page<Member>>(base ? base + '/members' : '', revision),
    relations = useResource<Page<Relation>>(base && admin ? base + '/relations' : '', revision)
  const refresh = () => setRevision(revision + 1)
  if (selected && record)
    return <Records system={selected} member={record} close={() => (entry ? entry.close() : setRecord(null))} />
  return (
    <>
      <PageHeader
        title="业务系统"
        description={selected?.name}
        actions={
          <div className={s.actions}>
            {selected && <Button onClick={() => setSelected(null)}>返回系统列表</Button>}
            {admin && (
              <Button variant="primary" onClick={() => setMode({ kind: selected ? 'member' : 'system' })}>
                {selected ? '添加成员表' : '新建系统'}
              </Button>
            )}
          </div>
        }
      />
      <Notice error={systems.error || members.error || relations.error} retry={refresh} />
      {selected ? (
        <>
          <Section title="成员表">
            <DataTable minWidth={440}>
              <thead>
                <tr>
                  <th>业务表</th>
                  <th>记录浏览</th>
                  <th>操作</th>
                </tr>
              </thead>
              <tbody>
                {members.data?.items.map((m) => (
                  <tr key={m.id}>
                    <td data-label="业务表">
                      {m.displayName}
                      {admin && <small className={s.detailName}>成员 ID {m.id}</small>}
                    </td>
                    <td data-label="记录浏览">{!m.browseEnabled ? '已关闭' : m.canBrowse ? '可浏览' : '仅元数据'}</td>
                    <td data-label="操作">
                      {m.canBrowse && permissions.includes('asset.records.read') && (
                        <button className={s.link} onClick={() => setRecord(m)}>
                          查看数据
                        </button>
                      )}
                      {admin && (
                        <button className={s.link} onClick={() => setMode({ kind: 'member', member: m })}>
                          配置
                        </button>
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </DataTable>
            {members.data && !members.data.items?.length && <p>暂无可见成员表</p>}
          </Section>
          {admin && (
            <Section title="表关系" actions={<Button onClick={() => setMode({ kind: 'relation' })}>配置关系</Button>}>
              <DataTable minWidth={460}>
                <thead>
                  <tr>
                    <th>关系</th>
                    <th>反向名称</th>
                    <th>状态</th>
                    <th>操作</th>
                  </tr>
                </thead>
                <tbody>
                  {relations.data?.items.map((r) => (
                    <tr key={r.id}>
                      <td data-label="关系">
                        {r.name}
                        <small className={s.detailName}>关系 ID {r.id}</small>
                      </td>
                      <td data-label="反向名称">{r.reverseName}</td>
                      <td data-label="状态">{r.status}</td>
                      <td data-label="操作">
                        <button className={s.link} onClick={() => setMode({ kind: 'relation', relation: r })}>
                          编辑
                        </button>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </DataTable>
            </Section>
          )}
        </>
      ) : (
        <Section>
          <DataTable minWidth={420}>
            <thead>
              <tr>
                <th>系统名称</th>
                <th>编码</th>
                <th>状态</th>
                {admin && <th>操作</th>}
              </tr>
            </thead>
            <tbody>
              {systems.data?.items.map((sy) => (
                <tr key={sy.id}>
                  <td data-label="系统名称">
                    <button className={s.link} onClick={() => setSelected(sy)}>
                      {sy.name}
                    </button>
                  </td>
                  <td data-label="编码">{sy.systemCode}</td>
                  <td data-label="状态">{sy.enabled ? '启用' : '停用'}</td>
                  {admin && (
                    <td data-label="操作">
                      <button className={s.link} onClick={() => setMode({ kind: 'system', system: sy })}>
                        配置
                      </button>
                    </td>
                  )}
                </tr>
              ))}
            </tbody>
          </DataTable>
          {systems.data && !systems.data.items?.length && <p>暂无可见业务系统</p>}
        </Section>
      )}
      {mode && (
        <SystemConfig
          mode={mode}
          systemId={selected?.id || ''}
          members={members.data?.items || []}
          close={() => setMode(null)}
          saved={refresh}
        />
      )}
    </>
  )
}
