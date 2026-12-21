import assert from 'node:assert/strict'
import test from 'node:test'
import { canViewNavigationItem } from '../.test-dist/appShell/navigationPermissions.js'

test('open API configuration navigation requires existing system account administration permission', () => {
  assert.equal(canViewNavigationItem('open_api', []), false)
  assert.equal(canViewNavigationItem('open_api', ['system.account.read']), false)
  assert.equal(canViewNavigationItem('open_api', ['system.account.manage']), true)
})
