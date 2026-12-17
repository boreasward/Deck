import {
  shortDate,
  type Agent,
  type Client,
  type Config,
  type Day,
  type Row,
  type Runtime,
  type RuntimeInfo,
  type Frame,
  type Validity,
} from '../client'
import { flatten, targets, project } from '../outline'

export const scenarios = [
  '今日计划',
  '空列表',
  '长列表',
  '只读模式',
  '读取失败',
  '慢速保存',
  '保存失败',
  '外部修改',
  '跨到次日',
  '迁移冲突',
  '备份失败',
  '迁移中断',
  '人工核对',
  'Herdr 离线',
  '恢复连接',
  '无 Agent',
  '数据库异常',
  '部分模型信息',
  '配置损坏',
] as const
type Scenario = (typeof scenarios)[number]
const delay = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms))
function split(rows: Row[], path: string[] = [], names: string[] = []): Row[] {
  return rows.flatMap((row) => {
    const full = [...path, row.title]
    if (row.done === false) names.push(full.join(' › '))
    const children = split(row.children, full, names)
    return children.length || row.done === false
      ? [{ ...row, done: row.done === false ? false : undefined, children }]
      : []
  })
}
function merge(rows: Row[], from: Row[]) {
  for (const item of from) {
    const matches = rows.filter((r) => r.title === item.title && r.done === undefined)
    if (item.done === undefined && matches.length === 1) merge(matches[0].children, item.children)
    else rows.push(item)
  }
}
function reopen(rows: Row[], id: string): boolean {
  return rows.some((row) => {
    if (row.id === id) return true
    if (!reopen(row.children, id)) return false
    if (row.done) row.done = false
    return true
  })
}
export function sample(initial: Scenario = '今日计划') {
  let serial = 0
  const node = (title: string, done?: boolean, ...children: Row[]): Row => ({
    id: String(++serial),
    title,
    done,
    children,
  })
  const task = (title: string, ...children: Row[]) => node(title, false, ...children)
  const group = (title: string, ...children: Row[]) => node(title, undefined, ...children)
  const done = (title: string) => node(title, true)
  const runtime = (id: string): Runtime => ({
    id,
    executable: '/demo/bin/' + id,
    models: [],
    defaultModel: '',
    args: [],
    enabled: true,
  })
  const recompute = (info: RuntimeInfo): RuntimeInfo => {
    let validity: Validity = 'known'
    if (info.override) {
      if (info.complete) validity = info.models.includes(info.override) ? 'known' : 'missing'
      else validity = info.models.includes(info.override) ? 'known' : 'unverified'
    } else if (!info.defaultModel) validity = 'unverified'
    return {
      ...info,
      effectiveModel: info.override || info.defaultModel,
      validity,
    }
  }
  const info = (raw: Omit<RuntimeInfo, 'effectiveModel' | 'validity'>): RuntimeInfo =>
    recompute({ ...raw, effectiveModel: '', validity: 'known' })
  let configError = initial === '配置损坏' ? '设置文件 ~/.desk/settings.json 无法解析' : ''
  const config: Config = {
    vaultPath: '/demo/演示库',
    authorized: initial !== '只读模式',
    sqlitePath: '/demo/.desk/deck.db',
    hcPath: '/demo/bin/hc',
    hcManual: false,
    defaultID: 'atlas',
    runtimes: [runtime('atlas'), runtime('nova')],
    databaseError: initial === '数据库异常' ? '数据库被锁定，偏好和发现结果暂存在内存' : '',
    discovered: [
      info({
        key: 'builtin:pi',
        kind: 'pi',
        executable: '/demo/bin/pi',
        version: 'pi 0.5.1',
        models: ['openai/gpt-5', 'anthropic/claude-sonnet-4'],
        defaultModel: 'anthropic/claude-sonnet-4',
        source: 'pi --list-models',
        complete: true,
        refreshedAt: 1765900000,
        enabled: true,
        override: '',
        stale: false,
        error: '',
      }),
      info({
        key: 'builtin:claude',
        kind: 'claude',
        executable: '/demo/bin/claude',
        version: 'claude 2.1.0',
        models: ['sonnet', 'opus'],
        defaultModel: 'sonnet',
        source: '本机配置',
        complete: false,
        refreshedAt: 1765900000,
        enabled: true,
        override: '',
        stale: false,
        error: '',
      }),
    ],
  }
  if (initial === '部分模型信息') {
    const claude = config.discovered.find((item) => item.kind === 'claude')!
    Object.assign(
      claude,
      recompute({
        ...claude,
        models: ['sonnet'],
        defaultModel: '',
        complete: false,
        source: '本机配置',
      }),
    )
  }
  const pathErrors: Record<string, string> = {
    vaultPath: '模板含未知变量',
    hcPath: 'Herdr 不可达',
    executable: '程序不可执行',
  }
  const validate = (key: string, path: string) => {
    if (!path.startsWith('/')) throw Error('请使用绝对路径')
    if (path.includes('missing')) throw Error('文件不存在，请重新选择')
    if (path.includes('invalid')) throw Error(pathErrors[key] ?? '路径无效')
  }
  const release = task('交付说明', done('核对版本号'), task('补安装步骤'))
  const rows = [
    group('发布准备', release, task('整理更新日志'), task('确认发布窗口')),
    group('设计走查', task('检查深色模式下的对比度'), task('整理访谈笔记，标出待跟进的问题')),
    task('预约周五的演示会议'),
  ]
  if (initial === '长列表')
    rows.push(
      task(
        '检查跨平台导出文件的长路径、连续英文和中文换行 — ' +
          'project-release-candidate-20261216/'.repeat(7),
      ),
      ...Array.from({ length: 17 }, (_, i) => done(`归档第 ${i + 1} 份记录`)),
      ...Array.from({ length: 20 }, (_, i) => task(`核对第 ${i + 1} 页`)),
    )
  const day: Day = {
    date: '2026-12-16',
    yesterday: '2026-12-15',
    vault: config.vaultPath,
    scope: '1',
    version: '1',
    rows: initial === '空列表' ? [] : rows,
    folded: [],
    expanded: false,
    readOnly: config.authorized ? '' : '尚未允许 Deck 写入此库',
    candidates: [],
  }
  const archives = new Map<string, Day>()
  let previous =
    initial === '空列表'
      ? []
      : [group('发布准备', task('整理发布说明')), group('验收', group('核对安装包', task('补签名记录')))]
  const candidates = () => {
    day.candidates = []
    previous = split(previous, [], day.candidates)
  }
  candidates()
  const backup = '/demo/演示库/.tmp-backup/deck/1216-0915/'
  if (initial === '迁移中断' || initial === '人工核对') {
    const manual = initial === '人工核对'
    merge(day.rows, previous)
    day.readOnly = '迁移尚未完成，相关日记暂时只读'
    day.recovery = {
      id: '1216-0915',
      action: manual ? 'manual' : 'clean',
      reason: manual ? '昨天的日记已在外部修改，需要人工核对。' : '今天已写入，昨天尚未清理。',
      files: [
        {
          day: day.yesterday,
          original: '整理发布说明、补签名记录',
          expected: '移除两项待办',
          current: manual ? '新增了外部记录，与预期不符' : '与原文相同',
          backup: backup + day.yesterday + '.md',
        },
        {
          day: day.date,
          original: '发布准备、设计走查',
          expected: '新增两项待办',
          current: '与预期相同',
          backup: backup + day.date + '.md',
        },
      ],
    }
  }
  const people: Agent[] = [
    {
      name: '校对',
      address: 't21',
      cwd: '~/demo/notes',
      runtime: 'atlas',
      life: '存活',
      status: '等待处理',
    },
    {
      name: '界面走查',
      address: 'studio:t18',
      cwd: '~/demo/design',
      runtime: 'nova',
      life: '存活',
      status: '工作中',
    },
    {
      name: '校对',
      address: 't22',
      cwd: '~/demo/app',
      runtime: 'nova',
      life: '存活',
      status: '本轮结束',
    },
    {
      name: '整理',
      address: 't23',
      cwd: '~/demo/app',
      runtime: '未知',
      life: '已退出',
      status: '状态未知',
    },
  ]
  let frame: Frame = { updated: '09:42:16', agents: people }
  let fault = initial
  let removed: Row[] = []
  let refresh: Parameters<Client['subscribe']>[0] = () => {}
  function change() {
    day.version = String(++serial)
    delete day.undo
  }
  function resetScope() {
    day.scope = String(++serial)
    change()
  }
  function simulate(scene: Scenario) {
    switch (scene) {
      case 'Herdr 离线':
        frame = { ...frame, error: 'Herdr 暂时不可达' }
        break
      case '恢复连接':
        frame = {
          updated: '09:43:21',
          agents: [{ ...people[0], address: 't24', status: '空闲' }, ...people.slice(1)],
        }
        break
      case '无 Agent':
        frame = { updated: '09:43:22', agents: [] }
        break
      case '跨到次日': {
        previous = day.rows
        day.yesterday = day.date
        const next = new Date(day.date + 'T00:00Z')
        next.setUTCDate(next.getUTCDate() + 1)
        day.date = next.toISOString().slice(0, 10)
        day.rows = []
        day.folded = []
        resetScope()
        candidates()
        if (day.recovery) {
          day.recovery.action = 'manual'
          day.recovery.reason = '批次已跨日，请人工核对原日期。'
          day.readOnly = config.authorized ? '' : '尚未允许 Deck 写入此库'
        }
        refresh('today')
        return true
      }
      case '外部修改': {
        const item = flatten(day.rows).find((r) => r.title === '补安装步骤') ?? day.rows[0]
        if (item) item.title += '（外部更新）'
        change()
        refresh('today')
        return true
      }
      default:
        return false
    }
    refresh('agents')
    return true
  }
  const client: Client = {
    subscribe(fn) {
      refresh = fn
      return () => {
        refresh = () => {}
      }
    },
    async today() {
      if (fault === '读取失败') {
        fault = '今日计划'
        throw Error('/demo/演示库/01-journal/daily/2026-12-16.md 暂时无法读取')
      }
      return structuredClone(day)
    },
    async execute(scope, version, cmd, progress) {
      if (initial === '慢速保存') await delay(420)
      const snapshot = () => structuredClone(day)
      if (cmd.type === 'migrate' && fault === '迁移冲突') {
        fault = '今日计划'
        flatten(previous).at(-1)!.title = '核实签名记录'
        candidates()
        change()
      }
      if (scope !== day.scope || version !== day.version)
        return { day: snapshot(), problem: 'conflict', message: '日记已在外部更新，本次修改未保存' }
      if (fault === '保存失败' || (fault === '备份失败' && cmd.type === 'migrate')) {
        fault = '今日计划'
        return {
          day: snapshot(),
          problem: 'retry',
          message:
            cmd.type === 'migrate'
              ? '备份失败，两篇日记均未改动。请检查可用空间。'
              : '未能保存，文件暂时被占用。',
        }
      }
      if ((day.readOnly && cmd.type !== 'recover') || !config.authorized) throw Error(day.readOnly)
      const all = flatten(day.rows)
      const find = (id: string) => all.find((row) => row.id === id)!
      let message = '已保存',
        path: string | undefined
      switch (cmd.type) {
        case 'add': {
          const parent = cmd.parent ? find(cmd.parent) : null
          ;(parent?.children ?? day.rows).push(cmd.group ? group(cmd.title) : task(cmd.title))
          if (parent) reopen(day.rows, parent.children.at(-1)!.id)
          break
        }
        case 'rename':
          find(cmd.id).title = cmd.title
          break
        case 'toggle':
        case 'complete': {
          const list = cmd.type === 'toggle' ? [find(cmd.id)] : targets(day.rows, cmd.ids, true)
          for (const row of flatten(list))
            if (row.done !== undefined) row.done = cmd.type === 'toggle' ? cmd.done : true
          if (cmd.type === 'toggle' && !cmd.done) reopen(day.rows, cmd.id)
          break
        }
        case 'delete':
        case 'clear': {
          const trees = cmd.type === 'clear' ? project(day.rows).completed : targets(day.rows, cmd.ids)
          removed = structuredClone(day.rows)
          const prune = (list: Row[]): Row[] =>
            list
              .filter((row) => !trees.includes(row))
              .map((row) => ({ ...row, children: prune(row.children) }))
          day.rows = prune(day.rows)
          change()
          day.undo = { trees: trees.length, until: Date.now() + 10000 }
          return { day: snapshot() }
        }
        case 'undo':
          if (!day.undo || Date.now() >= day.undo.until) throw Error('撤销已失效')
          day.rows = removed
          message = `已恢复 ${day.undo.trees} 棵子树`
          break
        case 'ignore':
          day.candidates = []
          return { day: snapshot(), message: '今天已忽略' }
        case 'migrate': {
          for (const text of ['正在核验两份备份', '正在写入今天', '正在清理昨天', '正在核对两篇日记']) {
            progress(text)
            await delay(90)
            if (day.scope !== scope || day.version !== version)
              return { day: snapshot(), problem: 'conflict', message: '日记已更新' }
          }
          message = `已迁移 ${day.candidates.length} 项到 ${shortDate(day.date)}`
          merge(day.rows, previous)
          path = backup
          previous = []
          day.candidates = []
          break
        }
        case 'recover':
          if (day.recovery?.id !== cmd.id || day.recovery.action !== cmd.action)
            throw Error('请重新核对批次')
          delete day.recovery
          day.readOnly = ''
          day.candidates = []
          message = cmd.action === 'manual' ? '已记录人工处理结果，备份仍保留' : '已完成核对'
          break
      }
      change()
      return { day: snapshot(), message, backup: path }
    },
    async preferences(scope, prefs) {
      if (scope === day.scope) Object.assign(day, prefs)
    },
    async agents() {
      return structuredClone(frame)
    },
    async settings() {
      if (configError) throw Error(configError)
      return structuredClone(config)
    },
    async choose(key) {
      return {
        vaultPath: '/demo/演示库 B',
        hcPath: '/demo/bin/hc',
        sqlitePath: '/demo/新库.sqlite',
        executable: '/demo/bin/atlas',
      }[key]
    },
    async check(key, path) {
      await delay(100)
      validate(key, path)
      if (key === 'hcPath' && frame.error) throw Error(frame.error)
      return {
        vaultPath: '01-journal/daily · YYYY-MM-DD · templates/日记.md',
        hcPath: `已连接 · ${frame.agents.length} 个 Agent`,
        executable: `${path} · v2.1.0`,
      }[key as 'vaultPath' | 'hcPath' | 'executable']
    },
    async save(change) {
      if (change.type === 'runtimes') {
        config.runtimes = change.runtimes
        config.defaultID = change.defaultID
      }
      if (change.type === 'defaultRuntime') config.defaultID = change.defaultID
      if (change.type === 'runtimeEnabled') {
        const item = config.discovered.find((d) => d.key === change.runtimeKey)
        if (item) item.enabled = change.value
        const manual = config.runtimes.find((r) => r.id === change.runtimeKey)
        if (manual) manual.enabled = change.value
        if (!change.value && config.defaultID === change.runtimeKey) config.defaultID = ''
      }
      if (change.type === 'runtimeChoice') {
        const item = config.discovered.find((d) => d.key === change.runtimeKey)
        if (item) Object.assign(item, recompute({ ...item, override: change.override }))
      }
      if (change.type === 'autoHC') {
        config.hcManual = false
        config.hcPath = '/demo/bin/hc'
        frame = { ...frame, error: '' }
        refresh('agents')
      }
      if (change.type === 'path') {
        validate(change.key, change.path)
        if (change.key === 'vaultPath' && change.path !== config.vaultPath) {
          archives.set(day.vault, structuredClone(day))
          const stored = archives.get(change.path)
          delete day.recovery
          delete day.undo
          Object.assign(
            day,
            stored ?? { rows: [], folded: [], expanded: false, candidates: [] },
          )
          day.vault = change.path
          config.authorized = false
          day.readOnly = '尚未允许 Deck 写入此库'
          resetScope()
          refresh('today')
        }
        config[change.key] = change.path
        if (change.key === 'hcPath') {
          config.hcManual = true
          refresh('agents')
        }
      }
      if (change.type === 'authorize' && change.vault === day.vault) {
        config.authorized = change.value
        day.readOnly = change.value ? (day.recovery ? '迁移尚未完成' : '') : '尚未允许 Deck 写入此库'
        resetScope()
        refresh('today')
      }
      return structuredClone(config)
    },
    async retrySettings() {
      configError = ''
      return structuredClone(config)
    },
    async retryDatabase() {
      config.databaseError = ''
      return structuredClone(config)
    },
    async refreshRuntimes() {
      config.discovered = config.discovered.map((item) =>
        recompute({ ...item, refreshedAt: 1765900100, stale: false }),
      )
      return structuredClone(config)
    },
    async retryHerdr() {
      frame = { ...frame, updated: '09:44:00', error: '' }
      refresh('agents')
      return structuredClone(frame)
    },
  }
  return { client, simulate }
}
