import { isMyGo } from 'mygo-runtime'
import {
  Deck,
  events,
  type TaskRow,
  type Day as GoDay,
  type Config as GoConfig,
  type Frame as GoFrame,
  type Runtime as GoRuntime,
  type RuntimeInfo as GoRuntimeInfo,
} from '../bindings/mygo'
import type { Client, Row, Day, Config, Agent, Frame, Runtime, RuntimeInfo, Validity } from './client'

// Every parent precedes its children in the Go document traversal. Never guess
// a parent when handed an inconsistent snapshot, even for duplicate titles.
export function tree(flat: TaskRow[]): Row[] {
  const roots: Row[] = [],
    index = new Map<string, Row>()
  for (const { parent, ...item } of flat) {
    const children = parent ? index.get(parent)?.children : roots
    if (!children || !item.id || index.has(item.id)) throw Error('大纲层级无效，请重新读取')
    const row: Row = { ...item, children: [] }
    index.set(item.id, row)
    children.push(row)
  }
  return roots
}
function day(raw: GoDay): Day {
  const { rows, recovery, ...rest } = raw
  const action = recovery?.action
  if (!recovery) return { ...rest, rows: tree(rows) }
  if (
    (action !== 'cancel' && action !== 'clean' && action !== 'finish' && action !== 'manual') ||
    recovery.files.length !== 2
  )
    throw Error('未决批次状态无效')
  return { ...rest, rows: tree(rows), recovery: { ...recovery, action } }
}
const strings = (value?: string[]): string[] => value ?? []
function runtime(raw: GoRuntime): Runtime {
  return {
    ...raw,
    models: strings(raw.models),
    args: strings(raw.args),
    defaultModel: raw.defaultModel ?? '',
    kind: raw.kind ?? '',
    override: raw.override ?? '',
  }
}
const validities: Validity[] = ['known', 'missing', 'unverified']
function info(raw: GoRuntimeInfo): RuntimeInfo {
  return {
    ...raw,
    models: strings(raw.models),
    source: raw.source ?? '',
    error: raw.error ?? '',
    validity: validities.find((item) => item === raw.validity) ?? 'unverified',
  }
}
function config(raw: GoConfig): Config {
  return {
    ...raw,
    runtimes: (raw.runtimes ?? []).map(runtime),
    discovered: (raw.discovered ?? []).map(info),
  }
}
const statuses: Agent['status'][] = ['工作中', '等待处理', '异常', '空闲', '本轮结束', '状态未知']
const lives: Agent['life'][] = ['存活', '已退出', '未知']
function frame(raw: GoFrame): Frame {
  return {
    ...raw,
    agents: (raw.agents ?? []).map((agent) => ({
      ...agent,
      status: statuses.find((item) => item === agent.status) ?? '状态未知',
      life: lives.find((item) => item === agent.life) ?? '未知',
    })),
  }
}
let writing = false
export const desktop: Client = {
  async today(initialize) {
    if (!isMyGo()) throw Error('MyGo 服务未连接，请在 Deck 桌面应用中打开')
    return day(await Deck.today(initialize))
  },
  async execute(scope, version, command, progress) {
    const unsubscribe = events.migrationProgress.on(progress)
    writing = true
    try {
      const result = await Deck.execute(scope, version, command)
      const { problem } = result
      return {
        ...result,
        day: day(result.day),
        problem: !problem
          ? undefined
          : problem === 'conflict' || problem === 'partial' || problem === 'retry'
            ? problem
            : 'review',
      }
    } finally {
      writing = false
      unsubscribe()
    }
  },
  preferences: (scope, p) => Deck.preferences(scope, p.folded, p.expanded),
  async settings() {
    return config(await Deck.settings())
  },
  async save(change) {
    return config(await Deck.save(change))
  },
  async retrySettings() {
    return config(await Deck.retrySettings())
  },
  async retryDatabase() {
    return config(await Deck.retryDatabase())
  },
  async refreshRuntimes() {
    return config(await Deck.refreshRuntimes())
  },
  async retryHerdr() {
    return frame(await Deck.retryHerdr())
  },
  async choose(key) {
    return (await Deck.choose(key)) || null
  },
  check: (key, path) => Deck.check(key, path),
  async agents() {
    return frame(await Deck.agents())
  },
  subscribe(refresh) {
    // Do not reload the journal between the mutation and its verified response.
    const tick = () => {
      if (!writing) refresh('today')
      refresh('agents')
    }
    const timer = setInterval(tick, 2000)
    window.addEventListener('focus', tick)
    document.addEventListener('visibilitychange', tick)
    const offSettings = events.settingsChanged.on(() => refresh('settings'))
    return () => {
      clearInterval(timer)
      window.removeEventListener('focus', tick)
      document.removeEventListener('visibilitychange', tick)
      offSettings()
    }
  },
}
