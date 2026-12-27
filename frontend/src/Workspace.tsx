import {batchCounts,selectionRange,type BatchResult} from './explorerState.ts'
import {Icon} from './Icon.tsx'
import {useTabList} from './tabList.ts'
import {subscribeGit} from './gitStore.ts'
import {MutationReceipts} from './MutationReceipts.tsx'
import {Operation,reserve} from './operation.ts'
import {AppLinks,WorkMenu,RailItem} from './WorkMenu.tsx'
import {terminalIntent,restoredIds,limits} from './toolTabs.ts'
import {useId,useContext,useState,useEffect,useRef,useMemo,useCallback,type KeyboardEvent,type PointerEvent} from 'react'
import {type Remote,type Entry,type Layout,type Profile,type GitStatus,type GitDiscovery,type LayoutTool,type LayoutEditor,type LayoutTerminal} from './generated.ts'
import {UnknownMutation,list,run,join,parent,ref,ext,type Command} from './files.ts'
import {words,message,type Words} from './words.ts'
import {Editor} from "./Editor.tsx"
import {BrowserPane} from './BrowserPane.tsx'
import {MonitorPane} from './MonitorPane.tsx'
import {TunnelsPane} from './TunnelsPane.tsx'
import {DockerPane} from './DockerPane.tsx'
import {GitPane} from "./GitPane.tsx"
import {Console} from './Console.tsx'
import {Preview,visual,type Cache} from './Preview.tsx'
import {useTransfers} from './Transfers.tsx'
import {Palette,type PaletteAction} from './Palette.tsx'
import {resolveConflict} from './conflicts.ts'
import {Navigation,type Direction} from './navigation.ts'
import type {FileHistory as History} from './generated.ts'
import './workspace.css'
import {adaptive,subscribe,watchState} from './sync.ts'
import {Logs,Agent} from './Audit.tsx'

const initial:Layout={schemaVersion:3,revision:0,focus:'',collapsed:'',tool:'properties',tools:[],editors:[],activeEditor:'',terminals:[],terminalSplit:'single',activeTerminal:0,browserTabs:0,bashConsent:false,gitPinned:'',path:'',view:'table',sort:'name',width:42,height:52,editorWidth:42,editorHeight:52,hidden:false,reverse:false,favorites:[]}
type Tool='properties'|'preview'|'transfers'|'bin'|'editor'|'git'|`git-${string}`|'logs'|'agent'|'monitor'|'tunnels'|`browser-${string}`|`docker-${string}`
type Props={reserveServer:()=>()=>void,density:'comfortable'|'compact',profile:Profile,remote:Remote,active:boolean,lang:'ru'|'en',disconnect:()=>void,disconnected?:boolean,onDocs?:(has:boolean)=>void}
const glyph=(e:Entry)=>e.type==='directory'?'▰':e.type==='link'?'↗':e.type==='special'?'◇':({js:'JS',ts:'TS',tsx:'TS',go:'Go',py:'Py',rs:'Rs',json:'{}',html:'<>',css:'#',zip:'ZIP',sh:'$_'} as Record<string,string>)[ext(e.name)]??'▤'
const size=(n:string)=>Number(n).toLocaleString()+' B'
const stamp=(n:number,lang:string)=>new Date(n*1000).toLocaleString(lang)
export function Workspace({reserveServer,density,profile,remote,active,lang,disconnect,disconnected,onDocs}:Props){
 const t=words(lang)
 const [layout,setLayout]=useState(initial)
 const [loaded,setLoaded]=useState(false),[pendingSnapshot,setPendingSnapshot]=useState<Layout>(),[restoring,setRestoring]=useState(false),[snapshotConflict,setSnapshotConflict]=useState(false),[snapshotPaused,setSnapshotPaused]=useState(false)
 const snapshotRevision=useRef(0),savedSnapshot=useRef(''),snapshotFlight=useRef(false),restoreSerial=useRef(0)
 const [snapshotTick,bumpSnapshot]=useState(0),[restoreEditor,setRestoreEditor]=useState<{id:number,editors:LayoutEditor[],active:string}>(),[restoreConsole,setRestoreConsole]=useState<{id:number,terminals:LayoutTerminal[],split:Layout['terminalSplit'],active:number}>()
 const [toolMeta,setToolMeta]=useState<Record<string,LayoutTool>>({})
 const [entries,setEntries]=useState<Entry[]>([])
 const [home,setHome]=useState('')
 const [address,setAddress]=useState('')
 const [selected,setSelected]=useState<string[]>([])
 const [clipboard,setClipboard]=useState<{items:Entry[],cut:boolean}>()
 const [err,setError]=useState('')
 const [loading,setLoading]=useState(false)
 const [busy,setBusy]=useState(false)
 const [query,setQuery]=useState('')
 const [content,setContent]=useState(false)
 const [results,setResults]=useState<Entry[]>()
 const [history,setHistory]=useState<History>({undo:0,redo:0,trash:[]})
 const popup=useRef<HTMLDivElement>(null),opener=useRef<HTMLElement|null>(null)
 const [menu,setMenu]=useState<{x:number,y:number}>()
 const editorDirty=useRef(false)
 const [editorRequest,setEditorRequest]=useState<{path:string,id:number}>()
 const editSeq=useRef(0)
 const edit=(path:string)=>{setTool("editor");setEditorRequest({path,id:++editSeq.current});focusEditor("");collapseEditor("")}
 const [gitStatus,setGitStatus]=useState<GitStatus>()
 const [browsers,tabs]=useState<string[]>([])
 const links=useContext(AppLinks)
 const leases=useRef(new Map<string,number>())
 const [locked,setLocked]=useState<string[]>([])
 function acquire(id:string){
  const unlock=reserveServer(),release=reserve(leases.current,id)
  setLocked([...leases.current.keys()])
  return ()=>{unlock();release();setLocked([...leases.current.keys()])}
 }
 const [gits,repos]=useState<string[]>([])
 const [problemHost,problems]=useState<HTMLDivElement|null>(null)
 const head=useRef<HTMLDivElement>(null)
 const columns=layout.columns??{extension:true,size:true,modified:true}

 const [dockers,setDockers]=useState<string[]>([])
 const [homeTab,chooseHome]=useState<Tool>('properties')
 const [section,navigate]=useState<Layout['section']>()
 const tool=section??homeTab
 function setTool(value:Tool){
  if(value==='editor'||value==='logs'||value==='monitor'){navigate(value);return}
  navigate(undefined);chooseHome(value)
 }
 const [request,setRequest]=useState<ReturnType<typeof terminalIntent>>()
 const [hover,setHover]=useState<Entry>()
 const [homeFocus,focusHome]=useState(''),[editFocus,focusEditor]=useState('')
 const [homeCollapse,collapseHome]=useState(''),[editCollapse,collapseEditor]=useState('')
 const [focus,setFocus]=section?[editFocus,focusEditor] as const:[homeFocus,focusHome] as const
 const [collapsed,collapse]=section?[editCollapse,collapseEditor] as const:[homeCollapse,collapseHome] as const
 const [scroll,setScroll]=useState(0)
 const [bounds,setBounds]=useState([420,480])
 const [summary,setSummary]=useState<BatchResult>()
 const counts=summary&&batchCounts(summary)
 const [measurement,measureSize]=useState<{path:string,version:string,value:string}>()
 const optionBase=useId(),[cursor,point]=useState('')
 const optionId=(p:string)=>optionBase+'-'+encodeURIComponent(p)
 const workspaceRoot=useRef<HTMLDivElement>(null),root=useRef<HTMLDivElement>(null),viewport=useRef<HTMLDivElement>(null),picker=useRef<HTMLInputElement>(null)
 const nav=useRef(new Navigation()),anchor=useRef('')
 const timer=useRef(0)
 const cache=useRef<Cache>(new Map())
 const reading=useRef<AbortController|null>(null),operation=useRef<AbortController|null>(null)
 const current=useRef(remote);current.current=remote
 const currentLayout=useRef(layout);currentLayout.current=layout
 const ready=remote.state==='ready'&&!remote.stale
 const verified=remote.identityVerified
 const identityLimit=lang==='ru'?'UID не подтверждён: только временный просмотр файлов. Запись и сохранение состояния недоступны.':'UID not verified: temporary read-only file browsing. Writes and saved state are unavailable.'
 const requireVerified=()=>{if(verified)return true;setError(identityLimit);return false}
 const {path,view}=layout
 const [retryWatch,retry]=useState(0),[enabled,enable]=useState(false),[watching,watch]=useState(false),[editing,track]=useState('')
 useEffect(()=>{
  setGitStatus(undefined)
  if(!active||!ready||!verified||!path||path==='/')return
  const initialRead=new AbortController()
  let unsubscribe:(()=>void)|undefined,running=false
  const live=()=>!initialRead.signal.aborted&&!current.current.stale&&current.current.sid===remote.sid&&current.current.generation===remote.generation&&currentLayout.current.path===path
  async function observe(signal:AbortSignal){
   if(running)return
   running=true
   let newer=false
   try{
    const found=await run<GitDiscovery>(remote,{action:'git-discover',path,mode:'containing'},{signal})
    if(!live())return
    const repo=found.items.find(v=>!v.bare&&(path===v.root||path.startsWith(v.root+'/')))
    unsubscribe?.()
    if(!repo){setGitStatus(undefined);return}
    newer=false
    unsubscribe=subscribeGit(remote,repo.id,v=>{if(live()){newer=true;setGitStatus(v)}},false)

    const status=await run<GitStatus>(remote,{action:'git-status',path:repo.root,git:{repo:repo.id}},{signal})
    if(!live())return
    if(!newer)setGitStatus(status)
   }catch{if(live()&&!newer){unsubscribe?.();setGitStatus(undefined)}}
   finally{running=false}
  }
  void observe(initialRead.signal)
  const stop=adaptive(remote,12000,observe)
  return ()=>{initialRead.abort();stop();unsubscribe?.()}
 },[active,ready,path,remote.sid,remote.generation])
 const roots=JSON.stringify([...new Set([path,editing,gitStatus?.repo.root,gitStatus?.repo.gitDir,gitStatus?.repo.commonDir].filter(Boolean))])
 useEffect(()=>{
  if(!ready||!verified)return
  return subscribe(remote,watch)
 },[ready,remote.sid,remote.generation])
 useEffect(()=>{
  if(!ready||!verified||!enabled||!path){watch(false);watchState(remote,false);return}
  const ctrl=new AbortController()
  const timer=setTimeout(()=>void run(remote,{action:'agent-start',query:roots,mode:'resubscribe'},{signal:ctrl.signal}).then(()=>{watch(true);watchState(remote,true)}).catch(()=>{if(!ctrl.signal.aborted){watch(false);watchState(remote,false)}}),300)
  return ()=>{clearTimeout(timer);ctrl.abort()}
 },[ready,enabled,roots,remote.sid,remote.generation,retryWatch])
 useEffect(()=>{
  if(!ready||!verified||!enabled||watching||!path)return
  const timer=setTimeout(()=>retry(n=>n+1),30000)
  return ()=>clearTimeout(timer)
 },[ready,enabled,watching,path,retryWatch])
 const update=(patch:Partial<Layout>)=>setLayout(l=>{const n={...l,...patch};return JSON.stringify(n)===JSON.stringify(l)?l:n})
 const toolSnapshot=(v:LayoutTool)=>setToolMeta(old=>JSON.stringify(old[v.id])===JSON.stringify(v)?old:{...old,[v.id]:v})
 const refresh=useCallback(async(dir?:string,poll=false,direction?:Direction)=>{
  const r=current.current
  if(r.state!=='ready'||r.stale||poll&&reading.current)return false
  reading.current?.abort()
  const ctrl=new AbortController();reading.current=ctrl
  if(!poll){setLoading(true);setError('')}
  try{
   const previous=currentLayout.current.path
   const next=await nav.current.load(()=>list(r,dir??previous,ctrl.signal,poll),ctrl.signal,previous,direction)
   if(!next||ctrl.signal.aborted)return false
   if(next.path!==currentLayout.current.path||!poll){
    setAddress(next.path);update({path:next.path});setResults(undefined);if(!poll&&next.path!==currentLayout.current.path)setSummary(undefined)
    if(next.path!==currentLayout.current.path){
     setSelected([]);point('');anchor.current='';setQuery('');setHover(undefined);if(viewport.current)viewport.current.scrollTop=0
    }
   }
   currentLayout.current={...currentLayout.current,path:next.path}
   setEntries(next.items);setHome(next.home)
   const present=new Set(next.items.map(e=>e.path));setSelected(old=>old.filter(p=>present.has(p)))
   if(!poll){const data=await run<History>(r,{action:'history'},{signal:ctrl.signal});if(!ctrl.signal.aborted)setHistory(data)}
   return true
  }catch(e){if(!ctrl.signal.aborted){if(!poll)setAddress(currentLayout.current.path);setError(message(words(lang),e))}return false}
  finally{if(reading.current===ctrl){reading.current=null;setLoading(false)}}
 },[lang])
 const transfers=useTransfers({remote,t,refresh,report:setError})
 const snapshotScope=`${remote.sid}:${remote.generation}`
 const currentScope=useRef(snapshotScope);currentScope.current=snapshotScope
 async function readSnapshot(signal?:AbortSignal){
  const scope=snapshotScope, r=current.current
  setLoaded(false);setPendingSnapshot(undefined);setSnapshotConflict(false);setSnapshotPaused(false);savedSnapshot.current=''
  if(!r.identityVerified){setLoaded(true);void refresh('');return}
  try{const state=await run<Partial<Layout>>(r,{action:'load'},{signal});if(signal?.aborted||currentScope.current!==scope)return
   snapshotRevision.current=state.revision??0
   if(state.path){setPendingSnapshot({...initial,...state});return}
   setLoaded(true);void refresh('')
  }catch(e){if(!signal?.aborted&&currentScope.current===scope){setError(message(t,e));setSnapshotConflict(true);setLoaded(true);void refresh('')}}
 }
 useEffect(()=>{
  if(!ready)return
  cache.current.clear()
  const ctrl=new AbortController();void readSnapshot(ctrl.signal)
  return ()=>{ctrl.abort();reading.current?.abort();operation.current?.abort();clearTimeout(timer.current)}
 },[snapshotScope,ready])
 async function applySnapshot(restore:boolean){
  const saved=pendingSnapshot,scope=snapshotScope;if(!saved||!ready)return
  setPendingSnapshot(undefined);setSnapshotConflict(false);setRestoring(true)
  if(restore){
   const tools=saved.tools?.length?saved.tools:Array.from({length:Math.min(4,saved.browserTabs??0)},()=>({id:crypto.randomUUID(),kind:'browser' as const}))
   // Existing live panels/buffers win when reconnecting. Never dispose an
   // editor, terminal or browser solely because a persisted descriptor differs.
   const mergedBrowsers=restoredIds('browser',browsers,tools)
   const mergedDockers=restoredIds('docker',dockers,tools)
   const restored:LayoutTool[]=[...tools]
   if((saved.tool==='git'||saved.gitPinned)&&!restored.some(v=>v.kind==='git'))restored.push({id:crypto.randomUUID(),kind:'git',project:saved.gitPinned})
   const mergedGit=restoredIds('git',gits,restored)
   repos(mergedGit);tabs(mergedBrowsers);setDockers(mergedDockers)
   setToolMeta(old=>({...Object.fromEntries(restored.map(x=>[x.id,x])),...old}))
   const selectedTool=saved.tool==='git'?'git-'+mergedGit[0]:saved.tool??'properties'
   const available=[...mergedGit.map(id=>'git-'+id),...mergedBrowsers.map(id=>'browser-'+id),...mergedDockers.map(id=>'docker-'+id)]
   setTool((/^(git|docker|browser)-/.test(selectedTool)&&!available.includes(selectedTool)?'properties':selectedTool) as Tool)
   navigate(saved.section);focusHome(saved.focus??'');collapseHome(saved.collapsed??'')
   // A previous Bash integration confirmation is not permission to start a
   // shell. Terminal descriptors are inert until a separate user click.
   setLayout(old=>({...initial,...saved,gitPinned:'',path:old.path,editors:old.editors,activeEditor:old.activeEditor,terminals:old.terminals,activeTerminal:old.activeTerminal}))
   const id=++restoreSerial.current;setRestoreConsole({id,terminals:saved.terminals??[],split:saved.terminalSplit??'single',active:saved.activeTerminal??0})
   const editors=saved.editors??[];if(editors.length)setRestoreEditor({id,editors,active:saved.activeEditor??''})
   const ok=await refresh(saved.path);if(currentScope.current!==scope)return
   if(!ok){await refresh('');if(currentScope.current===scope)setError(lang==='ru'?'Сохранённая папка недоступна; открыт начальный каталог.':'Saved directory unavailable; opened starting directory.')}
   if(!editors.length)setRestoring(false)
  }else{setSnapshotPaused(true);await refresh(currentLayout.current.path||'');if(currentScope.current!==scope)return;setRestoring(false)}
  if(currentScope.current===scope)setLoaded(true)
 }
 useEffect(()=>{
  if(!ready){setRequest(undefined);setClipboard(undefined);operation.current?.abort();return}
  if(!active||!loaded)return
  return adaptive(current.current,4500,async()=>{if(!busy&&!results)await refresh(undefined,true)})
 },[ready,active,loaded,busy,results,refresh])
 const snapshotValue:Layout={...layout,schemaVersion:3,revision:0,browserTabs:browsers.length,focus:homeFocus,collapsed:homeCollapse,section,tool:homeTab,tools:[...gits.map(id=>toolMeta[id]??{id,kind:'git' as const}),...browsers.map(id=>toolMeta[id]??{id,kind:'browser' as const}),...dockers.map(id=>toolMeta[id]??{id,kind:'docker' as const})]}
 const snapshotKey=JSON.stringify(snapshotValue),latestSnapshot=useRef(snapshotKey);latestSnapshot.current=snapshotKey
 async function persistSnapshot(manual=false){
  if(!verified||!loaded||!path||!ready||restoring||snapshotConflict||snapshotPaused&&!manual||snapshotFlight.current||snapshotKey===savedSnapshot.current)return
  const scope=snapshotScope,r=current.current,key=snapshotKey; snapshotFlight.current=true
  try{const v=await run<{revision:number}>(r,{action:'save',layout:{...snapshotValue,revision:snapshotRevision.current}});if(currentScope.current!==scope)return;snapshotRevision.current=v.revision;savedSnapshot.current=key;if(manual)setSnapshotPaused(false)}
  catch(e){if(currentScope.current===scope){setSnapshotConflict(true);setError(message(t,e))}}
  finally{snapshotFlight.current=false;if(currentScope.current===scope&&latestSnapshot.current!==key)bumpSnapshot(n=>n+1)}
 }
 useEffect(()=>{
  if(!verified||!loaded||!path||!ready||restoring||snapshotConflict||snapshotPaused)return
  const id=setTimeout(()=>void persistSnapshot(),650);return()=>clearTimeout(id)
 },[snapshotKey,loaded,ready,restoring,snapshotConflict,snapshotPaused,snapshotTick])
 useEffect(()=>{
  if(!viewport.current)return
  const obs=new ResizeObserver(([r])=>setBounds([r.contentRect.width,r.contentRect.height]))
  obs.observe(viewport.current)
  return ()=>obs.disconnect()
 },[])
 const rows=useMemo(()=>{
  const collator=new Intl.Collator(lang,{numeric:true})
  const key=layout.sort
  return (results??entries).filter(e=>e.name!=='.distantgaze-trash'&&!e.name.startsWith('.dg-shell-')&&!e.name.startsWith('.dg-stage-')&&e.name!=='.distantgaze-agent'&&(layout.hidden||!e.name.startsWith('.'))&&(!query||results||content||e.name.toLowerCase().includes(query.toLowerCase()))).sort((a,b)=>{
   if((a.type==='directory')!==(b.type==='directory'))return a.type==='directory'?-1:1
   const cmp=key==='modified'?a.modified-b.modified:key==='size'?Number(a.size)-Number(b.size):key==='extension'?collator.compare(ext(a.name),ext(b.name)):0
   return (cmp||collator.compare(a.name,b.name))*(layout.reverse?-1:1)
  })
 },[entries,layout,results,query,content,lang])
 const picked=useMemo(()=>{const ids=new Set(selected);return rows.filter(e=>ids.has(e.path))},[rows,selected])
 const one=picked[0]
 const gitMarks=useMemo(()=>{
  const marks=new Map<string,string>()
  if(gitStatus)for(const item of gitStatus.entries){
   if(item.kind==='ignored')continue
   marks.set(item.path,item.kind==='conflict'?'!':item.kind==='untracked'?'?':item.index+item.worktree)
   let p=parent(item.path)
   while(p!==gitStatus.repo.root&&p.startsWith(gitStatus.repo.root+'/')){if(!marks.has(p))marks.set(p,'•');p=parent(p)}
  }
  return marks
 },[gitStatus])
 const selectedSet=useMemo(()=>new Set(selected),[selected])
 const height=view==='grid'?104:density==='compact'?28:34,cols=view==='grid'?Math.max(1,Math.floor(bounds[0]/110)):1
 const currentIndex=rows.findIndex(row=>row.path===cursor)
 const begin=Math.max(0,Math.floor(scroll/height)-2)*cols,end=begin+(Math.ceil(bounds[1]/height)+4)*cols
 function go(dir:string){void refresh(dir,false,'push')}
 function travel(back:boolean){
  const direction=back?'back':'forward'
  const p=nav.current[direction].at(-1)
  if(p)void refresh(p,false,direction)
 }
 async function perform(fn:(signal:AbortSignal)=>Promise<void>,reload=true){
  if(busy||loading||!ready||!path)return
  const ctrl=new AbortController();operation.current=ctrl
  setBusy(true);setError('');setMenu(undefined);setSummary(undefined)
  try{await fn(ctrl.signal);if(reload)await refresh()}
  catch(e){if(reload)await refresh();setError(message(t,e))}
  finally{setBusy(false);operation.current=null}
 }
 function terminal(p:string){if(!requireVerified())return;setMenu(undefined);setFocus('');collapse('');setRequest(()=>terminalIntent(remote,p))}
 function batch(action:Command['action'],items:Entry[],dir=path){
  if(!requireVerified())return
  void perform(async signal=>{
   const result:BatchResult={total:items.length,succeeded:0,unknown:[],errors:[],canceled:false}
   for(const e of items){
    if(signal.aborted)break
    const cmd:Command={action,...ref(e)}
    if(action==='copy'||action==='move')cmd.dest=join(dir,e.name)
    try{
     if(action==='delete'||action==='chmod'){
      if(action==='chmod'){
       const mode=prompt(t.mode,e.mode);if(!mode)continue
       cmd.mode=mode
      }
      const c=await run<{token:string}>(remote,{...cmd,query:action,action:'confirm'},{signal})
      if(!confirm(profile.username+'@'+profile.host+' · '+e.path+'\n'+t[action]+' '+(cmd.mode??'')+'\n'+(action==='delete'&&e.type==='directory'?t.recursiveDelete:t.confirm)))continue
      cmd.token=c.token
     }
     if(!await resolveConflict(remote,cmd,t,{signal,trackMutation:true}))continue
     result.succeeded++
     if(action==='move')setClipboard(old=>old&&({...old,items:old.items.filter(i=>i.path!==e.path)}))
    }catch(error){
     if(error instanceof UnknownMutation){result.unknown.push(error.target);break}
     if(error instanceof Error&&error.message==='CANCELED'){result.canceled=true;break}
     result.errors.push(e.path+' · '+message(t,error))
    }
   }
   if(signal.aborted)result.canceled=true
   setSummary(result)
  })
 }
 function create(action:'create'|'mkdir'|'move'|'archive'|'extract'){
  if(!requireVerified())return
  const e=one
  const name=prompt(action==='create'?t.newFile:t[action],action==='move'?e.name:action==='archive'?e.name+'.zip':action==='extract'?e.name.replace(/\.zip$/i,''):'')
  if(!name||name.includes('/')||name==='.'||name==='..')return
  const dest=join(path,name)
  void perform(async signal=>{
   if(action==='extract'){
    const {names}=await run<{names:string[]}>(remote,{action:'manifest',...ref(e)},{signal})
    if(!confirm(t.extract+' · '+names.length+'\n'+names.slice(0,16).join('\n')))return
   }
   if(action==='move'){await resolveConflict(remote,{action,...ref(e),dest},t,{signal});return}
   if(action==='archive'&&ext(name)!=='zip')throw Error('zipOnly')
   await run(remote,action==='create'||action==='mkdir'?{action,path:dest}:{action,...ref(e),dest},{signal})
  })
 }
 function simple(action:'undo'|'redo'|'restore',token?:string,dest?:string){if(!requireVerified())return;void perform(async signal=>{await run(remote,{action,token,dest},{signal})})}
 function paste(dir=path){if(clipboard)batch(clipboard.cut?'move':'copy',clipboard.items,dir)}
 function key(e:KeyboardEvent){
  if((e.target as HTMLElement).closest('input,select,textarea,button,.workMenu')||busy||loading||!ready||!path)return
  const k=e.key.toLowerCase()
  if(k==='escape'){setMenu(undefined);return}
  const arrow=k==='arrowdown'||k==='arrowup'
  const primary=e.ctrlKey||e.metaKey
  if(arrow&&(e.altKey||e.target!==viewport.current))return
  if(primary&&!arrow){
   if(k==='a')setSelected(rows.map(v=>v.path))
   else if(k==='v')paste()
   else if(k==='z'||k==='y')simple(k==='y'||e.shiftKey?'redo':'undo')
   else if((k==='c'||k==='x')&&one)setClipboard({items:picked,cut:k==='x'})
   else return
  }else if(k===' '&&currentIndex>=0){
   setSelected(old=>old.includes(cursor)?old.filter(p=>p!==cursor):[...old,cursor])
   anchor.current=cursor
  }else if(one&&k==='f2')create('move')
  else if(one&&k==='delete')batch('trash',picked)
  else if(k==='enter'&&(currentIndex>=0||one))open(rows[currentIndex]??one)
  else if(arrow){
   if(!rows.length)return
   const i=Math.max(0,Math.min(rows.length-1,currentIndex+(k==='arrowdown'?1:-1)))
   const next=rows[i].path
   if(!primary||e.shiftKey){
    if(!e.shiftKey||currentIndex<0)anchor.current=next
    setSelected(selectionRange(rows,anchor.current,i))
   }
   point(next)
   const y=Math.floor(i/cols)*height
   if(viewport.current&&(y<scroll||y+height>scroll+bounds[1]))viewport.current.scrollTop=y
  }else return
  e.preventDefault()
 }
 function open(e:Entry){if(e.type==='directory')go(e.path);else if(e.type==='file'&&!visual(e.name)){edit(e.path)}else{setSelected([e.path]);showTool(e.type==='file'?'preview':'properties')}}
 const dimensions=section==='editor'?{width:layout.editorWidth??42,height:layout.editorHeight??52}:layout
 function adjust(key:'width'|'height',value:number){
  const field=section==='editor'?(key==='height'?'editorHeight':'editorWidth'):key
  update({[field]:Math.max(27,Math.min(73,Math.round(value)))})
 }
 function resize(e:PointerEvent,vertical:boolean){
  if(!e.currentTarget.hasPointerCapture(e.pointerId))return
  const rect=root.current!.getBoundingClientRect()
  if(vertical)adjust('height',(e.clientY-rect.top)*100/rect.height)
  else adjust('width',(e.clientX-rect.left)*100/rect.width)
 }
 function divider(vertical:boolean){
  const k=vertical?'height':'width'
  return <div role="separator" aria-label={t[k]} aria-orientation={vertical?'horizontal':'vertical'} aria-valuemin={27} aria-valuemax={73} aria-valuenow={dimensions[k]} tabIndex={0} className={'divider '+k}
   onDoubleClick={()=>adjust(k,initial[k])} onPointerDown={e=>e.currentTarget.setPointerCapture(e.pointerId)}
   onPointerMove={e=>resize(e,vertical)} onKeyDown={e=>{if(['ArrowUp','ArrowDown','ArrowLeft','ArrowRight'].includes(e.key)){e.preventDefault();adjust(k,dimensions[k]+(['ArrowUp','ArrowLeft'].includes(e.key)?-2:2))}}}/>
 }
 const btn=(label:string,icon:string,fn:()=>void,disabled=false)=><button type="button" aria-label={label} title={label} disabled={disabled||!verified&&[t.newFile,t.mkdir,t.undo,t.redo,t.bin,t.upload,t.paste].includes(label)} onClick={fn}><Icon symbol={icon}/></button>
 useEffect(()=>{
  const node=popup.current
  if(!menu||!node||!active)return
  const source=opener.current
  const position=()=>{
   const rect=source?.getBoundingClientRect()
   const x=source===viewport.current?menu.x:rect?.left??menu.x
   const y=source===viewport.current?menu.y:rect?.bottom??menu.y
   node.style.left=Math.max(4,Math.min(x,innerWidth-node.offsetWidth-5))+'px'
   node.style.top=Math.max(4,Math.min(y,innerHeight-node.offsetHeight-5))+'px'
  }
  function escape(e:globalThis.KeyboardEvent){
   if(e.key==='Escape'){e.preventDefault();e.stopPropagation();setMenu(undefined)}
  }
  position()
  ;(node.querySelector<HTMLElement>('button:enabled')??node).focus()
  window.addEventListener('keydown',escape,true);window.addEventListener('resize',position)
  return ()=>{
   window.removeEventListener('keydown',escape,true);window.removeEventListener('resize',position)
   if(document.activeElement===document.body||node.contains(document.activeElement))source?.focus()
  }
 },[menu,active,ready,busy])
 const menuAction=(label:string,fn:()=>void,disabled=false)=><button disabled={disabled||!verified&&![t.properties,t.preview,lang==='ru'?'Редактировать':'Edit'].includes(label)} onClick={()=>{setMenu(undefined);fn()}}>{label}</button>
 function drop(files:FileList,dir:string,source?:string){if(!requireVerified())return;if(files.length){transfers.upload(dir,files);setTool('transfers')}else if(source===remote.sid&&picked.length)batch('move',picked,dir)}
 const target=one?.type==='directory'?one.path:path
 const L=(ru:string,en:string)=>lang==='ru'?ru:en
 const stripTabs=useTabList(L('Инструменты','Tools'))
 const hiddenPanes=section==='logs'||section==='monitor'?L('Откройте Главную или Редактор','Open Home or Editor'):undefined
 const obscured=tool==='logs'||tool==='monitor'||focus==='terminal'||collapsed==='left'
 const unavailable=obscured?L('Сначала покажите проводник','Show Explorer first'):!ready||!loaded?t.stale:busy||loading||restoring?t.loading:!path?t.select:undefined
 const needsSelection=unavailable||(!picked.length?t.select:undefined),needsFile=unavailable||(!one||one.type!=='file'||picked.length!==1?t.select:undefined)

 useEffect(()=>{
  if(!active||section==='logs'||section==='monitor')setMenu(undefined)
  if(!active)workspaceRoot.current?.querySelectorAll<HTMLElement>('.workMenu:popover-open').forEach(el=>el.hidePopover())
 },[active,section])
 function closeTool(kind:LayoutTool['kind'],id:string){
  if(leases.current.has(id))return
  const ordered=[...gits,...dockers,...browsers]
  stripTabs.closing(ordered.indexOf(id))
  const remaining=(snapshotValue.tools??[]).filter(item=>item.id!==id)
  const remove={git:repos,docker:setDockers,browser:tabs}[kind]
  remove(old=>old.filter(key=>key!==id))
  setToolMeta(old=>Object.fromEntries(Object.entries(old).filter(([key])=>key!==id)))
  if(tool===kind+'-'+id){

   const index=ordered.indexOf(id)
   const next=remaining.find(item=>item.id===(ordered[index+1]??ordered[index-1]))
   setTool(next?(next.kind+'-'+next.id) as Tool:'properties')
  }

 }
 const showTool=(value:Tool)=>{
  if(!['editor','properties','preview'].includes(value)&&!requireVerified())return
  if(value==='git'){
   if(gits.length>=limits.git){setError(t.LIMIT);return}
   const id=crypto.randomUUID();repos(old=>[...old,id]);value=`git-${id}`
  }
  setTool(value)
  if(value!=='editor'&&value!=='monitor'&&value!=='logs'&&(homeFocus||homeCollapse==='bottom')){focusHome('');collapseHome('')}
 }
 const tableGrid=['24px','minmax(7rem,1fr)',columns.extension&&'4.4rem',columns.size&&'5rem',columns.modified&&'9.2rem'].filter(Boolean).join(' ')
 const tableWidth=(12+Number(columns.extension)*5+Number(columns.size)*6+Number(columns.modified)*10)+'rem'
 const fileColumns={gridTemplateColumns:tableGrid,minWidth:tableWidth}
 const paletteActions:PaletteAction[]=([
  {id:'refresh',group:t.explorer,label:t.reload,run:()=>void refresh(),disabled:unavailable},
  {id:'back',group:t.explorer,label:t.back,run:()=>travel(true),disabled:unavailable||(!nav.current.back.length?t.none:undefined)},
  {id:'forward',group:t.explorer,label:t.forward,run:()=>travel(false),disabled:unavailable||(!nav.current.forward.length?t.none:undefined)},
  {id:'home',group:t.explorer,label:t.home,run:()=>go(home),disabled:unavailable||(!home?t.select:undefined)},
  {id:'up',group:t.explorer,label:t.up,run:()=>go(parent(path)),disabled:unavailable||(path==='/'?t.none:undefined)},
  {id:'new',group:t.files,label:t.newFile,run:()=>create('create'),disabled:unavailable},
  {id:'mkdir',group:t.files,label:t.mkdir,run:()=>create('mkdir'),disabled:unavailable},
  {id:'upload',group:t.transfers,label:t.upload,run:()=>picker.current?.click(),disabled:unavailable},
  {id:'download',group:t.transfers,label:t.download,run:()=>{showTool('transfers');void transfers.download(one)},disabled:needsFile},
  {id:'open',group:t.files,label:L('Открыть выбранное','Open selected'),run:()=>open(one),disabled:needsSelection||(picked.length!==1?t.select:undefined)},
  {id:'edit',group:t.files,label:L('Открыть в редакторе','Open in editor'),run:()=>edit(one.path),disabled:needsFile},
  {id:'preview',group:t.files,label:t.preview,run:()=>showTool('preview'),disabled:needsFile},
  {id:'rename',group:t.files,label:t.move,run:()=>create('move'),disabled:needsSelection||(picked.length!==1?t.select:undefined)},
  {id:'copy',group:t.files,label:t.copy,run:()=>setClipboard({items:picked,cut:false}),disabled:needsSelection},
  {id:'cut',group:t.files,label:t.cut,run:()=>setClipboard({items:picked,cut:true}),disabled:needsSelection},
  {id:'paste',group:t.files,label:t.paste,run:()=>paste(),disabled:unavailable||(!clipboard?.items.length?t.none:undefined)},
  {id:'trash',group:t.files,label:t.trash,run:()=>batch('trash',picked),disabled:needsSelection},
  {id:'delete',group:t.files,label:t.delete,run:()=>batch('delete',picked),disabled:needsSelection},
  {id:'chmod',group:t.files,label:t.chmod,run:()=>batch('chmod',picked),disabled:needsSelection},
  {id:'zip',group:t.files,label:t.archive,run:()=>create('archive'),disabled:needsSelection||(picked.length!==1?t.select:undefined)},
  {id:'unzip',group:t.files,label:t.extract,run:()=>create('extract'),disabled:needsFile||(one&&ext(one.name)!=='zip'?t.zipOnly:undefined)},
  {id:'undo',group:t.files,label:t.undo,run:()=>simple('undo'),disabled:unavailable||(!history.undo?t.none:undefined)},
  {id:'redo',group:t.files,label:t.redo,run:()=>simple('redo'),disabled:unavailable||(!history.redo?t.none:undefined)},
  {id:'terminal',group:t.terminal,label:t.here,run:()=>terminal(target),disabled:unavailable||(focus==='explorer'||collapsed==='bottom'?t.terminal:undefined)},
  {id:'save-workspace',group:L('Пространство','Workspace'),label:L('Сохранить пространство','Save workspace'),run:()=>void persistSnapshot(true),disabled:unavailable||(snapshotConflict?t.CONFLICT:undefined)},
  {id:'normal',disabled:hiddenPanes,group:L('Пространство','Workspace'),label:t.normal,run:()=>{setFocus('');collapse('')}},
  {id:'maximize-explorer',disabled:hiddenPanes,group:L('Пространство','Workspace'),label:t.maximize+' · '+t.explorer,run:()=>{setFocus('explorer');collapse('')}},
  {id:'maximize-terminal',disabled:hiddenPanes,group:L('Пространство','Workspace'),label:t.maximize+' · '+t.terminal,run:()=>{setFocus('terminal');collapse('')}},
  ...([['editor',L('Редактор','Editor')],['git','Git'],['monitor',L('Мониторинг','Monitor')],['tunnels',L('Туннели','Tunnels')],['transfers',t.transfers],['bin',t.bin],['logs',L('Журналы','Logs')],['agent',L('Агент','Agent')]] as [Tool,string][]).map(([v,label])=>({id:'tool-'+v,group:L('Инструменты','Tools'),label,run:()=>showTool(v)})),
  {id:'docker',group:L('Инструменты','Tools'),label:L('Новая вкладка Docker','New Docker tab'),disabled:unavailable||(dockers.length>=6?t.LIMIT:undefined),run:()=>{const id=crypto.randomUUID();setDockers(old=>[...old,id]);showTool(`docker-${id}`)}},
  {id:'chrome',group:L('Инструменты','Tools'),label:L('Новая вкладка Chrome','New Chrome tab'),disabled:unavailable||(browsers.length>=4?t.LIMIT:undefined),run:()=>{const id=crypto.randomUUID();tabs(old=>[...old,id]);showTool(`browser-${id}`)}}
 ] as PaletteAction[]).map(a=>!verified&&!['refresh','back','forward','up','home','open','edit','preview','normal','maximize-explorer','tool-editor'].includes(a.id)?{...a,disabled:identityLimit}:a)
 const icon=(e:Entry)=>verified&&visual(e.name)&&view==='grid'&&e.type==='file'?<Preview small {...{entry:e,t,remote,cache:cache.current}}/>:<span className="glyph"><Icon symbol={glyph(e)}/></span>
 return <div ref={workspaceRoot} className="work" data-page={section?tool:"home"} onPointerDown={e=>{if(!(e.target as HTMLElement).closest('.popup'))setMenu(undefined)}}>
  <nav className="studioRail" aria-label={L('Разделы','Sections')}>
   <svg viewBox="0 0 36 28" width="34" height="28" aria-label="DistantGaze">{[0,5,10].map(i=><path key={i} d={`M2 ${11+i}Q10 ${-1+i} 18 ${8+i}T34 ${5+i}`} stroke="currentColor" fill="none" strokeWidth="2.2"/>)}</svg>
   <RailItem kind="home" label={L('Главная','Home')} current={!section} run={()=>navigate(undefined)}/>
   <RailItem kind="editor" label={L('Редактор','Editor')} current={tool==='editor'} run={()=>showTool('editor')}/>
   <RailItem kind="logs" disabled={!verified} label={L('Журналы','Logs')} current={tool==='logs'} run={()=>showTool('logs')}/>
   <RailItem kind="monitor" disabled={!verified} label={L('Мониторинг','Monitor')} current={tool==='monitor'} run={()=>showTool('monitor')}/>
   <div className="railGap"/>
   {links&&<><RailItem kind="notices" label={L('Уведомления','Notifications')+(links.unread?' · '+links.unread:'')} run={links.notices}/>
   <RailItem kind="settings" label={L('Настройки','Settings')} run={links.settings}/></>}
   <RailItem kind="disconnect" label={L('Отключить','Disconnect')} disabled={disconnected} run={disconnect}/>
  </nav>
  <div className="bar workHead">
   <strong title={profile.host}>{profile.username}@{profile.host}</strong>
   <span role="status">{ready?'● SSH · '+(remote.capabilities.os||'Linux'):t.stale}</span>
   <button disabled={!verified} onClick={()=>showTool('agent')}>{L('Агент','Agent')} · {watching?'●':L('опрос','polling')}</button>
   <button disabled={!verified} onClick={()=>showTool('transfers')}>{t.transfers} · {transfers.count}</button>
   <Palette actions={paletteActions} lang={lang} active={active} owner={workspaceRoot}/>
   <WorkMenu label={L('Рабочее пространство','Workspace')} icon="◫">
   {(['explorer','terminal','normal'] as const).map(k=><button disabled={!!hiddenPanes} key={k} aria-pressed={focus===k} onClick={()=>{collapse('');setFocus(k==='normal'||focus===k?'':k)}}>{t[k]}</button>)}
   {btn(t.collapse+' · '+t.explorer,collapsed==='left'?'▷':'◁',()=>{setFocus('');collapse(collapsed==='left'?'':'left')},!!hiddenPanes)}
   {btn(t.collapse+' · '+t.terminal,collapsed==='bottom'?'△':'▽',()=>{setFocus('');collapse(collapsed==='bottom'?'':'bottom')},!!hiddenPanes)}
   <button disabled={!verified||!loaded||!ready||restoring||snapshotConflict} onClick={()=>void persistSnapshot(true)}>{lang==='ru'?'Сохранить пространство':'Save workspace'}</button>
   <button disabled={!verified} onClick={()=>showTool('tunnels')}>{L('Туннели','Tunnels')}</button>
   </WorkMenu>
  </div>
  {ready&&!verified&&<div role="status" className="snapshotBanner">{identityLimit}</div>}
  <MutationReceipts remote={remote} active={active} lang={lang}/>
  {pendingSnapshot&&<div className="snapshotBanner" role="status"><div><strong>{lang==='ru'?'Восстановить рабочее пространство?':'Restore workspace?'}</strong><small>{pendingSnapshot.path} · {pendingSnapshot.editors?.length??0} {lang==='ru'?'файлов':'files'} · {pendingSnapshot.terminals?.length??0} {lang==='ru'?'терминалов (без запуска)':'terminal descriptors (not started)'}</small></div><button onClick={()=>void applySnapshot(true)}>{t.restore}</button><button onClick={()=>void applySnapshot(false)}>{lang==='ru'?'Продолжить без восстановления':'Continue without restoring'}</button></div>}
  {snapshotPaused&&<div className="snapshotBanner"><span>{lang==='ru'?'Прежний снимок сохранён. Нажмите «Сохранить пространство», только если хотите его заменить. Защищённые черновики остаются в хранилище.':'Previous snapshot is retained. Use Save workspace only to replace it. Protected drafts stay in the vault.'}</span><button disabled={!ready} onClick={()=>void readSnapshot()}>{t.restore}</button></div>}
  {snapshotConflict&&<div className="snapshotBanner"><span>{lang==='ru'?'Снимок не сохранён. Проверьте текущую версию.':'Snapshot not saved. Check the current version.'}</span><button disabled={!ready} onClick={()=>void readSnapshot()}>{t.reload}</button></div>}
  {(err||summary)&&<div className="issue">
   {err&&<div role="alert">{err}</div>}
   {summary&&counts&&<>
    <div role="status">{summary.canceled&&t.CANCELED+' · '}{L('Всего','Total')} {counts.total} · {L('Выполнено','Succeeded')} {counts.succeeded} · {L('Ошибки','Failed')} {counts.failed} · {L('Пропущено','Skipped')} {counts.skipped} · {L('Неизвестно','Unknown')} {counts.unknown}</div>
    {!!counts.unknown&&<div role="alert">{L('Проверьте результат перед повтором','Verify the outcome before retrying')}<ul>{summary.unknown.map((target,i)=><li key={i}>{target}</li>)}</ul></div>}
    {!!counts.failed&&<details><summary>{L('Все ошибки','All errors')}</summary><ul>{summary.errors.map((error,i)=><li key={i}>{error}</li>)}</ul></details>}
   </>}
   <button aria-label={t.close} onClick={()=>{setError('');setSummary(undefined)}}>×</button>
  </div>}
  <div ref={root} className={'panes '+focus+' '+collapsed} style={{gridTemplateColumns:dimensions.width+'% 7px minmax(0,1fr)'}}>
   <section className="explorerPane" onKeyDown={key}>
    <fieldset disabled={!ready||busy||loading||!loaded}>
     <div className="bar">
      {btn(t.back,'←',()=>travel(true),!nav.current.back.length)}{btn(t.forward,'→',()=>travel(false),!nav.current.forward.length)}
      {btn(t.up,'↑',()=>go(parent(path)),path==='/')}{btn(t.home,'⌂',()=>go(home))}
      {btn(t.reload,'↻',()=>void refresh())}
      <input aria-label={t.path} value={address} onChange={e=>setAddress(e.target.value)} onKeyDown={e=>{if(e.key==='Enter')go(address)}}/>
      <WorkMenu icon="★" label={t.favorite}>
      {btn(t.favorite,layout.favorites.includes(path)?'− '+t.favorite:'+ '+t.favorite,()=>update({favorites:layout.favorites.includes(path)?layout.favorites.filter(p=>p!==path):[...layout.favorites,path]}),!path)}
      {layout.favorites.map(p=><button key={p} onClick={()=>go(p)}>{p}</button>)}
      </WorkMenu>
     </div>
     <div className="bar crumbs"><button onClick={()=>go('/')}>/</button>{path.split('/').filter(Boolean).map((part,i,a)=><button key={i} onClick={()=>go('/'+a.slice(0,i+1).join('/'))}>{part} ›</button>)}</div>
     <div className="bar">
      <WorkMenu label={t.newFile+" / "+t.mkdir} icon="＋">{btn(t.newFile,t.newFile,()=>create('create'))}{btn(t.mkdir,t.mkdir,()=>create('mkdir'))}</WorkMenu>
      <input className="nativeUpload" disabled={!verified} aria-label={t.upload} title={t.upload} ref={picker} type="file" multiple onChange={e=>{if(e.target.files)drop(e.target.files,path);e.target.value=''}}/>
      <WorkMenu label={t.undo+" / "+t.bin} icon="↶">
      {btn(t.undo,'↶ '+t.undo,()=>simple('undo'),!history.undo)}{btn(t.redo,'↷ '+t.redo,()=>simple('redo'),!history.redo)}
      {btn(t.bin,'♲ '+t.bin,()=>setTool('bin'))}</WorkMenu>
      <WorkMenu icon="☷" label={t.table+" / "+t.sort} keep><select aria-label={t.table} value={view} onChange={e=>update({view:e.target.value as Layout['view']})}>{(['table','list','grid'] as const).map(k=><option key={k} value={k}>{t[k]}</option>)}</select>
      <select aria-label={t.sort} value={layout.sort} onChange={e=>update({sort:e.target.value as Layout['sort']})}>{(['name','size','extension','modified'] as const).map(k=><option key={k} value={k}>{t[k]}</option>)}</select>
      {btn(t.sort,layout.reverse?'↓':'↑',()=>update({reverse:!layout.reverse}))}
      <label><input type="checkbox" checked={layout.hidden} onChange={e=>update({hidden:e.target.checked})}/>{t.hidden}</label>
      {(['extension','size','modified'] as const).map(k=><label key={k}><input type="checkbox" checked={columns[k]} onChange={()=>update({columns:{...columns,[k]:!columns[k]}})}/>{t[k]}</label>)}
      </WorkMenu>
      <input type="search" placeholder={t.search} aria-label={t.search} value={query} onChange={e=>{setResults(undefined);setQuery(e.target.value);if(viewport.current)viewport.current.scrollTop=0}}/>
      <WorkMenu icon="⌕" label={t.recursive}>
      <label><input type="checkbox" checked={content} onChange={e=>setContent(e.target.checked)}/>{t.content}</label>
      <button disabled={!query} onClick={()=>void perform(async signal=>{const data=await run<{items:Entry[]}>(remote,{action:'search',path,query,mode:content?'content':'name'},{signal});setSelected([]);setResults(data.items)},false)}>{t.recursive}</button></WorkMenu>
      <button data-actions="explorer" aria-label={t.actions} disabled={!!unavailable} title={unavailable??t.actions} onClick={e=>{opener.current=e.currentTarget;setMenu({x:0,y:0})}}><Icon symbol="⋯"/></button>
     </div>
    </fieldset>
    {view==='table'&&<div ref={head} className="fileHeader"><div style={fileColumns}><span/>{(['name','extension','size','modified'] as const).filter(k=>k==='name'||columns[k]).map(k=><button key={k} onClick={()=>update({sort:k,reverse:layout.sort===k&&!layout.reverse})}>{k==='extension'?t.type:t[k]}{layout.sort===k?(layout.reverse?' ↓':' ↑'):''}</button>)}</div></div>}
    <div className="inventory" ref={viewport} tabIndex={0} role="listbox" aria-activedescendant={!loading&&currentIndex>=begin&&currentIndex<end?optionId(cursor):undefined} aria-label={t.files} aria-multiselectable="true" onScroll={e=>{setScroll(e.currentTarget.scrollTop);if(head.current)head.current.scrollLeft=e.currentTarget.scrollLeft}}
     onDragOver={e=>e.preventDefault()} onDrop={e=>{e.preventDefault();if(ready)drop(e.dataTransfer.files,path,e.dataTransfer.getData('application/x-dg'))}}
     onContextMenu={e=>{e.preventDefault();if(unavailable)return;opener.current=e.currentTarget;setMenu({x:e.clientX,y:e.clientY})}}>
     {loading?<p role="status">{t.loading}</p>:!rows.length?<p>{query||results?<>{L('Совпадений нет','No matches')} <button onClick={()=>{setQuery('');setResults(undefined)}}>{L('Очистить поиск','Clear search')}</button></>:t.empty}</p>:<div style={{height:Math.ceil(rows.length/cols)*height,position:'relative'}}>
      {rows.slice(begin,end).map((e,j)=>{
       const i=j+begin
       return <div role="option" id={optionId(e.path)} data-cursor={cursor===e.path} key={e.path} aria-selected={selectedSet.has(e.path)} className={'fileRow '+view} title={e.path}
        style={{...(view==='table'?fileColumns:{}),top:Math.floor(i/cols)*height,height,left:(i%cols)*100/cols+'%',width:100/cols+'%'}}
        draggable={ready&&verified} onDragStart={event=>{event.dataTransfer.setData('application/x-dg',remote.sid);if(!selected.includes(e.path))setSelected([e.path])}}
        onDrop={event=>{if(e.type==='directory'&&ready){event.stopPropagation();event.preventDefault();drop(event.dataTransfer.files,e.path,event.dataTransfer.getData('application/x-dg'))}}}
        onContextMenu={()=>{if(!selected.includes(e.path))setSelected([e.path])}}
        onClick={event=>{
         point(e.path);viewport.current?.focus({preventScroll:true})
         if(event.shiftKey)setSelected(selectionRange(rows,anchor.current,i))
         else{anchor.current=e.path;setSelected(event.metaKey||event.ctrlKey?selected.includes(e.path)?selected.filter(p=>p!==e.path):[...selected,e.path]:[e.path])}
         if(['properties','preview','bin'].includes(tool))setTool('properties');setSummary(undefined)
        }} onDoubleClick={()=>open(e)}
        onMouseEnter={()=>{if(visual(e.name)&&e.type==='file')timer.current=window.setTimeout(()=>setHover(e),600)}}
        onMouseLeave={()=>{clearTimeout(timer.current);setHover(undefined)}}>
        {icon(e)}<span>{results?e.path:e.name}{gitMarks.has(e.path)&&<b className="gitDecoration" title="Git">{gitMarks.get(e.path)}</b>}</span>
        {view==='table'&&<>{columns.extension&&<small>{e.type==='file'?ext(e.name)||'—':t[e.type]}</small>}{columns.size&&<small>{e.type==='file'?size(e.size):'—'}</small>}{columns.modified&&<time>{stamp(e.modified,lang)}</time>}</>}
       </div>
      })}
     </div>}
    </div>
    <div className="bar foot">{picked.length} / {rows.length} · {t.files}
     {(loading||busy)&&<button onClick={()=>{reading.current?.abort();operation.current?.abort()}}>{t.cancel}</button>}
     {clipboard?.items.length? <button disabled={!ready} onClick={()=>paste()}>{t.paste} ({clipboard.items.length})</button>:null}
    </div>
    {menu&&ready&&!busy&&<div ref={popup} tabIndex={-1} className="popup" style={{left:Math.max(0,Math.min(menu.x,innerWidth-240)),top:Math.max(0,Math.min(menu.y,innerHeight-480))}}>
     {menuAction(t.here,()=>terminal(target))}
     {menuAction(t.newFile,()=>create('create'))}{menuAction(t.mkdir,()=>create('mkdir'))}
     {menuAction(t.paste,()=>paste(target),!clipboard?.items.length)}
     {one&&<>
      {menuAction(t.properties,()=>showTool('properties'))}
      {menuAction(lang==='ru'?'Редактировать':'Edit',()=>edit(one.path),one.type!=='file')}
      {menuAction(t.preview,()=>showTool('preview'),one.type!=='file')}
      {menuAction(t.download,()=>{showTool('transfers');void transfers.download(one)},one.type!=='file')}
      {menuAction(t.move,()=>create('move'))}
      {menuAction(t.copy,()=>setClipboard({items:picked,cut:false}))}
      {menuAction(t.cut,()=>setClipboard({items:picked,cut:true}))}
      {menuAction(t.archive,()=>create('archive'))}
      {menuAction(t.extract+' · ZIP',()=>create('extract'),ext(one.name)!=='zip')}
      {menuAction(t.chmod,()=>batch('chmod',picked))}
      {menuAction(t.trash,()=>batch('trash',picked))}
      {menuAction(t.delete,()=>batch('delete',picked))}
     </>}
    </div>}
   </section>
   {divider(false)}
   <div className="rightPane" style={{gridTemplateRows:dimensions.height+'% 7px minmax(0,1fr)'}}>
    <section className="inspector">
     <div className="bar toolStrip" {...stripTabs.list}>
      <WorkMenu icon="＋" label={L('Добавить инструмент','Add tool')}>
       <button disabled={!verified||gits.length>=limits.git} onClick={()=>showTool('git')}>Git</button>
      <button disabled={!verified||dockers.length>=6} onClick={()=>{const id=crypto.randomUUID();setDockers(old=>[...old,id]);setTool(`docker-${id}`)}}>Docker</button>
      <button disabled={!verified||!loaded||browsers.length>=4} onClick={()=>{const id=crypto.randomUUID();tabs(old=>[...old,id]);setTool(`browser-${id}`)}}>Chrome</button>
      </WorkMenu>
      <WorkMenu icon="⋯" label={t.actions}>
       {(['properties','preview','transfers','bin'] as const).map(k=><button key={k} onClick={()=>showTool(k)}>{t[k]}</button>)}
       <button onClick={()=>showTool('agent')}>{L('Агент','Agent')}</button>
       <button onClick={()=>showTool('tunnels')}>{L('Туннели','Tunnels')}</button>
      </WorkMenu>
      {gits.map((id,i)=><span key={id}><button title={toolMeta[id]?.project||path} {...stripTabs.tab(tool==='git-'+id)} onClick={()=>setTool(`git-${id}`)}>Git · {toolMeta[id]?.project?.split('/').pop()||i+1}</button>
       <button disabled={locked.includes(id)} aria-label={t.close+' Git '+(i+1)} onClick={()=>closeTool('git',id)}>×</button></span>)}
      {dockers.map((id,i)=><span key={id}><button {...stripTabs.tab(tool==='docker-'+id)} onClick={()=>setTool(`docker-${id}`)}>Docker · {toolMeta[id]?.project||toolMeta[id]?.context||i+1}</button><button disabled={locked.includes(id)} aria-label={t.close+' Docker '+(i+1)} onClick={()=>closeTool('docker',id)}>×</button></span>)}
      {browsers.map((id,i)=><button key={id} {...stripTabs.tab(tool==='browser-'+id)} onClick={()=>setTool(`browser-${id}`)}>Chrome · {toolMeta[id]?.profile||i+1}</button>)}
      {!gits.length&&!dockers.length&&!browsers.length&&<small>{L('Инструменты','Tools')} · Git / Docker / Chrome</small>}
     </div>
     <div {...stripTabs.panel} className="panelContents">
     <MonitorPane remote={remote} lang={lang} show={tool==='monitor'} active={active}/>
     <TunnelsPane remote={remote} profile={profile} lang={lang} show={tool==='tunnels'} active={active}/>
     {browsers.map(id=><BrowserPane key={id} {...{remote,profile,lang,go}} restoredProfile={toolMeta[id]?.profile} onSnapshot={profile=>toolSnapshot({id,kind:'browser',profile})} show={active&&tool==='browser-'+id} close={()=>closeTool('browser',id)}/>)}
     {dockers.map(id=><Operation.Provider key={id} value={()=>acquire(id)}><DockerPane {...{remote,lang,edit}} restored={toolMeta[id]} onSnapshot={(context,project)=>toolSnapshot({id,kind:'docker',context,project})} show={tool==='docker-'+id} active={active}/></Operation.Provider>)}
     {gits.map(id=><Operation.Provider key={id} value={()=>acquire(id)}><GitPane remote={remote} path={path} lang={lang} show={tool==='git-'+id} active={active&&tool==='git-'+id} pinned={toolMeta[id]?.project??''} onPin={project=>toolSnapshot({id,kind:'git',project})} edit={edit}/></Operation.Provider>)}
     <Editor problemHost={problemHost} revealEditor={()=>{navigate('editor');focusEditor('');collapseEditor('')}} track={track} remote={remote} t={t} lang={lang} show={tool==='editor'} visible={active&&tool==='editor'&&focus!=='terminal'&&focus!=='explorer'} request={editorRequest} dirty={editorDirty} root={path} onDocs={onDocs} restore={restoreEditor} onSnapshot={(editors,activeEditor)=>update({editors,activeEditor})} onRestoreDone={()=>{setRestoreEditor(undefined);setRestoring(false)}}/>
     {tool==='logs'?<Logs {...{remote,lang}}/>:tool==='agent'?<Agent {...{remote,lang,enable,watching,enabled}}/>:tool==='editor'||tool.startsWith('git-')||tool==='monitor'||tool==='tunnels'||tool.startsWith('docker-')||tool.startsWith('browser-')?null:tool==='transfers'?transfers.panel:tool==='bin'?<div className="queue">{!history.trash.length?t.empty:history.trash.map(x=><div key={x.id}>{x.path||x.id} · {new Date(x.at).toLocaleString(lang)} <button disabled={!ready} onClick={()=>{
       const dest=x.unknown?prompt(t.unknownPath,join(path,'restored-'+x.id.slice(0,8))):undefined
       if(!x.unknown||dest)simple('restore',x.id,dest??undefined)
      }}>{t.restore}</button></div>)}</div>:
      !one?<div className="toolEmpty">
       <svg viewBox="0 0 320 60" aria-hidden="true">{Array.from({length:7},(_,i)=><path key={i} d={`M0 ${32+i*3} C98 ${-36+i*9},197 ${100-i*6},320 ${6+i*5}`}/>)}</svg>
       {t.select} · ＋ Git / Docker / Chrome</div>:tool==='preview'?one.type==='file'&&ready?<Preview entry={one} {...{remote,t,cache:cache.current}}/>:<p>{t.UNSUPPORTED}</p>:
      <Properties {...{remote,one,t,lang}} measured={measurement?.path===one.path&&measurement.version===one.version?measurement.value:undefined} measure={()=>void perform(async signal=>{const v=await run<{bytes:string}>(remote,{action:'size',path:one.path},{signal});measureSize({path:one.path,version:one.version,value:size(v.bytes)})},false)}/>}
     </div>
    </section>
    {divider(true)}
    {verified&&!remote.stale&&<Console problems={problems} lang={lang} consent={layout.bashConsent} allow={()=>update({bashConsent:true})} key={remote.sid+':'+remote.generation} {...{remote,t,active,request,report:setError}} restore={restoreConsole} onSnapshot={(terminals,terminalSplit,activeTerminal)=>update({terminals,terminalSplit,activeTerminal})}/>}
   </div>
  </div>
  {hover&&ready&&<div className="hoverPreview"><Preview entry={hover} {...{remote,t,cache:cache.current}}/></div>}
 </div>
}
function Properties({one,t,lang,remote,measure,measured}:{measured?:string,one:Entry,t:Words,lang:string,remote:Remote,measure:()=>void}){
 const [target,set]=useState('')
 useEffect(()=>{set('');if(one.type==='link')void run<Entry>(remote,{action:'stat',...ref(one)}).then(e=>set(e.target??'')).catch(()=>set(t.IO_ERROR))},[one.path,one.version])
 return <div className="metadata"><strong>{one.path}</strong><dl>
 {[[t.type,t[one.type]],[t.size,one.type==='directory'?<><button onClick={measure}>{t.size} ∑</button> <span role="status">{measured}</span></>:size(one.size)],[t.mode,one.mode],['UID / GID',one.uid+' / '+one.gid],[t.modified,stamp(one.modified,lang)],[t.access,stamp(one.access,lang)],[t.link,target]].map(([label,v])=>v?<div key={String(label)}><dt>{label}</dt><dd>{v}</dd></div>:null)}
 </dl></div>
}
