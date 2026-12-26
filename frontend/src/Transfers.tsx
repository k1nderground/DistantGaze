import {useState,useRef,useEffect} from 'react'
import {run,memorySink,ref,join,type Sink} from './files.ts'
import type {Entry,Remote} from './generated.ts'
import {type Words,message} from './words.ts'
type Handle={createWritable:()=>Promise<Sink>}
type Task={id:string,name:string,size:number,file?:File,entry?:Entry,path:string,handle?:Handle,progress:number,rate:number,state:string}
type Props={remote:Remote,t:Words,refresh:()=>void,report:(s:string)=>void}
export function useTransfers({remote,t,refresh,report}:Props){
 const [tasks,set]=useState<Task[]>([])
 const running=useRef<{id:string,abort:AbortController}|null>(null)
 const mounted=useRef(true)
 function patch(id:string,change:Partial<Task>){if(mounted.current)set(old=>old.map(x=>x.id===id?{...x,...change}:x))}
 function enqueue(path:string,file?:File,entry?:Entry,handle?:Handle){
  set(old=>[...old.slice(-99),{id:crypto.randomUUID(),path,file,entry,handle,name:file?.name??entry!.name,size:file?.size??Number(entry!.size),progress:0,rate:0,state:'queued'}])
 }
 async function download(entry:Entry){
  const picker=(window as Window&{showSaveFilePicker?:(v:{suggestedName:string})=>Promise<Handle>}).showSaveFilePicker
  if(!picker&&Number(entry.size)>25<<20){report(t.unsupportedDownload);return}
  try{enqueue(entry.path,undefined,entry,picker?await picker.call(window,{suggestedName:entry.name}):undefined)}catch{report(t.CANCELED)}
 }
 useEffect(()=>()=>{mounted.current=false;running.current?.abort.abort()},[])
 useEffect(()=>{
  if(remote.stale){
   running.current?.abort.abort()
   if(tasks.some(x=>x.state==='queued'))set(old=>old.map(x=>x.state==='queued'?{...x,state:'DISCONNECTED'}:x))
   return
  }
  if(running.current)return
  const task=tasks.find(x=>x.state==='queued');if(!task)return
  const {id,file,entry,path,size}=task
  const abort=new AbortController()
  running.current={id,abort}
  patch(id,{state:'running'})
  const start=performance.now()
  let last=0
  const progress=(n:number)=>{
   const now=performance.now()
   if(now-last>125||n===size){last=now;patch(id,{progress:n,rate:Math.round(n*1000/Math.max(1,now-start)),state:n===size?'verifying':'running'})}
  }
  void (async()=>{
   let sink:Sink|undefined
   try{
    if(file)await run(remote,{action:'upload',path,size},{signal:abort.signal,file,progress})
    else if(entry){
     const memory=memorySink(25<<20)
     sink=task.handle?await task.handle.createWritable():memory.sink
     await run(remote,{action:'download',...ref(entry)},{signal:abort.signal,sink,progress})
     await sink.close()
     if(!task.handle){
      const a=document.createElement('a')
      a.href=URL.createObjectURL(memory.blob('application/octet-stream'));a.download=entry.name;a.click()
      setTimeout(()=>URL.revokeObjectURL(a.href),30000)
     }
    }
    patch(id,{state:'OK'});if(file)refresh()
   }catch(e){
    await sink?.abort().catch(()=>{})
    patch(id,{state:e instanceof Error?e.message:'IO_ERROR'})
   }finally{running.current=null}
  })()
 },[tasks,remote.stale])
 function upload(dir:string,files:FileList){
  if(tasks.filter(x=>x.state==='queued').length+files.length>90){report(t.LIMIT);return}
  for(const file of files)enqueue(join(dir,file.name),file)
 }
 const panel=<div className="queue">{!tasks.length?t.none:tasks.map(x=><div className="transfer" key={x.id}>
  <strong>{x.file?'↑':'↓'} {x.name}</strong> · {message(t,x.state)}
  <progress max={Math.max(1,x.size)} value={x.progress}/>
  <small>{x.progress.toLocaleString()} / {x.size.toLocaleString()} B · {x.rate.toLocaleString()} {t.speed}</small>
  {['queued','running','verifying'].includes(x.state)?<button onClick={()=>running.current?.id===x.id?running.current.abort.abort():patch(x.id,{state:'CANCELED'})}>{t.cancel}</button>:
   <>{x.state!=='OK'&&<button onClick={()=>patch(x.id,{state:'queued',progress:0})}>{t.retry}</button>}<button onClick={()=>set(old=>old.filter(v=>v!==x))}>{t.close}</button></>}
 </div>)}</div>
 return {upload,download,panel,count:tasks.filter(x=>['queued','running','verifying'].includes(x.state)).length}
}
