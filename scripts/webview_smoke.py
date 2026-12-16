"""Drive only an isolated Deck e2e process. Usage: python3 -I scripts/webview_smoke.py <evidence-dir> [--min].

<evidence-dir> holds DeckQA (go build -tags e2e) and mygo-automation, both built from the
project's MyGo version. Every run gets its own HOME, config, vault, fake hc, clock and
automation session; nothing outside <evidence-dir>/<session>/ is read or written.

A page in front is captured after two animation frames. WKWebView suspends them for a hidden
page, which is captured once its layout holds still and marked as a background shot: it shows
the page, not that the window was displayed in front.
"""
import json
import os
from pathlib import Path
import subprocess
import sys
import time
import uuid

root = Path(sys.argv[1]).resolve()
small = '--min' in sys.argv
session = 'deck' + uuid.uuid4().hex[:8]
area = root / session
area.mkdir(mode=0o700)
name = 'DeckQA-' + session
socket = Path(sys.argv[1]).absolute() / (session + '.sock')
# The plugin first binds a private sibling .maXXXXXXXXXX/s.
if len(str(socket.parent).encode()) + 17 >= 104:
    raise ValueError('Choose a shorter private evidence directory')
home = area / 'home'
config = home / 'Library/Application Support/Deck'
vault = area / '演示库'
daily = vault / '01-journal/daily'
for path in [daily, vault / '.obsidian', vault / 'templates', config]:
    path.mkdir(parents=True)
(vault / '.obsidian/daily-notes.json').write_text(json.dumps(dict(folder='01-journal/daily', format='YYYY-MM-DD', template='templates/day')))
(vault / 'templates/day.md').write_text('# {{date:YYYY-MM-DD}}\n## Herdr Todos\n')
date = area / 'date'
date.write_text('2026-12-16')
today = daily / '2026-12-16.md'
yesterday = daily / '2026-12-15.md'
today.write_text('''# 固定样本
## Herdr Todos
- 发布准备
  - [ ] 交付说明
    - [x] 核对版本号
    - [ ] 补安装步骤
  - [ ] 整理更新日志
  - [ ] 确认发布窗口
- 设计走查
  - [ ] 检查深色模式下的对比度
  - [ ] 整理访谈笔记，标出待跟进的问题
- [ ] 预约周五的演示会议
''')
yesterday.write_text('## Herdr Todos\n- 发布准备\n  - [ ] 整理发布说明\n- 验收\n  - 核对安装包\n    - [ ] 补签名记录\n- [x] 已完成的昨天\n')
hc = area / 'fake-hc'
hc.write_text('#!/bin/sh\nprintf \'%s\' \'{"terminals":[{"name":"校对","agent":"atlas","address":"t21","status":"blocked","state":"live","cwd":"~/demo/notes"}]}\'\n')
hc.chmod(0o700)
(config / 'settings.json').write_text(json.dumps(dict(version=1,vaultPath=str(vault),hcPath=str(hc),sqlitePath='',defaultID='',runtimes=[])))
env = dict(os.environ, HOME=str(home), CFFIXED_USER_HOME=str(home), TMPDIR=str(area)+'/', MYGO_AUTOMATION=str(socket), MYGO_AUTOMATION_SESSION=session, DECK_TEST_MIN='1' if small else '0', DECK_TEST_DATE=str(date))
for key in ['MYGO_DEV_URL','MYGO_DEV','MYGO_ENV','HC_TERMINAL_ID','HERDR_SOCKET']:
    env.pop(key,None)
log = (area/'app.log').open('w')
app = subprocess.Popen([root/'DeckQA'],env=env,stdout=log,stderr=log)
shots, steps = [], []
print(area,app.pid,flush=True)

def auto(*args,required=True,script=None):
    p=subprocess.run([root/'mygo-automation',*args],env=env,text=True,capture_output=True,timeout=10,input=script)
    if p.returncode:
        if required: raise RuntimeError((args,p.stderr.strip(),p.stdout.strip()))
        return None
    return p.stdout.strip()

def js(script): return auto('eval',script)

# The web view starts at about:blank and only then loads the app: wait for the real document
# before any promise that the first navigation would otherwise cut off.
def wait_page():
    end=time.monotonic()+8
    while True:
        state=auto('eval','location.protocol+"|"+document.readyState',required=False)
        if state=='mygo:|complete':break
        if app.poll() is not None or time.monotonic()>=end:raise RuntimeError('页面未加载：'+str(state))
        time.sleep(.05)
    js('document.title='+json.dumps(name)+';"ok"')

def wait(expr):
    return js('new Promise((ok,fail)=>{const end=Date.now()+4800;function test(){if('+expr+')return ok(true);if(Date.now()>end)return fail(Error(document.body.innerText.slice(0,700)));setTimeout(test,40)}test()})')

def text(value):wait('document.body.innerText.includes('+json.dumps(value)+')')

# A task row holds a checkbox whose aria-label repeats the title; buttons are the rest.
def button(label,partial=False):
    match='some(t=>(t||\'\').startsWith('+json.dumps(label)+'))' if partial else 'includes('+json.dumps(label)+')'
    return f'''[...document.querySelectorAll('button')].find(e=>e.getClientRects().length&&e.getAttribute('role')!=='checkbox'&&[e.title,e.innerText.trim(),e.getAttribute('aria-label')].{match})'''

def box(label):
    return f'''[...document.querySelectorAll('button[role=checkbox]')].find(e=>e.getAttribute('aria-label')==={json.dumps(label)})'''

def click(label,partial=False):
    el=button(label,partial);wait(f'({el})&&!({el}).disabled');js(f'({el}).click()')

# “正在保存「标题」” shows a title before its row does, and the row renders one frame
# before the saving state clears: wait for the row's own button, then for it to unlock.
def shown(label):
    wait('!!('+button(label)+')')
    wait('!document.querySelector("#inline")&&[...document.querySelectorAll("button.remove")].every(b=>!b.disabled)')

# A controlled input takes its value on the input event; let the page apply it before the key.
def enter(selector,value,key='Enter'):
    js(f'''(async()=>{{const e=document.querySelector('{selector}');e.focus();Object.getOwnPropertyDescriptor(HTMLInputElement.prototype,'value').set.call(e,{json.dumps(value)});e.dispatchEvent(new Event('input',{{bubbles:true}}));await new Promise(r=>setTimeout(r,40));e.dispatchEvent(new KeyboardEvent('keydown',{{bubbles:true,key:'{key}'}}));return e.value}})()''')

# WKWebView suspends animation frames for hidden documents. In front, a shot waits for two
# frames; in the background, for the fonts and for two layout samples taken in a row to agree.
CAPTURE='''new Promise(resolve=>{let n=0,frame,timer
function finish(){clearTimeout(timer);if(frame!==undefined)cancelAnimationFrame(frame);document.removeEventListener('visibilitychange',finish)
resolve(JSON.stringify({hidden:document.hidden,focus:document.hasFocus(),ready:document.readyState,fonts:document.fonts.status,frames:n,
layout:document.hidden?[...document.querySelectorAll('header,main,#new,#inline,.scroll,.line,.row,.railFoot')].map(e=>[e.offsetTop,e.offsetLeft,e.offsetWidth,e.offsetHeight]):null}))}
if(document.hidden)return finish()
document.addEventListener('visibilitychange',finish);timer=setTimeout(finish,1000)
frame=requestAnimationFrame(function next(){if(++n===2)finish();else frame=requestAnimationFrame(next)})})'''

def shot(label):
    wait('document.fonts.status==="loaded"')
    end,previous,state=time.monotonic()+5,None,None
    while time.monotonic()<end:
        state=json.loads(js(CAPTURE))
        if state['hidden']:
            if state['ready']=='complete' and state['fonts']=='loaded' and state==previous:break
        elif state['frames']==2:break
        previous,state=state,None
        time.sleep(.16)
    else:raise RuntimeError('截图等待超时，双帧或后台布局未稳定：'+json.dumps(previous,ensure_ascii=False))
    # A hidden or unfocused page is captured as it is. That shows the page, not that the
    # window was displayed in front, so the shot is marked in the log and in smoke.json.
    background=state['hidden'] or not state['focus']
    shots.append(label+'.png'+('（后台，未验证前台显示）' if background else ''))
    if background:print('background shot',label,'等待方式','stable-layout' if state['hidden'] else 'double-frame',flush=True)
    print('shot',auto('screenshot',str(area/(label+'.png'))),flush=True)

def quit_app():
    for item in ['Quit '+name,'退出'+name,'退出 '+name,'退出“'+name+'”']:
        if auto('menu',name,item,required=False) is not None:
            print('menu',name,item,'exit',app.wait(timeout=8),flush=True);break
    else:raise RuntimeError('未找到退出菜单')
    assert app.returncode==0

try:
    end=time.monotonic()+10
    while not socket.exists():
        if app.poll() is not None or time.monotonic()>=end:raise RuntimeError('启动失败')
        time.sleep(.05)
    print(auto('open'),auto('windows'),flush=True)
    wait_page()
    wait('!!document.querySelector("#new")');text('补安装步骤')
    assert js('document.querySelector("#new").disabled')=='true'
    # The isolated vault is itself named 演示库, so look for a label only the preview carries.
    assert js('document.body.innerText.includes("演示场景")')=='false'
    print('Window',js('[innerWidth,innerHeight,devicePixelRatio,location.origin]'),flush=True)
    js('document.documentElement.dataset.theme="light"');shot('first-launch-light')
    click('设置');text('允许 Deck 写入')
    # A long effective path must not split the label in front of it, nor widen the page.
    assert js('(()=>{const s=document.querySelector(".settings p .fixed");const r=document.createRange();r.selectNodeContents(s);return String(r.getClientRects().length)})()')=='1','“当前生效”被长路径挤成多行'
    assert js('String(document.documentElement.scrollWidth<=window.innerWidth)')=='true'
    shot('settings-light')
    click('允许 Deck 写入');text('撤销写入许可');click('Today')
    wait('!document.querySelector("#new").disabled');steps.append('只读启动 → 设置授权 → Today 可写')
    js('document.querySelector("#new").focus()');shot('today-light')
    js('document.documentElement.dataset.theme="dark"')
    if small:
        js('('+button('交付说明')+').dispatchEvent(new MouseEvent("click",{bubbles:true,metaKey:true}))')
        js('('+button('补安装步骤')+').dispatchEvent(new MouseEvent("click",{bubbles:true,shiftKey:true}))')
        # 交付说明 → its open child 补安装步骤: two rows.
        text('已选 2 行');shot('selection-dark');click('取消')
    else:
        click('查看清单');text('迁移到今天');shot('migration-dark');click('收起')
    js('document.documentElement.dataset.theme="light"')
    unique='服务端-'+session
    today.write_text(today.read_text()+'- [ ] '+unique+'\n')
    shown(unique);print('unique',unique,flush=True)
    click('给交付说明添加子任务');wait('document.activeElement.id==="inline"')
    enter('#inline','取消子项','Escape');wait('document.activeElement.innerText==="交付说明"')
    click('给交付说明添加子任务');enter('#inline','新增子项');shown('新增子项')
    js('('+button('新增子项')+').dispatchEvent(new MouseEvent("dblclick",{bubbles:true}))');wait('document.activeElement.id==="inline"');enter('#inline','改名子项');shown('改名子项')
    assert '改名子项' in today.read_text() and '取消子项' not in today.read_text()
    click('删除改名子项');text('已删除 1 棵子树');assert '改名子项' not in today.read_text()
    click('撤销（',partial=True);shown('改名子项');assert '[ ] 改名子项' in today.read_text()
    js('('+box('改名子项')+').click()');wait('!!('+button('已完成 2')+')')
    assert '[x] 改名子项' in today.read_text()
    steps.append('唯一值回读、子任务新增/Esc/改名、删除与撤销、勾选完成')
    daily.chmod(0o500)
    try:
        enter('#new','故障重试-'+session);text('重试保存');shot('save-failure');assert '故障重试' not in today.read_text()
    finally:daily.chmod(0o700)
    click('重试保存');shown('故障重试-'+session);assert today.read_text().count('故障重试-'+session)==1
    steps.append('保存失败保留输入，恢复后只提交一次')
    click('Agents');text('t21');shot('agents-light');hc.write_text('#!/bin/sh\nexit 2\n');text('非实时');shot('agents-offline');click('Today')
    enter('#new','断线计划');shown('断线计划');assert '断线计划' in today.read_text()
    hc.write_text('#!/bin/sh\nprintf \'%s\' \'{"terminals":[{"name":"恢复","agent":"nova","address":"t26","state":"live","status":"done"}]}\'\n')
    click('Agents');text('t26');assert js('document.body.innerText.includes("t21")')=='false';click('Today')
    steps.append('Agents 断线保留旧名单并标非实时，Today 仍可写，重连替换名单')
    click('查看清单');text('迁移到今天')
    # Feed the click through an already-running process so the external edit and the stale
    # confirm sit as close together as possible.
    pending=subprocess.Popen([root/'mygo-automation','eval','-'],env=env,stdin=subprocess.PIPE,stdout=subprocess.PIPE,stderr=subprocess.PIPE,text=True)
    yesterday.write_text(yesterday.read_text().replace('补签名记录','核实签名记录'))
    out,err=pending.communicate('('+button('迁移到今天')+').click()',timeout=10)
    assert pending.returncode==0,(out,err)
    text('重新核对清单');click('重新核对清单');text('核实签名记录');click('迁移到今天');text('已迁移 2 项')
    assert today.read_text().count('核实签名记录')==1 and '核实签名记录' not in yesterday.read_text() and '已完成的昨天' in yesterday.read_text()
    assert len(list((vault/'.tmp-backup/deck').glob('*/today.before')))==1
    steps.append('迁移冲突要求重新核对，核对后迁移并留备份')
    date.write_text('2026-12-17');text('12 月 17 日');text('今天还没有任务');assert (daily/'2026-12-17.md').exists()
    wait('!document.querySelector("#new").disabled');shot('new-day-light')
    steps.append('跨到次日重置为空列表并仍可写')
    quit_app();steps.append('菜单退出，退出码 0')
    (area/'smoke.json').write_text(json.dumps(dict(session=session,pid=app.pid,window='960x600' if small else '1200x800',steps=steps,shots=shots),ensure_ascii=False,indent=1))
    print('PASS',session,flush=True)
finally:
    if app.poll() is None:
        print('failure state',auto('eval','document.body?.innerText.slice(0,900)',required=False),flush=True)
        print('buttons',auto('eval','JSON.stringify([...document.querySelectorAll("button,input")].map(e=>[e.tagName,e.className,e.title,e.innerText?.trim().slice(0,16),e.getAttribute("aria-label"),e.getClientRects().length,e.value]))',required=False),flush=True)
        app.terminate()
        try: app.wait(timeout=5)
        except subprocess.TimeoutExpired:app.kill();app.wait()
    auto('close',required=False);log.close()
    logs=(area/'app.log').read_text();print('app log',logs[-550:],flush=True);assert 'panic:' not in logs
