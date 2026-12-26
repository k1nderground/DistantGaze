import {useEffect,useRef,useState} from 'react'
import {Emulator} from './Console.tsx'
import {run} from './files.ts'
import type {Remote,DockerInventory as Inventory,DockerRequest as Q,DockerContainer as Container} from './generated.ts'
import {words,message} from './words.ts'
import {dockerScope,watchDocker,invalidateDocker} from './dockerScope.ts'
import './docker.css'

type Props={remote:Remote,show:boolean,active:boolean,lang:'ru'|'en',edit:(p:string)=>void}
type Plan={digest:string,services:string[],volumes:string[],networks:string[]}
const sections=[['Контейнеры','Containers'],['Образы','Images'],['Тома','Volumes'],['Сети','Networks'],['Compose','Compose']]
const split=(s:string)=>s.split('\n').filter(Boolean)
const call=<T,>(remote:Remote,docker:Q,signal:AbortSignal)=>run<T>(remote,{action:'docker',docker},{signal})

export function DockerPane({remote,show,active,lang,edit}:Props){
 const t=words(lang),l=(ru:string,en:string)=>lang==='ru'?ru:en
 const [context,choose]=useState('default'),[contexts,setContexts]=useState<string[]>([])
 const [data,set]=useState<Inventory>(),[section,view]=useState(0),[project,select]=useState('')
 const [issue,report]=useState(''),[stale,mark]=useState(true),[revision,reload]=useState(0)
 const [job,busy]=useState<AbortController>(),[file,path]=useState(''),[name,title]=useState(''),[plan,preview]=useState<Plan>()
 const [panel,open]=useState<{mode:string,c?:Container}>()
 const [shell,pick]=useState('/bin/sh')
 const [term,attach]=useState<{id:number,path:string,mode:string,docker:Q}>()
 const jobRef=useRef<AbortController|undefined>(undefined)
 const scope=dockerScope(remote,context,data?.daemon??'')
 const visible=active&&show&&!remote.stale
 const refresh=()=>reload(i=>i+1)
 function error(e:unknown){
  const code=e instanceof Error?e.message:''
  const dict:Record<string,string>={
   COMPOSE_MISSING:l('Compose недоступен','Compose unavailable'),
   DOCKER_MISSING:l('Docker CLI не найден','Docker CLI missing'),
   DOCKER_FAILED:l('Docker отклонил запрос. Проверьте конфигурацию и права.','Docker rejected the request. Check configuration and permissions.'),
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
    if(!signal.aborted){if(data&&data.daemon!==v.daemon){open(undefined);attach(undefined);preview(undefined);select('');path('');title('')}set(v);mark(false)}
   }catch(e){if(!signal.aborted){mark(true);error(e)}}finally{loading=false;if(pending){pending=false;void load()}}
  }
  const listen=async(daemon:string)=>{
   try{
    const v=await call<{changed:boolean}>(remote,{op:'events',context,daemon},signal)
    if(v.changed)await load()
   }catch{if(!signal.aborted)await load()}
   if(!signal.aborted)again=window.setTimeout(()=>void listen(daemon),900)
  }
  void call<{contexts:string[]}>(remote,{op:'contexts'},signal).then(v=>{if(!signal.aborted)setContexts(v.contexts)}).catch(e=>{if(!signal.aborted)error(e)})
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
  if(q.op==='update'||q.op==='recreate'){
   const read=new AbortController()
   busy(read);jobRef.current=read
   try{
    const current=await call<{digest:string,config:unknown}>(remote,{...base,op:'inspect',resource:q.resource},read.signal)
    if(read.signal.aborted)return
    q.target=current.digest
    summary+='\n'+JSON.stringify(current.config,null,2).slice(0,2000)
   }catch(e){error(e);return}finally{busy(undefined);jobRef.current=undefined}
  }
  if(!confirm([context+' · '+data?.daemon.slice(0,12),q.op,summary,l('Продолжить?','Continue?')].join('\n')))return
  const ctrl=new AbortController();busy(ctrl);jobRef.current=ctrl;report('')
  try{
   const result=await call<Plan>(remote,{...base,...q,confirm:true},ctrl.signal)
   if(q.op==='services')preview(result)
   else{open(undefined);preview(undefined);report(t.OK)}
  }catch(e){error(ctrl.signal.aborted?Error('DOCKER_UNKNOWN'):e)}
  finally{busy(undefined);jobRef.current=undefined;invalidateDocker(scope)}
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
 const compose=(op:Q['op'])=>void act({op,project:name,file,target:plan?.digest},[
  name,file,l('Используйте только проверенные YAML и .env.','Only use trusted YAML and .env files.'),
  ...rows.filter(c=>c.project===name).map(c=>c.name+' · '+c.id),
  ...(plan?[...plan.services,...plan.networks,...plan.volumes]:[]),
  op==='compose-volumes'?l('Удалить тома и данные!','Delete volumes and data!'):''
 ].join('\n'))
 const c=panel?.c
 return <div className="dockerPane" hidden={!show}>
  <div className="bar">
   <select aria-label="Docker context" disabled={!!job} value={context} onChange={e=>{set(undefined);choose(e.target.value);select('');title('');path('');report('')}}>
    {[...new Set([context,...contexts])].map(n=><option key={n}>{n}</option>)}
   </select>
   <select aria-label="Compose" value={project} onChange={e=>{const p=e.target.value;select(p);title(p==='*'?'':p);preview(undefined);path('');open(undefined);attach(undefined)}}>
    <option value="">{l('Все проекты','All projects')}</option><option value="*">{l('Вне Compose','Standalone')}</option>
    {projects.map(p=><option key={p}>{p}</option>)}
   </select>
   <button onClick={()=>{report('');refresh()}}>{t.reload}</button>
   {data&&<small>Docker {data.engine} · {data.api} {data.rootless?'rootless':''} · {data.daemon.slice(0,8)}</small>}
   {job&&<button onClick={()=>job.abort()}>{t.cancel}…</button>}
  </div>
  {issue&&<div role="alert">{issue} <button onClick={()=>report('')}>×</button></div>}
  {(remote.stale||stale)&&<div role="status">{data||remote.stale?l('Данные устарели','Stale data'):issue?'':t.loading}</div>}
  <div className="bar">{sections.map(([ru,en],i)=><button key={en} aria-pressed={section===i} onClick={()=>{view(i);open(undefined);attach(undefined)}}>{l(ru,en)}</button>)}</div>
  {data&&<fieldset disabled={disabled}>
  {panel?<><div className="bar"><button onClick={()=>{open(undefined);attach(undefined)}}>← {t.back}</button><strong>{c?.name} · {panel.mode}</strong></div>
   {term?<Emulator tab={term} t={t} remote={remote} register={()=>{}} fallback={()=>{}} report={report}/>:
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
    <label>Restart<select name="restart">{['','no','always','unless-stopped','on-failure'].map(n=><option key={n}>{n}</option>)}</select></label>
    <label>RAM MiB<input name="memory" type="number" min="6"/></label><label>CPU<input name="cpu" type="number" min=".01" step=".01"/></label>
    <button>{t.saved}</button></form>:c&&visible&&<Details {...{remote,context,lang}} daemon={data.daemon} mode={panel.mode} id={c.id}/>}
   </>:<>
   {section===0&&<>
    <div className="bar"><button onClick={()=>open({mode:'create'})}>＋ {l('Создать','Create')}</button><select value={shell} aria-label="Exec" onChange={e=>pick(e.target.value)}><option>/bin/sh</option><option>/bin/bash</option></select></div>
    {!filtered.length&&t.empty}
    {filtered.map(c=><article key={c.id}>
     <strong>{c.name}</strong> · {c.image} · {c.state} {c.health} · {c.project||'—'} {c.service}
     <small>{c.ports?.map(p=>(p.PublicPort?p.IP+':'+p.PublicPort+' → ':'')+p.PrivatePort+'/'+p.Type).join(', ')}</small>
     <div>{(['start','stop','restart','remove'] as const).map(op=><button key={op} disabled={op==='start'?c.state==='running':op==='remove'?c.state==='running':c.state!=='running'} onClick={()=>void act({op,resource:c.id},c.name+' · '+c.id)}>{lang==='en'?op:{start:'Запуск',stop:'Стоп',restart:'Перезапуск',remove:'Удалить'}[op]}</button>)}
     {['inspect','stats','logs','update','recreate'].map(mode=><button key={mode} disabled={mode==='recreate'&&(!!c.project||c.state==='running')||mode==='stats'&&c.state!=='running'} onClick={()=>open({mode,c})}>{lang==='en'?mode:({inspect:'Свойства',stats:'Нагрузка',logs:'Логи',update:'Изменить',recreate:'Пересоздать'} as Record<string,string>)[mode]}</button>)}
     <button disabled={c.state!=='running'} onClick={()=>{open({mode:'Exec',c});attach({id:1,path:'',mode:'exec',docker:{...base,op:'exec',resource:c.id,target:shell}})}}>Exec</button></div>
    </article>)}
   </>}
   {section===1&&<><button onClick={()=>image('pull')}>Pull</button><button onClick={()=>image('build')}>Build</button>
    {!data.images?.length&&t.empty}{data.images?.map(i=><article key={i.ID}>{i.RepoTags?.join(', ')||i.ID} · {i.Size.toLocaleString()} B
    <button onClick={()=>image('tag',i.ID)}>Tag</button><button onClick={()=>void act({op:'image-remove',resource:i.ID},i.ID)}>{t.delete}</button></article>)}</>}
   {section===2&&<><button onClick={()=>create('volume-create')}>＋ Volume</button>
    {!data.volumes?.length&&t.empty}{data.volumes?.map(v=><article key={v.Name}>{v.Name} · {v.Driver} · {rows.filter(c=>c.mounts?.some(m=>m.Name===v.Name)).map(c=>c.name).join(', ')}
    <button onClick={()=>void act({op:'volume-remove',resource:v.Name},v.Name+' · '+l('Данные будут потеряны','Data will be lost'))}>{t.delete}</button></article>)}</>}
   {section===3&&<><button onClick={()=>create('network-create')}>＋ Network</button>
    {data.networks?.map(n=><article key={n.ID}>{n.Name} · {n.Driver}
     <form onSubmit={e=>{e.preventDefault();const f=new FormData(e.currentTarget),target=String(f.get('target'));void act({op:f.get('op')==='connect'?'connect':'disconnect',resource:n.ID,target},n.Name+' · '+target)}}>
      <select aria-label="Container" name="target" required>{rows.map(c=><option key={c.id} value={c.id}>{c.name}</option>)}</select>
      <select aria-label="Action" name="op"><option>connect</option><option>disconnect</option></select><button>OK</button>
     </form><button onClick={()=>void act({op:'network-remove',resource:n.ID},n.Name)}>{t.delete}</button></article>)}</>}
   {section===4&&(!data.compose?l('Compose недоступен','Compose unavailable'):<>
    <div className="bar">Compose {data.compose}<input aria-label="Project" placeholder={t.name} value={name} onChange={e=>{title(e.target.value);preview(undefined)}}/>
    <input aria-label="Compose YAML" placeholder="/…/compose.yaml" value={file} onChange={e=>{path(e.target.value);preview(undefined)}}/>
    <button disabled={!file.startsWith('/')} onClick={()=>edit(file)}>YAML ↗</button>
    <button disabled={!name||!file} onClick={()=>compose('services')}>{l('Проверить','Validate')}</button></div>
    {rows.filter(c=>c.project===name).map(c=><div key={c.id}>{c.service} · {c.name} · {c.state}</div>)}
    {plan&&<article>{plan.services.join(', ')} · Networks {plan.networks.join(', ')} · Volumes {plan.volumes.join(', ')}
     <div>{(['build','pull','up','down','start','stop','restart','volumes','orphans'] as const).map(op=><button key={op} onClick={()=>compose(`compose-${op}`)}>{op==='volumes'?'down --volumes':op==='orphans'?'down --remove-orphans':op}</button>)}</div></article>}
   </>)}
  </>}
  </fieldset>}
 </div>
}

function Details({remote,context,daemon,mode,id,lang}:{remote:Remote,context:string,daemon:string,mode:string,id:string,lang:'ru'|'en'}){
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
    const v=await call<{text?:string}>(remote,{op:mode as Q['op'],resource:id,context,daemon,timestamps},ctrl.signal)
    if(!ctrl.signal.aborted)set(v.text??JSON.stringify(v,null,2))
   }catch(e){if(!ctrl.signal.aborted)set(message(t,e))}
   if(!ctrl.signal.aborted&&(mode==='stats'))timer=window.setTimeout(load,2200)
  }
  void load()
  return ()=>{ctrl.abort();clearTimeout(timer)}
 },[context,daemon,id,mode,pause,timestamps,follow,remote.generation])
 const content=text.split('\n').filter(s=>s.includes(query)).join('\n')
 return <>{mode==='logs'&&<div className="bar">
  <input type="search" placeholder={t.search} value={query} onChange={e=>find(e.target.value)}/>
  <button aria-pressed={follow} onClick={()=>watch(!follow)}>{lang==='ru'?'Следить':'Follow'}</button>
  <button aria-pressed={pause} onClick={()=>hold(!pause)}>{lang==='ru'?'Пауза':'Pause'}</button>
  <button aria-pressed={timestamps} onClick={()=>stamp(!timestamps)}>{lang==='ru'?'Время':'Time'}</button>
  <button onClick={()=>void navigator.clipboard.writeText(content).catch(()=>set(t.DENIED))}>{t.copy}</button>
 </div>}<pre>{content||t.empty}</pre></>
}
