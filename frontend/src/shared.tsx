import {useEffect,useRef,useState,type ReactNode} from 'react'
import {clamp,duration,remaining,type ToastItem} from './timing.ts'
import type {Labels} from './language.ts'

export function Waves(){
 return <svg className="waves" viewBox="0 0 1440 300" preserveAspectRatio="none" aria-hidden="true">
  <defs><linearGradient id="tide"><stop stopColor="var(--wave-teal)"/><stop offset=".62" stopColor="var(--wave-green)"/><stop offset="1" stopColor="#92bb52"/></linearGradient></defs>
  <g stroke="url(#tide)" fill="none">{Array.from({length:28},(_,i)=>
   <path key={i} d={`M-60 ${90+i*6} C280 ${-160+i*13} 400 ${420-i*6} 750 ${190+i*2} S1160 ${-45+i*11} 1510 ${130-i*3}`}/>)}</g>
 </svg>
}

export function Split({label,left,right}:{label:string,left:ReactNode,right:ReactNode}){
 const ref=useRef<HTMLDivElement>(null)
 const [width,setWidth]=useState(42)
 const frame=useRef(0)
 function resize(value:number){
  const w=ref.current!.clientWidth
  const min=28000/w
  setWidth(clamp(value,min,100-min-700/w))
 }
 useEffect(()=>{
  const observer=new ResizeObserver(()=>{if(ref.current!.clientWidth>620)resize(width)})
  observer.observe(ref.current!)
  return ()=>{observer.disconnect();cancelAnimationFrame(frame.current)}
 },[width])
 return <div ref={ref} className="split" style={{gridTemplateColumns:`${width}% 7px 1fr`}}>
  <section>{left}</section>
  <div role="separator" aria-label={label} aria-orientation="vertical" aria-valuenow={Math.round(width)} tabIndex={0}
   onDoubleClick={()=>resize(42)}
   onPointerDown={e=>e.currentTarget.setPointerCapture(e.pointerId)}
   onPointerMove={e=>{
    if(!e.currentTarget.hasPointerCapture(e.pointerId))return
    const box=ref.current!.getBoundingClientRect()
    cancelAnimationFrame(frame.current)
    frame.current=requestAnimationFrame(()=>resize(100*(e.clientX-box.left)/box.width))
   }}
   onKeyDown={e=>{
    if(e.key==='ArrowRight'||e.key==='ArrowLeft'||e.key==='Home'){
     e.preventDefault();resize(e.key==='Home'?42:width+(e.key==='ArrowLeft'?-2:2))
    }
   }}/>
  <section>{right}</section>
 </div>
}

function Toast({item,t,remove}:{item:ToastItem,t:Labels,remove:()=>void}){
 const total=duration(item)
 const [left,setLeft]=useState(total)
 const [hover,setHover]=useState(false)
 const [focus,setFocus]=useState(false)
 const [closing,setClosing]=useState(false)
 const [busy,setBusy]=useState(false)
 const [failed,setFailed]=useState(false)
 const [now,setNow]=useState(Date.now)
 useEffect(()=>{
  if(!Number.isFinite(total)&&!item.action)return
  let previous=performance.now()
  const timer=setInterval(()=>{
   const time=performance.now(),delta=time-previous
   previous=time
   setLeft(value=>remaining(value,delta,hover||focus||busy||failed))
   setNow(Date.now())
  },100)
  return ()=>clearInterval(timer)
 },[hover,focus,busy,failed,total,item.action])
 useEffect(()=>{if(left===0)setClosing(true)},[left])
 useEffect(()=>{
  if(!closing)return
  const timer=setTimeout(remove,160)
  return ()=>clearTimeout(timer)
 },[closing,remove])
 const action=item.action
 return <article className={'toast '+item.level+(closing?' leaving':'')} role={item.level==='error'?'alert':'status'}
   onMouseEnter={()=>setHover(true)} onMouseLeave={()=>setHover(false)}
   onFocus={()=>setFocus(true)} onBlur={e=>setFocus(e.currentTarget.contains(e.relatedTarget))}>
  <span aria-hidden="true">{{success:'✓',warning:'⚠',error:'!',info:'ⓘ'}[item.level]}</span>
  <strong>{failed?t.failed:item.title}</strong>
  {action&&(action.expires<=now?t.expired:<button disabled={busy} onClick={async()=>{
   if(Date.now()>=action.expires)return
   setBusy(true)
   try{await action.run();setClosing(true)}catch{setFailed(true)}finally{setBusy(false)}
  }}>{action.label} · {Math.ceil((action.expires-now)/1000)}</button>)}
  <button aria-label={t.close} title={t.close} onClick={()=>setClosing(true)}>×</button>
  {Number.isFinite(total)&&<progress aria-label={item.title} max={total} value={left}/>}
 </article>
}
export function Toasts({items,t,dismiss}:{items:ToastItem[],t:Labels,dismiss:(id:string)=>void}){
 return <aside>{items.slice(0,3).map(item=><Toast key={item.id} item={item} t={t} remove={()=>dismiss(item.id)}/>)}</aside>
}
