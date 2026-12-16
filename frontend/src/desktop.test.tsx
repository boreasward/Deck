import { test, expect, afterEach } from 'vitest'
import { cleanup, render, screen } from '@testing-library/react'
import { App } from './App'
import { desktop, tree } from './desktop'

afterEach(cleanup)
test('正式入口绑定不可用时明确失败，不展示演示库', async () => {
  render(<App client={desktop} />)
  expect((await screen.findByRole('alert')).textContent).toMatch(/MyGo/)
  expect(screen.queryByText('交付说明')).toBeNull()
  expect(screen.queryByText('演示场景')).toBeNull()
})
test('从文档序恢复层级、同名行和未勾选状态，拒绝孤立子项', () => {
  const rows = tree([
    { id: '1', parent: '', title: '同名' },
    { id: '2', parent: '1', title: '子项', done: false },
    { id: '3', parent: '', title: '同名', done: true },
  ])
  expect(rows.map((r) => r.id)).toEqual(['1', '3'])
  expect(rows[0].children[0].done).toBe(false)
  expect(rows[0].done).toBeUndefined()
  expect(() => tree([{ id: '3', parent: '2', title: '孤立' }])).toThrow()
})
