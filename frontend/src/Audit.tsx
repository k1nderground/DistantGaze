import {useEffect,useState} from 'react'
import {run} from './files.ts'
import type {Remote,AgentStatus,AgentPlan,Tracking,LogPage,AuditPolicy} from './generated.ts'
import {words,message} from './words.ts'
import './audit.css'

type Props={remote:Remote,lang:'ru'|'en'}
const local=(lang:string)=>(ru:string,en:string)=>lang==='ru'?ru:en
export function Agent({remote,lang,enable,watching,enabled}:Props&{enable:(on:boolean)=>void,watching:boolean,enabled:boolean}){
 const l=local(lang),t=words(lang)
 const [status,set]=useState<AgentStatus>(),[issue,error]=useState(''),[busy,lock]=useState(false),[revision,refresh]=useState(0)
 useEffect(()=>{
  if(remote.stale)return
  const ctrl=new AbortController()
  lock(true);error('')
  void run<AgentStatus>(remote,{action:'agent-status'},{signal:ctrl.signal}).then(set).catch(e=>{if(!ctrl.signal.aborted)error(message(t,e))}).finally(()=>{if(!ctrl.signal.aborted)lock(false)})
  return ()=>ctrl.abort()
 },[remote.sid,remote.generation,remote.stale,revision,watching])
 async function apply(action:'agent-install'|'agent-remove'|'agent-stop'|'agent-rollback'){
  lock(true);error('')
  try{
   let token:string|undefined
   if(action!=='agent-stop'){
    const plan=await run<AgentPlan>(remote,{action:'agent-plan',mode:action})
    if(!confirm([action,plan.nextVersion,status?.arch,plan.file,'0700 · '+(plan.size||'—')+' B','SHA-256 '+plan.sha256,l('Продолжить от имени текущего пользователя?','Continue as the current user?')].join('\n')))return
    token=plan.token
   }
   await run(remote,{action,token})
   enable(action==='agent-install'||action==='agent-rollback')
   refresh(v=>v+1)
  }catch(e){error(message(t,e))}finally{lock(false)}
 }
 return <div className="auditPane">
  <div className="bar"><strong>{l('Настройки подключения · Агент','Connection settings · Agent')}</strong><button disabled={busy||remote.stale} onClick={()=>refresh(v=>v+1)}>{t.reload}</button></div>
  {issue&&<p role="alert">{issue}</p>}{busy&&<p>{t.loading}</p>}
  {status&&<fieldset disabled={busy||remote.stale}>
   <p>{status.arch} · {status.installed?status.version:l('Не установлен','Not installed')} · {watching&&status.running?'SSH stdio':l('Опрос по SSH','SSH polling')}</p>
   <code>{status.directory}</code><p>{status.capabilities.join(' · ')}</p>
   {enabled&&!watching&&<p>{l('Подписка недоступна или запускается. Опрос продолжается.','Watch unavailable or starting. Polling continues.')}</p>}
   {status.available?<button onClick={()=>void apply('agent-install')}>{status.installed?l('Обновить','Update'):status.manual?l('Подключить установленный агент','Adopt verified installation'):l('Установить','Install')}</button>:<p>{l('Нет проверенного пакета для этой архитектуры.','No verified release for this architecture.')}</p>}
   {status.installed&&!watching&&<button onClick={()=>{enable(false);setTimeout(()=>enable(true),50)}}>{l('Запустить наблюдение','Start watching')}</button>}
   {(enabled||status.running)&&<button onClick={()=>void apply('agent-stop')}>{l('Остановить','Stop')}</button>}
   {status.rollback&&<button onClick={()=>void apply('agent-rollback')}>{l('Откатить','Roll back')}</button>}
   {status.digest&&<button onClick={()=>void apply('agent-remove')}>{t.delete}</button>}
   <p>{l('События файловой системы не определяют автора. Ввод терминала не записывается.','File notifications cannot identify the author. Terminal input is not recorded.')}</p>
  </fieldset>}
 </div>
}

type Row={time:string,user:string,session:string,source:string,module:string,action:string,result:string,correlationId:string}
export function Logs({remote,lang}:Props){
 const t=words(lang),l=local(lang)
 const [day,date]=useState(''),[offset,page]=useState(0),[data,set]=useState<LogPage>(),[busy,lock]=useState(false)
 const [sources,profiles]=useState<Tracking[]>([]),[key,select]=useState(''),[revision,refresh]=useState(0)
 const [issue,error]=useState(''),[query,search]=useState(''),[module,filter]=useState('')
 function reset(source:string){select(source);date('');page(0);set(undefined);filter('');search('')}
 useEffect(()=>{
  if(remote.stale)return
  const ctrl=new AbortController(),signal=ctrl.signal
  lock(true);error('')
  async function load(){
   try{
    const list=await run<Tracking[]>(remote,{action:'audit-list'},{signal})
    const result=await run<LogPage>(remote,key&&key!==':attempts'?{action:'audit-read',query:key,path:day,offset}:{action:'logs',query:day,offset,mode:key?'attempts':''},{signal})
    if(signal.aborted)return
    profiles(list);set(result)
    if(!day&&result.dates.length)date([...result.dates].sort().reverse()[0])
   }catch(e){if(!signal.aborted){set(undefined);error(message(t,e))}}
   finally{if(!signal.aborted)lock(false)}
  }
  void load()
  return ()=>ctrl.abort()
 },[remote.sid,remote.stale,remote.generation,key,day,offset,revision])
 async function change(remove:boolean){
  lock(true)
  try{
   if(remove){
    if(!confirm(key+' · '+l('Отключить просмотр? Серверные журналы сохранятся.','Disable viewing? Remote logs will be retained.')))return
    await run(remote,{action:'audit-remove',query:key,mode:'confirm'})
   }else{
    const id=prompt(l('Ключ политики администратора','Administrator policy key'))
    if(!id)return
    const plan=await run<{policy:AuditPolicy,revision:string}>(remote,{action:'audit-plan',query:id})
    const p=plan.policy,name=prompt(t.name,id)
    if(!name||!confirm([name,p.user+' · UID '+p.uid,p.source,p.directory,l('Есть разрешение на просмотр этого источника?','Are you authorized to view this source?')].join('\n')))return
    await run(remote,{action:'audit-enable',query:id,dest:name,version:plan.revision,mode:'consent'})
   }
   reset('');refresh(v=>v+1)
  }catch(e){error(message(t,e))}finally{lock(false)}
 }
 const all=(data?.lines??[]).map(line=>JSON.parse(line) as Row)
 const rows=all.filter(r=>(!module||module===r.module)&&JSON.stringify(r).toLowerCase().includes(query.toLowerCase()))
 const policy=sources.find(x=>x.policy.key===key)?.policy
 return <div className="auditPane">
  <fieldset disabled={remote.stale||busy}>
   <div className="bar"><select aria-label={l('Источник','Source')} value={key} onChange={e=>reset(e.target.value)}>
    <option value="">DistantGaze</option><option value=":attempts">{l('Ошибки подключения профиля','Profile connection failures')}</option>{sources.map(s=><option key={s.policy.key} value={s.policy.key}>{s.name} · {s.policy.user}</option>)}</select>
    <button onClick={()=>void change(false)}>＋ {l('Профиль','Profile')}</button>
    {key&&key!==':attempts'&&<button onClick={()=>void change(true)}>{l('Отключить просмотр','Disable viewing')}</button>}
    <button onClick={()=>refresh(v=>v+1)}>{t.reload}</button></div>
   {policy?<p>{policy.source} · UID {policy.uid} · {policy.directory} · {l('Частичный аудит.','Partial coverage.')} {policy.source==='auditd'?l('UID из Linux Audit','Linux Audit UID'):l('Сообщение источника, автор не подтверждён','Source report, actor unverified')}</p>:<p>{l('Активные сессии','Active sessions')} · {data?.active.map(id=>id.slice(0,8)).join(', ')||'—'}</p>}
   <div className="bar"><select aria-label={l('Дата','Date')} value={day} onChange={e=>{date(e.target.value);page(0)}}>{data?.dates.map(v=><option key={v}>{v}</option>)}</select>
    <input type="search" value={query} placeholder={t.search} onChange={e=>search(e.target.value)}/>
    <select aria-label={l('Модуль','Module')} value={module} onChange={e=>filter(e.target.value)}><option value="">{l('Все','All')}</option>{[...new Set(all.map(r=>r.module))].map(k=><option key={k}>{k}</option>)}</select>
    <button disabled={!rows.length} onClick={async()=>{try{await navigator.clipboard.writeText(rows.map(v=>JSON.stringify(v)).join('\n'))}catch{error(t.DENIED)}}}>{t.copy}</button>
    <button disabled={!offset} onClick={()=>page(offset-250)}>←</button><button disabled={all.length<250} onClick={()=>page(offset+250)}>→</button></div>
  </fieldset>
  {issue&&<p role="alert">{issue}</p>}
  {busy?<p>{t.loading}</p>:!rows.length?<p>{t.empty}</p>:rows.map((r,i)=><div className="logEntry" key={i} title={r.correlationId}>
   <time>{new Date(r.time).toLocaleString(lang)}</time><span>{r.user} · {r.module}</span><b>{r.action}</b><span>{r.result}</span>
  </div>)}
 </div>
}
