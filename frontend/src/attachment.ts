import {api} from './api.ts'
import type {Remote,Entry} from './generated.ts'

export async function attachment(remote:Remote,entry:Entry,signal:AbortSignal,progress:(bytes:number)=>void,verify:()=>void,transferId?:string){
 const {id}=await api.grant({sid:remote.sid,generation:remote.generation,path:entry.path,version:entry.version,size:Number(entry.size),transferId})
 const cancel=()=>{void api.cancelDownload(id,{}).catch(()=>{})}
 signal.addEventListener('abort',cancel)
 try{
  if(signal.aborted){cancel();throw Error('CANCELED')}
  const link=document.createElement('a')
  link.href='/api/v1/downloads/'+encodeURIComponent(id)+'/bytes'
  link.download=''
  document.body.append(link)
  try{link.click()}finally{link.remove()}
  while(!signal.aborted){
   await new Promise(resolve=>setTimeout(resolve,400))
   const status=await api.downloadState(id)
   if(status.state==='verifying')verify()
   else if(status.state==='running'||status.state==='delivered'){
    progress(status.bytes)
    if(status.state==='delivered')return
   }else if(status.state!=='queued')throw Error(status.state)
  }
  throw Error('CANCELED')
 }catch(e){if(!signal.aborted)cancel();throw e}
 finally{signal.removeEventListener('abort',cancel)}
}
