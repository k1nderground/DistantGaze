// Disposable Core + loopback OpenSSH only. Chromium uses private CDP pipes.
import test from 'node:test'
import assert from 'node:assert/strict'
import {createHash,randomBytes,randomUUID} from 'node:crypto'
import {spawn,execFileSync} from 'node:child_process'
import {once} from 'node:events'
import {mkdtempSync,readFileSync,writeFileSync,rmSync,realpathSync} from 'node:fs'
import {fileURLToPath} from 'node:url'
import {join} from 'node:path'
import {setTimeout as sleep} from 'node:timers/promises'

const fixture=fileURLToPath(new URL('../../.dg-dev/e092',import.meta.url))
const sha=b=>createHash('sha256').update(b)
async function until(label,fn){
 for(let i=0;i<150;i++){
  const value=await fn()
  if(value)return value
  await sleep(150)
 }
 throw Error('Timed out: '+label)
}

function protocol(child){
 let id=0,sessionId,buffer='',remoteStarts=0
 const pending=new Map(),runtimeErrors=[]
 child.stdio[4].setEncoding('utf8').on('data',chunk=>{
  const frames=(buffer+chunk).split('\0')
  buffer=frames.pop()
  for(const frame of frames){
   const msg=JSON.parse(frame)
   if(msg.method==='Runtime.exceptionThrown'||msg.method==='Runtime.consoleAPICalled'&&msg.params.type==='error')runtimeErrors.push(msg.method)
   // Observe only process-start request types in this isolated Chromium. Never retain frames.
   if(msg.method==='Network.webSocketFrameSent'){
    let q;try{q=JSON.parse(msg.params.response.payloadData).request}catch{}
    if(q&&(q.action==='terminal'||q.action==='docker-exec'||(q.action==='browser'&&q.mode==='start')))remoteStarts++
   }
   pending.get(msg.id)?.(msg)
  }
 })
 child.once('exit',()=>{for(const respond of pending.values())respond({error:true})})
 function send(method,params={}){
  return new Promise((resolve,reject)=>{
   const key=++id
   const timeout=setTimeout(()=>finish({error:true}),30000)
   function finish(msg){
    clearTimeout(timeout);pending.delete(key)
    if(msg.error)reject(Error(method+' failed'))
    else resolve(msg.result)
   }
   pending.set(key,finish)
   child.stdio[3].write(JSON.stringify({id:key,method,params,sessionId})+'\0')
  })
 }
 return {send,runtimeErrors,starts:()=>remoteStarts,async attach(){
  const {targetId}=await send('Target.createTarget',{url:'about:blank'})
  sessionId=(await send('Target.attachToTarget',{targetId,flatten:true})).sessionId
 },async js(expression){
  const v=await send('Runtime.evaluate',{expression,awaitPromise:true,returnByValue:true})
  if(v.exceptionDetails)throw Error('Browser script failed')
  return v.result.value
 }}
}

// Executed only in the disposable local Core's authenticated origin.
async function connect({config,key,pins,count=0,reuse=false}){
 const {csrf}=(await (await fetch('/api/v1/auth/session')).json()).data
 async function api(path,body){
  const r=await fetch('/api/v1/'+path,{method:body?'POST':'GET',redirect:'error',
   headers:body?{'Content-Type':'application/json','X-CSRF-Token':csrf,'Idempotency-Key':crypto.randomUUID()}:{},body:JSON.stringify(body)})
  if(!r.ok)throw Error(path)
  return (await r.json()).data
 }
 const profiles=(await api('profiles')).items
 if(profiles.length!==count)throw Error('unexpected fixture profile count')
 const credential={key,password:'',passphrase:''}
 const p=reuse?profiles.find(p=>p.name===config.name&&p.username===config.username&&p.host===config.host&&p.port===config.port):await api('profiles',{config,remember:false,expectedRevision:0,credential})
 if(!p)throw Error('missing fixture profile')
 const {sid}=await api('profiles/'+p.id+'/connect',{expectedRevision:p.revision,credential})
 for(let i=0;i<100;i++){
  const v=await api('connections/'+sid)
  if(v.state==='awaitingHostKey'){
   if(!pins.includes(v.fingerprint))throw Error('wrong fixture')
   await api('connections/'+sid+'/host-key',{challengeId:v.challengeId,accept:true,fingerprint:v.fingerprint})
  }
  if(v.state==='ready')return pins.includes(v.fingerprint)
  if(v.state==='error')break
  await new Promise(resolve=>setTimeout(resolve,150))
 }
 return false
}

const redesign=process.env.DG_E11==='1'
test('E11 workspace and E09.2 palette focus and native input + file drag to OpenSSH',{skip:!redesign&&process.env.DG_E092!=='1',timeout:redesign?360000:120000},async t=>{
 const {DG_CHROMIUM,DG_CORE_URL,DG_SSH_PORT_ONE}=process.env
 if(!DG_CHROMIUM||!/^http:\/\/127\.0\.0\.1:\d+\/#[-_A-Za-z0-9]{43}$/.test(DG_CORE_URL))throw Error('Missing local Core or Chromium')
 const port=Number(DG_SSH_PORT_ONE)
 assert.ok(Number.isInteger(port)&&port>1024&&port<=65535)
 const username='dg_e08_alice',name='dg-'+randomUUID(),dir='/home/'+username+'/'+name
 const keyPath=join(fixture,'id_ed25519')
 assert.equal(realpathSync(keyPath),keyPath)
 const key=readFileSync(keyPath,'utf8')
 const [type,data]=readFileSync(join(fixture,'host.pub'),'utf8').trim().split(/\s+/)
 assert.equal(type,'ssh-ed25519')
 const pinFor=data=>'SHA256:'+sha(Buffer.from(data,'base64')).digest('base64').replace(/=+$/,'')
 const [coreType,coreData]=readFileSync(join(fixture,'core-host.pub'),'utf8').trim().split(/\s+/)
 assert.equal(coreType,'ecdsa-sha2-nistp256')
 // CLI prefers the pinned ED25519 key; Go SSH may negotiate pinned ECDSA.
 const pins=[pinFor(data),pinFor(coreData)]
 const tmp=mkdtempSync(join(fixture,'run-'))
 const known=join(tmp,'known_hosts')
 writeFileSync(known,'[127.0.0.1]:'+port+' '+type+' '+data+'\n')
 const ssh=cmd=>execFileSync('ssh',['-F','/dev/null','-p',String(port),'-i',keyPath,'-o','IdentityAgent=none','-o','IdentitiesOnly=yes','-o','BatchMode=yes','-o','StrictHostKeyChecking=yes','-o','GlobalKnownHostsFile=/dev/null','-o','UserKnownHostsFile='+known,username+'@127.0.0.1',cmd],{encoding:'utf8',timeout:5000})
 const shellPids=()=>ssh("ps -u dg_e08_alice -o pid=,tty=,comm= | awk '$2 ~ /^pts\\// && $3 ~ /^(ba|da|z)?sh$/ { print $1 }'").trim()
 const beforeShells=redesign?shellPids():''
 const files=process.env.DG_E092==='1'?['drop.bin','input.bin']:[]
 let created=false,child
 t.after(async()=>{
  try{
   if(child?.pid&&child.exitCode===null&&child.signalCode===null){
    const done=once(child,'exit')
    child.kill()
    const timer=setTimeout(()=>child.kill('SIGKILL'),3000)
    try{await done}finally{clearTimeout(timer)}
   }
  }finally{
   try{if(created)ssh((redesign?'rm -rf -- '+dir+'/.git '+dir+'/repo-b && ':'')+'rm -f -- '+[...files,'note.txt','broken.json','samefile.py'].map(f=>dir+'/'+f).join(' ')+' && rmdir -- '+dir)}
   finally{rmSync(tmp,{recursive:true,force:true})}
  }
 })
 ssh('mkdir -m 700 -- '+dir)
 created=true
 if(redesign)ssh("cd "+dir+" && git init -q --template= && git init -q --template= repo-b && echo demo >note.txt && printf '%s\\n' '{\"value\": ?}' >broken.json")
 if(redesign&&process.env.DG_E11_LSP==='1')ssh("printf '%s\\n' 'def e11_target():' '    return 17' '' 'value = e11_target()' >"+dir+"/samefile.py")
 child=spawn(DG_CHROMIUM,['--user-data-dir='+join(tmp,'profile'),'--headless=new','--no-first-run','--disable-background-networking','--remote-debugging-pipe','--window-size=1440,960'],{stdio:['ignore','ignore','ignore','pipe','pipe'],env:{PATH:process.env.PATH,HOME:tmp}})
 await once(child,'spawn')
 const {attach,send,js,runtimeErrors,starts}=protocol(child)
 await attach()
 await send('Runtime.enable')
 await send('Network.enable')
 await send('Network.enable')
 await send('Network.setCacheDisabled',{cacheDisabled:true})
 await send('Page.navigate',{url:DG_CORE_URL})
 await until('cold profile list',async()=>{
  assert.deepEqual(runtimeErrors,[])
  try{return await js('!!document.querySelector(".ssh .tabs")')}catch{return false}
 })
 const config={name,username,port,host:'127.0.0.1',authMode:'key',startingPath:dir,keepAliveSec:10,connectTimeoutSec:10,autoConnect:false,autoReconnect:false}
 assert.ok(await js('('+connect.toString()+')('+JSON.stringify({config,key,pins})+')'))
 await until('SSH tab',()=>js(`[...document.querySelectorAll('.ssh .tabs button')].some(b=>{if(!b.textContent.startsWith('${name}'))return false;b.click();return true})`))
 const ready=()=>js(`document.querySelector('.explorerPane .bar input')?.value==='${dir}'&&!!document.querySelector('input.nativeUpload:enabled')`)
 await until('Explorer',ready)
 assert.deepEqual(runtimeErrors,[],'cold start through live workspace')
 const press=async(key,modifiers=0)=>{
  for(const type of ['rawKeyDown','keyUp'])await send('Input.dispatchKeyEvent',{type,key,modifiers,code:key==='P'?'KeyP':key===' '?'Space':key,windowsVirtualKeyCode:({' ':32,P:80,Escape:27,ArrowUp:38,ArrowDown:40})[key]})
 }
 for(const toggle of [false,true]){
  await js("document.querySelector('.inventory').focus()")
  await press('P',10)
  await until('palette',()=>js("document.activeElement.matches('.commandPalette input')"))
  await press('ArrowDown')
  assert.ok(await js("document.getElementById(document.activeElement.getAttribute('aria-activedescendant'))?.matches('.paletteList [role=option][aria-selected=true]')"))
  await send('Input.insertText',{text:'abc'})
  assert.equal(await js("document.activeElement.value"),'abc')
  if(toggle)await press('P',10);else await press('Escape')
  await until('focus restored',()=>js("!document.querySelector('.commandPalette[open]')&&document.activeElement.matches('.inventory')"))
 }
 if(redesign){
  const click=selector=>js('document.querySelector('+JSON.stringify(selector)+').click();true')
  const add='.toolStrip > button[popovertarget]'
  const menu='.toolStrip .workMenu:popover-open'
  const openMenu=async()=>{
   await click(add)
   await until('tool menu focus',()=>js("document.activeElement.matches('.toolStrip .workMenu button')"))
   assert.deepEqual(await js(`[...document.querySelectorAll('${menu} button')].map(b=>b.textContent)`),['Git','Docker','Chrome'])
  }
  assert.equal(await js("document.querySelectorAll('.gitPane,.dockerPane,.remoteChrome').length"),0)
  await until('Git decorations before Git tab',()=>js("!!document.querySelector('.fileRow .gitDecoration')"))
  await js("document.querySelector('.inventory').focus();true")
  await press('ArrowDown')
  await press('ArrowDown',8)
  await until('two rendered rows',()=>js("document.querySelectorAll('.fileRow[aria-selected=true]').length===2"))
  assert.ok(await js("document.getElementById(document.activeElement.getAttribute('aria-activedescendant'))?.matches('.fileRow[data-cursor=true]')"))
  await press('ArrowUp',8)
  await until('selection contracts',()=>js("document.querySelectorAll('.fileRow[aria-selected=true]').length===1"))
  for(const modifier of [2,4]){
   await press('ArrowDown',modifier)
   await press('ArrowDown',modifier)
   await until('cursor moves without selection',()=>js("document.getElementById(document.activeElement.getAttribute('aria-activedescendant'))===document.querySelectorAll('.fileRow')[2]&&document.querySelectorAll('.fileRow[aria-selected=true]').length===1"))
   await press(' ')
   await until('Space selects nonadjacent paths',()=>js("[...document.querySelectorAll('.fileRow')].filter(row=>row.ariaSelected==='true').map(row=>[...document.querySelectorAll('.fileRow')].indexOf(row)).join(',')==='0,2'"))
   await press('ArrowUp')
   await press('ArrowUp')
  }
  await click('[data-actions=explorer]')
  await until('Explorer action focused',()=>js("document.activeElement.matches('.popup button')"))
  assert.ok(await js("(()=>{const b=document.querySelector('.popup').getBoundingClientRect();const a=document.querySelector('[data-actions=explorer]').getBoundingClientRect();return b.left>=0&&b.top>=0&&b.right<=innerWidth&&b.bottom<=innerHeight&&Math.abs(b.left-Math.max(4,Math.min(a.left,innerWidth-b.width-5)))<=2&&Math.abs(b.top-Math.max(4,Math.min(a.bottom,innerHeight-b.height-5)))<=2})()"))
  await press('Escape')
  await until('Explorer focus restored',()=>js("!document.querySelector('.popup')&&document.activeElement.matches('[data-actions=explorer]')"))
  await click('.fileRow[title$="/note.txt"]')
  for(const n of [3,4]){
   await click('.studioRail button:nth-of-type('+n+')')
   await until('hidden section reached',()=>js(`document.querySelector('.work')?.dataset.page==='${n===3?'logs':'monitor'}'`))
   await press('P',10)
   await until('palette opened in hidden section',()=>js("document.activeElement.matches('.commandPalette input')"))
   await until('hidden targets blocked',()=>js("['trash','delete','terminal','upload','maximize-explorer','maximize-terminal','normal'].every(id=>document.querySelector('.commandPalette[open] [data-action='+id+']')?.getAttribute('aria-disabled')==='true')"))
   await press('Escape')
   await click('.studioRail button')
  }
  await openMenu()
  await press('Escape')
  await until('return focus to plus',()=>js(`document.activeElement.matches('${add}')`))
  for(let n=1;n<=2;n++){
   await openMenu()
   await click(menu+' button')
   await until('independent Git view',()=>js(`document.querySelectorAll('.gitPane').length===${n}&&document.querySelectorAll('.gitPane:not([hidden])').length===1`))
  }
  const {delayedStage}=await import('./studio.mjs')
  const {githubLease,problemsAndFocus,dockerSibling,delayedCwdFallback,sameFileDefinition}=await import('./lifecycle.mjs')
  await delayedStage({js,until,dir})
  assert.equal(ssh('cd '+dir+' && git diff --cached --name-only').trim(),'note.txt')
  assert.equal(ssh('cd '+dir+'/repo-b && git diff --cached --name-only').trim(),'')
  await githubLease({js,click,until})
  await js("document.querySelector('.toolStrip [aria-selected=true]').focus();true")
  for(const [key,index] of [['Home',0],['ArrowRight',1],['End',1],['ArrowLeft',0]]){
   await send('Input.dispatchKeyEvent',{type:'rawKeyDown',key,code:key})
   await send('Input.dispatchKeyEvent',{type:'keyUp',key,code:key})
   await until(key,()=>js(`document.activeElement===document.querySelectorAll('.toolStrip [role=tab]')[${index}]&&document.activeElement.getAttribute('aria-selected')==='true'`))
  }
  await js("document.querySelector('.fileRow[title$=\"/note.txt\"]').dispatchEvent(new MouseEvent('dblclick',{bubbles:true}));true")
  await click('.studioRail button:nth-of-type(2)')
  await until('editor',()=>js("!!document.querySelector('.work[data-page=editor] .remoteEditor:not([hidden])')"))
  await click('.studioRail button')
  await until('restore active Git tab',()=>js("document.querySelector('.toolStrip span button').getAttribute('aria-selected')==='true'"))
  await until('open file',()=>js("!!document.querySelector('.editorTabs [role=tab]')"))
  assert.equal(await js("document.querySelectorAll('.xterm,.remoteChrome canvas').length"),0)
  await click('.console button[popovertarget]')
  await until('terminal menu',()=>js("!!document.querySelector('.console .workMenu:popover-open')"))
  await js("(()=>{const m=document.querySelector('.console select');m.value='';m.dispatchEvent(new Event('change',{bubbles:true}));m.closest('.workMenu').hidePopover()})()")
  await click('.console .startTerm')
  await until('PTY ready',()=>js("!!document.querySelector('.console .xterm-rows')?.textContent.trim()"))
  await js("window.shellNode=document.querySelector('.console .xterm');true")
  const {matrix,execContinuity}=await import('./studio.mjs')
  await matrix({send,js,click,until})
  if(process.env.DG_E11_CWD==='1')await delayedCwdFallback({send,js,click,until})
  if(process.env.DG_E11_LSP==='1')await sameFileDefinition({send,js,click,until,dir})
  await problemsAndFocus({js,click,send,press,until,ssh,dir})
  for(let n=1;n>=0;n--){
   await click('.toolStrip span button+button')
   await until('Git tab close',()=>js(`document.querySelectorAll('.gitPane').length===${n}`))
  }
  await openMenu()
  await click(menu+' button:nth-child(3)')
  await until('real Chrome pane',()=>js("!!document.querySelector('.remoteChrome:not([hidden])')"))
  assert.equal(await js("document.querySelectorAll('.remoteChrome canvas').length"),0)
  await until('Chrome idle',()=>js("!!document.querySelector('.remoteChrome .bar button:last-of-type:enabled')"))
  await click('.remoteChrome .bar button:last-of-type')
  await until('Chrome closed',()=>js("!document.querySelector('.remoteChrome')"))
  if(process.env.DG_E11_EXEC==='1'){
   await openMenu()
   await click(menu+' button:nth-child(2)')
   await execContinuity({send,js,click,until})
   await dockerSibling({js,click,until,openMenu,menu,ssh})
  }
  const other={...config,name:name+'-second',startingPath:'/home/'+username}
  assert.ok(await js('('+connect.toString()+')('+JSON.stringify({config:other,key,pins,count:1})+')'))
  await until('two server tabs',()=>js("document.querySelectorAll('.ssh .tabs [role=tab]').length===2"))
  await js(`[...document.querySelectorAll('.ssh .tabs [role=tab]')].find(b=>b.textContent.startsWith('${other.name}')).click();true`)
  await until('receipt stays owned by first server',()=>js("!document.querySelector('.mutationReceipt')"))
  await until('isolated second workspace',()=>js(`[...document.querySelectorAll('.work')].some(w=>w.offsetWidth&&w.querySelector('.explorerPane input').value==='${other.startingPath}'&&!w.querySelector('.xterm,.editorTabs [role=tab],.remoteChrome'))`))
  await js(`[...document.querySelectorAll('.ssh .tabs [role=tab]')].find(b=>b.textContent.startsWith('${name} ·')).click();true`)
  await until('first PTY retained',()=>js("window.shellNode.isConnected&&window.shellNode.offsetWidth>0"))
  await js(`(()=>{
   const original=window.confirm
   try{
    window.confirm=()=>false
    document.querySelector('.ssh .tabs [aria-selected=true]+button').click()
   }finally{window.confirm=original}
  })()`)
  assert.ok(await js("window.shellNode.isConnected&&document.querySelectorAll('.ssh .tabs [role=tab]').length===2"))

 }
 for(const file of files){
  await until('destination',ready)
  const bytes=randomBytes(262157),path=join(tmp,file)
  writeFileSync(path,bytes)
  if(file==='drop.bin'){
   const point=await js("(()=>{const r=document.querySelector('.inventory').getBoundingClientRect();return {x:r.x+r.width/2,y:r.y+r.height/2}})()")
   for(const type of ['dragEnter','dragOver','drop'])await send('Input.dispatchDragEvent',{type,...point,data:{items:[],files:[path],dragOperationsMask:1}})
  }else{
   const {root}=await send('DOM.getDocument')
   const {nodeId}=await send('DOM.querySelector',{nodeId:root.nodeId,selector:'input.nativeUpload[type=file]'})
   assert.ok(nodeId)
   await send('DOM.setFileInputFiles',{nodeId,files:[path]})
  }
  const digest=await until(file,()=>ssh('if test -f '+dir+'/'+file+'; then sha256sum -- '+dir+'/'+file+'; fi').split(' ')[0])
  assert.equal(digest,sha(bytes).digest('hex'))
 }
 if(redesign){
  const {closeNeighbor}=await import('./lifecycle.mjs')
  const {reconnectNoReplay}=await import('./lifecycle.mjs')
  await reconnectNoReplay({send,js,until,name,shellPids,beforeShells,connectAgain:()=>js('('+connect.toString()+')('+JSON.stringify({config,key,pins,count:2,reuse:true})+')')})
  await closeNeighbor({send,js,until,name,shellPids,beforeShells,starts})
  assert.deepEqual(runtimeErrors,[],'no React runtime exceptions')
 }
})
