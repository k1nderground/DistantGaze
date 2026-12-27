import {Icon} from './Icon.tsx'
import {useEffect,useId,useRef,useState} from 'react'
import type RFB from '@novnc/novnc'
import {api,workspaceSocket} from './api.ts'
import {run} from './files.ts'
import type {Remote,Profile,BrowserState,BrowserPlan,BrowserClipboard,BrowserClipboardWrite} from './generated.ts'
import './browser.css'

type Binding={generation:number,uid:string,session:string,profile:string}
type BrowserDialog={kind:'close'}|{kind:'create'|'paste'|'copy'|'stop',scope:Binding}|{kind:'delete',scope:Binding,plan:BrowserPlan}
type Props={remote:Remote,profile:Profile,lang:'ru'|'en',show:boolean,go:(dir:string)=>void,close:()=>void,restoredProfile?:string,onSnapshot?:(profile:string)=>void}
export function BrowserPane({remote,profile,lang,show,go,close,restoredProfile,onSnapshot}:Props){
 const l=(ru:string,en:string)=>lang==='ru'?ru:en
 const owner=profile.username+'@'+profile.host+':'+profile.port
 const [state,set]=useState<BrowserState>(),[chosen,choose]=useState(restoredProfile??''),[target,attach]=useState('')
 const [issue,error]=useState(''),[phase,status]=useState(''),[busy,lock]=useState(false)
 const [fit,scale]=useState(true),[keyboard,capture]=useState(false),[memory,ram]=useState(2048),[cpus,cpu]=useState(2)
 const [revision,refresh]=useState(0),[online,connected]=useState(false)
 const screen=useRef<HTMLDivElement>(null),pane=useRef<HTMLDivElement>(null),client=useRef<RFB|null>(null)
 const work=useRef<AbortController|null>(null),job=useRef('')
 const dialog=useRef<HTMLDialogElement>(null),opener=useRef<HTMLElement|null>(null),dialogId=useId()
 const [modal,setModal]=useState<BrowserDialog>(),[dialogValue,setDialogValue]=useState(''),[dialogError,setDialogError]=useState('')
 const modalRef=useRef<BrowserDialog|undefined>(undefined);modalRef.current=modal
 const stale=remote.stale||!['ready','readyLimited'].includes(remote.state)
 const active=state?.session===target&&!!target&&!stale
 const selected=state?.profiles.includes(chosen)?chosen:state?.profiles[0]||''
 const snapshot=useRef(onSnapshot);snapshot.current=onSnapshot
 useEffect(()=>{if(state)snapshot.current?.(state.session?state.profile:selected)},[state?.profile,state?.session,selected])
 const latest=useRef({state,show,stale,online,generation:remote.generation});latest.current={state,show,stale,online,generation:remote.generation}
 const messages:Record<string,string>={
  CLIPBOARD_MISSING:l('Для работы с буфером нужен xclip','Clipboard requires xclip'),
  CLIPBOARD_FAILED:l('Не удалось передать или прочитать удалённый буфер. Повторите попытку.','Unable to set or read the remote clipboard. Try again.'),
  CHROME_MISSING:l('Нужен Chromium в /usr/lib/chromium/chromium','Install Chromium at /usr/lib/chromium/chromium'),
  DISPLAY_MISSING:l('Нужны Xtigervnc с Unix-сокетом, xauth, xrandr, xprintidle, системная libX11 и поддерживаемая геометрия Chromium','Requires Xtigervnc with Unix socket, xauth, xrandr, xprintidle, system libX11 and supported Chromium geometry'),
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
  void import('@novnc/novnc').then(({default:RFB})=>{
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
  if(v){v.scaleViewport=fit;v.focusOnClick=keyboard&&!modal;if(keyboard&&!modal)v.focus();else v.blur()}
 },[keyboard,fit,online,modal])
 function binding(name=state?.profile||''):Binding|undefined{
  if(!state)return
  return {generation:remote.generation,uid:state.uid,session:state.session,profile:name}
 }
 function matches(scope:Binding){
  const r=latest.current,v=r.state
  return r.show&&!r.stale&&r.generation===scope.generation&&v?.uid===scope.uid&&v.session===scope.session&&(scope.session?v.profile===scope.profile:!scope.profile||v.profiles.includes(scope.profile))
 }
 function openDialog(value:BrowserDialog,text=''){
  if(modalRef.current||!latest.current.show)return
  opener.current=document.activeElement instanceof HTMLElement?document.activeElement:null
  client.current?.blur();setDialogValue(text);setDialogError('');modalRef.current=value;setModal(value)
 }
 function closeDialog(){
  const v=client.current,previous=opener.current
  dialog.current?.close();modalRef.current=undefined;setModal(undefined);setDialogValue('');setDialogError('');opener.current=null
  requestAnimationFrame(()=>{if(!latest.current.show)return;if(keyboard&&latest.current.online&&client.current===v)v?.focus();else if(previous?.isConnected)previous.focus()})
 }
 useEffect(()=>{
  if(!modal||!show)return
  const node=dialog.current;if(!node)return
  if(!node.open)node.showModal()
  const input=node.querySelector<HTMLInputElement|HTMLTextAreaElement>('[data-browser-input]')
  if(input){input.focus();if(modal.kind==='copy')input.select()}
  else node.querySelector<HTMLButtonElement>('[data-browser-cancel]')?.focus()
  return ()=>{if(node.open)node.close()}
 },[modal,show])
 useEffect(()=>{
  if(modal&&(!show||('scope' in modal&&(!matches(modal.scope)||((modal.kind==='paste'||modal.kind==='copy')&&!online)))))closeDialog()
 },[show,stale,remote.generation,state?.session,state?.profile,state?.uid,online,modal])
 async function apply(mode:'start'|'create'|'stop'|'delete'|'resize',value='',scope?:Binding,plan?:BrowserPlan){
  if(busy||!state||stale)return
  if(scope&&!matches(scope)){error('CONFLICT');return}
  if(mode==='delete'&&(!scope||!plan)){error('CONFLICT');return}
  const ctrl=new AbortController();work.current=ctrl;job.current=''
  lock(true);error('')
  const options={signal:ctrl.signal,onJob:(id:string)=>{job.current=id;status(l('Запуск дисплея и Chromium','Starting display and Chromium'))}}
  try{
   const query=mode==='create'?value:mode==='stop'||mode==='resize'?state.profile:scope?.profile||selected
   const version=mode==='delete'?plan!.revision:value,token=mode==='delete'?plan!.token:''
   if(mode==='start')status(l('Подготовка','Preparing'))
   const v=await run<BrowserState>(remote,{action:'browser',mode,query,dest:state.session,version,token,size:memory,offset:cpus},options)
   if(ctrl.signal.aborted)return
   set(v)
   if(mode==='create')choose(value)
   if(mode==='start')attach(v.session)
   if(mode==='stop')attach('')
  }catch(e){if(!ctrl.signal.aborted||mode==='start')error((e as Error).message)}
  finally{lock(false);work.current=null;status('')}
 }
 async function previewDelete(){
  const scope=binding(selected);if(!scope||busy||stale||!matches(scope))return
  const ctrl=new AbortController();work.current=ctrl;lock(true);error('');job.current='';status(l('Проверка профиля','Checking profile'))
  try{const plan=await run<BrowserPlan>(remote,{action:'browser',mode:'plan',query:scope.profile},{signal:ctrl.signal});if(!ctrl.signal.aborted&&matches(scope))openDialog({kind:'delete',scope,plan})}
  catch(e){if(!ctrl.signal.aborted)error((e as Error).message)}finally{lock(false);work.current=null;status('')}
 }
 async function copyRemote(){
  const scope=binding();if(!scope||busy||!online||!matches(scope))return
  const ctrl=new AbortController();work.current=ctrl;lock(true);error('');job.current='';status(l('Чтение буфера','Reading clipboard'))
  try{const {text}=await run<BrowserClipboard>(remote,{action:'browser',mode:'clipboard',query:scope.profile,dest:scope.session},{signal:ctrl.signal});if(!ctrl.signal.aborted&&matches(scope)&&latest.current.online){if(text)openDialog({kind:'copy',scope},text);else error(l('Буфер пуст','Clipboard empty'))}}
  catch(e){if(!ctrl.signal.aborted)error((e as Error).message)}finally{lock(false);work.current=null;status('')}
 }
 const validProfile=/^[A-Za-z0-9_-]{1,40}$/.test(dialogValue),pasteBytes=new TextEncoder().encode(dialogValue).length
 const canSubmit=!!modal&&!busy&&(modal.kind==='create'?validProfile:modal.kind==='paste'?pasteBytes>0&&pasteBytes<=16384&&!dialogValue.includes('\0'):true)
 function cancelDialog(){if(modalRef.current?.kind==='paste'&&busy)work.current?.abort();closeDialog()}
 async function submitDialog(){
  const current=modalRef.current;if(!current||!canSubmit)return
  if('scope' in current&&!matches(current.scope)){closeDialog();error('CONFLICT');return}
  switch(current.kind){
   case 'create':{const name=dialogValue;closeDialog();void apply('create',name,current.scope);break}
   case 'stop':closeDialog();void apply('stop','',current.scope);break
   case 'delete':closeDialog();void apply('delete','',current.scope,current.plan);break
   case 'close':closeDialog();close();break
   case 'paste':{
    if(!latest.current.online||!client.current){closeDialog();error('DISCONNECTED');return}
    const ctrl=new AbortController();work.current=ctrl;lock(true);setDialogError('')
    try{const receipt=await run<BrowserClipboardWrite>(remote,{action:'browser',mode:'clipboard-write',query:current.scope.profile,dest:current.scope.session,clipboard:dialogValue},{signal:ctrl.signal});if(!receipt.written)throw Error('CLIPBOARD_FAILED');if(modalRef.current===current&&matches(current.scope))closeDialog()}
    catch(e){if(!ctrl.signal.aborted&&modalRef.current===current){const code=(e as Error).message;setDialogError(messages[code]||code)}}
    finally{lock(false);work.current=null}
    break
   }
   case 'copy':{
    try{if(!navigator.clipboard)throw Error();await navigator.clipboard.writeText(dialogValue);if(modalRef.current===current)closeDialog()}
    catch{if(modalRef.current===current){dialog.current?.querySelector<HTMLTextAreaElement>('textarea')?.select();setDialogError(l('Автокопирование недоступно. Текст выделен, скопируйте вручную.','Automatic copy is unavailable. The text is selected; copy it manually.'))}}
    break
   }
  }
 }
 const modalTitle=modal?.kind==='create'?l('Новый профиль','New profile'):modal?.kind==='paste'?l('Передать текст в удалённый буфер','Send text to remote clipboard'):modal?.kind==='copy'?l('Удалённый буфер','Remote clipboard'):modal?.kind==='stop'?l('Остановить браузер','Stop browser'):modal?.kind==='delete'?l('Удалить профиль','Delete profile'):l('Закрыть Chrome-вкладку','Close Chrome tab')
 const modalDescription=modal?.kind==='create'?l('Имя: A–Z, a–z, 0–9, _ или -, от 1 до 40 символов.','Name: A–Z, a–z, 0–9, _ or -, 1–40 characters.'):modal?.kind==='paste'?l('Введите или вставьте текст. Он будет передан в буфер удалённого браузера после подтверждения.','Type or paste text. It is sent to the remote clipboard only after confirmation.'):modal?.kind==='copy'?l('Вы можете скопировать этот текст в локальный буфер или вручную.','Copy this text into your local clipboard or manually.'):modal?.kind==='stop'?l('Все вкладки этой сессии отсоединятся. Профиль сохранится.','All tabs attached to this session will disconnect. The profile is preserved.'):modal?.kind==='delete'?l('Профиль, cookies и история будут удалены без возможности восстановления.','The profile, cookies and history will be permanently deleted.'):l('Вкладка отсоединится, браузер останется до тайм-аута. Чтобы завершить сессию, выберите «Остановить».','The tab will detach and the browser remains until idle timeout. Use Stop to end the session.')
 const problem=issue||state?.problem||''
 return <div ref={pane} className="remoteChrome" hidden={!show}>
  <div className="bar"><strong>Chromium</strong><span>{owner}</span>
   <span role="status">{stale?messages.DISCONNECTED:phase||(!state&&!issue?l('Подготовка','Preparing'):online?l('Подключено','Connected'):state?.session?l('Запущен','Running'):l('Остановлен','Stopped'))}</span>
   <button disabled={busy} onClick={()=>{error('');refresh(n=>n+1)}}><Icon symbol="↻"/> {l('Обновить','Refresh')}</button>
   <button disabled={!state||stale} onClick={()=>state&&go(state.downloads)}>{l('Загрузки','Downloads')}</button>
   <button disabled={busy} onClick={()=>{if(state?.session)openDialog({kind:'close'});else close()}}>× {l('Закрыть','Close')}</button>
  </div>
  {problem&&<div role="alert">{messages[problem]||problem}</div>}
  {busy&&phase&&<button onClick={()=>{if(job.current)void api.cancel(job.current,{}).catch(()=>error('DISCONNECTED'));work.current?.abort()}}>{l('Отменить','Cancel')}</button>}
  {state&&<fieldset disabled={busy||stale} className="bar">
   {state.session?<><b>{state.profile}</b> {state.memory} MiB · {state.cpus} CPU
    {active?<button onClick={()=>attach('')}>{l('Отсоединить','Detach')}</button>:<button onClick={()=>{error('');attach(state.session)}}>{l('Подключиться','Reconnect')}</button>}
    <button onClick={()=>{const scope=binding();if(scope)openDialog({kind:'stop',scope})}}>{l('Остановить','Stop')}</button>
    <span role="status">{state.remaining<=120?'⚠ ':''}{l('До остановки','Idle timeout')} {Math.ceil(state.remaining/60)} {l('мин','min')}</span>
   </>:<>
    <select aria-label={l('Профиль','Profile')} value={selected} onChange={e=>choose(e.target.value)}>{state.profiles.map(p=><option key={p}>{p}</option>)}</select>
    <button onClick={()=>{const scope=binding('');if(scope)openDialog({kind:'create',scope})}}><Icon symbol="＋"/> {l('Профиль','Profile')}</button>
    <select aria-label="RAM" value={memory} onChange={e=>ram(+e.target.value)}>{[512,1024,1536,2048].map(n=><option key={n} value={n}>{n} MiB</option>)}</select>
    <select aria-label="CPU" value={cpus} onChange={e=>cpu(+e.target.value)}><option value="1">1 CPU</option><option value="2">2 CPU</option></select>
    <button disabled={!selected||!!state.problem} onClick={()=>void apply('start')}>{l('Запустить','Start')}</button>
    <button disabled={!selected} onClick={()=>void previewDelete()}>{l('Удалить профиль','Delete profile')}</button>
   </>}
  </fieldset>}
  {online&&<div className="bar">
   <select aria-label={l('Разрешение','Resolution')} value="" onChange={e=>void apply('resize',e.target.value)}><option disabled value="">{l('Разрешение','Resolution')}</option>{['1024x768','1280x720','1440x900','1920x1080'].map(x=><option key={x}>{x}</option>)}</select>
   <button aria-pressed={fit} onClick={()=>scale(!fit)}>{l('Вписать','Fit')}</button>
   <button onClick={()=>void (document.fullscreenElement?document.exitFullscreen():pane.current?.requestFullscreen())}>{l('На весь экран','Fullscreen')}</button>
   <button aria-pressed={keyboard} onClick={()=>capture(!keyboard)}>{l('Захват клавиатуры','Capture keyboard')}</button>
   <button disabled={busy} onClick={()=>{const scope=binding();if(scope)openDialog({kind:'paste',scope})}}>{l('Вставить','Paste')}</button>
   <button disabled={busy} onClick={()=>void copyRemote()}>{l('Копировать','Copy')}</button>
  </div>}
  <div ref={screen} className="rfbScreen"/>
  <dialog ref={dialog} className="browserDialog" aria-labelledby={dialogId+'-title'} aria-describedby={dialogId+'-description'} onCancel={e=>{e.preventDefault();cancelDialog()}}>
   {modal&&<form onSubmit={e=>{e.preventDefault();void submitDialog()}}>
    <h2 id={dialogId+'-title'}>{modalTitle}</h2>
    {'scope' in modal&&<div className="browserDialogScope">{owner}{modal.scope.profile?' · '+modal.scope.profile:''}</div>}
    <p id={dialogId+'-description'}>{modalDescription}</p>
    {modal.kind==='create'&&<input data-browser-input aria-label={l('Имя нового профиля','New profile name')} maxLength={40} value={dialogValue} onChange={e=>setDialogValue(e.target.value)}/>}
    {(modal.kind==='paste'||modal.kind==='copy')&&<textarea data-browser-input aria-label={l('Текст буфера','Clipboard text')} rows={6} value={dialogValue} readOnly={modal.kind==='copy'||busy} onChange={e=>setDialogValue(e.target.value)}/>}
    {modal.kind==='paste'&&<span className={pasteBytes>16384?'danger':''}>{pasteBytes} / 16384 {l('байт','bytes')}</span>}
    {dialogError&&<p role="alert">{dialogError}</p>}
    <div className="bar browserDialogActions"><button type="button" data-browser-cancel onClick={cancelDialog}>{modal.kind==='copy'?l('Закрыть','Close'):l('Отмена','Cancel')}</button><button type="submit" disabled={!canSubmit} className={modal.kind==='delete'||modal.kind==='stop'?'danger':''}>{modal.kind==='create'?l('Создать','Create'):modal.kind==='paste'?l('Передать','Send'):modal.kind==='copy'?l('Скопировать локально','Copy locally'):modal.kind==='delete'?l('Удалить навсегда','Permanently delete'):modal.kind==='stop'?l('Остановить','Stop'):l('Отсоединить','Detach')}</button></div>
   </form>}
  </dialog>
  <small>{l('Один браузер на UID. Общая квота сервера неизвестна. Остановка через 30 минут без ввода.','One browser per UID. Server quota unknown. Stops after 30 minutes without input.')}</small>
 </div>
}
