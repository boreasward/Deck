import { afterEach, expect, test, vi } from 'vitest'
import { act } from '@testing-library/react'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { Preview } from './preview/Preview'
import { sample } from './preview/sample'
import { App } from './App'
import type { Change, Client } from './client'

afterEach(() => {
  cleanup()
  vi.useRealTimers()
})

test('慢保存切到 Agents 后队列仍然提交全部输入', async () => {
  start()
  await scenario('慢速保存')
  await screen.findByText('补安装步骤')
  vi.useFakeTimers()
  enter(input('新增标题'), '导航前第一项')
  enter(input('新增标题'), '导航前第二项')
  fireEvent.click(button('Agents'))
  await act(() => vi.advanceTimersByTimeAsync(1000))
  fireEvent.click(button('Today'))
  await act(async () => {})
  expect(button('导航前第一项')).toBeTruthy()
  expect(button('导航前第二项')).toBeTruthy()
})

test('外部更新时原草稿可核对，不能继续提交旧版本', async () => {
  const user = start()
  await user.dblClick(await screen.findByRole('button', { name: '补安装步骤' }))
  fireEvent.change(input('编辑标题'), { target: { value: '我的版本' } })
  await scenario('外部修改')
  await screen.findByText(/我的草稿.*我的版本/)
  expect(button('补安装步骤（外部更新）')).toBeTruthy()
  expect(input('新增标题').disabled).toBe(true)
  await user.click(button('放弃旧草稿'))
  expect(input('新增标题').disabled).toBe(false)
})

test('重新核对迁移清单后仍能查看并放弃冲突草稿', async () => {
  start()
  await screen.findByText('补安装步骤')
  fireEvent.click(button('查看清单'))
  fireEvent.change(input('新增标题'), { target: { value: '清单旁的草稿' } })
  await scenario('外部修改')
  await screen.findByText(/我的草稿.*清单旁的草稿/)
  await act(async () => { fireEvent.click(button('重新核对清单')) })
  expect(input('新增标题').disabled).toBe(true)
  expect(screen.queryByText(/我的草稿.*清单旁的草稿/)).toBeTruthy()
  fireEvent.click(button('放弃旧草稿'))
  expect(input('新增标题').disabled).toBe(false)
  expect(input('新增标题').value).toBe('')
})

test.each(['同版本', '外改', '换日', '换库'])('轮询失败后恢复到%s时按范围处理草稿', async (mode) => {
  const { client } = sample('今日计划')
  const day = await client.today(true)
  let refresh = () => {}
  let failed = false
  client.subscribe = (notify) => {
    refresh = () => notify('today')
    return () => {}
  }
  client.today = async () => {
    if (failed) throw Error('昨日代码围栏未闭合')
    return { ...day }
  }
  render(<App client={client} />)
  await screen.findByText('补安装步骤')
  fireEvent.change(input('新增标题'), { target: { value: '未提交标题' } })
  failed = true
  await act(async () => refresh())
  expect(screen.getByText('无法读取今日日记')).toBeTruthy()
  expect(screen.queryByRole('textbox', { name: '新增标题' })).toBeNull()
  failed = false
  if (mode === '外改') day.version += '-changed'
  if (mode === '换日' || mode === '换库') {
    day.scope += '-new'
    if (mode === '换日') day.date = '2026-12-17'
    else day.vault = '/demo/B'
  }
  await act(async () => refresh())
  expect(input('新增标题').value).toBe(mode === '同版本' ? '未提交标题' : '')
  expect(!!screen.queryByText(/我的草稿.*未提交标题/)).toBe(mode === '外改')
  expect(input('新增标题').disabled).toBe(mode === '外改')
})

test('昨天解析失败只暂停迁移，保留今天草稿和已有冲突，修复后重开清单', async () => {
  const { client } = sample('今日计划')
  const valid = await client.today(true)
  const day = { ...valid, todayVersion: 'today-1', migrationError: '' }
  const msg = '01-journal/daily/2026-12-15.md · 第 5 行：代码围栏未闭合'
  let refresh = () => {}
  client.subscribe = (notify) => {
    refresh = () => notify('today')
    return () => {}
  }
  client.today = async () => ({ ...day })
  async function update(broken: boolean) {
    day.version += '+'
    day.migrationError = broken ? msg : ''
    day.candidates = broken ? [] : valid.candidates
    await act(async () => refresh())
  }
  render(<App client={client} />)
  await screen.findByText('补安装步骤')
  fireEvent.click(button('查看清单'))
  fireEvent.change(input('新增标题'), { target: { value: '今天的草稿' } })
  await update(true)
  expect(screen.queryByText(/第 5 行：代码围栏未闭合/)?.closest('.migration')).toBeTruthy()
  expect(screen.queryByRole('button', { name: '迁移到今天' })).toBeNull()
  expect(input('新增标题').disabled).toBe(false)
  expect(input('新增标题').value).toBe('今天的草稿')
  await update(false)
  expect(input('新增标题').value).toBe('今天的草稿')
  fireEvent.click(button('查看清单'))
  expect(button('迁移到今天')).toBeTruthy()
  day.todayVersion = 'today-2'
  await update(true)
  expect(screen.getByText(/我的草稿.*今天的草稿/)).toBeTruthy()
  await update(false)
  expect(input('新增标题').disabled).toBe(true)
  expect(screen.getByText(/我的草稿.*今天的草稿/)).toBeTruthy()
  fireEvent.click(button('放弃旧草稿'))
  expect(input('新增标题').disabled).toBe(false)
})

test('选择确认满三秒复位，删除满十秒失去撤销机会', async () => {
  start()
  const row = await screen.findByText('交付说明')
  vi.useFakeTimers()
  fireEvent.click(row, { metaKey: true })
  fireEvent.click(button('删除'))
  await act(() => vi.advanceTimersByTimeAsync(3000))
  fireEvent.click(button('删除'))
  expect(button('交付说明')).toBeTruthy()
  fireEvent.click(button(/确认删除 1 棵/))
  await act(async () => {})
  expect(button(/撤销/)).toBeTruthy()
  await act(() => vi.advanceTimersByTimeAsync(10000))
  expect(screen.queryByRole('button', { name: /撤销/ })).toBeNull()
})

test('已完成父任务下加待办会恢复祖先并保留原完成项', async () => {
  const user = start()
  await user.click(await screen.findByRole('checkbox', { name: '交付说明' }))
  await user.click(button('已完成 1'))
  await user.click(button('给交付说明添加子任务'))
  enter(input('子任务标题'), '跟进交付')
  await screen.findByText('跟进交付')
  expect(screen.getByRole('checkbox', { name: '交付说明' }).getAttribute('aria-checked')).toBe('false')
  expect(button('已完成 2')).toBeTruthy()
})

test('检查旧路径时修改输入，迟到的结果不能让新地址可保存', async () => {
  const user = start()
  await user.click(button('设置'))
  await user.click(button('Herdr'))
  const field = input('hc路径')
  vi.useFakeTimers()
  fireEvent.click(button('测试连接'))
  fireEvent.change(field, { target: { value: '/demo/missing' } })
  await act(() => vi.advanceTimersByTimeAsync(200))
  expect(screen.queryByRole('button', { name: '保存路径' })).toBeNull()
  fireEvent.click(button('测试连接'))
  await act(() => vi.advanceTimersByTimeAsync(200))
  expect(screen.getByText(/文件不存在/)).toBeTruthy()
})
const button = (name: string | RegExp) => screen.getByRole('button', { name })
const input = (name: string) => screen.getByRole('textbox', { name }) as HTMLInputElement
const enter = (el: HTMLElement, value: string) => {
  fireEvent.change(el, { target: { value } })
  fireEvent.keyDown(el, { key: 'Enter' })
}
function start() {
  render(<Preview />)
  return userEvent.setup()
}
async function scenario(label: string) {
  fireEvent.click(button('演示场景'))
  fireEvent.click(button(label))
}

test('慢写入期间连续提交，分组只用一次，组合键不误保存', async () => {
  start()
  await scenario('慢速保存')
  await screen.findByText('补安装步骤')
  fireEvent.click(button('分组'))
  const field = input('新增标题')
  field.focus()
  enter(field, '校对')
  enter(field, '复核')
  fireEvent.change(field, { target: { value: '拼音' } })
  fireEvent.keyDown(field, { key: 'Enter', isComposing: true })
  await screen.findByText('复核', {}, { timeout: 3000 })
  expect(
    screen.getByText('校对').compareDocumentPosition(screen.getByText('复核')) &
      Node.DOCUMENT_POSITION_FOLLOWING,
  ).toBeTruthy()
  expect(screen.queryByRole('checkbox', { name: '校对' })).toBeNull()
  expect(screen.getByRole('checkbox', { name: '复核' })).toBeTruthy()
  expect(field.value).toBe('拼音')
  expect(document.activeElement).toBe(field)
})

test('子项按顺序插入，编辑 Esc 及取消新增都回到原行', async () => {
  const user = start()
  await screen.findByText('交付说明')
  const parent = button('交付说明')
  await user.click(button('给交付说明添加子任务'))
  expect(document.activeElement).toBe(input('子任务标题'))
  await user.keyboard('{Escape}')
  expect(document.activeElement).toBe(parent)
  await user.click(button('给交付说明添加子任务'))
  enter(input('子任务标题'), '更新截图')
  const child = await screen.findByRole('button', { name: '更新截图' })
  expect(
    screen.getByText('补安装步骤').compareDocumentPosition(child) & Node.DOCUMENT_POSITION_FOLLOWING,
  ).toBeTruthy()
  await user.dblClick(child)
  enter(input('编辑标题'), '  ')
  expect(screen.getByText('名称不能为空')).toBeTruthy()
  await user.keyboard('{Escape}')
  expect(document.activeElement).toBe(button('更新截图'))
  await user.dblClick(button('更新截图'))
  enter(input('编辑标题'), '补两张图')
  expect(await screen.findByText('补两张图')).toBeTruthy()
  await user.dblClick(button('发布准备'))
  expect(screen.getByText('补两张图')).toBeTruthy()
})

test('子项完成只计子树，父任务完成后归并，撤销恢复整树', async () => {
  const user = start()
  await screen.findByText('补安装步骤')
  await user.click(screen.getByRole('checkbox', { name: '补安装步骤' }))
  await screen.findByText('2/2')
  await user.click(screen.getByRole('checkbox', { name: '交付说明' }))
  await user.click(await screen.findByRole('button', { name: '已完成 1' }))
  await user.click(button('清除全部 1 项'))
  await user.click(await screen.findByRole('button', { name: /撤销/ }))
  expect(await screen.findByText('核对版本号')).toBeTruthy()
})

test('多选父子只删一树，取消后重选需要重新确认', async () => {
  start()
  const node = await screen.findByText('交付说明')
  const select = () => {
    fireEvent.click(node, { ctrlKey: true })
    fireEvent.click(button('补安装步骤'), { shiftKey: true })
  }
  select()
  fireEvent.click(button('删除'))
  expect(button(/确认删除 1 棵子树/)).toBeTruthy()
  fireEvent.click(button('取消'))
  select()
  fireEvent.click(button('删除'))
  fireEvent.click(button(/确认删除 1 棵子树/))
  await waitFor(() => expect(screen.queryByText('交付说明')).toBeNull())
  expect(screen.queryByText('补安装步骤')).toBeNull()
})

test('加载失败可以重读，空列表可以录入，保存失败保留输入且重试不会重复', async () => {
  start()
  await scenario('读取失败')
  fireEvent.click(await screen.findByRole('button', { name: '重新读取' }))
  await screen.findByText('补安装步骤')
  await scenario('空列表')
  await screen.findByText(/今天还没有任务/)
  enter(input('新增标题'), '第一项')
  await screen.findByText('第一项')
  await scenario('保存失败')
  await screen.findByText('补安装步骤')
  enter(input('新增标题'), '再次保存')
  fireEvent.click(await screen.findByRole('button', { name: '重试保存' }))
  await screen.findByRole('button', { name: '再次保存' })
  expect(screen.getAllByText('再次保存')).toHaveLength(1)
})

test('迁移冲突后先更新清单再确认，禁止直接重放', async () => {
  start()
  await scenario('迁移冲突')
  fireEvent.click(await screen.findByRole('button', { name: '查看清单' }))
  fireEvent.click(button('迁移到今天'))
  fireEvent.click(await screen.findByRole('button', { name: '重新核对清单' }))
  await screen.findByText(/核实签名记录/)
  fireEvent.click(button('迁移到今天'))
  await screen.findByText(/已迁移 2 项/)
  expect(button('核实签名记录')).toBeTruthy()
  expect(screen.queryByRole('button', { name: '迁移到今天' })).toBeNull()
})

test('跨日切走草稿和迟到提交，保留昨天未完成项清单', async () => {
  start()
  await scenario('慢速保存')
  await screen.findByText('补安装步骤')
  enter(input('新增标题'), '旧日提交')
  fireEvent.change(input('新增标题'), { target: { value: '旧日草稿' } })
  await scenario('跨到次日')
  await screen.findByText(/12 月 17 日/)
  await new Promise((resolve) => setTimeout(resolve, 550))
  expect(input('新增标题').value).toBe('')
  expect(screen.queryByText('旧日提交')).toBeNull()
  fireEvent.click(button('查看清单'))
  expect(screen.getByText(/补安装步骤/)).toBeTruthy()
})

test('Herdr 断线显示历史状态，Today 仍可保存，重连替换名单', async () => {
  const user = start()
  await user.click(button('Agents'))
  await screen.findByText('t21')
  await scenario('Herdr 离线')
  await screen.findByText(/连接已断开/)
  expect(screen.getAllByText('非实时').length).toBeGreaterThan(0)
  await user.click(button('Today'))
  enter(input('新增标题'), '离线计划')
  await screen.findByText('离线计划')
  await scenario('恢复连接')
  await user.click(button('Agents'))
  await screen.findByText('t24')
  expect(screen.queryByText('t21')).toBeNull()
})

test('切库后只读，授权独立，检查失败不覆盖保存路径', async () => {
  const user = start()
  await user.click(button('设置'))
  const vault = await screen.findByRole('textbox', { name: '笔记库路径' })
  fireEvent.change(vault, { target: { value: 'relative' } })
  await user.click(button('保存并切换'))
  await screen.findByText(/请使用绝对路径/)
  expect(screen.getByText('/demo/演示库')).toBeTruthy()
  fireEvent.change(vault, { target: { value: '/demo/B' } })
  await user.click(button('保存并切换'))
  await waitFor(() => expect(input('笔记库路径').value).toBe('/demo/B'))
  await user.click(button('Today'))
  await waitFor(() => expect(input('新增标题').disabled).toBe(true))
  await user.click(button('设置'))
  await user.click(button('允许 Deck 写入'))
  await user.click(button('Today'))
  await waitFor(() => expect(input('新增标题').disabled).toBe(false))
})

test('选库选择器确认即提交，切页后读回新笔记库', async () => {
  const user = start()
  await user.click(button('设置'))
  await user.click(button('选择笔记库'))
  await user.click(button('Today'))
  await user.click(button('设置'))
  await waitFor(() => expect(input('笔记库路径').value).toBe('/demo/演示库 B'))
})

test('取消选择保留当前笔记库', async () => {
  const base = sample('今日计划').client
  const saves: Change[] = []
  const client: Client = {
    ...base,
    choose: async (key) => (key === 'vaultPath' ? null : base.choose(key)),
    save: async (change) => {
      saves.push(change)
      return base.save(change)
    },
  }
  const user = userEvent.setup()
  render(<App client={client} />)
  await screen.findByText('补安装步骤')
  await user.click(button('设置'))
  fireEvent.change(input('笔记库路径'), { target: { value: '/demo/草稿路径' } })
  await user.click(button('选择笔记库'))
  expect(saves.some((change) => change.type === 'path' && change.key === 'vaultPath')).toBe(false)
  await user.click(button('Today'))
  await user.click(button('设置'))
  await waitFor(() => expect(input('笔记库路径').value).toBe('/demo/演示库'))
})

test('慢保存切库期间仍接收结果，重复提交被禁用', async () => {
  const base = sample('今日计划').client
  let release!: () => void
  const gate = new Promise<void>((resolve) => {
    release = resolve
  })
  let pathSaves = 0
  const client: Client = {
    ...base,
    save: async (change) => {
      if (change.type === 'path' && change.key === 'vaultPath') {
        pathSaves++
        await gate
      }
      return base.save(change)
    },
  }
  const user = userEvent.setup()
  render(<App client={client} />)
  await screen.findByText('补安装步骤')
  await user.click(button('设置'))
  fireEvent.change(input('笔记库路径'), { target: { value: '/demo/演示库 C' } })
  await user.click(button('保存并切换'))
  expect((screen.getByRole('button', { name: '保存并切换' }) as HTMLButtonElement).disabled).toBe(
    true,
  )
  fireEvent.click(screen.getByRole('button', { name: '保存并切换' }))
  expect(pathSaves).toBe(1)
  await user.click(button('Today'))
  await act(async () => {
    release()
    await gate
  })
  await user.click(button('设置'))
  await waitFor(() => expect(input('笔记库路径').value).toBe('/demo/演示库 C'))
})

test('切换笔记库失败保留原库，重试后成功', async () => {
  const base = sample('今日计划').client
  let fail = true
  const client: Client = {
    ...base,
    save: async (change) => {
      if (change.type === 'path' && change.key === 'vaultPath' && fail) {
        fail = false
        throw Error('暂时无法保存设置')
      }
      return base.save(change)
    },
  }
  const user = userEvent.setup()
  render(<App client={client} />)
  await screen.findByText('补安装步骤')
  await user.click(button('设置'))
  fireEvent.change(input('笔记库路径'), { target: { value: '/demo/演示库 B' } })
  await user.click(button('保存并切换'))
  await screen.findByText(/暂时无法保存设置/)
  expect(screen.getByText('/demo/演示库')).toBeTruthy()
  await user.click(button('重试'))
  await waitFor(() => expect(input('笔记库路径').value).toBe('/demo/演示库 B'))
  expect(screen.queryByText(/暂时无法保存设置/)).toBeNull()
})

test('配置修复后重新读取设置并恢复资源', async () => {
  const base = sample('今日计划').client
  let broken = true
  let retryCalls = 0
  const restored = vi.fn()
  const client: Client = {
    ...base,
    today: async (init) => {
      if (broken) throw Error('settings.json 无法解析')
      restored()
      return base.today(init)
    },
    settings: async () => {
      if (broken) throw Error('settings.json 无法解析')
      return base.settings()
    },
    retrySettings: async () => {
      retryCalls++
      broken = false
      return base.settings()
    },
  }
  render(<App client={client} />)
  await screen.findByText('无法读取今日日记')
  fireEvent.click(button('设置'))
  await screen.findByText('无法读取设置')
  expect(screen.getByText(/settings\.json 无法解析/)).toBeTruthy()
  fireEvent.click(button('重新读取'))
  await screen.findByText('笔记库路径')
  expect(retryCalls).toBe(1)
  expect(restored).toHaveBeenCalled()
  fireEvent.click(button('Today'))
  await screen.findByText('补安装步骤')
})

test('未选择 hc 时显示未连接，选择后失败才显示离线', async () => {
  const base = sample('今日计划').client
  const config = await base.settings()
  render(
    <App
      client={{
        ...base,
        settings: async () => ({ ...config, hcPath: '' }),
        agents: async () => ({ agents: [], error: '尚未选择 hc', updated: '' }),
      }}
    />,
  )
  await screen.findByText('补安装步骤')
  expect(screen.getByText('未连接 Herdr')).toBeTruthy()
  expect(screen.queryByText('Herdr 离线')).toBeNull()
  fireEvent.click(button('Agents'))
  await screen.findByText('未连接 · 尚未选择 hc')
})


test('同日重读数据库偏好后保留草稿，展开完成区不重置已恢复的折叠', async () => {
  const base = sample('今日计划').client
  const day = await base.today(true)
  const folded = [day.rows[0].id]
  let recovered = false
  const preferences = vi.fn(async () => {})
  const client: Client = {
    ...base,
    subscribe: () => () => {},
    today: async () => ({ ...day, folded: recovered ? folded : [], expanded: false }),
    preferences,
  }
  render(<App client={client} />)
  await screen.findByText('补安装步骤')
  fireEvent.change(input('新增标题'), { target: { value: '保留草稿' } })
  fireEvent.click(button('设置'))
  recovered = true
  fireEvent.click(button('Today'))
  await screen.findByRole('button', { name: '展开发布准备' })
  expect(input('新增标题').value).toBe('保留草稿')
  fireEvent.click(button('已完成 1'))
  expect(preferences).toHaveBeenCalledWith(day.scope, { folded, expanded: true })
})
