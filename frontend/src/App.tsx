import { useCallback, useEffect, useRef, useState, type ReactNode } from 'react'
import { describe, type Client, type Day, type Frame, type Config } from './client'
import { Icon, Logo } from './Icons'
import { Today } from './Today'
import { Settings } from './Settings'
import './style.css'

function useResource<T>(read: (init: boolean) => Promise<T>) {
  const [value, setValue] = useState<T>()
  const [error, setError] = useState('')
  const token = useRef(0)
  const replace = useCallback((v: T) => {
    token.current++
    setError('')
    setValue(v)
  }, [])
  const attempt = useCallback(
    async (run: () => Promise<T>) => {
      const n = ++token.current
      try {
        const v = await run()
        if (n !== token.current) return false
        replace(v)
        return true
      } catch (e) {
        if (n === token.current) setError(describe(e))
        return false
      }
    },
    [replace],
  )
  const reload = useCallback(
    async (init = false) => {
      await attempt(() => read(init))
    },
    [attempt, read],
  )
  const clear = useCallback(() => {
    token.current++
    setValue(undefined)
    setError('')
  }, [])
  useEffect(() => {
    void reload(true)
    return () => {
      token.current++
    }
  }, [reload])
  return { value, error, reload, attempt, replace, clear }
}
const pages = ['Today', 'Agents', '设置'] as const
type Page = (typeof pages)[number]
export function App({ client, extras }: { client: Client; extras?: ReactNode }) {
  const [page, setPage] = useState<Page>('Today')
  const day = useResource<Day>(client.today)
  const agents = useResource<Frame>(client.agents)
  const settings = useResource<Config>(client.settings)
  const [vaultBusy, setVaultBusy] = useState(false)
  const [vaultError, setVaultError] = useState<{ path: string; message: string }>()
  const vault = useRef({ seq: 0, running: false })
  const saveVault = useCallback(
    async (path: string) => {
      const target = path.trim()
      if (!target) {
        setVaultError({ path: target, message: '请输入笔记库路径' })
        return
      }
      if (vault.current.running) return
      vault.current.running = true
      const seq = ++vault.current.seq
      setVaultBusy(true)
      setVaultError(undefined)
      const previous = settings.value?.vaultPath
      try {
        const next = await client.save({ type: 'path', key: 'vaultPath', path: target })
        if (seq !== vault.current.seq) return
        settings.replace(next)
        if (previous !== next.vaultPath) {
          day.clear()
          void day.reload(true)
        }
      } catch (e) {
        if (seq === vault.current.seq) setVaultError({ path: target, message: describe(e) })
      } finally {
        if (seq === vault.current.seq) {
          vault.current.running = false
          setVaultBusy(false)
        }
      }
    },
    [client, day.clear, day.reload, settings.replace, settings.value?.vaultPath],
  )
  const update = useCallback(
    (config: Config) => {
      const previous = settings.value
      settings.replace(config)
      if (previous && previous.vaultPath !== config.vaultPath) {
        day.clear()
        void day.reload(true)
      }
      if (
        previous &&
        (previous.hcPath !== config.hcPath || previous.hcManual !== config.hcManual)
      ) {
        void agents.reload()
      }
      if (
        previous &&
        (previous.authorized !== config.authorized ||
          (!!previous.databaseError && !config.databaseError))
      ) {
        void day.reload()
      }
    },
    [agents.reload, day.clear, day.reload, settings.replace, settings.value],
  )
  const recoverSettings = useCallback(async () => {
    if (await settings.attempt(() => client.retrySettings())) {
      void day.reload(true)
      void agents.reload()
    }
  }, [agents.reload, client.retrySettings, day.reload, settings.attempt])
  const [dark, setDark] = useState(
    () =>
      document.documentElement.dataset.theme === 'dark' ||
      (!document.documentElement.dataset.theme &&
        window.matchMedia?.('(prefers-color-scheme: dark)').matches),
  )
  useEffect(
    () =>
      client.subscribe((area) => {
        if (area === 'today') void day.reload()
        if (area === 'agents') void agents.reload()
        if (area === 'settings') void settings.reload()
      }),
    [client, day.reload, agents.reload, settings.reload],
  )
  function navigate(p: Page) {
    setPage(p)
    if (p === 'Today') void day.reload(true)
    if (p === 'Agents') void agents.reload()
  }
  const frame = agents.value,
    // 未选择 hc 是“未连接”；选了路径却读不到名单才是“离线”。
    unconfigured = !!settings.value && !settings.value.hcPath,
    disconnected = frame?.error || agents.error
  const waiting = disconnected
    ? 0
    : frame?.agents.filter((a) => a.status === '等待处理' && !a.stale).length
  const nav = (p: Page) => (
    <button
      aria-label={p}
      aria-current={page === p ? 'page' : undefined}
      className="nav"
      onClick={() => navigate(p)}
    >
      <Icon name={p === 'Today' ? 'today' : p === 'Agents' ? 'agents' : 'settings'} size={19} />
      {p}
      {p === 'Agents' && !!waiting && <span title={`${waiting} 个等待处理`}>{waiting}</span>}
    </button>
  )
  const current = page === 'Today' ? day : page === 'Agents' ? agents : settings
  return (
    <div className="shell">
      <aside>
        <div className="brand">
          <Logo />
          Deck
        </div>
        <nav>
          {nav('Today')}
          {nav('Agents')}
        </nav>
        <div className="railFoot">
          {extras}
          <div className="connection">
            <i className={disconnected ? 'offline' : !frame ? 'pending' : ''} />
            {disconnected
              ? unconfigured
                ? '未连接 Herdr'
                : 'Herdr 离线'
              : frame
                ? 'Herdr 已连接'
                : '正在连接'}
          </div>
          <div className="line">
            {nav('设置')}
            <button
              className="icon"
              title={dark ? '切换浅色' : '切换深色'}
              onClick={() => {
                document.documentElement.dataset.theme = dark ? 'light' : 'dark'
                setDark(!dark)
              }}
            >
              <Icon name={dark ? 'sun' : 'moon'} />
            </button>
          </div>
        </div>
      </aside>
      {/* 短暂读取失败时隐藏旧页面，保留草稿。切库立即卸载，换日由 scope 重置。 */}
      {day.value && (
        <main hidden={page !== 'Today' || !!day.error}>
          <Today
            key={day.value.scope}
            client={client}
            day={day.value}
            replace={day.replace}
            reload={day.reload}
            open={() => navigate('设置')}
            authorized={!!settings.value?.authorized}
          />
        </main>
      )}
      {(page !== 'Today' || !day.value || day.error) && (
        <main key={page}>
          {page === 'Agents' && frame ? (
            <Agents frame={frame} error={agents.error} open={() => navigate('设置')} />
          ) : current.error ? (
            <div className="center">
              <Icon name="warn" size={30} />
              <h2>
                {page === 'Today'
                  ? '无法读取今日日记'
                  : page === '设置'
                    ? '无法读取设置'
                    : '读取失败'}
              </h2>
              <p role="alert">{current.error}</p>
              <button
                className="primary"
                onClick={() =>
                  void (page === '设置' ? recoverSettings() : current.reload(true))
                }
              >
                重新读取
              </button>
              <button onClick={() => navigate('设置')}>前往设置</button>
            </div>
          ) : page === '设置' && settings.value ? (
            <Settings
              client={client}
              config={settings.value}
              update={update}
              saveVault={saveVault}
              vaultBusy={vaultBusy}
              vaultError={vaultError}
              frame={frame}
              agentsError={agents.error}
              onFrame={agents.replace}
            />
          ) : (
            <div className="center" role="status">
              {page === 'Agents' ? '正在连接 Herdr…' : '正在读取…'}
            </div>
          )}
        </main>
      )}
    </div>
  )
}
function Agents({ frame, error, open }: { frame: Frame; error: string; open: () => void }) {
  const [info, setInfo] = useState('')
  const offline = error || frame.error
  async function copy(address: string) {
    try {
      await navigator.clipboard.writeText(address)
      setInfo('已复制终端地址，请回 Herdr 处理')
    } catch {
      setInfo('请选中地址复制 · ' + address)
    }
  }
  return (
    <>
      <header>
        <h1>Agents</h1>
        <span>
          {offline ? '未连接' : '已连接'} · {frame.agents.length} 个 Agent
        </span>
        <small className="push">{frame.updated && '上次更新 ' + frame.updated}</small>
      </header>
      <section className="scroll">
        {offline && (
          <div className="alert">
            {frame.updated ? '连接已断开，以下为上次结果。' : '未连接 · '}
            {offline}
            <button className="link push" onClick={open}>
              前往设置
            </button>
          </div>
        )}
        {!offline && !frame.agents.length && (
          <div className="center">当前没有 Agent，连接将自动更新</div>
        )}
        {frame.agents.map((a) => (
          <article key={a.address} className="agent">
            <div className="line wrap">
              <Icon name="terminal" />
              <strong>{a.name}</strong>
              <span
                className={
                  offline || a.stale
                    ? 'muted'
                    : a.status === '等待处理'
                      ? 'amber'
                      : a.status === '异常'
                        ? 'danger'
                        : 'blue'
                }
              >
                {a.status}
              </span>
              {(offline || a.stale) && <small>非实时</small>}
              <code className="push">{a.address}</code>
              <button className="icon" title={'复制 ' + a.address} onClick={() => void copy(a.address)}>
                <Icon name="copy" size={16} />
              </button>
            </div>
            <div className="details">
              {a.runtime || '未知'}　·　{a.cwd}　·　终端{a.life}
            </div>
            {a.status === '等待处理' && !offline && !a.stale && (
              <div className="details amber">请回 Herdr 处理对话或授权</div>
            )}
          </article>
        ))}
        <p role="status">{info}</p>
      </section>
    </>
  )
}
