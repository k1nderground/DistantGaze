import assert from 'node:assert/strict'

// UI fixtures are injected only into the disposable Core origin. Never send
// synthetic GitHub writes to Core/GitHub, or capture requests/tokens in logs.
const parentGuard=js=>js(`(()=>{
 const controls=['.ssh .tabs [aria-selected=true]+button','.studioRail button:last-child','.toolStrip [aria-selected=true]+button'].map(s=>document.querySelector(s))
 if(!controls.every(b=>b?.disabled))return false
 controls.forEach(b=>b.click())
 return controls.every(b=>b.isConnected&&b.disabled)
})()`)
export async function githubLease({js,click,until}){
 const pane='.gitPane:not([hidden])'
 await until('A repository selected',()=>js(`!!document.querySelector('${pane} .gitSummary')`))
 await js(`(()=>{
 const fetchOriginal=window.fetch
 window.publishCalls=0
 window.fetch=async (url,options)=>{
  if(typeof url!=='string'||!url.startsWith('/api/v1/github/'))return fetchOriginal(url,options)
  if(url==='/api/v1/github/account')return Response.json({data:{connected:true,locked:false,revision:'demo-revision',login:'fixture',scopes:[],verifiedAt:'fixture'}})
  if(url==='/api/v1/github/workspace-publish'&&options.method==='POST'&&JSON.parse(options.body).name==='e11-receipt'){
   const request=JSON.parse(options.body);if(!request.sid||request.generation<1)throw Error('missing verified workspace provenance')
   window.publishCalls++
   await new Promise(resolve=>window.releasePublish=resolve)
   return Response.json({error:{code:'GITHUB_UNCERTAIN'}},{status:502})
  }
  throw Error('unexpected fixture route')
 }
 window.restoreFetch=()=>{window.fetch=fetchOriginal}
 })()`)
 try{
  await click(pane+' .gitToolbar button[popovertarget]')
  await js(`[...document.querySelectorAll('${pane} .gitToolbar .workMenu button')].find(b=>/remotes/i.test(b.textContent)).click();true`)
  const field=pane+' .githubFields input'
  await until('controlled GitHub repository form',()=>js(`document.querySelector('${pane} .githubPane b')?.textContent==='@fixture'`))
  await js(`(()=>{const n=document.querySelector('${field}');Object.getOwnPropertyDescriptor(HTMLInputElement.prototype,'value').set.call(n,'e11-receipt');n.dispatchEvent(new Event('input',{bubbles:true}))})()`)
  await js(`(()=>{const ask=window.confirm;try{window.confirm=m=>m.includes('fixture/e11-receipt')&&m.includes('private');document.querySelector('${pane} .githubFields button').click()}finally{window.confirm=ask}})()`)
  await until('publish held after dispatch',()=>js('window.publishCalls===1&&!!window.releasePublish'))
  assert.ok(await parentGuard(js))
  await js('window.releasePublish();true')
  await until('controlled uncertain outcome',()=>js("/Outcome unknown|Неизвестный результат/.test(document.querySelector('.githubPane .gitNotice')?.textContent||'')"))
  assert.equal(await js('window.publishCalls'),1)
  await click(pane+' .gitTabs button')
 }finally{await js('window.restoreFetch();true')}
}

async function keyboardClose({js,send,selector}){
 assert.ok(await js(`(()=>{const el=document.querySelector(${JSON.stringify(selector)});if(!el)return false;el.focus();return document.activeElement===el})()`))
 await send('Input.dispatchKeyEvent',{type:'keyDown',key:'Enter',code:'Enter',windowsVirtualKeyCode:13,nativeVirtualKeyCode:13,text:'\r',unmodifiedText:'\r'})
 await send('Input.dispatchKeyEvent',{type:'keyUp',key:'Enter',code:'Enter',windowsVirtualKeyCode:13,nativeVirtualKeyCode:13})
}
export async function problemsAndFocus({js,click,send,until,ssh,dir}){
 const path=dir+'/broken.json',original=ssh('cat -- '+path)
 await js(`document.querySelector('.fileRow[title$="/broken.json"]').dispatchEvent(new MouseEvent('dblclick',{bubbles:true}));true`)
 await until('built-in Monaco diagnostic',()=>js("document.querySelector('.work[data-page=editor] .bottomProblems .editorProblems button')?.textContent.includes('broken.json:')"))
 // Choose Problems by label rather than child index (PTY count can vary).
 await js("[...document.querySelectorAll('.console button[role=tab]')].find(b=>/^(Problems|Проблемы)$/.test(b.textContent)).click();true")
 await click('button[title="Ctrl/⌘ + Shift + P"]')
 await until('maximize terminal command',()=>js("!!document.querySelector('.commandPalette[open] [data-action=maximize-terminal]')"))
 await click('.commandPalette [data-action=maximize-terminal]')
 await until('Monaco actually hidden',()=>js("document.querySelector('.monaco-editor').getBoundingClientRect().width===0||document.querySelector('.inspector').offsetHeight===0||!document.querySelector('.inspector').offsetWidth"))
 const marker=await js("document.querySelector('.bottomProblems button').textContent")
 const match=/broken\.json:(\d+):(\d+)/.exec(marker)
 assert.ok(match)
 await click('.bottomProblems button')
 assert.ok(await js("document.activeElement.closest('.remoteEditor .monaco-editor')?.getBoundingClientRect().width>0"),'diagnostic click must synchronously focus Monaco')
 await send('Input.insertText',{text:'X'})
 const lines=original.split('\n'),line=Number(match[1])-1,col=Number(match[2])-1
 lines[line]=lines[line].slice(0,col)+'X'+lines[line].slice(col)
 await until('editor received the first character',()=>js("!!document.querySelector('.remoteEditor:not([hidden]) .editorCommands>button:first-child:enabled')"))
 await click('.remoteEditor .editorCommands>button:first-child')
 await until('exact bytes at diagnostic position',()=>ssh('cat -- '+path)===lines.join('\n'))
 const close='.editorTabs .active button+button:enabled'
 await until('save settled and clean',()=>js("document.querySelector('.editorTabs .active [role=tab]')?.textContent==='broken.json'&&!!document.querySelector('.editorTabs .active button+button:enabled')"))
 await keyboardClose({js,send,selector:close})
 await until('saved document actually closed',()=>js("document.querySelectorAll('.editorTabs [role=tab]').length===1"))
 await until('focus in neighboring document',()=>js("document.activeElement.matches('.editorTabs [role=tab]')"))
 await keyboardClose({js,send,selector:close})
 await until('last document focus fallback',()=>js("!document.querySelector('.editorTabs [role=tab]')&&document.activeElement.closest('.work')&&document.activeElement.offsetWidth>0"))
 await click('.studioRail button')
 await keyboardClose({js,send,selector:'.console span button+button'})
 await until('last terminal focus on plus',()=>js("document.activeElement===document.querySelector('.console .bar button:first-child')&&!document.querySelector('.console .xterm')"))
 // A deliberately requested fresh terminal is retained for the server-switch test.
 await click('.console .bar button:first-child')
 await until('replacement PTY ready',()=>js("!!document.querySelector('.console .xterm-rows')?.textContent.trim()"))
 await js("window.shellNode=document.querySelector('.console .xterm');true")
}

// Stop/start only the prearranged running fixture. Check its exact identity,
// never mutate a different container that takes over its name.
export async function dockerSibling({js,click,until,openMenu,menu,ssh}){
 const id=ssh("docker inspect --format '{{.Id}} {{.State.Running}}' dg-e11-exec").trim().split(' ')
 assert.match(id[0],/^[0-9a-f]{64}$/);assert.equal(id[1],'true')
 const pane='.dockerPane:not([hidden])'
 const row=`${pane} .containerLine:has([title="${id[0]}"])`
 const tab=n=>js(`[...document.querySelectorAll('.toolStrip [role=tab]')].filter(b=>b.textContent.startsWith('Docker'))[${n}].click();true`)
 const running=()=>ssh("docker inspect --format '{{.State.Running}}' "+id[0]).trim()==='true'
 const action=()=>js(`(()=>{const ask=window.confirm;try{window.confirm=m=>m.includes('dg-e11-exec')&&m.includes('${id[0]}');document.querySelector('${row}>div:last-child>button').click()}finally{window.confirm=ask}})()`)
 try{
  let previous=0
  for(const scale of [100,125,150]){
   await click('.studioRail button:nth-of-type(6)')
   const sel='.workspace .form label:nth-of-type(2) select'
   await until('scale selector',()=>js(`document.querySelector('${sel}')?.matches(':enabled')`))
   await js(`(()=>{const s=document.querySelector('${sel}');s.value='${scale}';s.dispatchEvent(new Event('change',{bubbles:true}))})()`)
   await until('requested scale',()=>js(`document.documentElement.style.fontSize==='${scale}%'`))
   await click('.workspace > button')
   previous=await until('Exec cell grows',()=>js(`(()=>{const h=document.querySelector('${pane} .execHost .xterm-rows>div')?.getBoundingClientRect().height||0;return h>${previous}&&h})()`))
  }
  await click(pane+' fieldset>.bar button:first-child')
  await openMenu();await click(menu+' button:nth-child(2)')
  await until('second independent Docker inventory',()=>js(`!!document.querySelector('${row} .containerName:enabled')`))
  await js(`(()=>{
   const send=WebSocket.prototype.send
   window.dockerStops=0
   WebSocket.prototype.send=function(data){
    let req;try{req=typeof data==='string'&&JSON.parse(data).request}catch{}
    if(req?.action==='docker'&&req.docker?.op==='stop'&&req.docker.resource==='${id[0]}'){
     window.dockerStops++
     const onMessage=this.onmessage,onClose=this.onclose,queue=[]
     this.onmessage=e=>{if(typeof e.data==='string'&&('data' in JSON.parse(e.data)||'error' in JSON.parse(e.data)))queue.push(()=>onMessage.call(this,e));else onMessage.call(this,e)}
     this.onclose=e=>queue.push(()=>onClose.call(this,e))
     window.releaseStop=()=>{this.onmessage=onMessage;this.onclose=onClose;queue.forEach(fn=>fn())}
    }
    return send.call(this,data)
   }
   window.restoreDocker=()=>{WebSocket.prototype.send=send}
  })()`)
  await action();await until('actual container stopped',()=>!running())
  assert.ok(await parentGuard(js))
  await js('window.releaseStop();true')
  await until('second command settled',()=>js(`!!document.querySelector('${row} .containerName:enabled')`))
  assert.equal(await js('window.dockerStops'),1)
  await tab(0)
  await until('first inventory sees exact stopped container',()=>js(`document.querySelector('${row} .dgStatus')?.textContent.includes('exited')`))
  await action();await until('container running again',running)
  await tab(1)
  await until('second inventory sees restart',()=>js(`document.querySelector('${row} .dgStatus')?.textContent.includes('running')`))
 }finally{
  await js('window.restoreDocker?.();true')
  if(!running())ssh('docker start '+id[0])
 }
}
export async function reconnectNoReplay({send,js,until,name,shellPids,beforeShells,connectAgain}){
 // Only the active generated fixture profile. Clear the first PTY explicitly,
 // issue Open Terminal Here once and count only process-start request types.
 await keyboardClose({js,send,selector:'.work .console span button+button'})
 await until('previous PTY ended',()=>shellPids()===beforeShells)
 await until('Explorer transfer and refresh settled',()=>js("[...document.querySelectorAll('.work')].some(w=>w.offsetWidth&&w.querySelector('[data-actions=explorer]:enabled'))"))
 await js(`(()=>{
  const original=WebSocket.prototype.send;window.intentStarts=0
  WebSocket.prototype.send=function(data){let q;try{q=typeof data==='string'&&JSON.parse(data).request}catch{}
   if(q?.action==='terminal'||q?.action==='docker-exec')window.intentStarts++
   return original.call(this,data)}
  const w=[...document.querySelectorAll('.work')].find(x=>x.offsetWidth)
  w.querySelector('[data-actions=explorer]').click()
 })()`)
 await until('explicit terminal action',()=>js("!!document.querySelector('.popup button:enabled')"))
 await js("document.querySelector('.popup button').click();true")
 await until('one actual shell opened',()=>js("window.intentStarts===1&&!!document.querySelector('.work .console .xterm-rows')?.textContent.trim()"))
 await until('actual new SSH shell PID',()=>shellPids()!==beforeShells)
 await js(`(async()=>{
  const read=async p=>(await (await fetch('/api/v1/'+p)).json()).data
  const profiles=(await read('profiles')).items
  const p=profiles.find(p=>p.name===${JSON.stringify(name)}&&p.username==='dg_e08_alice'&&p.host==='127.0.0.1')
  const s=(await read('connections')).items.find(s=>s.profileId===p.id)
  const {csrf}=await read('auth/session')
  const r=await fetch('/api/v1/connections/'+s.sid+'/disconnect',{method:'POST',headers:{'Content-Type':'application/json','X-CSRF-Token':csrf,'Idempotency-Key':crypto.randomUUID()},body:'{}'})
  return r.ok
 })()`).then(value=>assert.equal(value,true))
 await until('no-doc workspace ended; receipt is not exposed offline',()=>js(`!document.querySelector('.work .console .xterm')&&document.querySelector('.selectedServer')?.textContent.includes(${JSON.stringify(name)})&&!document.querySelector('.mutationReceipt')`))
 await js('new Promise(resolve=>setTimeout(resolve,2700))')
 assert.equal(await js("document.querySelectorAll('.mutationReceipt').length"),0)
 assert.ok(await connectAgain())
 await until('explicit reconnect created fresh workspace',()=>js(`document.querySelector('.ssh .tabs [aria-selected=true]')?.textContent.startsWith(${JSON.stringify(name+' ·')})&&[...document.querySelectorAll('.work')].some(w=>w.offsetWidth&&(w.querySelector('.nativeUpload:enabled')||w.querySelector('.snapshotBanner')))`))
 await js("document.querySelector('.work .snapshotBanner button')?.click();true")
 await until('restored workspace ready',()=>js("[...document.querySelectorAll('.work')].some(w=>w.offsetWidth&&w.querySelector('.nativeUpload:enabled'))"))
 await js('new Promise(resolve=>setTimeout(resolve,2700))')
 assert.equal(await js('window.intentStarts'),1)
 assert.equal(shellPids(),beforeShells)
 await until('durable confirmed Git result on same verified reconnect',()=>js("[...document.querySelectorAll('.mutationReceipt [role=status]')].some(r=>/Git · (Stage|Добавление в индекс)/.test(r.textContent))"))
 await js("document.querySelector('.mutationReceipt summary').click();true")
}
// Install the same observer before positive and negative checks. Browser Start
// is encoded as q.mode, not q.browser.op.
const startObserver=`(()=>{const original=WebSocket.prototype.send;window.remoteStarts=0;window.savedTerminal=false;WebSocket.prototype.send=function(frame){let q;try{q=typeof frame==='string'&&JSON.parse(frame).request}catch{}
 if(q&&(q.action==='terminal'||q.action==='docker-exec'||(q.action==='browser'&&q.mode==='start')))window.remoteStarts++
 if(q?.action==='save'&&q.layout?.terminals?.length){const old=this.onmessage;this.onmessage=e=>{let msg;try{msg=JSON.parse(e.data)}catch{};if(msg?.data?.revision)window.savedTerminal=true;return old.call(this,e)}}
 return original.call(this,frame)}})()`
export async function closeNeighbor({send,js,until,name,shellPids,beforeShells,starts}){
 const active='.ssh>fieldset>.panelContents>div:not([hidden])>.work'
 const select=label=>js(`[...document.querySelectorAll('.ssh .tabs [role=tab]')].find(b=>b.textContent.startsWith(${JSON.stringify(label+' ·')})).click();true`)
 const sessions=()=>js("(async()=>{const r=await fetch('/api/v1/connections');return (await r.json()).data.items.map(v=>[v.profileId,v.sid,v.generation,v.state])})()")
 const before=await sessions()
 assert.equal(before.length,2)
 await js(startObserver)
 const initialStarts=starts()
 await select(name+'-second')
 await until('second workspace active',()=>js(`document.querySelector('${active} .startTerm')?.offsetWidth>0`))
 // Explicitly choose ordinary shell rather than interactive adapter consent.
 await js(`document.querySelector('${active} .console .bar button[popovertarget]').click();true`)
 await js(`(()=>{const m=document.querySelector('${active} .console select');m.value='';m.dispatchEvent(new Event('change',{bubbles:true}));m.closest('.workMenu').hidePopover()})()`)
 await js(`document.querySelector('${active} .startTerm').click();true`)
 await until('positive process-start observer',()=>starts()===initialStarts+1)
 assert.equal(await js('window.remoteStarts'),1)
 await until('second real terminal present',()=>shellPids()!==beforeShells)
 await until('second populated snapshot persisted',()=>js("window.savedTerminal"))
 await select(name)
 await until('first active server',()=>js(`document.querySelector('.ssh .tabs [aria-selected=true]')?.textContent.startsWith(${JSON.stringify(name+' ·')})`))
 await js(`(()=>{const ask=window.confirm;try{window.confirm=m=>m.startsWith(${JSON.stringify(name+' ·')});document.querySelector('.ssh .tabs [aria-selected=true]+button').click()}finally{window.confirm=ask}})()`)
 await until('confirmed close selects live neighbor',()=>js(`document.querySelectorAll('.ssh .tabs [role=tab]').length===1&&document.querySelector('.ssh .tabs [aria-selected=true]')?.textContent.startsWith(${JSON.stringify(name+'-second')})`))
 const remaining=await sessions()
 assert.equal(remaining.length,1);assert.deepEqual(remaining,before.filter(v=>v[0]===remaining[0][0]))
 const observedStarts=starts()
 await send('Page.reload',{ignoreCache:true})
 await until('neighbor restored after reload',async()=>{try{return await js(`document.querySelector('.ssh .tabs [aria-selected=true]')?.textContent.startsWith(${JSON.stringify(name+'-second')})&&!!document.querySelector('.snapshotBanner')`)}catch{return false}})
 await js("document.querySelector('.snapshotBanner button').click();true")
 await until('populated terminal descriptor restored without launch',()=>js("!!document.querySelector('.pendingTerminals button')"))
 await until('previous renderer shell ended',()=>shellPids()===beforeShells)
 await js('new Promise(resolve=>setTimeout(resolve,2800))')
 assert.deepEqual(await sessions(),remaining)
 assert.equal(starts(),observedStarts,'no automatic terminal, Docker Exec or browser requests across reload')
 assert.equal(await js("document.querySelectorAll('.xterm,.remoteChrome canvas,.mutationReceipt').length"),0)
 assert.equal(shellPids(),beforeShells)
}

// Requires the explicitly prepared OpenSSH fixture's /bin/bash adapter.
// Forward the actual CWD request; delay its response and deliver a controlled
// negative result to reproduce the race with a user moving to Explorer.
export async function delayedCwdFallback({send,js,click,until}){
 const activeTerm='.console .shells > div:not([hidden]) .xterm'
 await click('.console button[popovertarget]')
 await until('Bash mode available',()=>js("!!document.querySelector('.console select option[value=bash]')"))
 await js("(()=>{const m=document.querySelector('.console select');m.value='bash';m.dispatchEvent(new Event('change',{bubbles:true}));m.closest('.workMenu').hidePopover()})()")
 await js("(()=>{const ask=window.confirm;try{window.confirm=m=>/Bash integration|интеграцию Bash/.test(m);document.querySelector('.console .bar button:first-child').click()}finally{window.confirm=ask}})()")
 await until('explicit Bash PTY ready',()=>js(`document.querySelectorAll('.console .xterm').length===2&&!!document.querySelector('${activeTerm} .xterm-rows')?.textContent.trim()`))
 await js(`(()=>{
  const send=WebSocket.prototype.send;window.cwdCalls=0;window.extraStarts=0
  WebSocket.prototype.send=function(data){
   let msg;try{msg=typeof data==='string'&&JSON.parse(data)}catch{}
   if(msg?.request?.action==='terminal')window.extraStarts++
   if(msg?.action==='cwd'){
    window.cwdCalls++
    const onMessage=this.onmessage
    this.onmessage=e=>{
     let result;try{result=typeof e.data==='string'&&JSON.parse(e.data)}catch{}
     if(result?.type==='cwd'){
      window.releaseCwd=()=>{this.onmessage=onMessage;onMessage.call(this,{data:JSON.stringify({type:'cwd',changed:false})})}
     }else onMessage.call(this,e)
    }
   }
   return send.call(this,data)
  }
  window.restoreCwd=()=>{WebSocket.prototype.send=send}
 })()`)
 try{
  await click('[data-actions=explorer]')
  await until('Open Terminal Here visible',()=>js("!!document.querySelector('.popup button:enabled')"))
  await click('.popup button')
  await until('CWD response held',()=>js('window.cwdCalls===1&&!!window.releaseCwd'))
  await js("document.querySelector('.explorerPane .bar input').focus();true")
  await js('window.releaseCwd();true')
  await until('explicit fallback offer without focus theft',()=>js("document.activeElement.matches('.explorerPane .bar input')&&!!document.querySelector('.console .pendingTerminals small')"))
  assert.equal(await js('window.extraStarts'),0)
  assert.equal(await js("document.querySelectorAll('.console .xterm').length"),2)
  await click('.console .pendingTerminals button')
  await until('explicit acceptance opens exactly one shell',()=>js('window.extraStarts===1'))
  await until('three real PTYs',()=>js("document.querySelectorAll('.console .xterm').length===3"))
  for(let n=2;n>=1;n--){
   await keyboardClose({js,send,selector:'.console [role=tab][aria-selected=true]+button'})
   await until('explicit extra shell closed',()=>js(`document.querySelectorAll('.console .xterm').length===${n}`))
  await until('focus on selected remaining terminal',()=>js("document.activeElement.matches('.console [role=tab][aria-selected=true]')"))
  }
  assert.ok(await js("window.shellNode.isConnected"))
 }finally{
  await js("window.restoreCwd();document.querySelector('.console button[popovertarget]').click();true")
  await js("(()=>{const m=document.querySelector('.console select');m.value='';m.dispatchEvent(new Event('change',{bubbles:true}));m.closest('.workMenu').hidePopover()})()")
 }
}

// Opt-in real Python language server, never a renderer mock. Exercise native
// Monaco F12 in the same model so a resize/tab-change cannot hide a stale
// registered-opener visibility closure.
export async function sameFileDefinition({send,js,click,until,dir}){
 await js("document.querySelector('.fileRow[title$=\"/samefile.py\"]').dispatchEvent(new MouseEvent('dblclick',{bubbles:true}));true")
 await until('same file opened',()=>js("document.querySelector('.editorTabs [aria-selected=true]')?.textContent==='samefile.py'"))
 await js(`(()=>{
  const ask=window.confirm,enter=window.prompt
  try{
   window.prompt=()=>${JSON.stringify(dir)}
   window.confirm=m=>m.includes(${JSON.stringify(dir)})&&/language server|серверу языка/i.test(m)
   ;[...document.querySelectorAll('.lspTools button')].find(b=>/Connect LSP|Подключить LSP/.test(b.textContent)).click()
  }finally{window.confirm=ask;window.prompt=enter}
 })()`)
 await until('real Python LSP ready',()=>js("document.querySelector('.lspTools span')?.textContent.startsWith('Remote LSP ·')"))
 const point=await until('reference glyph measured',()=>js(`(()=>{
  const line=[...document.querySelectorAll('.remoteEditor .view-line')].find(e=>e.textContent.includes('value')&&e.textContent.includes('e11_target'));if(!line)return false
  const walker=document.createTreeWalker(line,NodeFilter.SHOW_TEXT)
  while(walker.nextNode()){const n=walker.currentNode,i=n.textContent.indexOf('e11_target');if(i<0)continue;const range=new Range();range.setStart(n,i+2);range.setEnd(n,i+3);const b=range.getBoundingClientRect();return {x:b.x+b.width/2,y:b.y+b.height/2}}
  return false
 })()`))
 for(const type of ['mousePressed','mouseReleased'])await send('Input.dispatchMouseEvent',{type,button:'left',clickCount:1,...point})
 await until('reference cursor positioned',()=>js("document.querySelector('.editorStatus span:nth-of-type(2)')?.textContent.startsWith('4:')"))
 await send('Input.dispatchKeyEvent',{type:'keyDown',key:'F12',code:'F12',windowsVirtualKeyCode:123})
 await send('Input.dispatchKeyEvent',{type:'keyUp',key:'F12',code:'F12',windowsVirtualKeyCode:123})
 await until('native F12 same-file definition',()=>js("document.querySelector('.editorTabs [aria-selected=true]')?.textContent==='samefile.py'&&document.querySelector('.editorStatus span:nth-of-type(2)')?.textContent.startsWith('1:5')"))
 assert.ok(await js("document.activeElement.closest('.remoteEditor .monaco-editor')?.getBoundingClientRect().width>0"))
 await keyboardClose({js,send,selector:'.editorTabs .active button+button:enabled'})
 await until('Definition fixture closed without another model',()=>js("document.querySelectorAll('.editorTabs [role=tab]').length===1"))
 await click('.studioRail button')
}
