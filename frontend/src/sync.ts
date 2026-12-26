import {run} from './files.ts'
import type {Remote,SyncCursor} from './generated.ts'

const changes=new EventTarget()
export function scope(r:Remote){return JSON.stringify([r.sid,r.generation])}
export function delay(base:number,hidden:boolean,failures:number,watching:boolean){
 return Math.min(60000,base*(hidden?6:watching?3:1)*2**Math.min(3,failures))
}
const watched=new Set<string>()
export function subscribe(r:Remote,agent:(running:boolean)=>void){
 const key=scope(r),ctrl=new AbortController()
 let timer=0,epoch='',sequence=0,failures=0
 async function loop(){
  try{
   const next=await run<SyncCursor>(r,{action:'sync',token:epoch,offset:sequence},{signal:ctrl.signal})
   if(ctrl.signal.aborted)return
   agent(next.running);watchState(r,next.running)
   if(next.changed||next.gap||failures)changes.dispatchEvent(new Event(key))
   epoch=next.epoch;sequence=next.sequence;failures=0
  }catch{if(ctrl.signal.aborted)return;failures++;epoch='';watched.delete(key);agent(false)}
  if(!ctrl.signal.aborted)timer=window.setTimeout(loop,failures?delay(800,false,failures,false):250)
 }
 void loop()
 return ()=>{ctrl.abort();clearTimeout(timer);watched.delete(key)}
}
export function watchState(r:Remote,on:boolean){if(on)watched.add(scope(r));else watched.delete(scope(r))}
export function adaptive(r:Remote,base:number,read:(signal:AbortSignal)=>Promise<void>){
 const ctrl=new AbortController(),key=scope(r)
 let timer=0,running=false,queued=false,failures=0
 const schedule=(ms:number)=>{clearTimeout(timer);timer=window.setTimeout(tick,ms)}
 async function tick(){
  if(ctrl.signal.aborted)return
  if(running){queued=true;return}
  running=true
  try{if(!document.hidden)await read(ctrl.signal);failures=0}catch{failures++}
  finally{running=false;if(!ctrl.signal.aborted)schedule(queued?300:delay(base,document.hidden,failures,watched.has(key)));queued=false}
 }
 const wake=()=>schedule(180)
 changes.addEventListener(key,wake);document.addEventListener('visibilitychange',wake);schedule(base)
 return ()=>{ctrl.abort();clearTimeout(timer);changes.removeEventListener(key,wake);document.removeEventListener('visibilitychange',wake)}
}
