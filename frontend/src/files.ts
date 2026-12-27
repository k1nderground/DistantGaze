import {sha256} from '@noble/hashes/sha2.js'
import {bytesToHex} from '@noble/hashes/utils.js'
import type {Remote,StreamRequest,Directory,Entry} from './generated.ts'
import {workspaceSocket} from './api.ts'
export type Command=Omit<StreamRequest,'id'>
export type Sink={write:(chunk:Uint8Array<ArrayBuffer>)=>Promise<void>,close:()=>Promise<void>,abort:()=>Promise<void>}
export class UnknownMutation extends Error{
 readonly target:string
 constructor(req:Command){
  super('OUTCOME_UNKNOWN')
  this.target=[req.path,req.dest].filter(Boolean).join(' → ')
 }
}
type Options={trackMutation?:boolean,onJob?:(id:string)=>void,onLog?:(data:Uint8Array)=>void,signal?:AbortSignal,file?:File,sink?:Sink,progress?:(n:number)=>void}
export function run<T=unknown>(remote:Remote,req:Command,opt:Options={}):Promise<T>{
 return new Promise((resolve,reject)=>{
  if(opt.signal?.aborted){reject(Error('CANCELED'));return}
  let sent=false
  const ws=workspaceSocket(remote.sid,remote.generation,req,()=>{sent=true})
  let n=0,ended=false
  const hash=sha256.create()
  function finish(error?:string|UnknownMutation,data?:T){
   if(ended)return
   ended=true
   opt.signal?.removeEventListener('abort',cancel)
   ws.onopen=null
   ws.close()
   if(error)reject(typeof error==='string'?Error(error):error);else resolve(data as T)
  }
  function interrupted(reason:string){
   finish(sent&&opt.trackMutation?new UnknownMutation(req):reason)
  }
  function cancel(){interrupted('CANCELED')}
  opt.signal?.addEventListener('abort',cancel)
  ws.onclose=()=>interrupted('DISCONNECTED')
  ws.onmessage=async({data})=>{
   try{
    if(data instanceof ArrayBuffer){
     if(opt.onLog){opt.onLog(new Uint8Array(data));ws.send(new Uint8Array([1]));return}
     if(!opt.sink)throw Error()
     const b=new Uint8Array(data)
     hash.update(b);await opt.sink.write(b)
     n+=b.length;opt.progress?.(n)
     ws.send(new Uint8Array([1]));return
    }
    const msg=JSON.parse(data)
    if(msg.type==='job'&&(req.action==='docker'||req.action==='browser')){opt.onJob?.(msg.jobId);return}
    if(msg.error==='CANCELED'){interrupted(msg.error);return}
    if(msg.error){finish(msg.error);return}
    if(msg.type==='pull'&&opt.file){
     opt.progress?.(n)
     if(n===opt.file.size){ws.send(new TextEncoder().encode(bytesToHex(hash.digest())));return}
     const b=new Uint8Array(await opt.file.slice(n,n+262144).arrayBuffer())
     hash.update(b);n+=b.length;ws.send(b);return
    }
    if(opt.sink&&bytesToHex(hash.digest())!==msg.data.sha256){finish('INTEGRITY');return}
    finish(undefined,msg.data)
   }catch{interrupted('IO_ERROR')}
  }
 })
}
export async function list(remote:Remote,path:string,signal:AbortSignal,poll=false){
 const result=await run<Directory>(remote,{action:'list',path,mode:poll?'poll':''},{signal})
 while(result.cursor){
  const next=await run<Directory>(remote,{action:'list',token:result.cursor,offset:result.items.length},{signal})
  result.items.push(...next.items);result.cursor=next.cursor
 }
 return result
}
export function memorySink(max:number){
 const chunks:Uint8Array<ArrayBuffer>[]=[]
 let size=0
 const sink:Sink={async write(b){size+=b.length;if(size>max)throw Error('LIMIT');chunks.push(b)},async close(){},async abort(){chunks.length=0}}
 return {sink,blob:(type:string)=>new Blob(chunks,{type})}
}
export const ref=(e:Entry)=>({path:e.path,version:e.version})
export const join=(p:string,name:string)=>(p==='/'?'':p)+'/'+name
export const parent=(p:string)=>p.slice(0,p.lastIndexOf('/'))||'/'
export {ext} from './toolTabs.ts'
