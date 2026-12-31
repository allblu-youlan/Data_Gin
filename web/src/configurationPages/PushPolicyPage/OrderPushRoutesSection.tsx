import { Plus } from 'lucide-react'
import { useEffect, useRef, useState } from 'react'
import { Button, DataTable, Dialog, Drawer, FeedbackState, Section, StatusTag } from '../../ui'
import {
  buildOrderPushRoutesPayload, parseOrderPushRoutes, selectPushMethod,
  type OrderPushRoute, type OrderPushRoutes, type PushMethod,
} from '../orderPushRouteContracts'
import type { ConfigurationClient } from '../types'
import styles from './PushPolicyPage.module.css'

const path = '/v1/order-push-routes'
const sourceNames = { bojun: '伯俊', qimai: '企迈' }

type Props = {
  client: ConfigurationClient
  canManage: boolean
  refreshVersion: number
  policyDirty: boolean
  onSaved: () => void
}

type Selection = { index: number; route: OrderPushRoute; action: 'edit' | 'delete' | 'toggle' }

function RouteFields({ route, methods, onChange }: {
  route: OrderPushRoute
  methods: PushMethod[]
  onChange: (route: OrderPushRoute) => void
}) {
  const choices = methods.filter((item) => item.sources.includes(route.source))
  const method = choices.find((item) => item.code === route.method)

  function changeSource(source: OrderPushRoute['source']) {
    const compatible = methods.filter((item) => item.sources.includes(source))
    const next = { ...route, source, store_code: '', status: source === 'qimai' ? '70' : '' }
    onChange(compatible.some((item) => item.code === route.method) ? next : selectPushMethod(next, ''))
  }

  return <>
    <label>店铺名
      <input required value={route.name} onChange={(event) => onChange({ ...route, name: event.target.value })} />
    </label>
    <label>推送目标编码
      <input required maxLength={100} value={route.code} onChange={(event) => onChange({ ...route, code: event.target.value })} />
      <small>唯一标识推送目标，少推策略按此编码匹配。</small>
    </label>
    <label>订单来源
      <select value={route.source} onChange={(event) => changeSource(event.target.value as OrderPushRoute['source'])}>
        <option value="bojun">伯俊</option><option value="qimai">企迈</option>
      </select>
    </label>
    <label>来源店铺编码
      <input required={route.enabled} value={route.store_code} onChange={(event) => onChange({ ...route, store_code: event.target.value })} />
    </label>
    {route.source === 'qimai' && <label>企迈订单状态
      <input value={route.status} placeholder="70" onChange={(event) => onChange({ ...route, status: event.target.value })} />
    </label>}
    <label>推送方法
      <select required value={route.method} onChange={(event) => onChange(selectPushMethod(route, event.target.value))}>
        <option value="" disabled>请选择推送方法</option>
        {choices.map((item) => <option value={item.code} key={item.code}>{item.name}</option>)}
      </select>
    </label>
    {method?.fields.map((field) => <label key={field.key}>{field.label}{field.required ? '' : '（选填）'}
      <input required={route.enabled && field.required} value={route.params[field.key] ?? ''}
        placeholder={field.required ? '' : field.key === 'shop_name' ? route.name : '留空使用服务端配置'}
        onChange={(event) => onChange({ ...route, params: { ...route.params, [field.key]: event.target.value } })} />
    </label>)}
    {method?.fields.some((field) => field.key === 'env_prefix') &&
      <small className={styles.profileNote}>留空会沿用该方法的默认店铺参数。新店使用独立账号时，请填写服务端已配置的环境变量前缀，核对终端和店铺编码后再启用。</small>}
    <label className={styles.enableRoute}>
      <input type="checkbox" checked={route.enabled} onChange={(event) => onChange({ ...route, enabled: event.target.checked })} />
      启用店铺推送
    </label>
  </>
}

export function OrderPushRoutesSection({ client, canManage, refreshVersion, policyDirty, onSaved }: Props) {
  const [data, setData] = useState<OrderPushRoutes | null>(null)
  const [retry, setRetry] = useState(0)
  const [loadError, setLoadError] = useState('')
  const [selection, setSelection] = useState<Selection | null>(null)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')
  const savingRef = useRef(false)

  useEffect(() => {
    const controller = new AbortController()
    async function load() {
      setSelection(null)
      setData(null)
      setLoadError('')
      setNotice('')
      try {
        const response = await client(path, { method: 'GET', signal: controller.signal, showResult: false, silentLoading: true })
        if (controller.signal.aborted) return
        const result = response.ok ? parseOrderPushRoutes(response.data) : null
        if (result) setData(result)
        else setLoadError(response.error?.message || '无法读取店铺配置，请重试。')
      } catch {
        if (!controller.signal.aborted) setLoadError('无法读取店铺配置，请重试。')
      }
    }
    void load()
    return () => controller.abort()
  }, [client, refreshVersion, retry])

  function open(action: Selection['action'], index: number, route: OrderPushRoute) {
    setError('')
    setNotice('')
    setSelection({ action, index, route })
  }

  async function save() {
    if (!canManage || !data || !selection || policyDirty || savingRef.current) return
    const { index, route, action } = selection
    const routes = [...data.routes]
    if (action === 'delete') routes.splice(index, 1)
    else routes[index] = action === 'toggle' ? { ...route, enabled: !route.enabled } : route
    const result = buildOrderPushRoutesPayload(routes, data.methods)
    if (!result.ok) { setError(result.error); return }

    savingRef.current = true
    setSaving(true)
    setError('')
    try {
      const response = await client(path, { method: 'PUT', body: result.payload, showResult: false, silentLoading: true })
      const saved = response.ok ? parseOrderPushRoutes(response.data) : null
      if (!saved) { setError(response.error?.message || '未能确认保存结果，请刷新后核对。'); return }
      setData(saved)
      setSelection(null)
      setNotice('店铺推送配置已保存。')
      onSaved()
    } catch {
      setError('未能确认保存结果，请刷新后核对。')
    } finally {
      savingRef.current = false
      setSaving(false)
    }
  }

  const selected = selection?.route
  const removing = selection?.action === 'delete'
  const operation = removing ? '删除' : selected?.enabled ? '停用' : '启用'
  const blocked = canManage && policyDirty
  const close = () => setSelection(null)
  return <Section title="店铺推送" description="按来源店铺编码匹配推送方法。保存后从下一批订单生效，停用后该店铺停止推送。"
    actions={canManage && <Button variant="primary" disabled={!data || blocked} onClick={() => data && open('edit', data.routes.length, {
      code: '', name: '', source: 'bojun', store_code: '', status: '', method: '', enabled: true, params: {},
    })}><Plus aria-hidden="true" />新增店铺</Button>}>
    {blocked && <p className={styles.contractNote} role="status">请先保存或放弃下方的少推策略修改，再调整店铺配置。</p>}
    {notice && <p className={styles.notice} role="status">{notice}</p>}
    {loadError ? <FeedbackState kind="error" title="店铺配置加载失败" description={loadError}
      action={<Button onClick={() => setRetry((value) => value + 1)}>重试</Button>} />
      : !data ? <FeedbackState kind="loading" title="正在加载店铺配置" />
      : !data.routes.length ? <FeedbackState kind="empty" title="暂无店铺推送配置" description="当前没有店铺会通过这里的推送方法发送订单。" />
      : <DataTable density="compact" minWidth={700} className={styles.routes} scrollLabel="店铺推送配置">
        <thead><tr><th scope="col">店铺名 / 目标编码</th><th scope="col">订单来源 / 店铺编码</th><th scope="col">推送方法</th><th scope="col">状态</th><th scope="col">操作</th></tr></thead>
        <tbody>{data.routes.map((route, index) => <tr key={route.code}>
          <td><strong>{route.name}</strong><code>{route.code}</code></td>
          <td>{sourceNames[route.source]}<code>{route.store_code || '未填写'}</code></td>
          <td>{data.methods.find((item) => item.code === route.method)?.name}</td>
          <td><StatusTag tone={route.enabled ? 'success' : 'neutral'}>{route.enabled ? '已启用' : '已停用'}</StatusTag></td>
          <td><div className={styles.routeActions}>
            <Button disabled={blocked} onClick={() => open('edit', index, route)}>{canManage ? '编辑' : '查看'}</Button>
            {canManage && <>
              <Button disabled={blocked} onClick={() => open('toggle', index, route)}>{route.enabled ? '停用' : '启用'}</Button>
              <Button variant="danger" disabled={blocked} onClick={() => open('delete', index, route)}>删除</Button>
            </>}
          </div></td>
        </tr>)}</tbody>
      </DataTable>}
    {data && selection && selection.action === 'edit' && <Drawer open title={!canManage ? '查看店铺推送' : selection.index === data.routes.length ? '新增店铺推送' : '编辑店铺推送'}
      description="选择与订单来源匹配的推送方法。接口凭据由服务端管理。"
      onClose={close} closeDisabled={saving} closeOnBackdrop={!canManage}
      footer={<><Button onClick={close} disabled={saving}>{canManage ? '取消' : '关闭'}</Button>
        {canManage && <Button type="submit" variant="primary" form="push-route-form" disabled={saving}>{saving ? '保存中…' : '保存店铺'}</Button>}</>}>
      <form id="push-route-form" onSubmit={(event) => { event.preventDefault(); void save() }}>
        <fieldset className={styles.routeFields} disabled={!canManage || saving}>
          <RouteFields route={selection.route} methods={data.methods} onChange={(route) => setSelection({ ...selection, route })} />
        </fieldset>
        {error && <p className={styles.routeError} role="alert">{error}</p>}
      </form>
    </Drawer>}
    {data && selected && selection?.action !== 'edit' && <Dialog open role="alertdialog" title={operation + '店铺推送'}
      onClose={close} closeDisabled={saving} footer={<>
        <Button disabled={saving} onClick={close}>取消</Button>
        <Button variant={removing ? 'danger' : 'primary'} disabled={saving} onClick={() => void save()}>{saving ? '保存中…' : '确认' + operation}</Button>
      </>}>
      <p>确认{operation}「{selected.name}」的推送配置吗？</p>
      {removing && data.routes.length === 1 && <p className={styles.routeError}>这是最后一条配置。删除后，伯俊和企迈的店铺推送将全部停止。</p>}
      {error && <p className={styles.routeError} role="alert">{error}</p>}
    </Dialog>}
  </Section>
}
