export interface Row {
  id: string
  title: string
  // 没有 done 的节点是分组，id 只在该快照有效。
  done?: boolean
  children: Row[]
}
export type Preferences = { folded: string[]; expanded: boolean }
export type Recovery = {
  id: string
  action: 'cancel' | 'clean' | 'finish' | 'manual'
  reason: string
  files: { day: string; original: string; expected: string; current: string; backup: string }[]
}
export type Day = Preferences & {
  scope: string
  version: string
  date: string
  vault: string
  readOnly: string
  rows: Row[]
  yesterday: string
  candidates: string[]
  todayVersion?: string
  migrationError?: string
  preferenceWarning?: string
  recovery?: Recovery
  undo?: { trees: number; until: number }
}
export type Command =
  | { type: 'add'; parent?: string; title: string; group: boolean }
  | { type: 'rename'; id: string; title: string }
  | { type: 'toggle'; id: string; done: boolean }
  | { type: 'delete' | 'complete' | 'clear'; ids: string[] }
  | { type: 'undo' | 'migrate' | 'ignore' }
  | { type: 'recover'; id: string; action: Recovery['action'] }
export type Result = {
  day: Day
  message?: string
  backup?: string
  problem?: 'conflict' | 'retry' | 'partial' | 'review'
}
export type Runtime = {
  id: string
  executable: string
  models: string[]
  defaultModel: string
  args: string[]
  enabled: boolean
  kind?: string
  override?: string
}
export type Validity = 'known' | 'missing' | 'unverified'
export type RuntimeInfo = {
  key: string
  kind: string
  executable: string
  version: string
  models: string[]
  defaultModel: string
  source: string
  complete: boolean
  refreshedAt: number
  enabled: boolean
  override: string
  effectiveModel: string
  validity: Validity
  stale: boolean
  error: string
}
export type PathKey = 'hcPath' | 'vaultPath'
export type Config = Record<PathKey, string> & {
  sqlitePath: string
  authorized: boolean
  defaultID: string
  runtimes: Runtime[]
  databaseError: string
  hcManual: boolean
  discovered: RuntimeInfo[]
}
export type Change =
  | { type: 'path'; key: PathKey; path: string }
  | { type: 'authorize'; value: boolean; vault: string }
  | { type: 'runtimes'; runtimes: Runtime[]; defaultID: string }
  | { type: 'defaultRuntime'; defaultID: string }
  | { type: 'runtimeEnabled'; runtimeKey: string; value: boolean }
  | { type: 'runtimeChoice'; runtimeKey: string; override: string }
  | { type: 'autoHC' }
export type Agent = {
  name: string
  address: string
  runtime: string
  cwd: string
  status: '工作中' | '等待处理' | '异常' | '空闲' | '本轮结束' | '状态未知'
  life: '存活' | '已退出' | '未知'
  stale?: boolean
}
export type Frame = { error?: string; updated: string; agents: Agent[] }
export interface Client {
  today(initialize: boolean): Promise<Day>
  execute(
    scope: string,
    version: string,
    command: Command,
    progress: (text: string) => void,
  ): Promise<Result>
  preferences(scope: string, value: Preferences): Promise<void>
  agents(): Promise<Frame>
  settings(): Promise<Config>
  choose(key: PathKey | 'executable'): Promise<string | null>
  check(key: PathKey | 'executable', path: string): Promise<string>
  save(change: Change): Promise<Config>
  retrySettings(): Promise<Config>
  retryDatabase(): Promise<Config>
  refreshRuntimes(): Promise<Config>
  retryHerdr(): Promise<Frame>
  subscribe(refresh: (area: 'today' | 'agents' | 'settings') => void): () => void
}
export const describe = (e: unknown) => (e instanceof Error ? e.message : String(e))
export const basename = (path: string) => path.split('/').filter(Boolean).at(-1) || '未选库'
export function shortDate(day: string, weekday = false) {
  const date = new Date(day + 'T12:00:00')
  return `${date.getMonth() + 1} 月 ${date.getDate()} 日${weekday ? ' 周' + '日一二三四五六'[date.getDay()] : ''}`
}
