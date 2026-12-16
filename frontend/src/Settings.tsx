import { useRef, useState } from 'react'
import {
  basename,
  describe,
  type Client,
  type Config,
  type Change,
  type Runtime,
  type PathKey,
} from './client'
import { Icon } from './Icons'

type Props = { client: Client; config: Config; update: (c: Config) => void }
const paths = {
  vaultPath: ['笔记库', '检查笔记库'],
  hcPath: ['Herdr', '测试连接'],
  sqlitePath: ['SQLite', '检查可用性'],
} as const
const tabs = ['笔记库', 'Herdr', 'SQLite', 'CLI 运行时']
const blank: Runtime = { id: '', executable: '', args: [], models: [], defaultModel: '', enabled: true }
function useProbe(client: Client, key: PathKey | 'executable', initial: string) {
  const [path, setPath] = useState(initial),
    [result, setResult] = useState(''),
    [failure, setFailure] = useState(''),
    [pending, setPending] = useState(false)
  const seq = useRef(0)
  function change(value: string) {
    seq.current++
    setPending(false)
    setPath(value)
    setResult('')
    setFailure('')
  }
  async function run(choose = false) {
    const current = ++seq.current
    setPending(true)
    setFailure('')
    try {
      if (choose) {
        const chosen = await client.choose(key)
        if (current === seq.current && chosen !== null) change(chosen)
      } else {
        setResult('')
        const text = await client.check(key, path)
        if (current === seq.current) setResult(text)
      }
    } catch (e) {
      if (current === seq.current) setFailure(describe(e))
    } finally {
      if (current === seq.current) setPending(false)
    }
  }
  return {
    path,
    change,
    result,
    pending,
    run,
    feedback: failure ? (
      <p role="alert" className="danger">
        {failure}
      </p>
    ) : result ? (
      <p className="good">{result}</p>
    ) : null,
  }
}
export function Settings({ client, config, update }: Props) {
  const [tab, setTab] = useState(0),
    [busy, setBusy] = useState(false),
    [error, setError] = useState('')
  async function save(change: Change) {
    setBusy(true)
    setError('')
    try {
      update(await client.save(change))
      return true
    } catch (e) {
      setError(describe(e))
      return false
    } finally {
      setBusy(false)
    }
  }
  const key = (Object.keys(paths) as PathKey[])[tab]
  return (
    <>
      <header>
        <h1>设置</h1>
      </header>
      <div className="tabs">
        {tabs.map((title, i) => (
          <button
            disabled={busy}
            key={title}
            aria-pressed={tab === i}
            onClick={() => {
              setError('')
              setTab(i)
            }}
          >
            {title}
          </button>
        ))}
      </div>
      {error && (
        <div role="alert" className="alert">
          {error}
        </div>
      )}
      <section className="scroll settings">
        <fieldset disabled={busy}>
          {key ? (
            <PathForm key={key} field={key} client={client} config={config} save={save} />
          ) : (
            <Runtimes client={client} config={config} save={save} />
          )}
        </fieldset>
      </section>
    </>
  )
}
type FormProps = Omit<Props, 'update'> & { save: (change: Change) => Promise<boolean> }
function PathForm({ field, client, config, save }: FormProps & { field: PathKey }) {
  const [label, check] = paths[field],
    vault = field === 'vaultPath'
  const probe = useProbe(client, field, config[field])
  return (
    <>
      <h2>{label}</h2>
      <p>
        <span className="fixed">当前生效</span>　<code>{config[field] || '未设置'}</code>
      </p>
      <label htmlFor={field}>{vault ? '笔记库' : field === 'hcPath' ? 'hc' : 'SQLite'}路径</label>
      <div className="line">
        <input id={field} value={probe.path} onChange={(e) => probe.change(e.target.value)} />
        <button className="secondary" onClick={() => void probe.run(true)}>
          <Icon name="folder" size={16} />
          选择{vault ? '笔记库' : '文件'}
        </button>
      </div>
      {probe.feedback}
      <div className="line wrap">
        <button
          className="secondary"
          disabled={probe.pending || !probe.path}
          onClick={() => void probe.run()}
        >
          {probe.pending ? '正在检查…' : check}
        </button>
        {probe.result && probe.path !== config[field] && (
          <button
            className="primary"
            onClick={() => void save({ type: 'path', key: field, path: probe.path })}
          >
            {vault ? '切换到 ' + basename(probe.path) : '保存路径'}
          </button>
        )}
      </div>
      {vault && config.vaultPath && (
        <div className="permission">
          <h2>写入许可</h2>
          <p>
            {basename(config.vaultPath)} · {config.authorized ? '本次会话可写' : '当前只读'}
          </p>
          <p>
            允许 Deck
            初始化今天的日记并保存任务。迁移与恢复须另行确认，涉及当天和前一天的日记。备份保存在{' '}
            <code>{config.vaultPath}/.tmp-backup/deck/</code>。
          </p>
          <button
            className={config.authorized ? 'secondary' : 'primary'}
            onClick={() =>
              void save({ type: 'authorize', value: !config.authorized, vault: config.vaultPath })
            }
          >
            {config.authorized ? '撤销写入许可' : '允许 Deck 写入'}
          </button>
        </div>
      )}
    </>
  )
}
function Runtimes({ client, config, save }: FormProps) {
  const [selected, select] = useState<number>()
  const { runtimes, defaultID } = config
  const persist = (next: Runtime[]) =>
    save({
      type: 'runtimes',
      runtimes: next,
      defaultID: next.some((r) => r.id === defaultID && r.enabled) ? defaultID : '',
    })
  return (
    <>
      <div className="line wrap">
        <h2>CLI 运行时</h2>
        <button className="secondary push" onClick={() => select(-1)}>
          新增配置
        </button>
      </div>
      <div className="line wrap">
        <label htmlFor="default">全局默认项</label>
        <select
          id="default"
          value={defaultID}
          onChange={(e) => void save({ type: 'runtimes', runtimes, defaultID: e.target.value })}
        >
          <option value="">未设置</option>
          {runtimes
            .filter((r) => r.enabled)
            .map((r) => (
              <option key={r.id}>{r.id}</option>
            ))}
        </select>
        <small>仅用于 Deck，已有会话保持原设置</small>
      </div>
      {!runtimes.length && <p>还没有 CLI 配置</p>}
      {runtimes.map((r, i) => (
        <div className="runtime line" key={r.id}>
          <button className="line" onClick={() => select(i)}>
            <Icon name="terminal" />
            {r.id}
            {r.id === defaultID && <small>默认</small>}
          </button>
          <button
            className="link push"
            onClick={() =>
              void persist(runtimes.map((item) => (item === r ? { ...r, enabled: !r.enabled } : item)))
            }
          >
            {r.enabled ? '停用' : '启用'}
          </button>
          <button
            className="danger"
            onClick={async () => {
              if (await persist(runtimes.filter((item) => item !== r))) select(undefined)
            }}
          >
            删除
          </button>
        </div>
      ))}
      {selected !== undefined && (
        <RuntimeForm
          key={selected}
          initial={runtimes[selected] ?? blank}
          client={client}
          others={runtimes.filter((_, i) => i !== selected)}
          cancel={() => select(undefined)}
          submit={async (r) => {
            if (
              await persist(
                selected === -1
                  ? [...runtimes, r]
                  : runtimes.map((item, i) => (i === selected ? r : item)),
              )
            )
              select(undefined)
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
  const [error, setError] = useState('')
  const probe = useProbe(client, 'executable', initial.executable)
  function save() {
    const list = models
      .split(/[,，]/)
      .map((s) => s.trim())
      .filter(Boolean)
    if (!/^[a-z][a-z0-9_-]{0,15}$/.test(id))
      return setError('标识须以小写字母开头，限 1 至 16 位小写字母、数字、下划线或连字符')
    if (others.some((r) => r.id === id)) return setError('标识已存在')
    if (!probe.path.startsWith('/')) return setError('可执行文件请使用绝对路径')
    if ((list.length || model) && !list.includes(model)) return setError('默认模型须在模型列表中')
    void submit({
      id,
      enabled: initial.enabled,
      models: list,
      defaultModel: model,
      args: args ? args.split('\n') : [],
      executable: probe.path,
    })
  }
  return (
    <div className="form">
      <label>
        标识
        <input id="runtime-id" value={id} onChange={(e) => setId(e.target.value)} />
      </label>
      <label htmlFor="program">可执行文件</label>
      <div className="line">
        <input id="program" value={probe.path} onChange={(e) => probe.change(e.target.value)} />
        <button className="secondary" onClick={() => void probe.run(true)}>
          选择文件
        </button>
        <button className="secondary" disabled={probe.pending} onClick={() => void probe.run()}>
          检查路径和版本
        </button>
      </div>
      {probe.feedback}
      <label>
        模型列表（逗号分隔）
        <input id="models" value={models} onChange={(e) => setModels(e.target.value)} />
      </label>
      <label>
        默认模型
        <input id="model" value={model} onChange={(e) => setModel(e.target.value)} />
      </label>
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
