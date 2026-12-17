import { useEffect, useRef, useState } from 'react'
import {
  basename,
  describe,
  type Client,
  type Config,
  type Change,
  type Frame,
  type PathKey,
} from './client'
import { Icon } from './Icons'
import { RuntimeSettings } from './RuntimeSettings'

type Props = {
  client: Client
  config: Config
  update: (c: Config) => void
  saveVault: (path: string) => Promise<void>
  vaultBusy: boolean
  vaultError?: { path: string; message: string }
  frame?: Frame
  agentsError?: string
  onFrame?: (frame: Frame) => void
}
type SaveFormProps = Omit<Props, 'update'> & {
  save: (change: Change) => Promise<boolean>
  busy: boolean
}
const tabs = ['笔记库', 'Herdr', 'SQLite', 'CLI 运行时']
function useProbe(client: Client, key: PathKey | 'executable', initial: string) {
  const [path, setPath] = useState(initial),
    [result, setResult] = useState(''),
    [failure, setFailure] = useState(''),
    [pending, setPending] = useState(false)
  const seq = useRef(0)
  const previous = useRef(initial)
  useEffect(() => {
    if (previous.current !== initial) {
      if (path === previous.current) setPath(initial)
      previous.current = initial
    }
  }, [initial, path])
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
export function Settings(props: Props) {
  const { client, config, update } = props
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
          {tab === 0 ? (
            <VaultForm {...props} save={save} busy={busy} />
          ) : tab === 1 ? (
            <HerdrForm {...props} save={save} busy={busy} />
          ) : tab === 2 ? (
            <DatabaseForm client={client} config={config} update={update} />
          ) : (
            <RuntimeSettings client={client} config={config} update={update} />
          )}
        </fieldset>
      </section>
    </>
  )
}
function VaultForm({ client, config, save, saveVault, vaultBusy, vaultError, busy }: SaveFormProps) {
  const [path, setPath] = useState(config.vaultPath)
    , [choosing, setChoosing] = useState(false)
    , [failure, setFailure] = useState('')
  useEffect(() => setPath(config.vaultPath), [config.vaultPath])
  const pending = vaultBusy || choosing || busy
  async function choose() {
    if (pending) return
    setChoosing(true)
    setFailure('')
    try {
      const chosen = await client.choose('vaultPath')
      if (chosen === null) return
      setPath(chosen)
      await saveVault(chosen)
    } catch (e) {
      setFailure(describe(e))
    } finally {
      setChoosing(false)
    }
  }
  return (
    <>
      <h2>笔记库</h2>
      <p>
        <span className="fixed">当前生效</span>　<code>{config.vaultPath || '未设置'}</code>
      </p>
      <label htmlFor="vaultPath">笔记库路径</label>
      <div className="line">
        <input id="vaultPath" value={path} onChange={(e) => setPath(e.target.value)} />
        <button className="secondary" disabled={pending} onClick={() => void choose()}>
          <Icon name="folder" size={16} />
          选择笔记库
        </button>
      </div>
      {(failure || vaultError) && (
        <div role="alert" className="alert danger">
          <span>{failure || vaultError?.message}</span>
          {vaultError && (
            <button
              className="link push"
              disabled={pending}
              onClick={() => void saveVault(vaultError.path)}
            >
              重试
            </button>
          )}
        </div>
      )}
      <div className="line wrap">
        <button
          className="primary"
          disabled={pending || !path.trim()}
          onClick={() => void saveVault(path.trim())}
        >
          保存并切换
        </button>
        {pending && <small>正在处理…</small>}
      </div>
      {config.vaultPath && (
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
            disabled={pending}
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
function HerdrForm({
  client,
  config,
  save,
  frame,
  agentsError,
  onFrame,
}: SaveFormProps) {
  const probe = useProbe(client, 'hcPath', config.hcPath)
  const [restarting, setRestarting] = useState(false)
  const [restartError, setRestartError] = useState('')
  const offlineError = agentsError || frame?.error || ''
  const searching = !config.hcPath && (!offlineError || offlineError === '尚未选择 hc')
  const missing =
    !searching &&
    (!config.hcPath || /hc\s*(文件不存在|文件不可执行|路径无效)|未找到 hc/.test(offlineError))
  const missingText =
    offlineError && offlineError !== '尚未选择 hc' && offlineError !== '未找到 hc 程序'
      ? `未找到 hc 程序：${offlineError}`
      : '未找到 hc 程序'
  async function restart() {
    if (restarting) return
    setRestarting(true)
    setRestartError('')
    try {
      onFrame?.(await client.retryHerdr())
    } catch (e) {
      setRestartError(describe(e))
    } finally {
      setRestarting(false)
    }
  }
  return (
    <>
      <h2>Herdr</h2>
      <p>
        <span className="fixed">当前生效</span>　
        <code>{config.hcPath || '尚未发现'}</code>
      </p>
      <p>
        <span className="fixed">来源</span>　
        <span>{config.hcManual ? '手动指定' : '自动发现'}</span>
      </p>
      {searching ? (
        <p role="status">正在查找 hc…</p>
      ) : missing ? (
        <p className="alert">{missingText}</p>
      ) : offlineError ? (
        <p className="alert">Herdr 服务离线：{offlineError}</p>
      ) : frame ? (
        <p className="good">Herdr 已连接 · {frame.agents.length} 个 Agent</p>
      ) : (
        <p>正在连接 Herdr…</p>
      )}
      {frame?.updated && <p>上次更新 {frame.updated}</p>}
      <div className="line wrap">
        <button
          className="secondary"
          disabled={restarting}
          onClick={() => void save({ type: 'autoHC' })}
        >
          恢复自动发现
        </button>
        <button className="primary" disabled={restarting} onClick={() => void restart()}>
          {restarting ? '正在启动…' : '重新启动'}
        </button>
      </div>
      {restartError && (
        <p role="alert" className="danger">
          {restartError}
        </p>
      )}
      <div className="permission">
        <h2>手动指定 hc 路径</h2>
        <label htmlFor="hcPath">hc路径</label>
        <div className="line">
          <input id="hcPath" value={probe.path} onChange={(e) => probe.change(e.target.value)} />
          <button className="secondary" onClick={() => void probe.run(true)}>
            <Icon name="folder" size={16} />
            选择文件
          </button>
        </div>
        {probe.feedback}
        <div className="line wrap">
          <button
            className="secondary"
            disabled={probe.pending || !probe.path}
            onClick={() => void probe.run()}
          >
            {probe.pending ? '正在检查…' : '测试连接'}
          </button>
          {probe.result && probe.path !== config.hcPath && (
            <button
              className="primary"
              onClick={() => void save({ type: 'path', key: 'hcPath', path: probe.path })}
            >
              保存路径
            </button>
          )}
        </div>
      </div>
    </>
  )
}
function DatabaseForm({
  client,
  config,
  update,
}: {
  client: Client
  config: Config
  update: (c: Config) => void
}) {
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  async function retry() {
    if (busy) return
    setBusy(true)
    setError('')
    try {
      update(await client.retryDatabase())
    } catch (e) {
      setError(describe(e))
    } finally {
      setBusy(false)
    }
  }
  return (
    <>
      <h2>SQLite 数据库</h2>
      <p>
        <span className="fixed">文件位置</span>　
        <code>{config.sqlitePath || '~/.desk/deck.db'}</code>
      </p>
      <p>
        偏好与本机发现缓存保存在固定的数据库文件中。数据库不可用时偏好暂存内存，恢复后合并保存；旧数据库保留在原位置，不做扫描或迁移。
      </p>
      {config.databaseError ? (
        <div role="alert" className="alert danger">
          <span>数据库降级运行：{config.databaseError}</span>
          <button className="link push" disabled={busy} onClick={() => void retry()}>
            {busy ? '正在重试…' : '重试'}
          </button>
        </div>
      ) : (
        <p className="good">数据库状态正常</p>
      )}
      {error && (
        <p role="alert" className="danger">
          {error}
        </p>
      )}
    </>
  )
}
