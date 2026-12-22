import assert from 'node:assert/strict'
import test from 'node:test'
import { canViewNavigationItem } from '../.test-dist/appShell/navigationPermissions.js'
import { navFromHash, navGroupFor, visibleNavigationGroups } from '../.test-dist/appShell/navigation.js'

test('open API configuration navigation requires existing system account administration permission', () => {
  assert.equal(canViewNavigationItem('open_api', []), false)
  assert.equal(canViewNavigationItem('open_api', ['system.account.read']), false)
  assert.equal(canViewNavigationItem('open_api', ['system.account.manage']), true)
})

test('the open platform has separate list and field-library links under one independent group', () => {
  const group = navGroupFor('open_api')
  assert.equal(group.label, '开放平台')
  assert.deepEqual(group.items.map(item => ({ key: item.key, label: item.label })), [{ key: 'open_api', label: '接口列表' }, { key: 'open_api_fields', label: '业务字段库' }])
  assert.equal(navFromHash('#/open_api_fields'), 'open_api_fields')
  assert.equal(navFromHash('#open_api'), 'open_api')
})

test('legacy open-api-config hashes and paths still open the interface list', () => {
  assert.equal(navFromHash('#open-api-config'), 'open_api')
  assert.equal(navFromHash('#/open-api-config'), 'open_api')
  assert.equal(navFromHash('', '/open-api-config'), 'open_api')
  assert.equal(navFromHash('#open_api_fields', '/open-api-config'), 'open_api_fields')
})

test('both open-platform pages retain the existing account-management permission', () => {
  for (const key of ['open_api', 'open_api_fields']) {
    assert.equal(canViewNavigationItem(key, []), false)
    assert.equal(canViewNavigationItem(key, ['system.account.read']), false)
    assert.equal(canViewNavigationItem(key, ['system.account.manage']), true)
  }
  const groups = visibleNavigationGroups(['system.account.manage'])
  assert.equal(groups.find(group => group.label === '开放平台').items.length, 2)
  assert.ok(groups.find(group => group.label === '系统管理').items.every(item => !item.key.startsWith('open_api')))
})
