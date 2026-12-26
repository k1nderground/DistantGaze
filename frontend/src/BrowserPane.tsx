import {useEffect,useRef,useState} from 'react'
import type RFB from '@novnc/novnc/lib/rfb.js'
import {api,workspaceSocket} from './api.ts'
import {run} from './files.ts'
import type {Remote,Profile,BrowserState,BrowserPlan} from './generated.ts'
import './browser.css'

type Props={remote:Remote,profile:Profile,lang:'ru'|'en',show:boolean,go:(dir:string)=>void,close:()=>void}
export function BrowserPane({remote,profile,lang,show,go,close}:Props){
 const l=(ru:string,en:string)=>lang==='ru'?ru:en
 const owner=profile.username+'@'+profile.host+':'+profile.port
 const [state,set]=useState<BrowserState>(),[chosen,choose]=useState(''),[target,attach]=useState('')
 const [issue,error]=useState(''),[phase,status]=useState(''),[busy,lock]=useState(false)
 const [fit,scale]=useState(true),[keyboard,capture]=useState(false),[memory,ram]=useState(2048),[cpus,cpu]=useState(2)
 const [revision,refresh]=useState(0),[online,connected]=useState(false)
 const screen=useRef<HTMLDivElement>(null),pane=useRef<HTMLDivElement>(null),client=useRef<RFB|null>(null)
 const work=useRef<AbortController|null>(null),job=useRef('')
 const stale=remote.stale||!['ready','readyLimited'].includes(remote.state)
 const active=state?.session===target&&!!target&&!stale
 const selected=state?.profiles.includes(chosen)?chosen:state?.profiles[0]||''
 const messages:Record<string,string>={
  CLIPBOARD_MISSING:l('Для чтения буфера нужен xclip','Reading the clipboard requires xclip'),
  CHROME_MISSING:l('Нужен Chromium в /usr/lib/chromium/chromium','Install Chromium at /usr/lib/chromium/chromium'),
  DISPLAY_MISSING:l('Нужны Xtigervnc с Unix-сокетом, xauth, xrandr, xprintidle и поддерживаемое разрешение','Requires Xtigervnc with Unix socket, xauth, xrandr, xprintidle and supported resolution'),
  RUNTIME_MISSING:l('Нужны Python 3.9+, systemd --user, D-Bus и cgroup v2','Requires Python 3.9+, systemd --user, D-Bus and cgroup v2'),
  SANDBOX_REQUIRED:l('Chromium не запустился с изоляцией PID и seccomp','Chromium failed to start with PID isolation and seccomp'),
  LIMIT:l('Проверьте доступную память и делегирование CPU и RAM в cgroup v2','Check free memory and delegation of cgroup v2 CPU and memory controllers'),
  CONFLICT:l('Состояние изменилось. Обновите список.','State changed. Refresh the list.'),
  DENIED:l('Требуется собственный непривилегированный аккаунт','Use your own unprivileged account'),
  CANCELED:l('Запуск прерван. Обновите состояние, чтобы проверить, завершился ли запуск.','Start interrupted. Refresh status to check whether launch completed.'),
  BROWSER_UNKNOWN:l('Результат запуска неизвестен. Обновите состояние перед повтором.','Launch outcome unknown. Refresh status before retrying.'),
  DISCONNECTED:l('Связь потеряна','Disconnected')
 }
 useEffect(()=>{
  if(!show||stale||busy)return
  const ctrl=new AbortController()
  let timer=0
  async function poll(){
   try{
    const v=await run<BrowserState>(remote,{action:'browser',mode:'status'},{signal:ctrl.signal})
    if(!ctrl.signal.aborted){set(v);error(old=>old==='DISCONNECTED'?'':old)}
   }catch(e){if(!ctrl.signal.aborted)error((e as Error).message)}
   if(!ctrl.signal.aborted)timer=window.setTimeout(poll,5000)
  }
  void poll()
  return ()=>{ctrl.abort();clearTimeout(timer)}
 },[show,stale,remote.generation,busy,revision])
 useEffect(()=>()=>{work.current?.abort()},[remote.generation])
 useEffect(()=>{
  if(!show||!active||!state)return
  let disposed=false,ws:WebSocket|undefined
  status(l('Подключение','Connecting'))
  const query=state.profile
  void import('@novnc/novnc/lib/rfb.js').then(({default:RFB})=>{
   if(disposed||!screen.current)return
   ws=workspaceSocket(remote.sid,remote.generation,{action:'browser-stream',mode:'attach',query,dest:target})
   const channel=ws
   channel.addEventListener('open',()=>{
    if(disposed||!screen.current)return
    const v=new RFB(screen.current,channel)
    client.current=v
    v.focusOnClick=false
    v.scaleViewport=true
    v.addEventListener('connect',()=>{if(!disposed){connected(true);status('');error('')}})
    v.addEventListener('disconnect',()=>{if(!disposed){connected(false);attach('');error('DISCONNECTED')}})
    v.addEventListener('securityfailure',()=>{if(!disposed){connected(false);attach('');error('DENIED')}})
   },{once:true})
   channel.addEventListener('close',()=>{if(!disposed){attach('');error('DISCONNECTED')}})
  }).catch(()=>{if(!disposed)error('DISCONNECTED')})
  return ()=>{disposed=true;client.current?.disconnect();client.current=null;ws?.close();connected(false);status('')}
 },[show,active,target,remote.generation,revision])
 useEffect(()=>{
  const v=client.current
  if(v){v.scaleViewport=fit;v.focusOnClick=keyboard;if(keyboard)v.focus();else v.blur()}
 },[keyboard,fit,online])
 async function apply(mode:'start'|'create'|'stop'|'delete'|'resize',value=''){
  if(busy||!state)return
  const ctrl=new AbortController();work.current=ctrl;job.current=''
  lock(true);error('')
  const options={signal:ctrl.signal,onJob:(id:string)=>{job.current=id;status(l('Запуск дисплея и Chromium','Starting display and Chromium'))}}
  try{
   const query=mode==='create'?value:mode==='stop'||mode==='resize'?state.profile:selected
   if(mode==='stop'&&!confirm(owner+' · '+query+' · '+state.session+'\n'+l('Остановить браузер для всех его вкладок?','Stop this browser for all attached tabs?')))return
   let token='',version=value
   if(mode==='delete'){
    const p=await run<BrowserPlan>(remote,{action:'browser',mode:'plan',query},options)
    if(!confirm(owner+' · '+query+'\n'+l('Удалить профиль, cookies и историю без возможности восстановления?','Permanently delete profile, cookies and history?')))return
    token=p.token;version=p.revision
   }
   if(mode==='start')status(l('Подготовка','Preparing'))
   const v=await run<BrowserState>(remote,{action:'browser',mode,query,dest:state.session,version,token,size:memory,offset:cpus},options)
   set(v)
   if(mode==='create')choose(value)
   if(mode==='start')attach(v.session)
   if(mode==='stop')attach('')
  }catch(e){error((e as Error).message)}
  finally{lock(false);work.current=null;status('')}
 }
 const problem=issue||state?.problem||''
 return <div ref={pane} className="remoteChrome" hidden={!show}>
  <div className="bar"><strong>Chromium</strong><span>{owner}</span>
   <span role="status">{stale?messages.DISCONNECTED:phase||(!state&&!issue?l('Подготовка','Preparing'):online?l('Подключено','Connected'):state?.session?l('Запущен','Running'):l('Остановлен','Stopped'))}</span>
   <button disabled={busy} onClick={()=>{error('');refresh(n=>n+1)}}>↻ {l('Обновить','Refresh')}</button>
   <button disabled={!state||stale} onClick={()=>state&&go(state.downloads)}>{l('Загрузки','Downloads')}</button>
   <button disabled={busy} onClick={()=>{if(!state?.session||confirm(l('Отсоединить вкладку и оставить браузер до тайм-аута? Для завершения выберите «Остановить».','Detach and keep the browser until idle timeout? Use Stop to end it.')))close()}}>× {l('Закрыть','Close')}</button>
  </div>
  {problem&&<div role="alert">{messages[problem]||problem}</div>}
  {busy&&phase&&<button onClick={()=>{if(job.current)void api.cancel(job.current,{}).catch(()=>error('DISCONNECTED'));work.current?.abort()}}>{l('Отменить','Cancel')}</button>}
  {state&&<fieldset disabled={busy||stale} className="bar">
   {state.session?<><b>{state.profile}</b> {state.memory} MiB · {state.cpus} CPU
    {active?<button onClick={()=>attach('')}>{l('Отсоединить','Detach')}</button>:<button onClick={()=>{error('');attach(state.session)}}>{l('Подключиться','Reconnect')}</button>}
    <button onClick={()=>void apply('stop')}>{l('Остановить','Stop')}</button>
    <span role="status">{state.remaining<=120?'⚠ ':''}{l('До остановки','Idle timeout')} {Math.ceil(state.remaining/60)} {l('мин','min')}</span>
   </>:<>
    <select aria-label={l('Профиль','Profile')} value={selected} onChange={e=>choose(e.target.value)}>{state.profiles.map(p=><option key={p}>{p}</option>)}</select>
    <button onClick={()=>{const name=prompt(l('Новый профиль','New profile')+' · A-Z a-z 0-9 _ - (1–40)');if(name)void apply('create',name)}}>＋ {l('Профиль','Profile')}</button>
    <select aria-label="RAM" value={memory} onChange={e=>ram(+e.target.value)}>{[512,1024,1536,2048].map(n=><option key={n} value={n}>{n} MiB</option>)}</select>
    <select aria-label="CPU" value={cpus} onChange={e=>cpu(+e.target.value)}><option value="1">1 CPU</option><option value="2">2 CPU</option></select>
    <button disabled={!selected||!!state.problem} onClick={()=>void apply('start')}>{l('Запустить','Start')}</button>
    <button disabled={!selected} onClick={()=>void apply('delete')}>{l('Удалить профиль','Delete profile')}</button>
   </>}
  </fieldset>}
  {online&&<div className="bar">
   <select aria-label={l('Разрешение','Resolution')} value="" onChange={e=>void apply('resize',e.target.value)}><option disabled value="">{l('Разрешение','Resolution')}</option>{['1024x768','1280x720','1440x900','1920x1080'].map(x=><option key={x}>{x}</option>)}</select>
   <button aria-pressed={fit} onClick={()=>scale(!fit)}>{l('Вписать','Fit')}</button>
   <button onClick={()=>void (document.fullscreenElement?document.exitFullscreen():pane.current?.requestFullscreen())}>{l('На весь экран','Fullscreen')}</button>
   <button aria-pressed={keyboard} onClick={()=>capture(!keyboard)}>{l('Клавиатура','Keyboard')}</button>
   <button onClick={()=>{const text=prompt(l('Передать текст в удалённый буфер','Send text to remote clipboard'));if(text){if(new TextEncoder().encode(text).length>16384)error('LIMIT');else client.current?.clipboardPasteFrom(text)}}}>{l('Вставить','Paste')}</button>
   <button onClick={()=>{if(state)void run<{text:string}>(remote,{action:'browser',mode:'clipboard',query:state.profile,dest:state.session}).then(({text})=>{if(text)void navigator.clipboard.writeText(text).catch(()=>prompt(l('Скопируйте вручную','Copy manually'),text));else error(l('Буфер пуст','Clipboard empty'))}).catch(e=>error(e.message))}}>{l('Копировать','Copy')}</button>
  </div>}
  <div ref={screen} className="rfbScreen"/>
  <small>{l('Один браузер на UID. Общая квота сервера неизвестна. Остановка через 30 минут без ввода.','One browser per UID. Server quota unknown. Stops after 30 minutes without input.')}</small>
 </div>
}
