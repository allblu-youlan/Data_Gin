import { useState } from 'react'
import { Button, DataTable, Dialog, PageHeader, Section } from '../ui'
import { request, useAssets, useCollection } from './api'
import { Notice } from './Common'
import { tagPath, type Tag } from './contracts'
import s from './assets.module.css'

export default function Tags() {
  const { client, permissions } = useAssets(),
    manage = permissions.includes('asset.manage')
  const [revision, setRevision] = useState(0),
    [edit, setEdit] = useState<Tag | null>(null),
    [deleting, setDeleting] = useState(false)
  const [error, setError] = useState(''),
    [busy, setBusy] = useState(false)
  const tags = useCollection<Tag>('/tags', revision),
    items = tags.items
  async function save() {
    if (!edit) return
    setBusy(true)
    setError('')
    try {
      await request(
        client,
        edit.id ? '/tags/' + edit.id : '/tags',
        deleting ? 'DELETE' : edit.id ? 'PATCH' : 'POST',
        edit,
      )
      setRevision(revision + 1)
      setEdit(null)
    } catch (e) {
      setError((e as Error).message)
    } finally {
      setBusy(false)
    }
  }
  function begin(t?: Tag, del = false) {
    setError('')
    setDeleting(del)
    setEdit(t || { id: '', parentId: '0', name: '', sort: 0, version: 0 })
  }
  return (
    <>
      <PageHeader
        title="标签管理"
        actions={
          manage && (
            <Button variant="primary" onClick={() => begin()}>
              新建标签
            </Button>
          )
        }
      />
      <Notice error={tags.error} retry={() => setRevision(revision + 1)} />
      <Section>
        <DataTable minWidth={280}>
          <thead>
            <tr>
              <th>标签路径</th>
              <th className={s.numeric}>排序</th>
              {manage && <th>操作</th>}
            </tr>
          </thead>
          <tbody>
            {items.map((t) => (
              <tr key={t.id}>
                <td data-label="标签路径">{tagPath(t, items)}</td>
                <td data-label="排序" className={s.numeric}>{t.sort}</td>
                {manage && (
                  <td data-label="操作">
                    <button className={s.link} onClick={() => begin(t)}>
                      编辑
                    </button>
                    <button className={s.link} onClick={() => begin(t, true)}>
                      删除
                    </button>
                  </td>
                )}
              </tr>
            ))}
          </tbody>
        </DataTable>
        {!tags.error && !items.length && <p>暂无标签</p>}
      </Section>
      {edit && (
        <Dialog
          open
          title={deleting ? '删除标签' : edit.id ? '编辑标签' : '新建标签'}
          onClose={() => setEdit(null)}
          closeDisabled={busy}
        >
          <form
            className={s.form}
            onSubmit={(e) => {
              e.preventDefault()
              void save()
            }}
          >
            {deleting ? (
              <p>确认删除「{edit.name}」？</p>
            ) : (
              <>
                <label>
                  标签名称
                  <input required value={edit.name} onChange={(e) => setEdit({ ...edit, name: e.target.value })} />
                </label>
                <label>
                  父标签
                  <select value={edit.parentId} onChange={(e) => setEdit({ ...edit, parentId: e.target.value })}>
                    <option value="0">根目录</option>
                    {items
                      .filter((t) => t.id !== edit.id)
                      .map((t) => (
                        <option key={t.id} value={t.id}>
                          {tagPath(t, items)}
                        </option>
                      ))}
                  </select>
                </label>
                <label>
                  排序
                  <input
                    type="number"
                    value={edit.sort}
                    onChange={(e) => setEdit({ ...edit, sort: Number(e.target.value) })}
                  />
                </label>
              </>
            )}
            <Notice error={error} />
            <Button disabled={busy} variant={deleting ? 'danger' : 'primary'} type="submit">
              {deleting ? '确认删除' : '保存标签'}
            </Button>
          </form>
        </Dialog>
      )}
    </>
  )
}
