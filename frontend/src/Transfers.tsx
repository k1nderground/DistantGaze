import {useState,useRef,useEffect,useId} from 'react'
import {run,ref,join,parent,type Sink} from './files.ts'
import type {Entry,Remote,TransferInfo,TransferList,TransferRequest,TransferInspect,FileConfirmation} from './generated.ts'
import {type Words,message} from './words.ts'
import {attachment} from './attachment.ts'
import {eligibleTransfers,transferReceipt} from './transferPlan.ts'
type Handle={createWritable:()=>Promise<Sink>}
type Source={file?:File,entry?:Entry,handle?:Handle,token?:string}
type Progress={bytes:number,rate:number,verifying?:boolean}
type Props={remote:Remote,t:Words,refresh:()=>void,report:(s:string)=>void}
type Retry={task:TransferInfo,source:Source,choice:'rename'|'overwrite'|'restart',name:string,inspection?:TransferInspect,busy:boolean,error:string}
const active=(x:TransferInfo)=>['queued','running','cancel_requested'].includes(x.state)
const leaf=(s:string)=>s.length>0&&s.length<=255&&!s.includes('/')&&!s.includes('\0')&&s!=='.'&&s!=='..'
const text=(e:unknown)=>e instanceof Error?e.message:'IO_ERROR'
const empty={items:[],parallel:2} satisfies TransferList
export function useTransfers({remote,t,refresh,report}:Props){
 const l=(ru:string,en:string)=>t.cancel==='Cancel'?en:ru
 const labels:Record<TransferInfo['state'],string>={queued:t.queued,running:t.running,succeeded:t.OK,failed:l('Ошибка','Failed'),cancel_requested:l('Отмена запрошена','Cancel requested'),canceled:t.CANCELED,unknown:l('Результат неизвестен','Unknown result'),paused:l('Приостановлено после отключения','Paused after disconnect'),skipped:t.skip}
 const scope=`${remote.sid}:${remote.generation}`
 const ready=remote.identityVerified&&remote.state==='ready'&&!remote.stale
 const current=useRef({scope,ready,remote});current.current={scope,ready,remote}
 const [snapshot,setSnapshot]=useState<{scope:string,data:TransferList}>({scope:'',data:empty})
 const data=snapshot.scope===scope?snapshot.data:empty
 const [progress,setProgress]=useState<Record<string,Progress>>({}),[localErrors,localError]=useState<Record<string,string>>({})
 const [retry,setRetry]=useState<Retry>(),[revision,wake]=useState(0)
 const sources=useRef(new Map<string,Source>()),running=useRef(new Map<string,AbortController>())
 const blocked=useRef(new Set<string>())
 const serial=useRef(0),accepted=useRef(0),dialog=useRef<HTMLDialogElement>(null),modalId=useId(),mounted=useRef(true)
 const modalScope=useRef('')
 const isCurrent=(s=scope)=>mounted.current&&current.current.scope===s&&current.current.ready
 const action=<T,>(argument:TransferRequest,signal?:AbortSignal)=>run<T>(remote,{action:'transfer',transfer:argument},{signal})
 function accept(v:TransferList,s=scope,n=++serial.current){if(isCurrent(s)&&n>=accepted.current){accepted.current=n;setSnapshot({scope:s,data:v})}}
 async function sync(){const n=++serial.current;try{accept(await action<TransferList>({op:'list'}),scope,n)}catch(e){if(isCurrent())report(message(t,e))}}
 async function inspect(path:string){return action<TransferInspect>({op:'inspect',path})}
 function setPatch(id:string,p:Progress){if(isCurrent())setProgress(old=>({...old,[id]:p}))}
 function updateLocal(id:string,error:string){if(isCurrent())localError(old=>({...old,[id]:error}))}
 async function picker(entry:Entry){const pick=(window as Window&{showSaveFilePicker?:(v:{suggestedName:string})=>Promise<Handle>}).showSaveFilePicker;return pick?await pick.call(window,{suggestedName:entry.name}):undefined}
 async function enqueue(path:string,source:Source){
  if(!isCurrent())throw Error('DISCONNECTED')
  const task=await action<TransferInfo>({op:'enqueue',direction:source.file?'upload':'download',path,version:source.entry?.version??'',size:source.file?.size??Number(source.entry!.size)})
  if(!isCurrent())return
  sources.current.set(task.id,source)
  await sync();wake(x=>x+1)
 }
 async function download(entry:Entry){try{const handle=await picker(entry);if(isCurrent())await enqueue(entry.path,{entry,handle})}catch(e){if(isCurrent())report(e instanceof DOMException&&e.name==='AbortError'?t.CANCELED:message(t,e))}}
 function upload(dir:string,files:FileList){const batch=Array.from(files);void(async()=>{for(const file of batch){if(!isCurrent())break;try{if(!leaf(file.name))throw Error('INVALID');await enqueue(join(dir,file.name),{file})}catch(e){report(message(t,e));break}}})()}
 useEffect(()=>{mounted.current=true;return()=>{mounted.current=false}},[])
 useEffect(()=>{
  const owned=running.current;return()=>{for(const a of owned.values())a.abort();owned.clear();sources.current.clear();blocked.current.clear();setProgress({});localError({});setRetry(undefined)}
 },[scope,ready])
 useEffect(()=>{
  if(!ready)return
  let stop=false,timer:ReturnType<typeof setTimeout>;const ctrl=new AbortController()
  async function poll(){try{const n=++serial.current;const v=await action<TransferList>({op:'list'},ctrl.signal);if(!stop)accept(v,scope,n)}catch(e){if(!stop&&isCurrent())report(message(t,e))}finally{if(!stop)timer=setTimeout(poll,document.hidden?15000:1000)}}
  void poll();return()=>{stop=true;clearTimeout(timer);ctrl.abort()}
 },[scope,ready])
 useEffect(()=>{
  if(!ready||data!==snapshot.data)return
  for(const task of eligibleTransfers(data.items,sources.current,running.current,blocked.current,data.parallel)){
   const source=sources.current.get(task.id)!
   const abort=new AbortController(),id=task.id;running.current.set(id,abort)
   updateLocal(id,'');const start=performance.now();let last=0
   const measured=(n:number)=>{const now=performance.now();if(now-last>125||n===task.size){last=now;setPatch(id,{bytes:n,rate:Math.round(n*1000/Math.max(1,now-start)),verifying:n===task.size})}}
   void(async()=>{let sink:Sink|undefined
    try{
     if(source.file){await run(remote,{action:'upload',path:task.path,size:task.size,transferId:id,token:source.token??''},{file:source.file,signal:abort.signal,progress:measured});if(isCurrent())refresh()}
     else if(source.entry){if(source.handle){sink=await source.handle.createWritable();await run(remote,{action:'download',...ref(source.entry),size:task.size,transferId:id},{sink,signal:abort.signal,progress:measured});await sink.close()}else await attachment(remote,source.entry,abort.signal,measured,()=>setPatch(id,{bytes:0,rate:0,verifying:true}),id)}
     if(isCurrent())sources.current.delete(id)
    }catch(e){if(isCurrent())blocked.current.add(id);await sink?.abort().catch(()=>{});updateLocal(id,text(e));if(source.file&&isCurrent())refresh()}
    finally{if(isCurrent()){running.current.delete(id);await sync();wake(x=>x+1)}}
   })()
  }
 },[snapshot,revision,scope,ready])
 async function control(arg:TransferRequest){try{accept(await action<TransferList>(arg));if(arg.op==='forget'&&arg.id){sources.current.delete(arg.id);blocked.current.delete(arg.id);updateLocal(arg.id,'')}}catch(e){if(isCurrent())report(message(t,e))}}
 async function openRetry(task:TransferInfo){
  modalScope.current=scope;const source=sources.current.get(task.id)??{}
  const next:Retry={task,source,choice:'restart',name:task.path.split('/').pop()!,busy:true,error:''};setRetry(next)
  try{const inspection=await inspect(task.path);if(isCurrent()&&modalScope.current===scope)setRetry(old=>old?.task.id===task.id?{...old,inspection,choice:task.direction==='upload'&&inspection.exists?'rename':'restart',busy:false}:old)}catch(e){if(isCurrent())setRetry(old=>old?.task.id===task.id?{...old,error:text(e),busy:false}:old)}
 }
 useEffect(()=>{const d=dialog.current;if(retry&&d&&!d.open)d.showModal();else if(!retry&&d?.open)d.close()},[!!retry])
 async function submitRetry(){
  if(!retry||retry.busy||!isCurrent()||modalScope.current!==scope)return
  const r=retry;setRetry({...r,busy:true,error:''})
  try{
   let path=r.task.path,source={...r.source};let size:number,version=''
   if(r.task.direction==='upload'){
    if(!source.file)throw Error('INVALID');size=source.file.size;source.token=undefined
    if(r.choice==='rename'){if(!leaf(r.name)||r.name===r.task.path.split('/').pop())throw Error('INVALID');path=join(parent(path),r.name)}
    const info=await inspect(path);if(!isCurrent())return
    if(info.exists){if(r.choice!=='overwrite'||info.entry?.type!=='file'||r.inspection?.entry?.version!==info.entry.version)throw Error('CONFLICT');const token=await run<FileConfirmation>(remote,{action:'overwrite',query:'upload',path,size});source.token=token.token}
   }else{
    if(!r.inspection?.entry||r.inspection.entry.type!=='file')throw Error('MISSING');const entry=r.inspection.entry;size=Number(entry.size);version=entry.version;source={entry,handle:await picker(entry)}
   }
   if(!isCurrent())return
   const result=await action<TransferList>({op:'retry',id:r.task.id,expected:r.task.state,direction:r.task.direction,path,size,version,confirm:true})
   if(!isCurrent())return
   sources.current.set(r.task.id,source);blocked.current.delete(r.task.id);updateLocal(r.task.id,'');setProgress(old=>{const n={...old};delete n[r.task.id];return n});setRetry(undefined);accept(result);wake(x=>x+1)
  }catch(e){if(isCurrent())setRetry(old=>old?{...old,busy:false,error:text(e)}:old)}
 }
 const panel=<div className="queue transferQueue">
  <div className="bar"><label>{l('Параллельных передач','Parallel transfers')} <select value={data.parallel} disabled={!ready} onChange={e=>void control({op:'configure',parallel:Number(e.target.value)})}>{[1,2,3,4].map(n=><option key={n}>{n}</option>)}</select></label><button disabled={!ready} onClick={()=>void sync()}>{t.reload}</button></div>
  <p className="muted">{l('Очередь сохраняется для этого аккаунта. Передачи допускаются в порядке запросов; загрузки пишутся по очереди (активная может ждать предыдущую запись). Возобновление с позиции не поддерживается. Неизвестный результат требует проверки.','Queue metadata is saved for this account. Files are admitted in request order; uploads serialize writes (a running upload may wait for the previous write). Byte-offset resume is unavailable. Reconcile unknown results before retrying.')}</p>
  {!data.items.length?t.none:data.items.map(x=>{
   const pending=active(x),p=progress[x.id],n=pending?Math.max(x.bytes,p?.bytes??0):x.bytes,rate=pending?p?.rate??0:0,eta=rate>0?Math.ceil(Math.max(0,x.size-n)/rate):null
   const sourceError=localErrors[x.id],receipt=transferReceipt(x,sourceError),status=receipt==='local-failed'?l('Передано сервером, локальная запись не подтверждена','Server delivered; local save not confirmed'):receipt==='delivered'?t.delivered:labels[x.state]
   return <div className="transfer" key={x.id}><strong>{x.direction==='upload'?'↑':'↓'} {x.path.split('/').pop()}</strong> · {status}<small className="transferPath" title={x.path}>{x.path}</small>
    <progress max={Math.max(1,x.size)} value={x.size===0&&x.state==='succeeded'?1:n}/><small>{n.toLocaleString()} / {x.size.toLocaleString()} B{rate>0?' · '+rate.toLocaleString()+' '+t.speed:''}{eta!==null&&eta>0?' · ~'+eta+' s':''}{p?.verifying&&pending?' · '+t.verifying:''}</small>
    {x.sha256&&<small className="transferPath" title={x.sha256}>SHA-256 · {x.sha256}</small>}{(sourceError||x.code&&x.code!=='DELIVERED')&&<small role="status">{message(t,sourceError||x.code)}</small>}
    {x.state==='unknown'&&<small>{l('Файл мог быть записан. Проверьте назначение перед повтором.','The file may have been written. Check the destination before retrying.')}</small>}
    {x.state==='queued'&&sourceError&&<small>{l('Передача не началась. Отмените очередь, затем выберите «Повторить».','Transfer did not start. Cancel the queued item, then choose Retry.')}</small>}
    {x.state==='queued'&&!sources.current.has(x.id)&&<small>{l('Этот вид не имеет исходного локального файла. Отмените и снова выберите файл для повтора.','This view has no local source. Cancel and select the file again to retry.')}</small>}
    <div className="bar">{pending?<button disabled={!ready||x.state==='cancel_requested'} onClick={()=>{void control({op:'cancel',id:x.id}).then(()=>running.current.get(x.id)?.abort())}}>{t.cancel}</button>:<>{(x.state!=='succeeded'||x.direction==='download')&&<button disabled={!ready} onClick={()=>void openRetry(x)}>{t.retry}</button>}{x.state!=='skipped'&&x.state!=='succeeded'&&<button disabled={!ready} onClick={()=>void control({op:'skip',id:x.id})}>{t.skip}</button>}<button disabled={!ready} onClick={()=>void control({op:'forget',id:x.id})}>{t.close}</button></>}</div></div>
  })}
  <dialog ref={dialog} className="browserDialog" aria-labelledby={modalId} onCancel={e=>{e.preventDefault();if(!retry?.busy)setRetry(undefined)}}>{retry&&<><h3 id={modalId}>{t.retry}</h3><p className="transferPath">{retry.task.path}</p>{retry.busy?<p>{t.loading}</p>:<>
   {!retry.inspection?<p>{l('Не удалось проверить путь. Закройте окно и повторите проверку.','Path inspection failed. Close this dialog and retry inspection.')}</p>:retry.task.direction==='upload'?<><label>{l('Локальный исходный файл','Local source file')}<input type="file" onChange={e=>{const file=e.target.files?.[0];if(file)setRetry(r=>r?{...r,source:{file}}:r)}}/></label><p>{retry.source.file?`${retry.source.file.name} · ${retry.source.file.size.toLocaleString()} B`:l('Выберите исходный файл','Choose a source file')}</p>
     <p>{retry.inspection?.exists?l('Назначение уже существует.','Destination already exists.') : l('Назначение отсутствует.','Destination does not exist.')}</p><label><input type="radio" checked={retry.choice==='restart'} disabled={retry.inspection?.exists} onChange={()=>setRetry(r=>r?{...r,choice:'restart'}:r)}/>{l('Записать в исходный путь','Write to original path')}</label><label><input type="radio" checked={retry.choice==='rename'} onChange={()=>setRetry(r=>r?{...r,choice:'rename'}:r)}/>{l('Новое имя','Rename destination')}</label>{retry.choice==='rename'&&<input aria-label={t.name} value={retry.name} maxLength={255} onChange={e=>setRetry(r=>r?{...r,name:e.target.value}:r)}/>}
     {retry.inspection?.entry?.type==='file'&&<label><input type="radio" checked={retry.choice==='overwrite'} onChange={()=>setRetry(r=>r?{...r,choice:'overwrite'}:r)}/>{t.overwrite}</label>}</>:<p>{retry.inspection?.entry?`${l('Текущий источник','Current source')}: ${retry.inspection.entry.size} B · ${new Date(retry.inspection.entry.modified*1000).toLocaleString()}`:t.MISSING}{retry.inspection.entry&&retry.inspection.entry.version!==retry.task.version?' · '+l('Версия изменилась','Version changed'):''}</p>}
     {retry.task.direction==='download'&&<small>{l('Повтор скачивает текущие байты. Совпадающие размер и время не гарантируют прежнее содержимое; SHA-256 будет рассчитан заново.','Retry downloads the current bytes. Matching size and timestamp do not prove identical content; SHA-256 will be calculated anew.')}</small>}{retry.error&&<p role="alert">{message(t,retry.error)}</p>}</>}
   <div className="bar"><button disabled={retry.busy} onClick={()=>setRetry(undefined)}>{t.cancel}</button><button disabled={retry.busy||!retry.inspection||retry.task.direction==='upload'&&!retry.source.file||retry.task.direction==='download'&&retry.inspection.entry?.type!=='file'} onClick={()=>void submitRetry()}>{l('Подтвердить повтор','Confirm retry')}</button></div></>}</dialog>
 </div>
 return {upload,download,panel,count:data.items.filter(active).length}
}
