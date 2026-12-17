import { test, expect, afterEach, beforeEach, vi } from 'vitest'
import { cleanup, render, screen } from '@testing-library/react'
const api = vi.hoisted(() => {
  const listeners = new Set<(value: string) => void>()
  const unavailable = () => Promise.reject(Error('MyGo 服务未连接，请在 Deck 桌面应用中打开'))
  return {
    connected: false,
    listeners,
    unsub: vi.fn(),
    deck: {
      agents: vi.fn(unavailable),
      check: vi.fn(),
      choose: vi.fn(),
      execute: vi.fn(),
      preferences: vi.fn(),
      save: vi.fn(),
      settings: vi.fn(unavailable),
      today: vi.fn(unavailable),
      retrySettings: vi.fn(),
      retryDatabase: vi.fn(),
      refreshRuntimes: vi.fn(),
      retryHerdr: vi.fn(),
    },
  }
})
vi.mock('mygo-runtime', () => ({ isMyGo: () => api.connected }))
vi.mock('../bindings/mygo', () => ({
  Deck: api.deck,
  events: {
    migrationProgress: { on: vi.fn(() => () => {}) },
    settingsChanged: {
      on: (listener: (value: string) => void) => {
        api.listeners.add(listener)
        return () => {
          api.listeners.delete(listener)
          api.unsub()
        }
      },
    },
  },
}))
import { App } from './App'
import { desktop, tree } from './desktop'

beforeEach(() => {
  api.connected = false
  api.listeners.clear()
  vi.clearAllMocks()
  const unavailable = () => Promise.reject(Error('MyGo 服务未连接，请在 Deck 桌面应用中打开'))
  api.deck.agents.mockImplementation(unavailable)
  api.deck.settings.mockImplementation(unavailable)
  api.deck.today.mockImplementation(unavailable)
})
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

test('desktop 归一化配置与空数组并转发四个恢复方法', async () => {
  api.connected = true
  const raw = {
    vaultPath: '/v',
    hcPath: '/h',
    sqlitePath: '/vault/.desk/deck.db',
    authorized: true,
    defaultID: 'builtin:pi',
    runtimes: [{ id: 'atlas', executable: '/e', enabled: true }],
    databaseError: '锁定',
    hcManual: true,
    discovered: [
      {
        key: 'builtin:pi',
        kind: 'pi',
        executable: '/epi',
        version: '1',
        defaultModel: 'x',
        complete: true,
        refreshedAt: 100,
        enabled: true,
        override: '',
        effectiveModel: 'x',
        validity: 'known',
        stale: false,
      },
    ],
  }
  api.deck.settings.mockResolvedValue(raw as never)
  const cfg = await desktop.settings()
  expect(cfg).toMatchObject({
    databaseError: '锁定',
    hcManual: true,
    sqlitePath: '/vault/.desk/deck.db',
  })
  expect(cfg.runtimes[0]).toEqual({
    id: 'atlas',
    executable: '/e',
    enabled: true,
    models: [],
    args: [],
    defaultModel: '',
    kind: '',
    override: '',
  })
  expect(cfg.discovered[0]).toMatchObject({
    key: 'builtin:pi',
    models: [],
    source: '',
    error: '',
    validity: 'known',
    stale: false,
    refreshedAt: 100,
  })
  for (const [method, vaultPath] of [
    ['retrySettings', '/a'],
    ['retryDatabase', '/b'],
    ['refreshRuntimes', '/c'],
  ] as const) {
    api.deck[method].mockResolvedValue({ ...raw, vaultPath } as never)
    const result = await desktop[method]()
    expect(result.vaultPath).toBe(vaultPath)
    expect(api.deck[method]).toHaveBeenCalledTimes(1)
  }
  api.deck.retryHerdr.mockResolvedValue({
    updated: '10:00:00',
    error: '',
    agents: [
      { name: 'a', address: 't1', cwd: '/c', runtime: 'pi', status: '工作中', life: '存活', stale: false },
    ],
  } as never)
  const frame = await desktop.retryHerdr()
  expect(frame.agents[0].status).toBe('工作中')
  expect(frame.error).toBe('')
  api.deck.retryHerdr.mockResolvedValue({ updated: '', error: '', agents: null } as never)
  expect((await desktop.retryHerdr()).agents).toEqual([])
})

test('订阅 settings-changed 触发设置刷新并在卸载时解绑', () => {
  const refresh = vi.fn()
  const unsubscribe = desktop.subscribe(refresh)
  expect(api.listeners.size).toBe(1)
  for (const listener of api.listeners) listener('')
  expect(refresh).toHaveBeenCalledWith('settings')
  refresh.mockClear()
  unsubscribe()
  expect(api.listeners.size).toBe(0)
  expect(api.unsub).toHaveBeenCalledTimes(1)
  for (const listener of api.listeners) listener('')
  expect(refresh).not.toHaveBeenCalled()
})
