import { useEffect, useLayoutEffect, useRef, useState, type KeyboardEvent, type MouseEvent } from 'react'
import {
  basename,
  describe,
  shortDate,
  type Client,
  type Command,
  type Day,
  type Row,
  type Preferences,
} from './client'
import { project, targets, visibleRows } from './outline'
import { Icon } from './Icons'
import { Migration } from './Migration'

type Props = {
  client: Client
  day: Day
  replace: (v: Day) => void
  reload: () => Promise<void>
  open: () => void
  authorized: boolean
}
type Editor = { id: string; child: boolean; value: string }
const composing = (e: KeyboardEvent) => e.nativeEvent.isComposing || e.keyCode === 229
const toggle = (ids: string[], id: string) =>
  ids.includes(id) ? ids.filter((i) => i !== id) : [...ids, id]
function useCountdown(end: number) {
  const [now, setNow] = useState(Date.now)
  useEffect(() => {
    if (!end) return
    setNow(Date.now())
    const timer = setInterval(() => {
      setNow(Date.now())
      if (Date.now() >= end) clearInterval(timer)
    }, 200)
    return () => clearInterval(timer)
  }, [end])
  return Math.max(0, Math.ceil((end - now) / 1000))
}
export function Today({ client, day, replace, reload, open, authorized }: Props) {
  const [value, setValue] = useState(''),
    [group, setGroup] = useState(false)
  const [editor, edit] = useState<Editor>()
  const [selection, select] = useState<string[]>([])
  const [deadline, confirm] = useState(0)
  const countdown = useCountdown(deadline),
    undo = useCountdown(day.undo?.until ?? 0)
  const [pref, setPref] = useState<Preferences>({ folded: day.folded, expanded: day.expanded })
  const pendingPreference = useRef(0)
  useLayoutEffect(() => {
    if (!pendingPreference.current) setPref({ folded: day.folded, expanded: day.expanded })
  }, [day.folded, day.expanded])
  const [limit, setLimit] = useState(5)
  const [busy, setBusy] = useState(''),
    [message, notify] = useState(''),
    [error, warn] = useState('')
  const [retry, setRetry] = useState(false),
    [review, setReview] = useState(false)
  const [conflict, setConflict] = useState<string[]>([])
  const [expanded, expand] = useState(false),
    [expired, expire] = useState(false)
  const [path, showPath] = useState(false),
    [help, showHelp] = useState(false)
  const [backup, setBackup] = useState('')
  const top = useRef<HTMLInputElement>(null),
    inline = useRef<HTMLInputElement>(null)
  const titles = useRef(new Map<string, HTMLButtonElement>()),
    anchor = useRef('')
  const click = useRef<ReturnType<typeof setTimeout> | undefined>(undefined)
  const alive = useRef(true),
    running = useRef(false),
    queue = useRef<Command[]>([])
  const base = useRef(day),
    focus = useRef(''),
    revision = useRef(0)
  const { main, completed, progress } = project(day.rows)
  const shown = completed.slice(0, limit)
  const visible = visibleRows([...main, ...(pref.expanded ? shown : [])], pref.folded)
  const ids = visible.map((r) => r.id)
  const locked = !!day.readOnly || !!busy || retry || review || !!conflict.length
  const clearSelection = () => {
    select([])
    anchor.current = ''
    confirm(0)
  }
  useEffect(() => {
    alive.current = true
    return () => {
      alive.current = false
      clearTimeout(click.current)
    }
  }, [])
  useLayoutEffect(() => {
    if (day.migrationError) {
      expand(false)
      expire(false)
    }
    if (day.version !== base.current.version) {
      // 只有昨日解析状态改变时，保留今日输入及既有冲突。排队或失败的命令不能换版本重放。
      const previous = base.current
      if (
        (day.migrationError || previous.migrationError) &&
        day.todayVersion && day.todayVersion === previous.todayVersion &&
        day.readOnly === previous.readOnly && !day.recovery && !previous.recovery &&
        !queue.current.length
      ) {
        base.current = day
        return
      }
      clearTimeout(click.current)
      const drafts = [
        editor?.value,
        value,
        ...queue.current.map((cmd) => ('title' in cmd ? cmd.title : '')),
      ].filter((s): s is string => !!s)
      if (drafts.length || editor) {
        setConflict(drafts.length ? drafts : ['空白草稿'])
        warn('日记已在外部更新，本次修改未保存')
      } else if (base.current.undo) warn('日记已在外部修改，无法撤销')
      if (expanded && !day.migrationError) expire(true)
      clearSelection()
      queue.current = []
      setRetry(false)
      edit(undefined)
      setValue('')
      notify('')
      base.current = day
    }
  }, [day])
  useLayoutEffect(() => {
    if (editor) {
      inline.current?.focus()
      inline.current?.select()
    }
  }, [editor?.id, editor?.child])
  useLayoutEffect(() => {
    if (focus.current) {
      ;(titles.current.get(focus.current) ?? top.current)?.focus()
      focus.current = ''
    }
  })
  useEffect(() => {
    if (!message) return
    const timer = setTimeout(() => notify(''), 3500)
    return () => clearTimeout(timer)
  }, [message])
  function preferences(next: Preferences) {
    const old = pref,
      n = ++revision.current
    setPref(next)
    confirm(0)
    const active = visibleRows([...main, ...(next.expanded ? shown : [])], next.folded).map((r) => r.id)
    select(selection.filter((id) => active.includes(id)))
    if (!active.includes(anchor.current)) anchor.current = ''
    if (editor && !active.includes(editor.id)) edit(undefined)
    pendingPreference.current = n
    void client.preferences(day.scope, next).catch((e) => {
      if (n === revision.current) {
        setPref(old)
        warn(describe(e))
      }
    }).finally(() => {
      if (pendingPreference.current === n) pendingPreference.current = 0
    })
  }
  function fold(id: string) {
    preferences({ ...pref, folded: toggle(pref.folded, id) })
  }
  function start(row: Row, child = false) {
    clearTimeout(click.current)
    if (locked) return
    clearSelection()
    warn('')
    if (child && pref.folded.includes(row.id)) fold(row.id)
    edit({ id: row.id, child, value: child ? '' : row.title })
  }
  function cancel() {
    focus.current = editor?.id ?? ''
    edit(undefined)
    warn('')
  }
  function choose(e: MouseEvent, id: string) {
    if (!e.ctrlKey && !e.metaKey && !e.shiftKey) return
    e.stopPropagation()
    e.preventDefault()
    clearTimeout(click.current)
    if (locked || editor) return
    confirm(0)
    const a = ids.indexOf(anchor.current),
      b = ids.indexOf(id)
    if (e.shiftKey && a >= 0) {
      const range = ids.slice(Math.min(a, b), Math.max(a, b) + 1)
      select(e.metaKey || e.ctrlKey ? [...new Set([...selection, ...range])] : range)
    } else {
      anchor.current = id
      select(e.shiftKey ? [id] : toggle(selection, id))
    }
  }
  async function drain() {
    if (running.current) return
    running.current = true
    setRetry(false)
    warn('')
    notify('')
    setBackup('')
    try {
      while (queue.current.length) {
        const command = queue.current[0],
          before = base.current
        setBusy('正在保存' + ('title' in command ? '「' + command.title + '」' : '…'))
        const result = await client.execute(before.scope, before.version, command, setBusy)
        if (!alive.current) {
          void reload()
          return
        }
        if (result.day.scope !== before.scope) {
          void reload()
          return
        }
        if (queue.current[0] !== command) {
          void reload()
          return
        }
        base.current = result.day
        replace(result.day)
        if (result.problem) {
          warn(result.message || '保存结果待核对')
          if (result.problem === 'retry') {
            setRetry(true)
            return
          }
          if (result.problem === 'conflict') {
            if (command.type === 'migrate') expire(true)
            else setConflict(queue.current.flatMap((c) => ('title' in c ? [c.title] : [])))
          }
          setReview(result.problem === 'review')
          queue.current = []
          clearSelection()
          edit(undefined)
          return
        }
        queue.current.shift()
        clearSelection()
        if (command.type === 'migrate' || command.type === 'ignore' || command.type === 'recover')
          expand(false)
        if (command.type === 'rename' || (command.type === 'add' && command.parent)) {
          focus.current = command.type === 'rename' ? command.id : command.parent!
          edit(undefined)
        } else if (
          command.type === 'delete' ||
          command.type === 'toggle' ||
          command.type === 'complete'
        ) {
          const id = command.type === 'toggle' ? command.id : command.ids[0]
          const after = project(result.day.rows)
          const list = visibleRows(
            [...after.main, ...(pref.expanded ? after.completed.slice(0, limit) : [])],
            pref.folded,
          )
          focus.current = list[Math.max(0, Math.min(ids.indexOf(id), list.length - 1))]?.id ?? 'top'
        }
        notify(result.message ?? '')
        setBackup(result.backup ?? '')
      }
    } catch (e) {
      warn('保存结果待核对 · ' + describe(e))
      setReview(true)
      setConflict(queue.current.flatMap((c) => ('title' in c ? [c.title] : [])))
      queue.current = []
    } finally {
      running.current = false
      setBusy('')
    }
  }
  function send(command: Command) {
    if (running.current || retry || review || conflict.length) return
    queue.current.push(command)
    void drain()
  }
  const canAdd =
    !day.readOnly &&
    !editor &&
    !review &&
    !retry &&
    !conflict.length &&
    (!busy || queue.current.every((c) => c.type === 'add' && !c.parent))
  function submit() {
    if (!value.trim() || !canAdd) return
    queue.current.push({ type: 'add', title: value.trim(), group })
    setValue('')
    setGroup(false)
    top.current?.focus()
    void drain()
  }
  function saveInline() {
    if (!editor || locked) return
    const title = editor.value.trim()
    if (!title) {
      warn('名称不能为空')
      return
    }
    send(
      editor.child
        ? { type: 'add', parent: editor.id, title, group: false }
        : { type: 'rename', id: editor.id, title },
    )
  }
  function textEditor() {
    return (
      <div className="line edit">
        <input
          ref={inline}
          id="inline"
          aria-label={editor?.child ? '子任务标题' : '编辑标题'}
          placeholder="添加子任务"
          readOnly={locked}
          value={editor?.value ?? ''}
          onChange={(e) => {
            warn('')
            edit({ ...editor!, value: e.target.value })
          }}
          onPaste={paste}
          onKeyDown={(e) => {
            if (composing(e) || locked) return
            if (e.key === 'Escape') cancel()
            if (e.key === 'Enter') saveInline()
          }}
        />
        <button title="保存" className="icon blue" disabled={locked} onClick={saveInline}>
          <Icon name="enter" />
        </button>
        <button title="放弃编辑" className="icon" disabled={locked} onClick={cancel}>
          <Icon name="close" />
        </button>
      </div>
    )
  }
  function paste(e: React.ClipboardEvent) {
    if (/[\r\n]/.test(e.clipboardData.getData('text'))) {
      e.preventDefault()
      warn('请粘贴单行标题')
    }
  }
  function renderRow(row: Row, depth = 0): React.ReactNode {
    const { id, title, children, done } = row,
      isGroup = done === undefined
    const folded = pref.folded.includes(id),
      p = progress.get(id)!
    const active = editor?.id === id,
      selected = selection.includes(id)
    function keyboard(e: KeyboardEvent) {
      if (composing(e)) return
      const index = ids.indexOf(id)
      switch (e.key) {
        case 'ArrowDown':
        case 'ArrowUp':
          titles.current.get(ids[index + (e.key === 'ArrowDown' ? 1 : -1)])?.focus()
          break
        case 'ArrowLeft':
        case 'ArrowRight':
          if (children.length && folded === (e.key === 'ArrowRight')) fold(id)
          break
        case 'Enter':
          start(row, e.metaKey || e.ctrlKey)
          break
        case ' ':
          if (isGroup) fold(id)
          else if (!locked && !editor) send({ type: 'toggle', id, done: !done })
          break
        case 'Escape':
          clearSelection()
          break
        default:
          return
      }
      e.preventDefault()
    }
    return (
      <div className={'branch' + (isGroup ? ' group' : '')} key={id}>
        <div
          className={
            'row' + (selected ? ' selected' : '') + (done ? ' done' : '') + (active ? ' editing' : '')
          }
          onClickCapture={(e) => {
            if (!(e.target instanceof HTMLInputElement)) choose(e, id)
          }}
        >
          {children.length ? (
            <button
              className="icon arrow"
              aria-expanded={!folded}
              title={(folded ? '展开' : '折叠') + title}
              onClick={() => fold(id)}
            >
              <Icon name={folded ? 'right' : 'down'} size={14} />
            </button>
          ) : (
            <span className="arrow" />
          )}
          {isGroup ? (
            <Icon name="folder" />
          ) : (
            <button
              className="box"
              role="checkbox"
              aria-checked={done}
              aria-label={title}
              disabled={locked || !!editor}
              onClick={() => send({ type: 'toggle', id, done: !done })}
            >
              {done && <Icon name="check" size={14} />}
            </button>
          )}
          {active && !editor.child ? (
            textEditor()
          ) : (
            <>
              <button
                ref={(el) => {
                  if (el) titles.current.set(id, el)
                  else titles.current.delete(id)
                }}
                className="title"
                aria-pressed={selected}
                onKeyDown={keyboard}
                onDoubleClick={() => start(row)}
                onClick={(e) => {
                  if (!isGroup || !children.length) return
                  clearTimeout(click.current)
                  if (e.detail < 2) click.current = setTimeout(() => fold(id), 300)
                }}
              >
                {title}
              </button>
              {!isGroup && p.total > 0 && (
                <small className="fraction">
                  {p.done}/{p.total}
                </small>
              )}
              {selected && <Icon name="check" size={15} />}
              <div className="rowTools">
                <button
                  className="icon"
                  title={'给' + title + '添加子任务'}
                  disabled={locked || !!editor}
                  onClick={() => start(row, true)}
                >
                  <Icon name="add" size={17} />
                </button>
                <button
                  className="icon remove"
                  title={'删除' + title}
                  disabled={locked || !!editor}
                  onClick={() => send({ type: 'delete', ids: [id] })}
                >
                  <Icon name="clear" size={16} />
                </button>
              </div>
            </>
          )}
        </div>
        {!folded && (children.length > 0 || (active && editor.child)) && (
          <div className={depth < 5 ? 'children' : 'deep'}>
            {children.map((c) => renderRow(c, depth + 1))}
            {active && editor.child && (
              <div className="row childInput">
                <span className="arrow" />
                <Icon name="add" />
                {textEditor()}
              </div>
            )}
          </div>
        )}
      </div>
    )
  }
  const trees = targets(day.rows, selection),
    tasks = targets(day.rows, selection, true)
  return (
    <>
      <header>
        <h1>Today</h1>
        <span className="date">{shortDate(day.date, true)}</span>
        <button className="vault push" aria-expanded={path} onClick={() => showPath(!path)}>
          <Icon name="stack" size={16} />
          {basename(day.vault)} · {day.readOnly ? '只读' : '可写'}
          <Icon name="down" size={14} />
        </button>
      </header>
      {path && (
        <div className="filepath">
          {day.vault}/01-journal/daily/{day.date}.md
        </div>
      )}
      <div className="composer">
        <Icon name={group ? 'folder' : 'add'} size={21} />
        <input
          id="new"
          ref={top}
          value={value}
          aria-label="新增标题"
          disabled={!canAdd}
          placeholder={group ? '添加分组' : '添加今天的任务'}
          onChange={(e) => setValue(e.target.value)}
          onPaste={paste}
          onKeyDown={(e) => {
            if (composing(e)) return
            if (e.key === 'Escape') setValue('')
            if (e.key === 'Enter') submit()
          }}
        />
        <div className="segment">
          {['任务', '分组'].map((label, i) => (
            <button
              key={label}
              disabled={!canAdd}
              aria-pressed={group === !!i}
              onClick={() => {
                setGroup(!!i)
                top.current?.focus()
              }}
            >
              {label}
            </button>
          ))}
        </div>
        <button
          className="icon submit"
          title="添加"
          onClick={submit}
          disabled={!canAdd || !value.trim()}
        >
          <Icon name="enter" />
        </button>
      </div>
      {day.preferenceWarning && <div role="alert" className="alert">{day.preferenceWarning}</div>}
      {day.readOnly && (
        <div className="alert">
          <Icon name="warn" />
          {day.readOnly}
          <button className="link push" onClick={open}>
            前往设置
          </button>
        </div>
      )}
      <div role="status" className="notice">
        {busy || message}
      </div>
      {(error || conflict.length > 0 || review || retry) && (
        <div role="alert" className="alert wrap">
          {error}
          {retry && (
            <>
              <span>{queue.current.flatMap((c) => ('title' in c ? [c.title] : [])).join('、')}</span>
              <button className="link" onClick={() => void drain()}>
                重试保存
              </button>
              <button
                onClick={() => {
                  const cmd = queue.current[0]
                  if (cmd?.type === 'add' && !cmd.parent && !value) setValue(cmd.title)
                  queue.current = []
                  setRetry(false)
                  warn('')
                }}
              >
                取消
              </button>
            </>
          )}
          {review && (
            <button
              className="link"
              onClick={async () => {
                await reload()
                setReview(false)
                if (!conflict.length) warn('')
              }}
            >
              重新读取
            </button>
          )}
          {!!conflict.length && (
            <>
              <span>我的草稿 · {conflict.join('、')}</span>
              <span>最新内容见下方列表</span>
              <button
                className="link"
                onClick={() => {
                  setConflict([])
                  if (!review) warn('')
                }}
              >
                放弃旧草稿
              </button>
            </>
          )}
          {!retry && !review && !conflict.length && (
            <button className="icon push" title="关闭提示" onClick={() => warn('')}>
              <Icon name="close" />
            </button>
          )}
        </div>
      )}
      <div className="scroll outline">
        <Migration
          day={day}
          expanded={expanded}
          expand={expand}
          expired={expired}
          check={async () => {
            await reload()
            expire(false)
            if (!conflict.length && !review && !retry) warn('')
          }}
          disabled={locked || !!editor}
          authorized={authorized && !busy && !review && !retry && !conflict.length}
          send={send}
        />
        {backup && <div className="filepath">备份位置 · {backup}</div>}
        {!main.length && (!day.readOnly || completed.length > 0) && (
          <div className="center">
            <Icon name="today" size={32} />
            {completed.length ? '今天的任务已全部完成' : '今天还没有任务，在上方输入后按回车'}
          </div>
        )}
        {main.map((r) => renderRow(r))}
        {!!completed.length && (
          <section className="completed">
            <div className="line wrap">
              <button
                className="line"
                aria-expanded={pref.expanded}
                aria-label={'已完成 ' + completed.length}
                onClick={() => {
                  preferences({ ...pref, expanded: !pref.expanded })
                  setLimit(5)
                }}
              >
                <Icon name={pref.expanded ? 'down' : 'right'} size={15} />
                已完成 <span>{completed.length}</span>
              </button>
              {pref.expanded && (
                <>
                  <small className="push">
                    已显示 {shown.length} / {completed.length}
                    {shown.length < completed.length &&
                      ` · 含尚未展示的 ${completed.length - shown.length} 项`}
                  </small>
                  <button
                    className="danger"
                    disabled={locked || !!editor}
                    onClick={() => send({ type: 'clear', ids: [] })}
                  >
                    清除全部 {completed.length} 项
                  </button>
                </>
              )}
            </div>
            {pref.expanded && (
              <>
                {shown.map((r) => renderRow(r))}
                {shown.length < completed.length && (
                  <button className="link more" onClick={() => setLimit(limit + 10)}>
                    显示更多
                  </button>
                )}
              </>
            )}
          </section>
        )}
      </div>
      {undo > 0 && day.undo && (
        <div className="bar">
          已删除 {day.undo.trees} 棵子树
          <button
            className="link push"
            disabled={locked || !!editor}
            onClick={() => send({ type: 'undo' })}
          >
            撤销（{undo} 秒）
          </button>
        </div>
      )}
      {selection.length ? (
        <div className="bar wrap">
          已选 {selection.length} 行{!tasks.length && <small>请选中任务，分组不会联动完成</small>}
          <button
            className="link push"
            disabled={!tasks.length || locked}
            onClick={() => send({ type: 'complete', ids: selection })}
          >
            标记完成
          </button>
          <button
            className="danger"
            disabled={locked}
            onClick={() => {
              if (Date.now() < deadline) send({ type: 'delete', ids: selection })
              else confirm(Date.now() + 3000)
            }}
          >
            {countdown ? `确认删除 ${trees.length} 棵子树（${countdown} 秒）` : '删除'}
          </button>
          <button onClick={clearSelection}>取消</button>
        </div>
      ) : (
        <footer>
          <button className="line" aria-expanded={help} onClick={() => showHelp(!help)}>
            <Icon name="keys" size={17} />
            快捷键
          </button>
          {help ? (
            <span>↑ ↓ 移动　空格 勾选　⌘ ↵ 新建子项　⌘ / Shift 多选</span>
          ) : (
            <span>双击编辑　·　↵ 保存　·　Esc 取消</span>
          )}
        </footer>
      )}
    </>
  )
}
