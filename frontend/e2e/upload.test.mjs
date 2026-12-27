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
 let id=0,sessionId,buffer=''
 const pending=new Map()
 child.stdio[4].setEncoding('utf8').on('data',chunk=>{
  const frames=(buffer+chunk).split('\0')
  buffer=frames.pop()
  for(const frame of frames){
   const msg=JSON.parse(frame)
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
 return {send,async attach(){
  const {targetId}=await send('Target.createTarget',{url:'about:blank'})
  sessionId=(await send('Target.attachToTarget',{targetId,flatten:true})).sessionId
 },async js(expression){
  const v=await send('Runtime.evaluate',{expression,awaitPromise:true,returnByValue:true})
  if(v.exceptionDetails)throw Error('Browser script failed')
  return v.result.value
 }}
}

// Executed only in the disposable local Core's authenticated origin.
async function connect({config,key,pins}){
 const {csrf}=(await (await fetch('/api/v1/auth/session')).json()).data
 async function api(path,body){
  const r=await fetch('/api/v1/'+path,{method:body?'POST':'GET',redirect:'error',
   headers:body?{'Content-Type':'application/json','X-CSRF-Token':csrf,'Idempotency-Key':crypto.randomUUID()}:{},body:JSON.stringify(body)})
  if(!r.ok)throw Error(path)
  return (await r.json()).data
 }
 if((await api('profiles')).items.length)throw Error('requires empty Core')
 const credential={key,password:'',passphrase:''}
 const p=await api('profiles',{config,remember:false,expectedRevision:0,credential})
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

test('E09.2 palette focus and native input + file drag to OpenSSH',{skip:process.env.DG_E092!=='1',timeout:120000},async t=>{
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
 const files=['drop.bin','input.bin']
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
   try{if(created)ssh('rm -f -- '+files.map(f=>dir+'/'+f).join(' ')+' && rmdir -- '+dir)}
   finally{rmSync(tmp,{recursive:true,force:true})}
  }
 })
 ssh('mkdir -m 700 -- '+dir)
 created=true
 child=spawn(DG_CHROMIUM,['--user-data-dir='+join(tmp,'profile'),'--headless=new','--no-first-run','--disable-background-networking','--remote-debugging-pipe','--window-size=1440,960'],{stdio:['ignore','ignore','ignore','pipe','pipe'],env:{PATH:process.env.PATH,HOME:tmp}})
 await once(child,'spawn')
 const {attach,send,js}=protocol(child)
 await attach()
 await send('Page.navigate',{url:DG_CORE_URL})
 await until('Core',async()=>{
  try{return await js('!!document.querySelector(".ssh .tabs")')}catch{return false}
 })
 const config={name,username,port,host:'127.0.0.1',authMode:'key',startingPath:dir,keepAliveSec:10,connectTimeoutSec:10,autoConnect:false,autoReconnect:false}
 assert.ok(await js('('+connect.toString()+')('+JSON.stringify({config,key,pins})+')'))
 await until('SSH tab',()=>js(`[...document.querySelectorAll('.ssh .tabs button')].some(b=>{if(!b.textContent.startsWith('${name}'))return false;b.click();return true})`))
 const ready=()=>js(`document.querySelector('.explorerPane .bar input')?.value==='${dir}'&&!!document.querySelector('input.nativeUpload:enabled')`)
 await until('Explorer',ready)
 const press=async(key,modifiers=0)=>{
  for(const type of ['rawKeyDown','keyUp'])await send('Input.dispatchKeyEvent',{type,key,modifiers,code:key==='P'?'KeyP':key,windowsVirtualKeyCode:key==='P'?80:27})
 }
 for(const toggle of [false,true]){
  await js("document.querySelector('.inventory').focus()")
  await press('P',10)
  await until('palette',()=>js("document.activeElement.matches('.commandPalette input')"))
  await send('Input.insertText',{text:'abc'})
  assert.equal(await js("document.activeElement.value"),'abc')
  if(toggle)await press('P',10);else await press('Escape')
  await until('focus restored',()=>js("!document.querySelector('.commandPalette[open]')&&document.activeElement.matches('.inventory')"))
 }
 if(process.env.DG_E11==='1'){
  const click=selector=>js('document.querySelector('+JSON.stringify(selector)+').click();true')
  const add='.toolStrip > button[popovertarget]'
  const menu='.toolStrip .workMenu:popover-open'
  const openMenu=async()=>{
   await click(add)
   await until('tool menu focus',()=>js("document.activeElement.matches('.toolStrip .workMenu button')"))
   assert.deepEqual(await js(`[...document.querySelectorAll('${menu} button')].map(b=>b.textContent)`),['Git','Docker','Chrome'])
  }
  assert.equal(await js("document.querySelectorAll('.gitPane,.dockerPane,.browserPane').length"),0)
  await openMenu()
  await press('Escape')
  await until('return focus to plus',()=>js(`document.activeElement.matches('${add}')`))
  for(let n=1;n<=2;n++){
   await openMenu()
   await click(menu+' button')
   await until('independent Git view',()=>js(`document.querySelectorAll('.gitPane').length===${n}&&document.querySelectorAll('.gitPane:not([hidden])').length===1`))
  }
  await click('.toolStrip span button')
  await click('.studioRail button:nth-of-type(2)')
  await until('editor',()=>js("!!document.querySelector('.work[data-page=editor] .remoteEditor:not([hidden])')"))
  await click('.studioRail button')
  await until('restore active Git tab',()=>js("document.querySelector('.toolStrip span button').getAttribute('aria-pressed')==='true'"))
  for(const width of [1024,1440]){
   await send('Emulation.setDeviceMetricsOverride',{width,height:768,deviceScaleFactor:1,mobile:false})
   for(const scale of [100,125,150]){
    await js(`document.documentElement.style.fontSize='${scale}%';true`)
    assert.ok(await js(`(()=>{
     const box=s=>document.querySelector(s).getBoundingClientRect()
     const left=box('.explorerPane'),right=box('.inspector'),bottom=box('.console'),rail=box('.studioRail')
     return left.width>0&&right.width>0&&bottom.height>0&&left.right<=right.left+1&&right.bottom<=bottom.top+1&&right.right<=rail.left+1&&rail.right<=innerWidth+1
    })()`))
   }
  }
  await js("document.documentElement.style.removeProperty('font-size');true")
  await send('Emulation.clearDeviceMetricsOverride')
  for(let n=1;n>=0;n--){
   await click('.toolStrip span button+button')
   await until('Git tab close',()=>js(`document.querySelectorAll('.gitPane').length===${n}`))
  }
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
})
