import { useState } from 'react'
import { App } from '../App'
import { Icon } from '../Icons'
import { sample, scenarios } from './sample'

export function Preview() {
  const [demo, setDemo] = useState(() => sample())
  const [epoch, setEpoch] = useState(0)
  const [menu, show] = useState(false)
  function reset(scene: (typeof scenarios)[number] = '今日计划') {
    setDemo(sample(scene))
    setEpoch((n) => n + 1)
    show(false)
  }
  return (
    <App
      key={epoch}
      client={demo.client}
      extras={
        <div className="demo">
          <button className="line" aria-expanded={menu} onClick={() => show(!menu)}>
            <Icon name="demo" size={16} />
            演示场景
          </button>
          <button className="icon" title="重置演示" onClick={() => reset()}>
            <Icon name="reset" size={16} />
          </button>
          {menu && (
            <>
              <div className="backdrop" onClick={() => show(false)} />
              <div
                className="menu"
                onKeyDown={(e) => {
                  if (e.key === 'Escape') show(false)
                }}
              >
                <strong>演示场景</strong>
                <small>仅使用虚构数据</small>
                {scenarios.map((s) => (
                  <button
                    key={s}
                    onClick={() => {
                      if (!demo.simulate(s)) reset(s)
                      show(false)
                    }}
                  >
                    {s}
                  </button>
                ))}
              </div>
            </>
          )}
        </div>
      }
    />
  )
}
