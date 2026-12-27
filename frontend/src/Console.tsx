import {Icon} from './Icon.tsx'
import {useTabList} from './tabList.ts'
import {observeFont} from './operation.ts'
import {WorkMenu} from './WorkMenu.tsx'
import {useEffect,useRef,useState} from 'react'
import {Terminal} from '@xterm/xterm'
import {FitAddon} from '@xterm/addon-fit'
import {SearchAddon} from '@xterm/addon-search'
import '@xterm/xterm/css/xterm.css'
import {workspaceSocket} from './api.ts'
import type {Remote,LayoutTerminal,Layout} from './generated.ts'
import {message,type Words} from './words.ts'
import {shellMode} from './shell.ts'
import {run} from './files.ts'

type Tab={docker?:import('./generated.ts').DockerRequest,id:number,path:string,mode:string}
type CwdIntent={eligible:()=>boolean,offer:()=>void}
type Controller={change:(path:string,intent:CwdIntent)=>void,find:(text:string)=>void}
type Log={arguments:string,module:string,operation:string,result:string,at:string,exit:number|null}
type Props={problems:(el:HTMLDivElement|null)=>void,lang:"ru"|"en",consent:boolean,allow:()=>void,t:Words,remote:Remote,active:boolean,request?:(current:Remote)=>string|undefined,report:(text:string)=>void,restore?:{id:number,terminals:LayoutTerminal[],split:Layout['terminalSplit'],active:number},onSnapshot?:(terminals:LayoutTerminal[],split:NonNullable<Layout['terminalSplit']>,active:number)=>void}
export function Emulator({tab,t,remote,register,fallback,report,onCwd,onEnded}:{tab:Tab,t:Words,remote:Remote,register:(v?:Controller)=>void,fallback:(p:string)=>void,report:Props['report'],onCwd?:(path:string)=>void,onEnded?:()=>void}){
 const root=useRef<HTMLDivElement>(null)
 const [ended,setEnded]=useState(false)
 const latest=useRef({t,report,fallback,onCwd,onEnded});latest.current={t,report,fallback,onCwd,onEnded}
 useEffect(()=>{
  const el=root.current!
  let focusTarget=document.activeElement,focusIntended=true
  const moved=(e:Event)=>{if(!el.contains(e.target as Node)&&e.target!==focusTarget)focusIntended=false}
  const focusIfIntended=()=>{if(el.clientWidth&&el.clientHeight&&(focusIntended&&document.activeElement===focusTarget||el.contains(document.activeElement)))term.focus()}
  document.addEventListener('focusin',moved)
  document.addEventListener('pointerdown',moved)
  const typed=(e:Event)=>{if(!el.contains(e.target as Node))focusIntended=false}
  document.addEventListener('keydown',typed)
  const term=new Terminal({scrollback:4000,fontSize:13,fontFamily:'Menlo,Consolas,monospace',allowProposedApi:false,linkHandler:{activate:()=>{}},theme:{background:'#121c18',foreground:'#e1f1e8',cursor:'#4bc49a'}})
  const fit=new FitAddon(),search=new SearchAddon()
  term.loadAddon(fit);term.loadAddon(search);term.open(el);fit.fit()
  term.parser.registerOscHandler(52,()=>true)
  const ws=workspaceSocket(remote.sid,remote.generation,{action:tab.docker?'docker-exec':'terminal',docker:tab.docker,path:tab.path,mode:tab.mode,cols:term.cols,rows:term.rows})
  const encoder=new TextEncoder()
  let unsafeUntil=0
  let ready=false,pending:{path:string,intent:CwdIntent}|undefined,disposed=false
  const send=(b:Uint8Array)=>{
   if(!ready||ws.readyState!==1)return
   if(ws.bufferedAmount>1048576||b.length>1048576){latest.current.report(latest.current.t.LIMIT);return}
   for(let i=0;i<b.length;i+=65536)ws.send(b.slice(i,i+65536))
  }
  term.onData(data=>{
   if(pending)focusIntended=false
   if(/[\r\n\x03\x04\x1a]/.test(data))unsafeUntil=performance.now()+750
   send(encoder.encode(data))
  })
  term.onBinary(data=>send(Uint8Array.from(data,c=>c.charCodeAt(0))))
  const paste=(text:string)=>{
   if(text&&(!/[\r\n]/.test(text)||confirm(latest.current.t.pasteLines)))term.paste(text)
  }
  const manual=()=>paste(prompt(latest.current.t.manualPaste)??'')
  const nativePaste=(event:ClipboardEvent)=>{
   event.preventDefault();event.stopImmediatePropagation()
   if(event.clipboardData)paste(event.clipboardData.getData('text/plain'))
   else manual()
  }
  el.addEventListener('paste',nativePaste,true)
  term.attachCustomKeyEventHandler(e=>{
   const mac=/Mac/.test(navigator.platform),key=e.key.toLowerCase()
   if(!(mac?e.metaKey:e.ctrlKey&&e.shiftKey)||!['c','v'].includes(key))return true
   if(e.type==='keydown'){
    if(mac&&key==='v')return false // Allow Safari's trusted paste event.
    e.preventDefault()
    if(key==='c'){
     if(!navigator.clipboard)latest.current.report(latest.current.t.DENIED)
     else void navigator.clipboard.writeText(term.getSelection()).catch(()=>latest.current.report(latest.current.t.DENIED))
    }else if(!navigator.clipboard?.readText)manual()
    else void navigator.clipboard.readText().then(paste,manual)
   }
   return false
  })
  term.onResize(({cols,rows})=>{if(ready&&ws.readyState===1)ws.send(JSON.stringify({action:'resize',cols,rows}))})
  const stopFont=observeFont(size=>{
   term.options.fontSize=size
   if(el.clientWidth>40&&el.clientHeight>32)fit.fit()
  })
  const observer=new ResizeObserver(()=>{if(el.clientWidth>40&&el.clientHeight>32)fit.fit()})
  observer.observe(el)
  ws.onmessage=e=>{
   if(e.data instanceof ArrayBuffer){term.write(new Uint8Array(e.data),()=>{if(ws.readyState===1)ws.send(JSON.stringify({action:"ack"}))});return}
   const msg=JSON.parse(e.data)
   if(msg.error){latest.current.report(message(latest.current.t,msg.error));return}
   if(msg.type==='ready'){ready=true;fit.fit();focusIfIntended()}
   if(msg.type==='cwd'){
    const request=pending;pending=undefined
    if(!request||disposed)return
    if(!msg.changed){
     const stillOwnsFocus=focusIntended&&(document.activeElement===focusTarget||el.contains(document.activeElement))
     if(stillOwnsFocus&&el.clientWidth&&el.clientHeight&&request.intent.eligible())latest.current.fallback(request.path)
     else request.intent.offer()
    }else {latest.current.onCwd?.(request.path);if(request.intent.eligible())focusIfIntended()}
   }
  }
  ws.onclose=()=>{ready=false;if(!disposed){setEnded(true);latest.current.onEnded?.()}}
  register({change:(path,intent)=>{
   if(performance.now()<unsafeUntil||!ready||pending||tab.mode!=='bash'||ws.readyState!==1){latest.current.fallback(path);return}
   focusTarget=document.activeElement;focusIntended=true;pending={path,intent};ws.send(JSON.stringify({action:'cwd',path}))
  },find:value=>search.findNext(value)})
  return ()=>{disposed=true;document.removeEventListener('focusin',moved);document.removeEventListener('pointerdown',moved);document.removeEventListener('keydown',typed);el.removeEventListener('paste',nativePaste,true);register();stopFont();observer.disconnect();ws.close();term.dispose()}
 },[tab,remote.sid,remote.generation])
 return <div className="emulator"><div ref={root}/>{ended&&<span role="status">{t.terminalEnded}</span>}</div>
}
export function Console({problems,lang,consent,allow,remote,t,active,request,report,restore,onSnapshot}:Props){
 const [tabs,setTabs]=useState<Tab[]>([])
 const [selected,setSelected]=useState(0)
 const navigation=useRef(0),requests=useRef(0)
 const select=(id:number)=>{navigation.current++;setSelected(id)}
 const [offer,setOffer]=useState<string>()
 const [mode,setMode]=useState('auto')
 const [split,setSplit]=useState<NonNullable<Layout['terminalSplit']>>('single')
 const [descriptors,setDescriptors]=useState<LayoutTerminal[]>([]),[cwd,setCwd]=useState<Record<number,string>>({})
 const snapshot=useRef(onSnapshot);snapshot.current=onSnapshot
 useEffect(()=>{if(!restore)return;setOffer(undefined);setDescriptors(restore.terminals.filter(d=>!tabs.some(t=>t.id===d.id)));setSplit(restore.split??'single');if(restore.active)select(restore.active);serial.current=Math.max(serial.current,...restore.terminals.map(t=>t.id),0)},[restore?.id])
 const [panel,setPanel]=useState<'pty'|'activity'|'problems'>('pty')
 const panelSelect=(value:typeof panel)=>{navigation.current++;setPanel(value)}
 const current=useRef({active,selected,panel,sid:remote.sid,generation:remote.generation})
 current.current={active,selected,panel,sid:remote.sid,generation:remote.generation}
 const activity=panel==='activity',setActivity=(value:boolean)=>panelSelect(value?'activity':'pty')
 const [logs,setLogs]=useState<Log[]>([])
 const controllers=useRef(new Map<number,Controller>())
 const serial=useRef(0)
 function add(path:string,descriptor?:LayoutTerminal){
  if(tabs.length>=4){report(t.LIMIT);return}
  const id=descriptor?.id??++serial.current
  const selectedMode=shellMode(descriptor?.mode??mode,remote.capabilities.shell,consent,()=>{
   if(!confirm(t.allowBash)){setMode('');return false}
   allow();return true
  })
  setTabs(old=>[...old,{id,path,mode:selectedMode}]);setDescriptors(old=>old.filter(d=>d.id!==id));select(id);setActivity(false)
 }
 const descriptorKey=JSON.stringify([...tabs.map(t=>({id:t.id,path:cwd[t.id]??t.path,mode:t.mode})),...descriptors])
 useEffect(()=>{const v=JSON.parse(descriptorKey) as LayoutTerminal[];snapshot.current?.(v,split,v.some(d=>d.id===selected)?selected:0)},[descriptorKey,split,selected])
 useEffect(()=>{
  const path=request?.(remote)
  if(!path)return
  setActivity(false);setOffer(undefined)
  const id=++requests.current,nav=navigation.current,sid=remote.sid,generation=remote.generation
  const sameRequest=()=>requests.current===id&&current.current.sid===sid&&current.current.generation===generation
  const controller=controllers.current.get(selected)
  if(controller)controller.change(path,{
   eligible:()=>sameRequest()&&navigation.current===nav&&current.current.active&&current.current.panel==='pty'&&current.current.selected===selected,
   offer:()=>{if(sameRequest())setOffer(path)}
  });else add(path)
 },[request])
 useEffect(()=>{
  if(!active||!activity)return
  const abort=new AbortController()
  const poll=()=>run<Log[]>(remote,{action:'activity'},{signal:abort.signal}).then(setLogs).catch(()=>{})
  void poll();const timer=setInterval(poll,2500)
  return ()=>{abort.abort();clearInterval(timer)}
 },[active,activity,remote.sid,remote.generation])
 const strip=useTabList(t.terminal)
 return <div className="console">
  <div className="bar" {...strip.list}>
   <button onClick={()=>add('')} title={t.newTerm} aria-label={t.newTerm}><Icon symbol="＋"/></button>
   {!tabs.length&&<button {...strip.tab(panel==='pty')} onClick={()=>setActivity(false)}>{t.terminal}</button>}
   {tabs.map(v=><span key={v.id}><button {...strip.tab(selected===v.id&&panel==='pty')} onClick={()=>{select(v.id);setActivity(false)}}
    onContextMenu={e=>{e.preventDefault();select(v.id);setActivity(false);e.currentTarget.closest('.bar')?.querySelector<HTMLElement>('.workMenu')?.showPopover()}}>{t.terminal} {v.id}</button>
    <button aria-label={t.close+' '+v.id} onClick={()=>{const i=tabs.indexOf(v);strip.closing(i,tabs.length===1);const rest=tabs.filter(x=>x!==v);setTabs(rest);if(selected===v.id)select((rest[i]??rest[i-1])?.id??0)}}>×</button></span>)}
   <button {...strip.tab(activity)} onClick={()=>setActivity(true)}>{t.activity}</button>
   <button {...strip.tab(panel==='problems')} onClick={()=>panelSelect('problems')}>{lang==='ru'?'Проблемы':'Problems'}</button>
   <WorkMenu icon="⋯" label={t.actions} keep>
   <select aria-label={t.terminal} value={mode} onChange={e=>setMode(e.target.value)}>
    <option value="auto">{t.autoMode}</option>
    <option value="">{t.terminal}</option>
    {remote.capabilities.shell?.endsWith('/bash')&&<option value="bash">{t.adapter}</option>}
    {remote.capabilities.tmux==='available'&&<option value="tmux">tmux</option>}
   </select>
   <select aria-label={t.tab} value={split} onChange={e=>setSplit(e.target.value as NonNullable<Layout['terminalSplit']>)}>{(['single','horizontal','vertical'] as const).map(k=><option key={k} value={k}>{t[k]}</option>)}</select>
   <input type="search" aria-label={t.find} placeholder={t.find} onKeyDown={e=>{if(e.key==='Enter')controllers.current.get(selected)?.find(e.currentTarget.value)}}/>
   </WorkMenu>
  </div>
  <div {...strip.panel} className="panelContents">
  <div hidden={panel!=='problems'} ref={problems} className="bottomProblems"/>
  {activity&&<div className="logs">{!logs.length?t.none:[...logs].reverse().map((l,i)=><div key={i}><time>{new Date(l.at).toLocaleTimeString()}</time> <bdi>{l.module} · {l.operation} {l.arguments}</bdi> · {message(t,l.result)} {l.exit!==null&&t.exit+' '+l.exit}</div>)}</div>}
  {panel==='pty'&&offer&&<div className="bar pendingTerminals" role="status">
   <small>{lang==='ru'?'Не удалось сменить каталог. Открыть новый терминал?':'Cannot change directory. Open a new terminal?'}</small>
   <button onClick={()=>{const target=offer;setOffer(undefined);add(target)}}>{t.newTerm} · {offer}</button>
   <button aria-label={t.close} onClick={()=>setOffer(undefined)}>×</button>
  </div>}
  {panel==='pty'&&descriptors.length>0&&<div className="bar pendingTerminals">{descriptors.map(d=><span key={d.id}><button title={d.path} onClick={()=>add(d.path,d)}>{t.restore} #{d.id} · {d.path||t.home}</button><button aria-label={t.close+` #${d.id}`} onClick={()=>setDescriptors(old=>old.filter(x=>x.id!==d.id))}>×</button></span>)}</div>}
  {panel==='pty'&&!tabs.length&&<button className="startTerm" onClick={()=>add('')}><Icon symbol="＋"/> {t.newTerm}</button>}
  <div className={'shells '+split} hidden={panel!=='pty'||!tabs.length}>
   {tabs.map(tab=><div key={tab.id} hidden={selected!==tab.id&&split==='single'} onPointerDown={()=>select(tab.id)}>
    <Emulator {...{tab,t,remote,report}} register={value=>{if(value)controllers.current.set(tab.id,value);else controllers.current.delete(tab.id)}} fallback={add} onCwd={path=>setCwd(old=>({...old,[tab.id]:path}))}/>
   </div>)}
  </div>
  </div>
 </div>
}
