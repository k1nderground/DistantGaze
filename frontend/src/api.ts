import {client,type CoreEvent,type Failure,type Job,type Settings,type Notice} from './generated.ts'

let csrf = ''
export const api = client(async <T>(method:string,path:string,body?:object):Promise<T> => {
  const headers:Record<string,string> = {}
  if(body) {
    headers['Content-Type']='application/json'
    if(csrf){
      headers['X-CSRF-Token']=csrf
      headers['Idempotency-Key']=crypto.randomUUID()
    }
  }
  const response=await fetch('/api/v1'+path,{
    method,headers,body:JSON.stringify(body),redirect:'error',cache:'no-store',
    signal:AbortSignal.timeout(path.startsWith('/github/')?15000:10000)
  })
  const value=await response.json()
  if(!response.ok) throw new Error((value as Failure).error.code)
  return value.data
})
export async function connect(ticket:string){
  csrf=(await (ticket?api.exchange({ticket}):api.session())).csrf
}

export type Snapshot={settings:Settings, notices:Notice[], jobs:Job[]}
export async function snapshot():Promise<Snapshot>{
  const [settings,notices,jobs]=await Promise.all([api.settings(),api.notices(),api.jobs()])
  return {settings,notices:notices.items,jobs:jobs.items}
}
export function subscribe(refresh:()=>void,offline:()=>void,expired:()=>void){
  const subscriptionId=crypto.randomUUID()
  let cursor:{epoch:string,seq:number}|undefined
  let socket:WebSocket, timer:number, closed=false, attempt=0
  function open(){
    socket=new WebSocket('ws://'+location.host+'/api/v1/ws')
    socket.onopen=()=>socket.send(JSON.stringify({type:'hello',csrf}))
    socket.onmessage=({data})=>{
      const msg=JSON.parse(data)
      if(msg.type==='ack'){
        if(!msg.subscriptionId){
          socket.send(JSON.stringify({type:'subscribe',sid:null,subscriptionId,topics:['notifications','jobs'],cursor}))
        }else{
          cursor=msg.cursor
          attempt=0
          refresh()
        }
        return
      }
      const event:CoreEvent=msg
      if(event.v!==1||event.subscriptionId!==subscriptionId||event.sid!==null)return
      const gap=cursor?.epoch!==event.epoch||cursor.seq+1!==event.seq
      cursor={epoch:event.epoch,seq:event.seq}
      if(gap||event.type!=='heartbeat')refresh()
    }
    socket.onclose=()=>{
      if(closed)return
      offline()
      timer=window.setTimeout(async()=>{
        try{
          const current=await api.session()
          if(closed)return
          if(current.csrf!==csrf){expired();return}
        }catch(e){if(!closed&&e instanceof Error&&e.message==='AUTH_REQUIRED'){expired();return}}
        if(!closed)open()
      },Math.min(30000,1000*2**attempt++)*(0.8+Math.random()*0.4))
    }
  }
  open()
  return ()=>{closed=true;clearTimeout(timer);socket.close()}
}

export function workspaceSocket(sid:string,generation:number,request:Omit<import('./generated.ts').StreamRequest,'id'>,onSent?:()=>void){
 const id=crypto.randomUUID()
 const socket=new WebSocket('ws://'+location.host+'/api/v1/connections/'+encodeURIComponent(sid)+'/streams/'+id)
 socket.binaryType='arraybuffer'
 socket.onopen=()=>{
  socket.send(JSON.stringify({csrf,generation,request:{...request,id}}))
  onSent?.()
 }
 return socket
}
