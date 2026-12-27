import {Icon} from './Icon.tsx'
import {Operation} from './operation.ts'
import {useContext} from 'react'
import {WorkMenu} from './WorkMenu.tsx'
import {useEffect,useRef,useState} from 'react'
import {Emulator} from './Console.tsx'
import {api} from './api.ts'
import {run} from './files.ts'
import type {Remote,DockerInventory as Inventory,DockerRequest as Q} from './generated.ts'
import {words,message} from './words.ts'
import {dockerScope,watchDocker,invalidateDocker} from './dockerScope.ts'
import {bytes,fields,filterLogs,shortIdentifier} from './dockerPresentation.ts'
import './docker.css'

type Props={remote:Remote,show:boolean,active:boolean,lang:'ru'|'en',edit:(p:string)=>void,restored?:{context?:string,project?:string},onSnapshot?:(context:string,project:string)=>void}
type Plan=import('./generated.ts').ComposePreview
const operations=['compose-up','compose-down','compose-build','compose-pull','compose-start','compose-stop','compose-restart','compose-volumes','compose-orphans'] as const
function Identifier({id,lang}:{id:string,lang:string}){
 const [full,expand]=useState(false),[error,set]=useState(false)
 return <span><button type="button" className="dgId" title={id} onClick={()=>expand(!full)}>{full?id:shortIdentifier(id)}</button>
 {full&&<button type="button" onClick={async()=>{try{await navigator.clipboard.writeText(id);set(false)}catch{set(true)}}}>{words(lang==='ru'?'ru':'en').copy}</button>}{error&&<small>{lang==='ru'?'Скопируйте вручную':'Copy manually'}</small>}</span>
}
const sections=[['Контейнеры','Containers'],['Образы','Images'],['Тома','Volumes'],['Сети','Networks'],['Compose','Compose']]
const split=(s:string)=>s.split('\n').filter(Boolean)
const call=<T,>(remote:Remote,docker:Q,signal:AbortSignal)=>run<T>(remote,{action:'docker',docker},{signal})

export function DockerPane({remote,show,active,lang,edit,restored,onSnapshot}:Props){
 const acquire=useContext(Operation)
 const t=words(lang),l=(ru:string,en:string)=>lang==='ru'?ru:en
 const [action,chooseAction]=useState<typeof operations[number]>('compose-up')
 const [progress,output]=useState('')
 const labels:Record<string,string>={'compose-up':'Создать и запустить','compose-down':'Остановить и удалить','compose-build':'Собрать','compose-pull':'Скачать образы','compose-start':'Запустить','compose-stop':'Остановить','compose-restart':'Перезапустить','compose-volumes':'Удалить вместе с томами','compose-orphans':'Удалить с осиротевшими контейнерами',create:'Создать',update:'Изменить',recreate:'Пересоздать',inspect:'Свойства',stats:'Нагрузка',logs:'Логи',pull:'Скачать',build:'Собрать',restart:'Перезапуск',start:'Запуск',stop:'Стоп',remove:'Удаление',running:'Работает',exited:'Завершён',healthy:'Исправен',unhealthy:'Ошибка',services:'Проверить проект'}
 const label=(k:string)=>lang==='ru'?labels[k]??k:k.replace('compose-volumes','Down + delete volumes').replace('compose-orphans','Down + remove orphans').replace('compose-','')
 const [context,choose]=useState(restored?.context||'default'),[contexts,setContexts]=useState<string[]>([])
 const [data,set]=useState<Inventory>(),[section,view]=useState(0),[project,select]=useState(restored?.project??'')
 const [issue,report]=useState(''),[stale,mark]=useState(true),[revision,reload]=useState(0)
 const [job,busy]=useState<AbortController>(),[file,path]=useState(''),[name,title]=useState(''),[plan,preview]=useState<Plan>()
 const [panel,open]=useState<{mode:string,id?:string}>()
 const [shell,pick]=useState('/bin/sh')
 const [session,attach]=useState<{scope:string,id:number,path:string,mode:string,docker:Q}>()
 const [execEnded,setExecEnded]=useState(false),execSerial=useRef(0)
 const task=useRef('')
 const [canceling,requestCancel]=useState(false)
 function cancelJob(ctrl:AbortController){
  const id=task.current
  requestCancel(true)
  report(l('Запрошена отмена…','Cancellation requested…'))
  if(!id){ctrl.abort();return}
  void api.cancel(id,{}).catch(()=>{if(jobRef.current===ctrl)ctrl.abort()})
  window.setTimeout(()=>{if(jobRef.current===ctrl)ctrl.abort()},1800)
 }
 const jobRef=useRef<AbortController|undefined>(undefined)
 const scope=dockerScope(remote,context,data?.daemon??'')
 const term=!remote.stale&&session?.scope===scope?session:undefined
 const visible=active&&show&&!remote.stale
 const snapshot=useRef(onSnapshot);snapshot.current=onSnapshot
 useEffect(()=>snapshot.current?.(context,project),[context,project])
 const refresh=()=>reload(i=>i+1)
 function error(e:unknown){
  const code=e instanceof Error?e.message:''
  const dict:Record<string,string>={
   COMPOSE_INDIRECT:l('Внешние ссылки, подстановки и косвенные настройки запрещены','External references, interpolation and indirect settings are blocked'),
   COMPOSE_PRIVILEGE:l('Запрещены привилегии, устройства и неподдерживаемые параметры сервиса','Privileges, devices or unsupported service options are blocked'),
   COMPOSE_MOUNT:l('Небезопасный том, драйвер или точка подключения','Unsafe mount, volume or driver'),
   COMPOSE_BUILD:l('Не удалось подтвердить безопасность контекста сборки','Cannot establish build context safety'),
   COMPOSE_UNVERIFIED:l('Нельзя подтвердить эквивалентность конфигурации','Configuration equivalence could not be established'),
   COMPOSE_OWNERSHIP:l('Ресурс занят или принадлежность проекту неоднозначна','Resource in use or project ownership ambiguous'),
   COMPOSE_MISSING:l('Compose недоступен','Compose unavailable'),
   DOCKER_MISSING:l('Docker CLI не найден','Docker CLI missing'),
   DOCKER_FAILED:l('Docker отклонил запрос. Проверьте конфигурацию и права.','Docker rejected the request. Check configuration and permissions.'),
   DOCKER_BUSY:l('Docker занят или ожидает сверки. Чтение доступно.','Docker busy or awaiting reconciliation. Reads remain available.'),
   RECEIPT_LIMIT:l('Просмотрите и закройте завершённые записи операций этого рабочего пространства.','Review and dismiss completed operation receipts for this workspace.'),
   DOCKER_NOT_DISPATCHED:l('Запрос Docker не был запущен.','Docker operation was not dispatched.'),
   DOCKER_UNKNOWN:l('Результат неизвестен. Сверьте состояние перед повтором.','Outcome unknown. Reconcile before retrying.'),
   UNSAFE:l('Недопустимый путь, контекст или параметр','Unsafe path, context or option'),
   DENIED:l('Нет доступа к Docker или каталогу','Docker or directory access denied')
  }
  report(dict[code]??message(t,e))
 }
 useEffect(()=>{
  mark(true);attach(undefined);open(undefined);preview(undefined)
  return ()=>jobRef.current?.abort()
 },[scope,remote.stale])
 useEffect(()=>{
  if(!visible){mark(true);return}
  const ctrl=new AbortController(),signal=ctrl.signal
  let timer=0,again=0,loading=false,pending=false
  const load=async():Promise<void>=>{
   if(signal.aborted)return
   if(loading){pending=true;return}
   loading=true
   try{
    const v=await call<Inventory>(remote,{op:'inventory',context},signal)
    if(!signal.aborted){if(data&&data.daemon!==v.daemon){open(undefined);attach(undefined);preview(undefined);select('');path('');title('')}set(v);mark(false);if(project&&project!=='*'&&!v.containers.some(c=>c.project===project))select('')}
   }catch(e){if(!signal.aborted){mark(true);error(e)}}finally{loading=false;if(pending){pending=false;void load()}}
  }
  const listen=async(daemon:string)=>{
   try{
    const v=await call<{changed:boolean}>(remote,{op:'events',context,daemon},signal)
    if(v.changed)await load()
   }catch{if(!signal.aborted)await load()}
   if(!signal.aborted)again=window.setTimeout(()=>void listen(daemon),900)
  }
  void call<{contexts:string[]}>(remote,{op:'contexts'},signal).then(v=>{if(!signal.aborted){setContexts(v.contexts);if(!v.contexts.includes(context)){choose('default');select('');report(l('Сохранённый контекст недоступен.','Saved context unavailable.'))}}}).catch(e=>{if(!signal.aborted)error(e)})
  void load()
  timer=window.setInterval(()=>void load(),15000)
  if(data?.daemon)void listen(data.daemon)
  const unsubscribe=watchDocker(scope,load)
  return ()=>{ctrl.abort();clearTimeout(again);clearInterval(timer);unsubscribe()}
 },[scope,visible,revision,data?.daemon])
 const disabled=stale||remote.stale||!!job||!data
 const rows=data?.containers??[]
 const projects=[...new Set(rows.map(c=>c.project).filter(Boolean))]
 const filtered=rows.filter(c=>!project||(project==='*'?!c.project:c.project===project))
 const base={context,daemon:data?.daemon,version:data?.version}
 async function act(q:Q,summary:string){
  if(disabled||jobRef.current)return
  const release=acquire()
  try{
  if(data?.uncertain&&q.op!=='recover'&&q.op!=='services'){error(Error('DOCKER_BUSY'));return}
  requestCancel(false);task.current=''
  if(q.op==='update'||q.op==='recreate'){
   const read=new AbortController()
   busy(read);jobRef.current=read
   try{
    const current=await call<{digest:string,config:unknown}>(remote,{...base,op:'inspect',resource:q.resource},read.signal)
    if(read.signal.aborted)return
    q.target=current.digest
    summary+='\n'+fields(current.config,lang).map(row=>row.join(' · ')).join('\n').slice(0,2000)
   }catch(e){error(e);return}finally{busy(undefined);jobRef.current=undefined}
  }
  if(q.op!=='services'&&!confirm([context+' · '+data?.daemon.slice(0,12),label(q.op),summary,l('Продолжить?','Continue?')].join('\n')))return
  const ctrl=new AbortController();busy(ctrl);jobRef.current=ctrl;report('')
  try{
   output('')
   if(q.op==='services')preview(undefined)
   const decoder=new TextDecoder()
   const result=await run<Plan>(remote,{action:'docker',docker:{...base,...q,confirm:true}},{signal:ctrl.signal,onJob:id=>{if(jobRef.current===ctrl)task.current=id},onLog:chunk=>{
    const line=decoder.decode(chunk,{stream:true})
    output(old=>(old+line).slice(-16384))
   }})
   if(q.op==='services')preview(result)
   else{open(undefined);preview(undefined);report(q.op==='recover'?l('Запись разрешена вручную. Исход операции не подтверждён.','Writes manually enabled. Prior outcome unconfirmed.'):t.OK)}
  }catch(e){preview(undefined);mark(true);const unknown=ctrl.signal.aborted||e instanceof Error&&['DISCONNECTED','DOCKER_UNKNOWN','CANCELED'].includes(e.message);error(unknown?Error('DOCKER_UNKNOWN'):e)}
  finally{task.current='';requestCancel(false);busy(undefined);jobRef.current=undefined;invalidateDocker(scope)}
  }finally{release()}
 }
 const create=(op:Q['op'])=>{
  const name=prompt(t.name)
  if(name)void act({op,name},name)
 }
 const image=(op:Q['op'],resource?:string)=>{
  const image=prompt(l('Образ:тег','Image:tag'))
  if(!image)return
  const file=op==='build'?prompt(l('Доверенный каталог сборки на сервере','Trusted remote build directory')):undefined
  if(file===null)return
  void act({op,image,file,resource},[image,file,resource].filter(Boolean).join('\n'))
 }
 const compose=(op:Q['op'])=>void act({op,name:action,project:name,file,target:plan?.digest},[
  name,file,...(plan?.warnings??[]),...(plan?.resources??[]),
  ...(plan?.services??[]),op==='compose-volumes'?l('Удалить тома и данные!','Delete volumes and data!'):'',
  op==='compose-orphans'?l('Удалить осиротевшие контейнеры!','Remove orphan containers!'):''
 ].join('\n'))
 const c=rows.find(row=>row.id===panel?.id)
 useEffect(()=>{
  if(!stale&&panel?.id&&!c){attach(undefined);open(undefined);report(l('Контейнер удалён','Container removed'))}
 },[stale,panel?.id,c])
 return <div className="dockerPane" hidden={!show}>
  <div className="bar">
   <select aria-label="Docker context" disabled={!!job} value={context} onChange={e=>{set(undefined);choose(e.target.value);select('');title('');path('');report('')}}>
    {[...new Set([context,...contexts])].map(n=><option key={n}>{n}</option>)}
   </select>
   <select aria-label="Compose" value={project} onChange={e=>{const p=e.target.value;select(p);title(p==='*'?'':p);preview(undefined);path('');open(undefined);attach(undefined)}}>
    <option value="">{l('Все проекты','All projects')}</option><option value="*">{l('Вне Compose','Standalone')}</option>
    {projects.map(p=><option key={p}>{p}</option>)}
   </select>
   {project&&project!=='*'&&<button onClick={()=>{attach(undefined);open(undefined);view(4)}}>Compose · {project}</button>}
   <button onClick={()=>{report('');refresh()}}>{t.reload}</button>
   {data&&<small>Docker {data.engine} · {data.api} {data.rootless?'rootless':''} · {data.daemon.slice(0,8)}</small>}
   {job&&<button disabled={canceling} onClick={()=>cancelJob(job)}>{canceling?l('Отмена запрошена','Cancel requested'):t.cancel}</button>}
  </div>
  {data?.uncertain&&<div className="dgNotice" role="status">{l('Итог операции неизвестен. Запись заблокирована.','Operation outcome unknown. Writes blocked.')}
   {data.recovery&&<button disabled={disabled} onClick={()=>void act({op:'recover',target:data.recovery},l('Подтвердите, что самостоятельно сверили состояние Docker. Разрешить запись, даже если операция ещё выполняется?','Confirm that you independently reviewed Docker. Allow writes even if the operation may still be running?'))}>{l('Разрешить запись вручную','Manually enable writes')}</button>}</div>}
  {progress&&<pre className="dgProgress" role="log" ref={el=>{if(el)el.scrollTop=el.scrollHeight}}>{progress}</pre>}
  {issue&&<div role="alert">{issue} <button onClick={()=>report('')}>×</button></div>}
  {(remote.stale||stale)&&<div role="status">{data||remote.stale?l('Данные устарели','Stale data'):issue?'':t.loading}</div>}
  <div className="bar">{sections.map(([ru,en],i)=><button key={en} aria-pressed={section===i} onClick={()=>{view(i);open(undefined);attach(undefined)}}>{l(ru,en)}</button>)}</div>
  {data&&<fieldset disabled={disabled}>
  {panel?.id&&!c?<p>{t.stale}</p>:panel?<><div className="bar"><button onClick={()=>{open(undefined);attach(undefined)}}>← {t.back}</button><strong>{c?.name} · {label(panel.mode)}</strong>
    {c&&['inspect','stats','logs','Exec'].includes(panel.mode)&&<>
     {['inspect','logs','stats'].map(mode=><button key={mode} aria-pressed={mode===panel.mode} disabled={mode==='stats'&&c.state!=='running'} onClick={()=>{open({mode,id:c.id})}}>{label(mode)}</button>)}
     <button aria-pressed={panel.mode==='Exec'} disabled={c.state!=='running'} onClick={()=>{open({mode:'Exec',id:c.id});if(!term||execEnded){setExecEnded(false);attach({scope,id:++execSerial.current,path:'',mode:'exec',docker:{...base,op:'exec',resource:c.id,target:shell}})}}} >{execEnded?l('Новая консоль','New Exec'):l('Консоль','Exec')}</button>
    </>}
   </div>
   {term&&<div className="execHost" hidden={panel.mode!=='Exec'}><Emulator key={term.id} onEnded={()=>setExecEnded(true)} tab={term} t={t} remote={remote} register={()=>{}} fallback={()=>{}} report={report}/></div>}
   {panel.mode==='Exec'?null:
    ['create','update','recreate'].includes(panel.mode)?<form onSubmit={event=>{
     event.preventDefault()
     const form=new FormData(event.currentTarget),v=(k:string)=>String(form.get(k)??'')
     const q:Q={op:panel.mode as Q['op'],resource:c?.id,image:v('image'),name:v('name'),restart:v('restart'),network:v('network'),memory:v('memory'),cpu:v('cpu'),env:split(v('env')),ports:split(v('ports')),mounts:split(v('mounts')),command:split(v('command'))}
     void act(q,[c?.id,q.name,q.image,q.network,q.restart,q.memory,q.cpu,...(q.mounts??[]),...(q.ports??[]),q.op==='recreate'?l('Новая конфигурация заменяет прежнюю. Старый контейнер останется как dg-backup. Подключите тома явно.','Full replacement. Original retained as dg-backup. Reattach volumes explicitly.'):''].join('\n'))
    }}>
    {panel.mode!=='update'&&<>
     <label>{t.name}<input required name="name" readOnly={!!c} defaultValue={c?.name}/></label>
     <label>{l('Образ','Image')}<input required name="image" defaultValue={c?.image}/></label>
     <label>{l('Сеть','Network')}<select name="network"><option value="">default</option>{data.networks?.filter(n=>n.Name!=='host').map(n=><option key={n.ID}>{n.Name}</option>)}</select></label>
     <small>{l('Один элемент на строку','One item per line')}</small>
     {Object.entries({command:l('Команда и аргументы','Command and arguments'),env:'ENV=value',ports:'127.0.0.1 · host:container',mounts:'volume:/path · /home/…:/path:ro'}).map(([k,label])=><label key={k}>{label}<textarea name={k} autoComplete="off" spellCheck={false}/></label>)}
    </>}
    <label>{l('Перезапуск','Restart')}<select name="restart">{['','no','always','unless-stopped','on-failure'].map(n=><option key={n}>{n}</option>)}</select></label>
    <label>RAM MiB<input name="memory" type="number" min="6"/></label><label>CPU<input name="cpu" type="number" min=".01" step=".01"/></label>
    <button>{t.saved}</button></form>:c&&visible&&<Details key={panel.mode} {...{remote,context,lang}} daemon={data.daemon} mode={panel.mode} id={c.id}/>}
   </>:<>
   {section===0&&<>
    <div className="bar"><button onClick={()=>open({mode:'create'})}><Icon symbol="＋"/> {l('Создать','Create')}</button><select value={shell} aria-label="Exec" onChange={e=>pick(e.target.value)}><option>/bin/sh</option><option>/bin/bash</option></select></div>
    {!filtered.length&&t.empty}
    {filtered.map(c=><article className="containerLine" key={c.id}>
     <div><button className="containerName" onClick={()=>open({mode:"inspect",id:c.id})}>{c.name}</button> · {c.image.includes('@sha256:')?<Identifier id={c.image} lang={lang}/>:c.image} · <span className="dgStatus">{label(c.state)} {label(c.health)}</span> <Identifier id={c.id} lang={lang}/> · {c.project||'—'} {c.service}</div>
     <small>{c.ports?.map(p=>(p.PublicPort?p.IP+':'+p.PublicPort+' → ':'')+p.PrivatePort+'/'+p.Type).join(', ')}</small>
     <div>
     <button onClick={()=>void act({op:c.state==='running'?'stop':'start',resource:c.id},c.name+' · '+c.id)}>{c.state==='running'?l('Стоп','Stop'):l('Запуск','Start')}</button>
     <WorkMenu icon="⋯" label={t.actions+' · '+c.name}>
     {(['restart','remove'] as const).map(op=><button key={op} disabled={op==='remove'?c.state==='running':c.state!=='running'} onClick={()=>void act({op,resource:c.id},c.name+' · '+c.id)}>{lang==='en'?op:{start:'Запуск',stop:'Стоп',restart:'Перезапуск',remove:'Удалить'}[op]}</button>)}
     {['inspect','stats','logs','update','recreate'].map(mode=><button key={mode} disabled={mode==='recreate'&&(!!c.project||c.state==='running')||mode==='stats'&&c.state!=='running'} onClick={()=>open({mode,id:c.id})}>{lang==='en'?mode:({inspect:'Свойства',stats:'Нагрузка',logs:'Логи',update:'Изменить',recreate:'Пересоздать'} as Record<string,string>)[mode]}</button>)}
     <button disabled={c.state!=='running'} onClick={()=>{open({mode:'Exec',id:c.id});if(!term||execEnded){setExecEnded(false);attach({scope,id:++execSerial.current,path:'',mode:'exec',docker:{...base,op:'exec',resource:c.id,target:shell}})}}}>{l('Консоль','Exec')}</button></WorkMenu></div>
    </article>)}
   </>}
   {section===1&&<><button onClick={()=>image('pull')}>{label('pull')}</button><button onClick={()=>image('build')}>{label('build')}</button>
    {!data.images?.length&&t.empty}{data.images?.map(i=><article key={i.ID}>{i.RepoTags?.join(', ')||'—'} <Identifier id={i.ID} lang={lang}/> · {bytes(i.Size,lang)}
    <button onClick={()=>image('tag',i.ID)}>{l('Тег','Tag')}</button><button onClick={()=>void act({op:'image-remove',resource:i.ID},i.ID)}>{t.delete}</button></article>)}</>}
   {section===2&&<><button onClick={()=>create('volume-create')}><Icon symbol="＋"/> {l("Том","Volume")}</button>
    {!data.volumes?.length&&t.empty}{data.volumes?.map(v=><article key={v.Name}>{v.Name} · {v.Driver} · {rows.filter(c=>c.mounts?.some(m=>m.Name===v.Name)).map(c=>c.name).join(', ')}
    <button onClick={()=>void act({op:'volume-remove',resource:v.Name},v.Name+' · '+l('Данные будут потеряны','Data will be lost'))}>{t.delete}</button></article>)}</>}
   {section===3&&<><button onClick={()=>create('network-create')}><Icon symbol="＋"/> {l("Сеть","Network")}</button>
    {data.networks?.map(n=><article key={n.ID}>{n.Name} · {n.Driver} <Identifier id={n.ID} lang={lang}/>
     <form onSubmit={e=>{e.preventDefault();const f=new FormData(e.currentTarget),target=String(f.get('target'));void act({op:f.get('op')==='connect'?'connect':'disconnect',resource:n.ID,target},n.Name+' · '+target)}}>
      <select aria-label="Container" name="target" required>{rows.map(c=><option key={c.id} value={c.id}>{c.name}</option>)}</select>
      <select aria-label="Action" name="op"><option value="connect">{l('Подключить','Connect')}</option><option value="disconnect">{l('Отключить','Disconnect')}</option></select><button>OK</button>
     </form><button onClick={()=>void act({op:'network-remove',resource:n.ID},n.Name)}>{t.delete}</button></article>)}</>}
   {section===4&&(!data.compose?l('Compose недоступен','Compose unavailable'):<>
    <div className="bar">Compose {data.compose}<input aria-label="Project" placeholder={t.name} value={name} onChange={e=>{title(e.target.value);preview(undefined)}}/>
    <input aria-label="Compose YAML" placeholder="/…/compose.yaml" value={file} onChange={e=>{path(e.target.value);preview(undefined)}}/>
    <button disabled={!file.startsWith('/')} onClick={()=>edit(file)}>YAML ↗</button>
    <select aria-label={l('Действие','Action')} value={action} onChange={e=>{chooseAction(e.target.value as typeof action);preview(undefined)}}>{operations.map(op=><option key={op} value={op}>{label(op)}</option>)}</select>
    <button disabled={!name||!file} onClick={()=>compose('services')}>{l('Проверить','Validate')}</button></div>
    {rows.filter(c=>c.project===name).map(c=><div key={c.id}>{c.service} · {c.name} · {c.state}</div>)}
    {plan&&<article><strong>{label(action)} · {name}</strong>
      <p>{l('Сервисы','Services')} · {plan.services.join(', ')}</p>
      {plan.warnings.map((w,i)=><div className="dgNotice" key={i}>{w.startsWith('PUBLIC')?l('Порт доступен вне loopback','Port exposed outside loopback'):l('Сборка из каталога','Build directory')} · {w}</div>)}
      {plan.resources.map(row=><div key={row}>{lang==='ru'?row.replace(/^KEEP volume /,'Сохранить том ').replace(/^DELETE volume /,'Удалить том ').replace(/^network /,'Сеть ').replace(/^container /,'Контейнер ').replace(/^orphan /,'Осиротевший контейнер ').replace(/^NEW /,'Создать '):row}</div>)}
      <button onClick={()=>compose(action)}>{l('Подтвердить','Confirm')} · {label(action)}</button></article>}
   </>)}
  </>}
  </fieldset>}
 </div>
}

function Details({remote,context,daemon,mode,id,lang}:{remote:Remote,context:string,daemon:string,mode:string,id:string,lang:'ru'|'en'}){
 const [values,display]=useState<Array<[string,string]>>([])
 const [copyError,failed]=useState(false)
 const [text,set]=useState(''),[query,find]=useState(''),[pause,hold]=useState(false),[timestamps,stamp]=useState(true),[follow,watch]=useState(true)
 const t=words(lang)
 useEffect(()=>{
  if(pause)return
  const ctrl=new AbortController()
  let timer=0
  async function load(){
   try{
    if(mode==='logs'){
     const decoder=new TextDecoder()
     set('')
     await run(remote,{action:'docker',docker:{op:'logs',resource:id,context,daemon,timestamps,follow}},{signal:ctrl.signal,onLog:data=>{
      const chunk=decoder.decode(data,{stream:true})
      if(!ctrl.signal.aborted)set(old=>(old+chunk).slice(-262144))
     }})
     return
    }
    const v=await call<{config?:unknown}>(remote,{op:mode as Q['op'],resource:id,context,daemon,timestamps},ctrl.signal)
    if(!ctrl.signal.aborted)display(fields(v.config??v,lang))
   }catch(e){if(!ctrl.signal.aborted){display([]);set(message(t,e))}}
   if(!ctrl.signal.aborted&&(mode==='stats'))timer=window.setTimeout(load,2200)
  }
  void load()
  return ()=>{ctrl.abort();clearTimeout(timer)}
 },[context,daemon,id,mode,pause,timestamps,follow,remote.generation,lang])
 if(mode!=='logs')return values.length?<dl className="dgMetrics">{values.map(([k,v])=><div key={k}><dt>{k}</dt><dd>{k==='ID'||v.includes('@sha256:')?<Identifier id={v} lang={lang}/>:v}</dd></div>)}</dl>:<p>{text||t.loading}</p>
 const content=filterLogs(text,query)
 return <>{mode==='logs'&&<div className="bar">
  <input type="search" placeholder={t.search} value={query} onChange={e=>find(e.target.value)}/>
  <button aria-pressed={follow} onClick={()=>watch(!follow)}>{lang==='ru'?'Следить':'Follow'}</button>
  <button aria-pressed={pause} onClick={()=>hold(!pause)}>{lang==='ru'?'Пауза':'Pause'}</button>
  <button aria-pressed={timestamps} onClick={()=>stamp(!timestamps)}>{lang==='ru'?'Время':'Time'}</button>
  <button disabled={!content} onClick={async()=>{try{await navigator.clipboard.writeText(content);failed(false)}catch{failed(true)}}}>{t.copy}</button>
 {copyError&&<span role="alert">{t.DENIED}</span>}</div>}<pre>{content||t.empty}</pre></>
}
