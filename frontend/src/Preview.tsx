import {useEffect,useRef,useState} from 'react'
import {memorySink,run,ext,ref} from './files.ts'
import type {Entry,Remote} from './generated.ts'
import {type Words,message} from './words.ts'

const raster:Record<string,string>={png:'image/png',jpg:'image/jpeg',jpeg:'image/jpeg',gif:'image/gif',webp:'image/webp'}
const media:Record<string,string>={mp4:'video/mp4',webm:'video/webm',mp3:'audio/mpeg',ogg:'audio/ogg',wav:'audio/wav'}
export function visual(name:string){const k=ext(name);return Object.hasOwn(raster,k)||['mp4','webm'].includes(k)}
export type Cache=Map<string,Blob>
type Props={t:Words,remote:Remote,entry:Entry,cache:Cache,small?:boolean}
async function thumbnail(blob:Blob,url:string){
 const video=blob.type.startsWith('video')
 const el=video?document.createElement('video'):new Image()
 await new Promise<void>((ok,fail)=>{
  const timer=setTimeout(()=>fail(Error('UNSUPPORTED')),6000)
  el.onerror=()=>{clearTimeout(timer);fail(Error('UNSUPPORTED'))}
  const done=()=>{clearTimeout(timer);ok()}
  if(el instanceof HTMLVideoElement){el.muted=true;el.onloadeddata=done}else el.onload=done
  el.src=url
 })
 const w=el instanceof HTMLVideoElement?el.videoWidth:el.naturalWidth
 const h=el instanceof HTMLVideoElement?el.videoHeight:el.naturalHeight
 if(!w||!h||w*h>32000000)throw Error('LIMIT')
 const canvas=document.createElement('canvas'),ratio=Math.min(1,192/Math.max(w,h))
 canvas.width=Math.max(1,w*ratio);canvas.height=Math.max(1,h*ratio)
 canvas.getContext('2d')!.drawImage(el,0,0,canvas.width,canvas.height)
 return new Promise<Blob>((ok,fail)=>canvas.toBlob(b=>b?ok(b):fail(Error('UNSUPPORTED'))))
}
// Limit simultaneous thumbnail requests independently of the visible grid.
let outstanding=0
export function Preview({t,remote,entry,cache,small=false}:Props){
 const [value,set]=useState<{type:string,src:string}>()
 const container=useRef<HTMLDivElement>(null)
 useEffect(()=>{
  let url='',started=false
  const abort=new AbortController()
  const key=entry.path+'\0'+entry.version
  const load=async()=>{
   if(started)return
   started=true
   const cached=small&&cache.get(key)
   const suffix=ext(entry.name)
   const mime=Object.hasOwn(raster,suffix)?raster[suffix]:Object.hasOwn(media,suffix)?media[suffix]:'text/plain'
   if(!cached){
    if(small&&remote.capabilities.ffmpeg==='available'&&suffix!=='gif'){
     const mem=memorySink(262144)
     try{
      await run(remote,{action:'thumbnail',...ref(entry)},{signal:abort.signal,sink:mem.sink})
      if(abort.signal.aborted)return
      const result=mem.blob('image/jpeg')
      if(cache.size>=64)cache.delete(cache.keys().next().value!)
      cache.set(key,result)
      url=URL.createObjectURL(result);set({type:'image',src:url});return
     }catch{if(abort.signal.aborted)return}
    }
    const limit=small?4<<20:mime==='text/plain'?1<<20:25<<20
    if(Number(entry.size)>limit)throw Error('LIMIT')
    const mem=memorySink(limit)
    await run(remote,{action:'preview',...ref(entry)},{signal:abort.signal,sink:mem.sink})
    const blob=mem.blob(mime)
    if(mime==='text/plain'){
     const text=new TextDecoder('utf-8',{fatal:true}).decode(await blob.arrayBuffer())
     if(text.includes('\0'))throw Error('UNSUPPORTED')
     if(!abort.signal.aborted)set({type:'text',src:text})
     return
    }
    if(abort.signal.aborted)return
    url=URL.createObjectURL(blob)
    if(small){
     const result=await thumbnail(blob,url)
     URL.revokeObjectURL(url)
     if(abort.signal.aborted)return
     if(cache.size>=64)cache.delete(cache.keys().next().value!)
     cache.set(key,result);url=URL.createObjectURL(result)
    }
   }else url=URL.createObjectURL(cached)
   if(!abort.signal.aborted)set({type:small?'image':mime.split('/')[0],src:url})
  }
  set(undefined)
  let timer=0
  const start=()=>{
   if(started||abort.signal.aborted)return
   if(small&&outstanding>=2){clearTimeout(timer);timer=window.setTimeout(start,150);return}
   outstanding++
   void load().catch(e=>{if(!abort.signal.aborted)set({type:'error',src:e.message==='LIMIT'?'LIMIT':'UNSUPPORTED'})}).finally(()=>outstanding--)
  }
  const observer=new IntersectionObserver(rows=>{if(rows.some(r=>r.isIntersecting))start()})
  observer.observe(container.current!)
  return ()=>{clearTimeout(timer);observer.disconnect();abort.abort();if(url)URL.revokeObjectURL(url)}
 },[entry.path,entry.version,small,remote.sid])
 const fail=()=>set({type:'error',src:'UNSUPPORTED'})
 return <div ref={container} className={small?'thumb':'preview'}>
  {!value?small?'…':t.loading:value.type==='text'?<pre>{value.src}</pre>:value.type==='error'?small?'◇':message(t,value.src):value.type==='image'?<img src={value.src} alt={entry.name} onError={fail}/>:value.type==='video'?<video controls src={value.src} onError={fail}/>:<audio controls src={value.src} onError={fail}/>}
 </div>
}
