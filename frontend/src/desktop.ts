import { isMyGo } from 'mygo-runtime'
import { Deck, events, type TaskRow, type Day as GoDay, type Config as GoConfig } from '../bindings/mygo'
import type { Client, Row, Day, Config, Agent } from './client'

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
function config(raw: GoConfig): Config {
  return {
    ...raw,
    runtimes: raw.runtimes.map((r) => ({ models: [], args: [], defaultModel: '', ...r })),
  }
}
const statuses: Agent['status'][] = ['工作中', '等待处理', '异常', '空闲', '本轮结束', '状态未知']
const lives: Agent['life'][] = ['存活', '已退出', '未知']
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
  async choose(key) {
    return (await Deck.choose(key)) || null
  },
  check: (key, path) => Deck.check(key, path),
  async agents() {
    const frame = await Deck.agents()
    return {
      ...frame,
      agents: frame.agents.map((a) => ({
        ...a,
        status: statuses.find((x) => x === a.status) ?? '状态未知',
        life: lives.find((x) => x === a.life) ?? '未知',
      })),
    }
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
    return () => {
      clearInterval(timer)
      window.removeEventListener('focus', tick)
      document.removeEventListener('visibilitychange', tick)
    }
  },
}
