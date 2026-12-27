import {Connections} from './Connections.tsx'
import {createRoot} from 'react-dom/client'
import {useEffect,useRef,useState} from 'react'
import {api,connect,snapshot,subscribe,type Snapshot} from './api.ts'
import type {Patch} from './generated.ts'
import {messages} from './language.ts'
import {Split,Toasts,Waves} from './shared.tsx'
import type {ToastItem} from './timing.ts'
import './theme.css'
import './studio.css'
import {AppLinks} from './WorkMenu.tsx'

let ticket=location.hash.slice(1)
history.replaceState(null,'','/')
const initial=navigator.language.startsWith('ru')?'ru':'en'

function App(){
 const [data,setData]=useState<Snapshot>()
 const [lastPreferences,setLastPreferences]=useState<Snapshot['settings']>()
 const [page,setPage]=useState<'connections'|'settings'|'notices'>('connections')
 const railFocus=useRef<HTMLElement|null>(null)
 const backLink=useRef<HTMLButtonElement>(null)
 function openSection(next:'settings'|'notices'){
  railFocus.current=document.activeElement instanceof HTMLElement?document.activeElement:null
  setPage(next)
 }
 useEffect(()=>{
  if(!railFocus.current)return
  if(page==='connections'){railFocus.current.focus();railFocus.current=null}
  else backLink.current?.focus()
 },[page])
 const [state,setState]=useState<'load'|'auth'|'ready'|'stopped'|'failed'|'stale'>('load')
 const [offline,setOffline]=useState(false)
 const [busy,setBusy]=useState(false)
 const [savedRevision,saved]=useState(0)
 useEffect(()=>{
  if(!savedRevision)return
  const timer=setTimeout(()=>saved(0),2200)
  return ()=>clearTimeout(timer)
 },[savedRevision])
 const [toasts,setToasts]=useState<ToastItem[]>([])
 const dialog=useRef<HTMLDialogElement>(null)
 const version=useRef(0)
 const settings=data?.settings
 const presentation=settings??lastPreferences
 const lang=presentation?.language??initial
 const t=messages[lang]
 const active=state==='ready'
 const disabled=busy||!active||offline
 useEffect(()=>{
  if(!active)return
  const stop=new AbortController()
  let next=0
  function input(event:Event){
   if(!event.isTrusted||document.visibilityState!=='visible'||performance.now()<next)return
   next=performance.now()+15000
   void api.activity({}).catch(()=>{next=0})
  }
  for(const name of ['pointerdown','keydown','input','wheel','paste'])
   window.addEventListener(name,input,{capture:true,passive:true,signal:stop.signal})
  return ()=>stop.abort()
 },[active])
 useEffect(()=>{
  document.documentElement.lang=lang
  document.documentElement.dataset.theme=presentation?.theme??'light'
  document.documentElement.dataset.density=presentation?.density??'comfortable'
  document.documentElement.dataset.reducedMotion=String(presentation?.reducedMotion??false)
  document.documentElement.style.fontSize=(presentation?.scale??100)+'%'
 },[lang,presentation])
 function fail(err:unknown){
  version.current++
  if(err instanceof Error&&err.message==='AUTH_REQUIRED'){setData(undefined);setState('auth')}
  else setState(err instanceof Error&&err.message==='STALE_STATE'?'stale':'failed')
 }
 async function refresh(){
  const current=++version.current
  try{
   const next=await snapshot()
   if(version.current===current){setLastPreferences(next.settings);setData(next);setState('ready');setOffline(false)}
  }catch(err){if(current===version.current)fail(err)}
 }
 useEffect(()=>{
  connect(ticket).then(refresh).catch(fail)
  ticket=''
 },[])
 useEffect(()=>{
  if(!active)return
  const onFocus=()=>void refresh()
  window.addEventListener('focus',onFocus)
  const unsubscribe=subscribe(refresh,()=>setOffline(true),()=>fail(new Error('AUTH_REQUIRED')))
  return ()=>{unsubscribe();window.removeEventListener('focus',onFocus)}
 },[active])
 async function change(work:()=>Promise<unknown>,end?:'auth'|'stopped'){
  if(disabled)return
  setBusy(true)
  try{
   await work()
   if(end){version.current++;setData(undefined);setState(end);setPage('connections');setToasts([])}
   else await refresh()
  }catch(err){fail(err)}finally{setBusy(false)}
 }
 function save(patch:Omit<Patch,'expectedRevision'>){
  if(!settings)return
  void change(async()=>{
   const result=await api.save({...patch,expectedRevision:settings.revision})
   saved(result.revision)
  })
 }
 const unread=data?.notices.filter(n=>!n.read).length??0
 const controls=settings&&<>
  <label>{t.language}<select disabled={disabled} value={lang} onChange={e=>save({language:e.target.value==='ru'?'ru':'en'})}>
   <option value="ru">Русский</option><option value="en">English</option>
  </select></label>
  <button disabled={disabled} aria-label={t.theme} title={t.theme} onClick={()=>save({theme:settings.theme==='light'?'dark':'light'})}>
   <span aria-hidden="true">{settings.theme==='light'?'☼':'☾'}</span> {t[settings.theme]}
  </button>
 </>
 return <>
  <header>
   <div className="brand"><svg width="34" height="24" viewBox="0 0 34 24" aria-hidden="true">
    {[0,5,10].map(i=><path key={i} d={`M2 ${9+i} C11 ${-7+i} 20 ${23+i} 32 ${4+i}`} fill="none" stroke="currentColor" strokeWidth="2.4" strokeLinecap="round"/>)}
   </svg>DistantGaze</div>
   {data&&<nav>
    {controls}
    {page!=='settings'&&savedRevision>0&&<small role="status">{t.saved}</small>}
    <button aria-pressed={page==='notices'} onClick={()=>setPage(page==='notices'?'connections':'notices')}>{t.notices} {unread>0&&<b aria-label={t.unread+' '+unread}>{unread}</b>}</button>
    <button aria-pressed={page==='settings'} onClick={()=>setPage(page==='settings'?'connections':'settings')}>{t.settings}</button>
   </nav>}
  </header>
  <main>
   {offline&&active&&<div role="status">{t.offline}</div>}
   {state==='failed'||state==='stale'?<div role="alert">{t[state]} <button onClick={()=>void refresh()}>{t.retry}</button></div>:null}
   {!data&&(state==='load'||state==='auth'||state==='stopped')&&<section className="panel" role="status">
    <h1>{t[state]}</h1>{state==='auth'&&<p>{t.launch}</p>}
   </section>}
   {data&&settings&&<div className="sshRoot" hidden={page!=='connections'}>
    <AppLinks.Provider value={{settings:()=>openSection('settings'),notices:()=>openSection('notices'),unread}}><Connections density={settings.density??'comfortable'} lang={lang} portable={settings.storage==='portable'} notify={item=>setToasts(items=>[...items,item])}/></AppLinks.Provider>
   </div>}
   {data&&settings&&page!=='connections'&&(<div className="workspace">
    <button ref={backLink} onClick={()=>setPage('connections')}>← {t.back}</button>
    {page==='settings'?<div className="panel">
     <h1>{t.settings} <small role="status">{savedRevision?t.saved:""}</small></h1>
     <div className="form">
      {controls}
      <label>{t.scale}<select disabled={disabled} value={settings.scale} onChange={e=>save({scale:Number(e.target.value) as 100|125|150})}>
       {[100,125,150].map(n=><option key={n} value={n}>{n}%</option>)}
      </select></label>
      <label>{lang==='ru'?'Плотность интерфейса':'Interface density'}<select disabled={disabled} value={settings.density} onChange={e=>save({density:e.target.value as 'comfortable'|'compact'})}><option value="comfortable">{lang==='ru'?'Обычная':'Comfortable'}</option><option value="compact">{lang==='ru'?'Компактная':'Compact'}</option></select></label>
      <label><input type="checkbox" disabled={disabled} checked={settings.reducedMotion} onChange={e=>save({reducedMotion:e.target.checked})}/>{lang==='ru'?'Уменьшить анимацию':'Reduce motion'}</label>
      <p>{t.storage} · {t[settings.storage]}</p>
      <div className="row">
       <button disabled={disabled} onClick={()=>void change(()=>api.logout({}),'auth')}>{t.logout}</button>
       <button className="danger" disabled={disabled} onClick={()=>dialog.current?.showModal()}>{t.shutdown}</button>
      </div>
     </div>
    </div>:<Split label={t.split} left={<>
     <h1>{t.notices}</h1>
     {!data.notices.length&&<p>{t.none}</p>}
     {data.notices.map(n=><div className="entry" key={n.id}>
      <strong>{t[n.messageKey]}</strong>
      <time dateTime={n.createdAt}>{new Date(n.createdAt).toLocaleString(lang)}</time>
      {!n.read&&<button disabled={disabled} onClick={()=>void change(()=>api.read(n.id,{}))}>{t.read}</button>}
     </div>)}
    </>} right={<>
     <h1>{t.jobs}</h1>
     {!data.jobs.length&&<p>{t.noJobs}</p>}
     {data.jobs.map(job=><div className="entry" key={job.jobId}>
      <code>{job.jobId}</code>{t[job.status==='failed'?'failedJob':job.status]}
      {['queued','running'].includes(job.status)&&<button disabled={disabled} onClick={()=>void change(()=>api.cancel(job.jobId,{}))}>{t.cancel}</button>}
     </div>)}
    </>}/>}
   </div>)}
   {page==='connections'&&<Waves/>}
   {busy&&<div role="status">{t.load}</div>}
  </main>
  <dialog ref={dialog} aria-labelledby="confirm">
   <h2 id="confirm">{t.confirm}</h2>
   <div className="row">
    <button onClick={()=>dialog.current?.close()}>{t.cancel}</button>
    <button className="danger" disabled={disabled} onClick={()=>{dialog.current?.close();void change(()=>api.shutdown({}),'stopped')}}>{t.shutdown}</button>
   </div>
  </dialog>
  <Toasts items={toasts} t={t} dismiss={id=>setToasts(items=>items.filter(item=>item.id!==id))}/>
 </>
}
createRoot(document.getElementById('root')!).render(<App/>)
