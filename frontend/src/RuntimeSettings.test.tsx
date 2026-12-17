import { afterEach, expect, test } from 'vitest'
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { App } from './App'
import type { Change, Client, Config, Frame, RuntimeInfo, Validity } from './client'
import { sample } from './preview/sample'

afterEach(cleanup)

const button = (name: string | RegExp) => screen.getByRole('button', { name })
const nav = (name: string) => screen.getByRole('button', { name })

async function openCli(user: ReturnType<typeof userEvent.setup>) {
  await user.click(nav('设置'))
  await user.click(nav('CLI 运行时'))
}

function validityOf(info: RuntimeInfo): Validity {
  if (info.override) {
    if (info.complete) return info.models.includes(info.override) ? 'known' : 'missing'
    return info.models.includes(info.override) ? 'known' : 'unverified'
  }
  return info.defaultModel ? 'known' : 'unverified'
}
function recompute(info: RuntimeInfo): RuntimeInfo {
  return { ...info, effectiveModel: info.override || info.defaultModel, validity: validityOf(info) }
}

test('展示未知默认值、部分候选与候选来源', async () => {
  const base = sample('今日计划').client
  const config = await base.settings()
  const stored: Config = {
    ...config,
    discovered: config.discovered.map((item) =>
      item.kind === 'claude'
        ? { ...item, defaultModel: '', effectiveModel: '', complete: false, models: ['sonnet'] }
        : item,
    ),
  }
  const client: Client = { ...base, settings: async () => structuredClone(stored) }
  const user = userEvent.setup()
  render(<App client={client} />)
  await screen.findByText('补安装步骤')
  await openCli(user)
  expect(screen.getByText('由 CLI 决定')).toBeTruthy()
  expect(screen.getByText('本机配置，可能不完整')).toBeTruthy()
  expect(screen.getByText(/候选来源：本机配置/)).toBeTruthy()
  const pi = screen.getByRole('group', { name: 'builtin:pi' })
  expect(within(pi).getByRole('button', { name: 'anthropic/claude-sonnet-4' })).toBeTruthy()
  expect(screen.queryByText(/未找到程序/)).toBeNull()
})

test('跟随 CLI 与自定义覆盖跨刷新保持各自规则', async () => {
  const base = sample('今日计划').client
  const seed = await base.settings()
  let config: Config = {
    ...seed,
    discovered: seed.discovered.map((item) =>
      item.kind === 'pi'
        ? { ...item, defaultModel: 'm1', models: ['m1', 'm2'], effectiveModel: 'm1' }
        : item,
    ),
  }
  const changes: Change[] = []
  const client: Client = {
    ...base,
    subscribe: () => () => {},
    settings: async () => structuredClone(config),
    save: async (change) => {
      changes.push(change)
      if (change.type === 'runtimeChoice') {
        config = {
          ...config,
          discovered: config.discovered.map((item) =>
            item.key === change.runtimeKey ? recompute({ ...item, override: change.override }) : item,
          ),
        }
      }
      return structuredClone(config)
    },
    refreshRuntimes: async () => {
      config = {
        ...config,
        discovered: config.discovered.map((item) =>
          item.kind === 'pi'
            ? recompute({ ...item, defaultModel: 'm2', refreshedAt: 1765900200 })
            : item.kind === 'claude'
              ? recompute({ ...item, defaultModel: 'c2', refreshedAt: 1765900200 })
              : item,
        ),
      }
      return structuredClone(config)
    },
  }
  const user = userEvent.setup()
  render(<App client={client} />)
  await screen.findByText('补安装步骤')
  await openCli(user)
  const pi = screen.getByRole('group', { name: 'builtin:pi' })
  expect(within(pi).getByText('m1', { selector: 'span' })).toBeTruthy()
  const draft = within(pi).getByRole('textbox', { name: '自定义模型' }) as HTMLInputElement
  fireEvent.change(draft, { target: { value: 'custom-model' } })
  await user.click(within(pi).getByRole('button', { name: '保存覆盖' }))
  await waitFor(() =>
    expect(changes).toContainEqual({
      type: 'runtimeChoice',
      runtimeKey: 'builtin:pi',
      override: 'custom-model',
    }),
  )
  await waitFor(() => expect(within(pi).getByText('custom-model', { selector: 'span' })).toBeTruthy())
  expect(within(pi).getByText('自定义')).toBeTruthy()
  await user.click(button('刷新本机发现'))
  await waitFor(() => expect(within(pi).getByText('m2', { selector: 'span' })).toBeTruthy())
  expect(within(pi).getByText('custom-model', { selector: 'span' })).toBeTruthy()
  const claude = screen.getByRole('group', { name: 'builtin:claude' })
  await waitFor(() => expect(within(claude).getByText('c2', { selector: 'span' })).toBeTruthy())
  await user.click(within(pi).getByRole('button', { name: '恢复跟随' }))
  await waitFor(() =>
    expect(changes.filter((change) => change.type === 'runtimeChoice').at(-1)).toEqual({
      type: 'runtimeChoice',
      runtimeKey: 'builtin:pi',
      override: '',
    }),
  )
  await waitFor(() => expect(within(pi).queryByText('custom-model')).toBeNull())
  expect(within(pi).getByText('m2', { selector: 'span' })).toBeTruthy()
  expect(within(pi).getByText('跟随 CLI')).toBeTruthy()
  expect(screen.getByText('本机配置，可能不完整')).toBeTruthy()
})

test('部分候选可输入自定义模型，刷新期间输入草稿不丢', async () => {
  const base = sample('今日计划').client
  const seed = await base.settings()
  const partial = recompute({
    ...seed.discovered[0],
    complete: false,
    defaultModel: '',
    effectiveModel: '',
    models: ['m1'],
  })
  const config: Config = { ...seed, discovered: [partial] }
  let resolveRefresh!: (value: Config) => void
  const pending = new Promise<Config>((resolve) => {
    resolveRefresh = resolve
  })
  const client: Client = {
    ...base,
    subscribe: () => () => {},
    settings: async () => structuredClone(config),
    refreshRuntimes: () => pending,
  }
  const user = userEvent.setup()
  render(<App client={client} />)
  await screen.findByText('补安装步骤')
  await openCli(user)
  expect(screen.getByText('由 CLI 决定')).toBeTruthy()
  expect(screen.getByText('本机配置，可能不完整')).toBeTruthy()
  const input = screen.getByRole('textbox', { name: '自定义模型' }) as HTMLInputElement
  fireEvent.change(input, { target: { value: 'draft-model' } })
  fireEvent.click(button('刷新本机发现'))
  expect(input.disabled).toBe(false)
  expect(input.value).toBe('draft-model')
  resolveRefresh({
    ...config,
    discovered: [
      recompute({
        ...partial,
        defaultModel: 'm1',
        effectiveModel: 'm1',
        refreshedAt: 1765900200,
      }),
    ],
  })
  await waitFor(() => expect(screen.getByText('m1', { selector: 'span' })).toBeTruthy())
  expect(input.value).toBe('draft-model')
  expect(input.disabled).toBe(false)
})

test('切换全局默认只更新 defaultID，手工运行时与日记不重建', async () => {
  const base = sample('今日计划').client
  const seed = await base.settings()
  let config: Config = seed
  let todayCalls = 0
  const changes: Change[] = []
  const client: Client = {
    ...base,
    subscribe: () => () => {},
    today: async (init) => {
      todayCalls++
      return base.today(init)
    },
    settings: async () => structuredClone(config),
    save: async (change) => {
      changes.push(change)
      if (change.type === 'defaultRuntime') config = { ...config, defaultID: change.defaultID }
      return structuredClone(config)
    },
  }
  const user = userEvent.setup()
  render(<App client={client} />)
  await screen.findByText('补安装步骤')
  const initialTodayCalls = todayCalls
  await openCli(user)
  expect(screen.getByRole('group', { name: 'atlas' })).toBeTruthy()
  expect(screen.getByRole('group', { name: 'nova' })).toBeTruthy()
  await user.selectOptions(screen.getByLabelText('全局默认项'), 'builtin:claude')
  await waitFor(() =>
    expect(changes).toContainEqual({ type: 'defaultRuntime', defaultID: 'builtin:claude' }),
  )
  expect(changes.some((change) => change.type === 'runtimes')).toBe(false)
  expect(config.runtimes.map((item) => item.id)).toEqual(['atlas', 'nova'])
  expect(screen.getByRole('group', { name: 'atlas' })).toBeTruthy()
  expect(todayCalls).toBe(initialTodayCalls)
})

test('数据库异常显示诊断并可通过重试恢复', async () => {
  const base = sample('今日计划').client
  const seed = await base.settings()
  let config: Config = { ...seed, databaseError: '数据库被锁定，偏好暂存内存' }
  let retryCalls = 0
  let todayCalls = 0
  const client: Client = {
    ...base,
    subscribe: () => () => {},
    today: async (init) => {
      todayCalls++
      return base.today(init)
    },
    settings: async () => structuredClone(config),
    retryDatabase: async () => {
      retryCalls++
      config = { ...config, databaseError: '' }
      return structuredClone(config)
    },
  }
  const user = userEvent.setup()
  render(<App client={client} />)
  await screen.findByText('补安装步骤')
  await user.click(nav('设置'))
  await user.click(nav('SQLite'))
  expect(screen.queryByRole('textbox', { name: 'SQLite路径' })).toBeNull()
  expect(screen.getByText(/\.desk\/deck\.db/)).toBeTruthy()
  expect(screen.getByText(/数据库被锁定/)).toBeTruthy()
  const before = todayCalls
  await user.click(button('重试'))
  await waitFor(() => expect(retryCalls).toBe(1))
  await waitFor(() => expect(screen.queryByText(/数据库被锁定/)).toBeNull())
  expect(screen.getByText(/正常/)).toBeTruthy()
  await waitFor(() => expect(todayCalls).toBeGreaterThan(before))
})

test('未配置 hc 时显示未找到，不混同服务离线', async () => {
  const base = sample('今日计划').client
  const seed = await base.settings()
  const config: Config = { ...seed, hcPath: '', hcManual: false }
  const client: Client = {
    ...base,
    subscribe: () => () => {},
    settings: async () => structuredClone(config),
    agents: async () => ({ updated: '', error: '未找到 hc 程序', agents: [] }),
  }
  const user = userEvent.setup()
  render(<App client={client} />)
  await screen.findByText('补安装步骤')
  await user.click(nav('设置'))
  await user.click(nav('Herdr'))
  expect(screen.getByText(/未找到 hc/)).toBeTruthy()
  expect(screen.queryByText(/服务离线/)).toBeNull()
})

test('Herdr 离线与恢复自动发现、重新启动', async () => {
  const base = sample('今日计划').client
  const seed = await base.settings()
  let config: Config = { ...seed, hcPath: '/demo/bin/manual-hc', hcManual: true }
  let frame: Frame = { updated: '09:42:16', agents: [], error: 'Herdr 暂时不可达' }
  let retryCalls = 0
  const changes: Change[] = []
  const client: Client = {
    ...base,
    subscribe: () => () => {},
    settings: async () => structuredClone(config),
    agents: async () => structuredClone(frame),
    retryHerdr: async () => {
      retryCalls++
      frame = { updated: '09:44:00', agents: [], error: '' }
      return structuredClone(frame)
    },
    save: async (change) => {
      changes.push(change)
      if (change.type === 'autoHC') {
        config = { ...config, hcManual: false, hcPath: '/demo/bin/hc' }
      }
      return structuredClone(config)
    },
  }
  const user = userEvent.setup()
  render(<App client={client} />)
  await screen.findByText('补安装步骤')
  await user.click(nav('设置'))
  await user.click(nav('Herdr'))
  expect(screen.getByText('手动指定')).toBeTruthy()
  expect(screen.getByText(/服务离线/)).toBeTruthy()
  expect(screen.getByText(/Herdr 暂时不可达/)).toBeTruthy()
  await user.click(button('恢复自动发现'))
  await waitFor(() => expect(screen.getByText('自动发现')).toBeTruthy())
  expect(changes).toContainEqual({ type: 'autoHC' })
  await user.click(button('重新启动'))
  await waitFor(() => expect(retryCalls).toBe(1))
  await waitFor(() => expect(screen.getByText(/Herdr 已连接 ·/)).toBeTruthy())
  expect(screen.queryByText(/服务离线/)).toBeNull()
})

test('手工运行时支持增删改启停且关联项不重复显示', async () => {
  const base = sample('今日计划').client
  const seed = await base.settings()
  let config: Config = {
    ...seed,
    defaultID: 'atlas',
    runtimes: [
      ...seed.runtimes,
      {
        id: 'team-pi',
        executable: '/demo/bin/pi',
        models: ['x'],
        defaultModel: 'x',
        args: ['--flag'],
        enabled: true,
        kind: 'pi',
        override: 'x',
      },
    ],
    discovered: [
      ...seed.discovered,
      recompute({
        key: 'team-pi',
        kind: 'pi',
        executable: '/demo/bin/pi',
        version: 'pi 0.5.1',
        models: ['x'],
        defaultModel: 'x',
        source: 'pi --list-models',
        complete: true,
        refreshedAt: 1765900000,
        enabled: true,
        override: 'x',
        effectiveModel: 'x',
        validity: 'known',
        stale: false,
        error: '',
      }),
    ],
  }
  const changes: Change[] = []
  const client: Client = {
    ...base,
    subscribe: () => () => {},
    settings: async () => structuredClone(config),
    save: async (change) => {
      changes.push(change)
      if (change.type === 'runtimes') {
        config = { ...config, runtimes: change.runtimes, defaultID: change.defaultID }
      }
      if (change.type === 'runtimeEnabled') {
        const manual = config.runtimes.find((item) => item.id === change.runtimeKey)
        if (manual) {
          config = {
            ...config,
            runtimes: config.runtimes.map((item) =>
              item.id === change.runtimeKey ? { ...item, enabled: change.value } : item,
            ),
            defaultID:
              !change.value && config.defaultID === change.runtimeKey ? '' : config.defaultID,
          }
        }
      }
      return structuredClone(config)
    },
  }
  const user = userEvent.setup()
  render(<App client={client} />)
  await screen.findByText('补安装步骤')
  await openCli(user)
  expect(screen.getAllByRole('group', { name: 'team-pi' })).toHaveLength(1)
  const atlas = screen.getByRole('group', { name: 'atlas' })
  await user.click(within(atlas).getByRole('button', { name: '停用' }))
  await waitFor(() => {
    const saved = changes.filter((change) => change.type === 'runtimes').at(-1)
    expect(saved?.runtimes.find((item) => item.id === 'atlas')?.enabled).toBe(false)
    expect(saved?.defaultID).toBe('')
  })
  expect(config.defaultID).toBe('')
  const nova = screen.getByRole('group', { name: 'nova' })
  await user.click(within(nova).getByRole('button', { name: '删除' }))
  await waitFor(() =>
    expect(
      changes.some(
        (change) => change.type === 'runtimes' && !change.runtimes.some((item) => item.id === 'nova'),
      ),
    ).toBe(true),
  )
  await user.click(button('新增配置'))
  fireEvent.change(screen.getByLabelText('标识'), { target: { value: 'lab' } })
  fireEvent.change(screen.getByLabelText('可执行文件'), { target: { value: '/demo/bin/lab' } })
  fireEvent.change(screen.getByLabelText('模型列表（逗号分隔）'), {
    target: { value: 'a, b' },
  })
  fireEvent.change(screen.getByLabelText('默认模型'), { target: { value: 'b' } })
  fireEvent.change(screen.getByLabelText('启动参数（每行一项）'), {
    target: { value: '--one\n--two' },
  })
  await user.click(button('保存配置'))
  await waitFor(() => {
    const last = changes.filter((change) => change.type === 'runtimes').at(-1)
    expect(last?.runtimes.find((item) => item.id === 'lab')).toMatchObject({
      executable: '/demo/bin/lab',
      models: ['a', 'b'],
      defaultModel: 'b',
      args: ['--one', '--two'],
      enabled: true,
    })
    expect(last?.runtimes.some((item) => item.id === 'team-pi')).toBe(true)
  })
})

test('大量候选默认折叠并可搜索过滤', async () => {
  const base = sample('今日计划').client
  const seed = await base.settings()
  const models = Array.from({ length: 60 }, (_, i) => `provider/model-${String(i).padStart(2, '0')}`)
  const config: Config = {
    ...seed,
    discovered: [
      recompute({
        ...seed.discovered[0],
        models,
        defaultModel: models[0],
        effectiveModel: models[0],
        complete: true,
      }),
    ],
  }
  const client: Client = { ...base, subscribe: () => () => {}, settings: async () => structuredClone(config) }
  const user = userEvent.setup()
  render(<App client={client} />)
  await screen.findByText('补安装步骤')
  await openCli(user)
  expect(screen.queryByRole('button', { name: 'provider/model-57' })).toBeNull()
  const toggle = screen.getByRole('button', { name: /展开候选/ })
  expect(toggle.getAttribute('aria-expanded')).toBe('false')
  const search = screen.getByRole('textbox', { name: '搜索候选模型' }) as HTMLInputElement
  fireEvent.change(search, { target: { value: 'model-57' } })
  expect(screen.getByRole('button', { name: 'provider/model-57' })).toBeTruthy()
  expect(screen.queryByRole('button', { name: 'provider/model-12' })).toBeNull()
  expect(screen.getByRole('button', { name: /收起候选/ }).getAttribute('aria-expanded')).toBe('true')
})

test('编辑关联手工项保留参数、启停、类型与覆盖', async () => {
  const base = sample('今日计划').client
  const seed = await base.settings()
  const linked = {
    id: 'team-pi',
    executable: '/demo/bin/pi',
    models: ['x'],
    defaultModel: 'x',
    args: ['--flag'],
    enabled: false,
    kind: 'pi',
    override: 'x',
  }
  const config: Config = {
    ...seed,
    runtimes: [...seed.runtimes, linked],
    discovered: [
      ...seed.discovered,
      recompute({
        key: 'team-pi',
        kind: 'pi',
        executable: '/demo/bin/pi',
        version: 'pi 0.5.1',
        models: ['x'],
        defaultModel: 'x',
        source: 'pi --list-models',
        complete: true,
        refreshedAt: 1765900000,
        enabled: false,
        override: 'x',
        effectiveModel: 'x',
        validity: 'known',
        stale: false,
        error: '',
      }),
    ],
  }
  const changes: Change[] = []
  const client: Client = {
    ...base,
    subscribe: () => () => {},
    settings: async () => structuredClone(config),
    save: async (change) => {
      changes.push(change)
      if (change.type === 'runtimes') config.runtimes = change.runtimes
      return structuredClone(config)
    },
  }
  const user = userEvent.setup()
  render(<App client={client} />)
  await screen.findByText('补安装步骤')
  await openCli(user)
  const team = screen.getByRole('group', { name: 'team-pi' })
  await user.click(within(team).getByRole('button', { name: '编辑' }))
  expect(screen.queryByLabelText('模型列表（逗号分隔）')).toBeNull()
  expect(screen.queryByLabelText('默认模型')).toBeNull()
  expect((screen.getByLabelText('启动参数（每行一项）') as HTMLTextAreaElement).value).toBe('--flag')
  fireEvent.change(screen.getByLabelText('启动参数（每行一项）'), {
    target: { value: '--flag\n--more' },
  })
  await user.click(button('保存配置'))
  await waitFor(() => {
    const saved = changes
      .filter((change) => change.type === 'runtimes')
      .at(-1)
      ?.runtimes.find((item) => item.id === 'team-pi')
    expect(saved).toMatchObject({
      executable: '/demo/bin/pi',
      args: ['--flag', '--more'],
      enabled: false,
      kind: 'pi',
      override: 'x',
    })
  })
})
