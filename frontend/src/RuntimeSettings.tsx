import { useState } from 'react'
import {
  describe,
  type Client,
  type Config,
  type Runtime,
  type RuntimeInfo,
} from './client'
import { Icon } from './Icons'

type Props = { client: Client; config: Config; update: (c: Config) => void }
type Act = (action: () => Promise<Config>) => Promise<boolean>
const blank: Runtime = {
  id: '',
  executable: '',
  args: [],
  models: [],
  defaultModel: '',
  enabled: true,
}
const runtimeTime = (seconds: number) =>
  seconds > 0 ? new Date(seconds * 1000).toLocaleString('zh-CN', { hour12: false }) : '尚未刷新'
function runtimeName(info: RuntimeInfo) {
  if (info.kind === 'pi') return 'Pi'
  if (info.kind === 'claude') return 'Claude Code'
  return info.kind || info.key || 'CLI'
}
function inputID(key: string) {
  return 'override-' + key.replace(/[^a-zA-Z0-9_-]/g, '-')
}
export function RuntimeSettings({ client, config, update }: Props) {
  const [busy, setBusy] = useState(false)
  const [refreshing, setRefreshing] = useState(false)
  const [error, setError] = useState('')
  const [drafts, setDrafts] = useState<Record<string, string>>({})
  const [queries, setQueries] = useState<Record<string, string>>({})
  const [openCandidates, setOpenCandidates] = useState<Record<string, boolean>>({})
  const [editing, setEditing] = useState<string | null>(null)
  async function act(action: () => Promise<Config>) {
    if (busy) return false
    setBusy(true)
    setError('')
    try {
      update(await action())
      return true
    } catch (e) {
      setError(describe(e))
      return false
    } finally {
      setBusy(false)
    }
  }
  async function refresh() {
    if (refreshing) return
    setRefreshing(true)
    setError('')
    try {
      update(await client.refreshRuntimes())
    } catch (e) {
      setError(describe(e))
    } finally {
      setRefreshing(false)
    }
  }
  const linked = new Set(config.discovered.map((item) => item.key))
  const manual = config.runtimes.filter((item) => !item.kind && !linked.has(item.id))
  const validDefault = (next: Runtime[]) =>
    config.discovered.some((item) => item.key === config.defaultID && item.enabled) ||
    next.some((item) => item.id === config.defaultID && item.enabled)
      ? config.defaultID
      : ''
  const persist = (next: Runtime[]) =>
    act(() => client.save({ type: 'runtimes', runtimes: next, defaultID: validDefault(next) }))
  const toggle = (runtimeKey: string, value: boolean) =>
    act(() => client.save({ type: 'runtimeEnabled', runtimeKey, value }))
  const remove = (id: string) => persist(config.runtimes.filter((item) => item.id !== id))
  const choose = (runtimeKey: string, override: string, clear: () => void) =>
    act(() => client.save({ type: 'runtimeChoice', runtimeKey, override })).then((ok) => {
      if (ok) clear()
      return ok
    })
  const defaultOptions = [
    ...config.discovered
      .filter((item) => item.enabled)
      .map((item) => ({ key: item.key, label: `${runtimeName(item)} · ${item.key}` })),
    ...manual.filter((item) => item.enabled).map((item) => ({ key: item.id, label: item.id })),
  ]
  const defaultValue = defaultOptions.some((item) => item.key === config.defaultID)
    ? config.defaultID
    : ''
  const editingManual =
    editing && editing !== 'new'
      ? config.runtimes.find((item) => item.id === editing) ?? null
      : null
  function clearDraft(key: string) {
    setDrafts((current) => {
      const next = { ...current }
      delete next[key]
      return next
    })
  }
  return (
    <>
      <div className="line wrap">
        <h2>CLI 运行时</h2>
        <button className="secondary push" disabled={refreshing} onClick={() => void refresh()}>
          {refreshing ? '正在刷新…' : '刷新本机发现'}
        </button>
      </div>
      {error && (
        <div role="alert" className="alert danger">
          {error}
        </div>
      )}
      <div className="line wrap">
        <label htmlFor="default">全局默认项</label>
        <select
          id="default"
          value={defaultValue}
          disabled={busy}
          onChange={(e) =>
            void act(() => client.save({ type: 'defaultRuntime', defaultID: e.target.value }))
          }
        >
          <option value="">未设置</option>
          {defaultOptions.map((item) => (
            <option key={item.key} value={item.key}>
              {item.label}
            </option>
          ))}
        </select>
        <small>仅用于 Deck，已有会话保持原设置</small>
      </div>
      {!config.discovered.length && <p>尚未发现本机 CLI</p>}
      {config.discovered.map((info) => {
        const draft = drafts[info.key]
        const value = draft ?? info.override ?? ''
        const manualItem = config.runtimes.find((item) => item.id === info.key)
        const clear = () => clearDraft(info.key)
        const query = queries[info.key] ?? ''
        const expanded = openCandidates[info.key] ?? info.models.length <= 8
        const keyword = query.trim().toLowerCase()
        const filtered = keyword
          ? info.models.filter((model) => model.toLowerCase().includes(keyword))
          : info.models
        return (
          <div className="runtime" key={info.key} role="group" aria-label={info.key}>
            <div className="line wrap">
              <Icon name="terminal" />
              <strong>{runtimeName(info)}</strong>
              <code>{info.key}</code>
              {!info.enabled && <small>已停用</small>}
              {info.override ? <small className="blue">自定义</small> : <small>跟随 CLI</small>}
              {info.stale && <small className="amber">已过期</small>}
              <button
                className="link push"
                disabled={busy}
                onClick={() => void toggle(info.key, !info.enabled)}
              >
                {info.enabled ? '停用' : '启用'}
              </button>
              {manualItem && (
                <>
                  <button className="link" disabled={busy} onClick={() => setEditing(info.key)}>
                    编辑
                  </button>
                  <button
                    className="danger"
                    disabled={busy}
                    onClick={() => {
                      if (editing === info.key) setEditing(null)
                      void remove(info.key)
                    }}
                  >
                    删除
                  </button>
                </>
              )}
            </div>
            <div className="details">
              <code>{info.executable || '未找到程序'}</code>
              {info.version && <>　·　{info.version}</>}
            </div>
            <div className="details wrap">
              <span>候选来源：{info.source || '未知'}</span>
              <span>更新于 {runtimeTime(info.refreshedAt)}</span>
            </div>
            {info.complete === false && (
              <p>
                <small>本机配置，可能不完整</small>
              </p>
            )}
            {info.error && <p className="danger">{info.error}</p>}
            <div className="details runtimeModels">
              {info.override ? (
                <>
                  <span>
                    CLI 默认　<span>{info.defaultModel || '由 CLI 决定'}</span>
                  </span>
                  <span>
                    实际生效　<span>{info.effectiveModel || info.override || '由 CLI 决定'}</span>
                  </span>
                </>
              ) : (
                <span>
                  CLI 默认 / 实际生效　<span>{info.defaultModel || '由 CLI 决定'}</span>
                </span>
              )}
            </div>
            {info.validity === 'missing' && (
              <p className="danger">已选模型不在最新候选清单中，仍保留自定义选择</p>
            )}
            {info.validity === 'unverified' && info.override && (
              <p className="amber">该自定义模型尚未在本机候选中验证</p>
            )}
            {!!info.models.length && (
              <div className="candidateTools line wrap">
                <label htmlFor={`search-${inputID(info.key)}`}>搜索候选模型</label>
                <input
                  id={`search-${inputID(info.key)}`}
                  value={query}
                  placeholder="输入关键字过滤"
                  onChange={(e) => {
                    const next = e.target.value
                    setQueries((current) => ({ ...current, [info.key]: next }))
                    if (next.trim()) setOpenCandidates((current) => ({ ...current, [info.key]: true }))
                  }}
                />
                <button
                  className="link"
                  aria-expanded={expanded}
                  aria-controls={`models-${inputID(info.key)}`}
                  onClick={() =>
                    setOpenCandidates((current) => ({ ...current, [info.key]: !expanded }))
                  }
                >
                  {expanded ? `收起候选（${info.models.length}）` : `展开候选（${info.models.length}）`}
                </button>
              </div>
            )}
            {!!info.models.length && expanded && (
              <div className="candidates line wrap" id={`models-${inputID(info.key)}`}>
                {filtered.length ? (
                  filtered.map((model) => (
                    <button
                      key={model}
                      className="secondary"
                      aria-pressed={info.override === model}
                      disabled={busy || !info.enabled}
                      onClick={() => void choose(info.key, model, clear)}
                    >
                      {model}
                    </button>
                  ))
                ) : (
                  <small>没有匹配的候选模型</small>
                )}
              </div>
            )}
            <div className="override line wrap">
              <label htmlFor={inputID(info.key)}>自定义模型</label>
              <input
                id={inputID(info.key)}
                value={value}
                placeholder="输入模型 ID"
                onChange={(e) =>
                  setDrafts((current) => ({ ...current, [info.key]: e.target.value }))
                }
              />
              <button
                className="secondary"
                disabled={busy || !info.enabled || !value.trim()}
                onClick={() => void choose(info.key, value.trim(), clear)}
              >
                保存覆盖
              </button>
              <button
                className="link"
                disabled={busy || !info.override}
                onClick={() => void choose(info.key, '', clear)}
              >
                恢复跟随
              </button>
            </div>
          </div>
        )
      })}
      <div className="line wrap">
        <h2>手工运行时</h2>
        <button className="secondary push" disabled={busy} onClick={() => setEditing('new')}>
          新增配置
        </button>
      </div>
      {!manual.length && <p>还没有手工 CLI 配置</p>}
      {manual.map((item) => (
        <div className="runtime" key={item.id} role="group" aria-label={item.id}>
          <div className="line wrap">
            <Icon name="terminal" />
            <strong>{item.id}</strong>
            {item.id === config.defaultID && <small>默认</small>}
            {!item.enabled && <small>已停用</small>}
            <button
              className="link push"
              disabled={busy}
              onClick={() =>
                void persist(
                  config.runtimes.map((entry) =>
                    entry.id === item.id ? { ...entry, enabled: !entry.enabled } : entry,
                  ),
                )
              }
            >
              {item.enabled ? '停用' : '启用'}
            </button>
            <button className="link" disabled={busy} onClick={() => setEditing(item.id)}>
              编辑
            </button>
            <button
              className="danger"
              disabled={busy}
              onClick={() => {
                if (editing === item.id) setEditing(null)
                void remove(item.id)
              }}
            >
              删除
            </button>
          </div>
          <div className="details">
            <code>{item.executable}</code>
          </div>
          <div className="details">
            模型：{item.models.length ? item.models.join('、') : '未配置'}　·　默认：
            {item.defaultModel || '由 CLI 决定'}
          </div>
        </div>
      ))}
      {editing !== null && (editing === 'new' || editingManual) && (
        <RuntimeForm
          key={editing}
          initial={editing === 'new' ? blank : editingManual!}
          client={client}
          others={config.runtimes.filter(
            (item) => editing === 'new' || item.id !== editingManual?.id,
          )}
          cancel={() => setEditing(null)}
          submit={async (next) => {
            const list =
              editing === 'new'
                ? [...config.runtimes, next]
                : config.runtimes.map((item) =>
                    item.id === editingManual?.id ? { ...item, ...next } : item,
                  )
            if (await persist(list)) setEditing(null)
          }}
        />
      )}
    </>
  )
}
function RuntimeForm({
  initial,
  client,
  others,
  cancel,
  submit,
}: {
  initial: Runtime
  client: Client
  others: Runtime[]
  cancel: () => void
  submit: (r: Runtime) => Promise<void>
}) {
  const [id, setId] = useState(initial.id),
    [models, setModels] = useState(initial.models.join(', ')),
    [model, setModel] = useState(initial.defaultModel),
    [args, setArgs] = useState(initial.args.join('\n'))
  const [path, setPath] = useState(initial.executable)
  const [result, setResult] = useState('')
  const [failure, setFailure] = useState('')
  const [pending, setPending] = useState(false)
  const [error, setError] = useState('')
  async function choose() {
    setPending(true)
    setFailure('')
    try {
      const chosen = await client.choose('executable')
      if (chosen !== null) {
        setPath(chosen)
        setResult('')
      }
    } catch (e) {
      setFailure(describe(e))
    } finally {
      setPending(false)
    }
  }
  async function check() {
    setPending(true)
    setFailure('')
    try {
      setResult('')
      setResult(await client.check('executable', path))
    } catch (e) {
      setFailure(describe(e))
    } finally {
      setPending(false)
    }
  }
  function save() {
    const list = models
      .split(/[,，]/)
      .map((s) => s.trim())
      .filter(Boolean)
    if (!/^[a-z][a-z0-9_-]{0,15}$/.test(id))
      return setError('标识须以小写字母开头，限 1 至 16 位小写字母、数字、下划线或连字符')
    if (others.some((r) => r.id === id)) return setError('标识已存在')
    if (!path.startsWith('/')) return setError('可执行文件请使用绝对路径')
    if ((list.length || model) && !list.includes(model)) return setError('默认模型须在模型列表中')
    void submit({
      id,
      enabled: initial.enabled,
      models: list,
      defaultModel: model,
      args: args ? args.split('\n') : [],
      executable: path,
    })
  }
  return (
    <div className="form">
      <label>
        标识
        <input id="runtime-id" value={id} onChange={(e) => setId(e.target.value)} />
      </label>
      <label htmlFor="program">可执行文件</label>
      <div className="line wrap">
        <input id="program" value={path} onChange={(e) => setPath(e.target.value)} />
        <button className="secondary" disabled={pending} onClick={() => void choose()}>
          选择文件
        </button>
        <button className="secondary" disabled={pending} onClick={() => void check()}>
          检查路径和版本
        </button>
      </div>
      {failure ? (
        <p role="alert" className="danger">
          {failure}
        </p>
      ) : result ? (
        <p className="good">{result}</p>
      ) : null}
      {initial.kind && path === initial.executable ? (
        <p>候选模型由 CLI 提供。请在上方的「自定义模型」中设置 Deck 使用的模型。</p>
      ) : (
        <>
          <label>
            模型列表（逗号分隔）
            <input id="models" value={models} onChange={(e) => setModels(e.target.value)} />
          </label>
          <label>
            默认模型
            <input id="model" value={model} onChange={(e) => setModel(e.target.value)} />
          </label>
        </>
      )}
      <label>
        启动参数（每行一项）
        <textarea id="args" value={args} onChange={(e) => setArgs(e.target.value)} />
      </label>
      {error && (
        <div role="alert" className="danger">
          {error}
        </div>
      )}
      <div className="line">
        <button onClick={cancel}>取消</button>
        <button className="primary" onClick={save}>
          保存配置
        </button>
      </div>
    </div>
  )
}
