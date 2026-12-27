import {reserve,RecordUncertain} from './operation.ts'
import {useTabList} from './tabList.ts'
import {Workspace} from './Workspace.tsx'
import {useEffect,useRef,useState} from 'react'
import {api} from './api.ts'
import type {Config,Profile,Profiles,Remote,Secret,Preview} from './generated.ts'
import {messages} from './language.ts'
import {sshLabels} from './sshLabels.ts'
import type {ToastItem} from './timing.ts'
import './connections.css'

const empty:Config={name:'',host:'',username:'',port:22,authMode:'password',startingPath:'',keepAliveSec:30,connectTimeoutSec:15,autoConnect:false,autoReconnect:false}
const blank:Secret={password:'',key:'',passphrase:''}
type Props={density:'comfortable'|'compact',lang:'ru'|'en',portable:boolean,notify:(item:ToastItem)=>void}
type Label=keyof typeof sshLabels.en
type WorkspaceView={key:string,remote:Remote,profile:Profile}
const remoteKey=(remote:Remote)=>remote.sid+'\x00'+remote.fingerprint
export function Connections({density,lang,portable,notify}:Props){
 const serverTabs=useTabList(messages[lang].connections)
 const t=sshLabels[lang]
 const notified=useRef(new Set<string>())
 const [profiles,setProfiles]=useState<Profiles>()
 const [sessions,setSessions]=useState<Remote[]>([])
 const [workspaces,setWorkspaces]=useState<WorkspaceView[]>([])
 const [receipts,setReceipts]=useState<{id:string,profile:string,subject:string,operation:string}[]>([])
 const leases=useRef(new Map<string,number>())
 const [locked,setLocked]=useState<string[]>([])
 function reserveServer(id:string){
  const release=reserve(leases.current,id)
  setLocked([...leases.current.keys()])
  return ()=>{release();setLocked([...leases.current.keys()])}
 }
 const retained=useRef(new Set<string>())
 const [offlineTab,setOfflineTab]=useState('')
 const latest=useRef({t,notify});latest.current={t,notify}
 const [selected,setSelected]=useState('')
 const [editing,setEditing]=useState<Profile|null>()
 const [config,setConfig]=useState(empty)
 const [remember,setRemember]=useState(false)
 const [secret,setSecret]=useState(blank)
 const [answer,setAnswer]=useState(blank)
 const [master,setMaster]=useState('')
 const [preview,setPreview]=useState<Preview>()
 const [busy,setBusy]=useState(false)
 const [error,setError]=useState<Label>()
 const [width,setWidth]=useState(42)
 const [offline,setOffline]=useState(false)
 const sequence=useRef(0)
 const first=useRef(true)
 const items=profiles?.items??[]
 const current=items.find(p=>p.id===selected)
 const tab=sessions.find(v=>v.profileId===selected&&selected!=='')
 const liveKey=tab&&tab.fingerprint?remoteKey(tab):''
 const activeWorkspace=(offlineTab&&workspaces.some(w=>w.key===offlineTab)?offlineTab:workspaces.some(w=>w.key===liveKey)?liveKey:workspaces.find(w=>w.profile.id===selected)?.key)??''
 useEffect(()=>setWidth(current?.width??42),[current?.id,current?.width])
 const test=sessions.find(v=>!v.profileId)
 async function refresh(){
  const {t,notify}=latest.current
  const n=++sequence.current
  try{
   const [list,views]=await Promise.all([api.profiles(),api.sessions()])
   if(sequence.current!==n)return
   setProfiles(list);setSessions(views.items);setOffline(false)
   setWorkspaces(previous=>{
    const next=new Map<string,WorkspaceView>()
    for(const remote of views.items){
     if(!remote.fingerprint||(!remote.state.startsWith('ready')&&!remote.stale))continue
     const key=remoteKey(remote),old=previous.find(w=>w.key===key),profile=old?.profile??list.items.find(p=>p.id===remote.profileId)
     if(profile)next.set(key,{key,remote,profile})
    }
    for(const old of previous)if(!next.has(old.key)&&(retained.current.has(old.key)||leases.current.has(old.profile.id))){
     // Retain the verified buffer/identity even if the SSH session disappears.
     // A changed host key creates a separate workspace, never rebinds old code.
     next.set(old.key,{...old,remote:{...old.remote,state:'disconnected',stale:true}})
    }
    return [...next.values()]
   })
   for(const v of views.items){
    const key=v.sid+v.generation+v.state
    if(notified.current.has(key)||!['error','ready','readyLimited','tested'].includes(v.state))continue
    notified.current.add(key)
    const name=list.items.find(p=>p.id===v.profileId)?.name??t.test
    notify({id:key,title:name+' · '+t[v.state as Label]+(v.code?' · '+v.code:''),level:v.state==='error'?'error':'success'})
   }
   if(first.current){
    first.current=false
    setSelected(list.items.find(p=>p.active)?.id??'')
   }
  }catch{if(n===sequence.current)setOffline(true)}
 }
 useEffect(()=>{
  let stopped=false,timer=0
  async function poll(){
   await refresh()
   if(!stopped)timer=window.setTimeout(poll,document.hidden?15000:1200)
  }
  api.resume({}).catch(()=>setError('invalid')).finally(poll)
  return ()=>{stopped=true;clearTimeout(timer);sequence.current++}
 },[])
 useEffect(()=>setAnswer(blank),[selected,tab?.challengeId,test?.challengeId])
 async function perform(fn:()=>Promise<unknown>){
  if(busy)return
  setBusy(true);setError(undefined)
  try{await fn();await refresh()}catch(e){
   setError(e instanceof Error&&e.message==='VAULT_LOCKED'?'locked':'invalid')
  }finally{setBusy(false)}
 }
 function form(p?:Profile,c?:Config){
  setEditing(p??null);setOfflineTab('');setSelected('');setSecret(blank);setRemember(!!p?.remembered)
  const draft={...empty}
  if(p)for(const k of Object.keys(empty) as (keyof Config)[])Object.assign(draft,{[k]:p[k]})
  setConfig(c??draft)
 }
 function exit(){setEditing(undefined);setSecret(blank);setConfig(empty);setRemember(false);setPreview(undefined)}
 async function file(f:File|undefined,use:(text:string)=>void){
  if(!f)return
  if(f.size>150000){setError('large');return}
  try{use(await f.text())}catch{setError('invalid')}
 }
 function credentials(method:Config['authMode'],value:Secret,update:(s:Secret)=>void){
  if(method==='agent')return null
  return method==='password'?<label>{t.password}<input type="password" autoComplete="new-password" value={value.password} onChange={e=>update({...value,password:e.target.value})}/></label>:<>
   <label>{t.key}<input type="file" onChange={e=>void file(e.target.files?.[0],key=>update({...value,key}))}/></label>
   <label>{t.passphrase}<input type="password" autoComplete="new-password" value={value.passphrase} onChange={e=>update({...value,passphrase:e.target.value})}/></label>
  </>
 }
 async function start(p:Profile){
  await api.connect(p.id,{expectedRevision:p.revision,credential:blank})
  exit();setOfflineTab('');setSelected(p.id)
 }
 async function select(p:Profile){
  await api.workspace(p.id,{expectedRevision:p.revision,width:p.width,close:false})
  exit();setOfflineTab('');setSelected(p.id)
 }
 async function remove(p:Profile,reset:boolean){
  const expectedRevision=p.revision
  const proof=await api.confirm(p.id,{expectedRevision,action:reset?'reset-trust':'delete'})
  const subject=p.name+' · '+p.username+'@'+proof.endpoint
  if(reset){
   if(!proof.fingerprint){setError('unknown');return}
   if(prompt(subject+'\n'+t.resetHint+'\n'+proof.fingerprint)!==proof.fingerprint)return
   await api.reset(p.id,{expectedRevision,confirmationToken:proof.confirmationToken,fingerprint:proof.fingerprint})
   return
  }
  if(!confirm(subject+'\n'+t.deleteHint))return
  const undo=await api.remove(p.id,{expectedRevision,confirmationToken:proof.confirmationToken,fingerprint:proof.fingerprint})
  notify({id:crypto.randomUUID(),title:t.removed+' · '+p.name,level:'info',action:{label:t.undo,expires:undo.expires,run:async()=>{
   await api.restore(p.id,{undoId:undo.undoId});await refresh()
  }}})
 }
 function status(v:Remote,method:Config['authMode']){
  const reasons:Record<string,string>={SSH_AUTH_FAILED:t.failed,HOST_KEY_CHANGED:t.changed,SSH_TIMEOUT:t.timeout,DISCONNECTED:t.network,CHALLENGE_EXPIRED:t.challengeExpired,CANCELED:t.canceled,VAULT_LOCKED:t.locked,INVALID_KEY:t.key,AGENT_UNAVAILABLE:t.unavailable}
  return <section className="remote" key={v.sid}>
   <strong role="status">{t[v.state as Label]??v.state} {v.stale&&' · '+t.stale}</strong>
   {v.code&&<p role="alert">{reasons[v.code]??t.invalid} · {v.code}</p>}
   {v.fingerprint&&<code dir="ltr">{v.algorithm} · {v.fingerprint}</code>}
   {v.state==='awaitingHostKey'&&<><p>{t.verify}</p>
    <button className="primary" onClick={()=>void perform(()=>api.trust(v.sid,{challengeId:v.challengeId,accept:true,fingerprint:v.fingerprint}))}>{t.trust}</button></>}
   {v.state==='awaitingCredentials'&&<>{credentials(method,answer,setAnswer)}
    <button className="primary" onClick={()=>void perform(async()=>{await api.credentials(v.sid,{challengeId:v.challengeId,credential:answer});setAnswer(blank)})}>{t.connect}</button></>}
   <dl>{Object.entries(v.capabilities).map(([k,value])=><div key={k}>
    <dt>{t[k as Label]??k}</dt><dd>{['unknown','available','unavailable','degraded'].includes(value)?t[value as Label]:value}</dd>
   </div>)}</dl>
   {v.state==='error'&&v.profileId&&v.code!=='HOST_KEY_CHANGED'&&<button onClick={()=>void perform(()=>api.reconnect(v.sid,{}))}>{t.retry}</button>}
   <button disabled={locked.includes(v.profileId)} onClick={()=>{if(!leases.current.has(v.profileId))void perform(()=>api.disconnect(v.sid,{}))}}>{v.state.startsWith('ready')?t.disconnect:v.state==='tested'||v.state==='error'?t.close:t.cancel}</button>
  </section>
 }
 if(!profiles)return <div role="status">{offline?t.network:t.wait}</div>
 const draft={config,remember,credential:secret,expectedRevision:editing?.revision??0}
 const testing=test&&!['error','tested'].includes(test.state)
 function field(k:'name'|'username'|'port'|'host'|'startingPath'|'keepAliveSec'|'connectTimeoutSec'){
  const numeric=typeof config[k]==='number'
  return <label>{t[k]}<input value={config[k]} type={numeric?'number':'text'} required={k!=='startingPath'}
   min={numeric?k==='keepAliveSec'?0:1:undefined} max={numeric?k==='port'?65535:k==='keepAliveSec'?3600:120:undefined}
   onChange={e=>setConfig({...config,[k]:numeric?Number(e.target.value):e.target.value})}/></label>
 }
 const confirmEnd=(p:Profile)=>confirm(p.name+' · '+p.username+'@'+p.host+'\n'+(lang==='ru'?'Отключить SSH? Терминалы завершатся. Проверьте незавершённые операции и несохранённые файлы.':'Disconnect SSH? Terminals will end. Check running operations and unsaved files.'))
 function closeServer(p:Profile){
  const session=sessions.find(v=>v.profileId===p.id)
  if(leases.current.has(p.id)||!confirmEnd(p))return
  const list=items.filter(v=>v.tab),i=list.indexOf(p)
  void perform(async()=>{
   if(session)await api.disconnect(session.sid,{})
   await api.workspace(p.id,{expectedRevision:p.revision,width:p.width,close:true})
   serverTabs.closing(i)
   if(p.id===selected){setOfflineTab('');setSelected(list[i+1]?.id??list[i-1]?.id??'')}
  })
 }
 return <div className="ssh">
  {(offline||error)&&<p role="alert">{offline?t.network:error&&t[error]}</p>}
  {busy&&<span role="status">{t.wait}</span>}
  <fieldset disabled={busy||offline}>
   <div className="row tabs" {...serverTabs.list}>
    <button className="addServer" title={messages[lang].connections} aria-label={messages[lang].connections} aria-pressed={!current&&!offlineTab} onClick={()=>{exit();setOfflineTab('');setSelected('')}}>＋</button>
    {items.filter(p=>p.tab).map(p=><span key={p.id}><button {...serverTabs.tab(p.id===selected&&!offlineTab)} onClick={()=>void perform(()=>select(p))}>{p.name} · {t[(sessions.find(v=>v.profileId===p.id)?.state??'disconnected') as Label]}</button><button disabled={locked.includes(p.id)} aria-label={t.close+" "+p.name} onClick={()=>closeServer(p)}>×</button></span>)}
    {current?.tab&&<><button aria-label={lang==='ru'?'Переместить вкладку влево':'Move server tab left'} disabled={items.filter(p=>p.tab)[0]?.id===current.id} onClick={()=>void perform(()=>api.workspace(current.id,{expectedRevision:current.revision,width:current.width,close:false,move:-1}))}>‹</button><button aria-label={lang==='ru'?'Переместить вкладку вправо':'Move server tab right'} disabled={items.filter(p=>p.tab).at(-1)?.id===current.id} onClick={()=>void perform(()=>api.workspace(current.id,{expectedRevision:current.revision,width:current.width,close:false,move:1}))}>›</button></>}
   </div>
   <div {...serverTabs.panel} className="panelContents">
   {workspaces.filter(w=>w.remote.stale&&retained.current.has(w.key)).map(w=><button key={w.key+'-offline'} className="offlineWorkspaceTab" aria-pressed={offlineTab===w.key} onClick={()=>{exit();setSelected(w.profile.id);setOfflineTab(w.key)}}>{lang==='ru'?'Офлайн-файлы':'Offline files'} · {w.profile.name}</button>)}
   {receipts.filter(item=>item.profile===selected).map(item=><div key={item.id} role="alert" className="gitNotice mutationReceipt">
    <strong>{lang==='ru'?'Результат не подтверждён':'Outcome unconfirmed'}</strong> · {item.subject} · {item.operation} · {lang==='ru'?'Проверьте перед повтором.':'Verify before retrying.'}
    <button onClick={()=>setReceipts(old=>old.filter(r=>r.id!==item.id))}>{lang==='ru'?'Прочитано':'Dismiss'}</button>
   </div>)}
   {workspaces.map(w=>{
    const r=w.remote,p=w.profile,visible=w.key===activeWorkspace&&!!selected
    const exists=sessions.some(s=>s.sid===r.sid&&s.fingerprint===r.fingerprint)
    return <div key={w.key} hidden={!visible}>
     <RecordUncertain.Provider value={operation=>setReceipts(old=>[...old,{id:crypto.randomUUID(),profile:p.id,subject:p.username+'@'+p.host+':'+p.port+' · '+r.fingerprint+' · #'+r.generation,operation}])}>
     <Workspace reserveServer={()=>reserveServer(p.id)} density={density} remote={r} profile={p} active={visible} lang={lang} disconnected={!exists||locked.includes(p.id)}
      onDocs={has=>{if(has)retained.current.add(w.key);else retained.current.delete(w.key)}}
      disconnect={()=>{if(exists&&!leases.current.has(p.id)&&confirmEnd(p))void perform(()=>api.disconnect(r.sid,{}))}}/>
     </RecordUncertain.Provider>
    </div>
   })}
   {current?tab?.state.startsWith('ready')?null:<div className="panel selectedServer">
    <h1>{current.name} · {current.username}@{current.host}:{current.port}</h1>
    <div className="form" style={{'--label-width':width+'%'} as React.CSSProperties}>
     <label>{t.width} · {width}%<input type="range" min="20" max="80" value={width} onChange={e=>setWidth(Number(e.target.value))} onBlur={()=>{if(width!==current.width)void perform(()=>api.workspace(current.id,{expectedRevision:current.revision,width,close:false}))}}/></label>
     {tab?status(tab,current.authMode):<><p>{t.disconnected}</p><button className="primary" onClick={()=>void perform(()=>start(current))}>{t.connect}</button></>}
     {!tab&&<button disabled={locked.includes(current.id)} onClick={()=>closeServer(current)}>{t.close}</button>}
    </div>
   </div>:<>
    <details className="vault"><summary>{t.vault}</summary>
     {profiles.unlocked?<button onClick={()=>void perform(()=>api.lock({}))}>{t.lock}</button>:<>
      {portable&&<label>{t.master}<input type="password" autoComplete="new-password" value={master} onChange={e=>setMaster(e.target.value)}/></label>}
      <button onClick={()=>void perform(async()=>{try{await api.unlock({master});await api.resume({})}finally{setMaster('')}})}>{t.unlock}</button></>}
    </details>
    {editing!==undefined||!items.length?<form className="panel form" onSubmit={e=>{e.preventDefault();void perform(async()=>{
     if(editing)await api.edit(editing.id,draft);else await api.create(draft)
     if(test)await api.disconnect(test.sid,{})
     exit()
    })}}>
     <h1>{editing?t.edit:t.add}</h1>
     <fieldset disabled={!!testing} className="fields">
      {field('name')}{field('username')}{field('host')}{field('port')}
      <label>{t.authMode}<select value={config.authMode} onChange={e=>{setSecret(blank);setConfig({...config,authMode:e.target.value as Config['authMode']})}}>
       <option value="password">{t.password}</option><option value="key">{t.key}</option><option value="agent" disabled={!profiles.agent}>{t.agent}{!profiles.agent?' · '+t.unavailable:''}</option>
      </select></label>
      {credentials(config.authMode,secret,setSecret)}
      {config.authMode!=='agent'&&<label><input type="checkbox" checked={remember} onChange={e=>setRemember(e.target.checked)}/>{t.remember}</label>}
      {editing?.remembered&&<p>{t.stored}</p>}
      <details><summary>{t.advanced}</summary>
       {field('startingPath')}{field('keepAliveSec')}{field('connectTimeoutSec')}
       {(['autoConnect','autoReconnect'] as const).map(k=><label key={k}><input type="checkbox" checked={config[k]} onChange={e=>setConfig({...config,[k]:e.target.checked})}/>{t[k]}</label>)}
      </details>
     </fieldset>
     <div className="row">
      <button type="button" disabled={!!testing} onClick={()=>void perform(()=>api.test(draft))}>{t.test}</button>
      {items.length>0&&<button type="button" disabled={!!testing} onClick={exit}>{t.cancel}</button>}
      <button className="primary" disabled={!!testing}>{t.save}</button>
     </div>
    </form>:<div className="panel servers">
     <button className="primary" onClick={()=>form()}>{t.add}</button>
     {items.map(p=><div key={p.id} className="entry">
      <div><strong>{p.name}</strong><p>{p.username}@{p.host}:{p.port}</p></div>
      <button onClick={()=>void perform(()=>p.tab?select(p):start(p))}>{p.tab?t[(sessions.find(v=>v.profileId===p.id)?.state??'disconnected') as Label]:t.connect}</button>
      <details><summary aria-label={t.more} title={t.more}>•••</summary>
       <button onClick={()=>form(p)}>{t.edit}</button>
       <button onClick={()=>void perform(()=>remove(p,true))}>{t.reset}</button>
       <button className="danger" onClick={()=>void perform(()=>remove(p,false))}>{t.remove}</button>
      </details>
     </div>)}
    </div>}
    {!testing&&<details className="import"><summary>{t.import}</summary>
     <input type="file" aria-label={t.import} onChange={e=>void file(e.target.files?.[0],text=>void perform(async()=>setPreview(await api.preview({text}))))}/>
     {preview&&<>{preview.warnings.length>0&&<p>{t.warnings} · {preview.warnings.join(', ')}</p>}
      {!preview.items.length&&<p>{t.noEntries}</p>}
      {preview.items.map((p,i)=><button key={i} onClick={()=>form(undefined,p)}>{p.name} · {p.host}</button>)}</>}
    </details>}
   </>}
   </div>
  </fieldset>
  {test&&!current&&<fieldset className="panel test" disabled={busy||offline}>{status(test,config.authMode)}</fieldset>}
 </div>
}
