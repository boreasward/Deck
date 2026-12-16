import { useState } from 'react'
import { shortDate, type Day, type Command } from './client'
import { Icon } from './Icons'

type Props = {
  day: Day
  expanded: boolean
  expand: (v: boolean) => void
  expired: boolean
  check: () => Promise<void>
  disabled: boolean
  authorized: boolean
  send: (cmd: Command) => void
}
export function Migration({ day, expanded, expand, expired, check, disabled, authorized, send }: Props) {
  const [confirm, setConfirm] = useState('')
  const { recovery, candidates, migrationError } = day
  if (!recovery && migrationError) {
    return (
      <section className="migration" role="alert">
        <div className="line"><Icon name="warn" size={17} />昨日任务迁移已暂停</div>
        <div>{migrationError}</div>
        <div>修正昨日日记后将自动更新清单。</div>
      </section>
    )
  }
  if (!recovery && !candidates.length && !expired) return null
  const action =
    recovery &&
    {
      clean: `仅清理 ${shortDate(recovery.files[0].day)}`,
      manual: '我已人工处理，解除限制',
      finish: '确认结束迁移',
      cancel: '取消本次迁移',
    }[recovery.action]
  const token = recovery?.id + day.version
  return (
    <section className="migration">
      <div className="line wrap">
        <Icon name="history" size={17} />
        <span>
          {recovery
            ? '迁移尚未完成 · ' + recovery.files.map((f) => shortDate(f.day)).join(' → ')
            : `昨天还有 ${candidates.length} 项未完成`}
        </span>
        <button
          className="line push"
          aria-expanded={expanded}
          onClick={() => {
            expand(!expanded)
            setConfirm('')
          }}
        >
          {expanded ? '收起' : recovery ? '核对两篇日记' : '查看清单'}
          <Icon name={expanded ? 'down' : 'right'} size={14} />
        </button>
      </div>
      {expanded && (
        <div className="migrationBody">
          {expired ? (
            <>
              <p>日记已更新，请重新核对清单。</p>
              <button className="primary" onClick={() => void check()}>
                重新核对清单
              </button>
            </>
          ) : recovery ? (
            <>
              <p>{recovery.reason}</p>
              {recovery.files.map((file) => (
                <article key={file.day}>
                  <strong>{file.day}</strong>
                  <div>原文 · {file.original}</div>
                  <div>预期 · {file.expected}</div>
                  <div>当前 · {file.current}</div>
                  <code>{file.backup}</code>
                </article>
              ))}
              {confirm === token ? (
                <>
                  <p>
                    {recovery.action === 'manual'
                      ? '仅记录处理结果，保留备份，两篇日记不变。'
                      : `确认批次 ${recovery.id} 的操作「${action}」？`}
                  </p>
                  <div className="line">
                    <button onClick={() => setConfirm('')}>取消</button>
                    <button
                      className="primary"
                      disabled={!authorized}
                      onClick={() => send({ type: 'recover', id: recovery.id, action: recovery.action })}
                    >
                      确认
                    </button>
                  </div>
                </>
              ) : (
                <button className="primary" disabled={!authorized} onClick={() => setConfirm(token)}>
                  {action}
                </button>
              )}
            </>
          ) : (
            <>
              <strong>
                {shortDate(day.yesterday)} → {shortDate(day.date)}
              </strong>
              <ol>
                {candidates.map((title, i) => (
                  <li key={i}>{title}</li>
                ))}
              </ol>
              <p>
                将以上 {candidates.length} 项从昨天移到今天，已完成任务留在昨天。写入前会备份两篇日记。
              </p>
              <div className="line">
                <button disabled={disabled} className="push" onClick={() => send({ type: 'ignore' })}>
                  忽略
                </button>
                <button
                  disabled={disabled}
                  className="primary"
                  onClick={() => send({ type: 'migrate' })}
                >
                  迁移到今天
                </button>
              </div>
            </>
          )}
        </div>
      )}
    </section>
  )
}
