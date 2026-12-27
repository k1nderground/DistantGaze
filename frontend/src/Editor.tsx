import {useTabList} from './tabList.ts'
import {observeFont} from './operation.ts'
import {createPortal} from 'react-dom'
import {adaptive} from './sync.ts'
import {useEffect,useLayoutEffect,useRef,useState,type RefObject} from 'react'
import type {Remote,EditorRead,EditorSave,LayoutEditor} from './generated.ts'
import type {Words} from './words.ts'
import {run,memorySink,parent} from './files.ts'
import {decodeText,encodeText,editorLanguage,type TextFormat} from './editorEncoding.ts'
import {RevealQueue} from './editorReveal.ts'
import {validCompletionRange} from './editorCompletion.ts'
import type {IRange,IPosition,Position,CancellationTokenSource,languages,editor as MonacoEditor} from 'monaco-editor'
import monaco from './monaco.ts'
import {LspSession,lspLanguages,lspFamily,modelAuthority,type RenameEdit} from './lsp.ts'
import SpellWorker from './spell.worker.ts?worker'
import type {SpellSegment,SpellWord} from './spellWords.ts'
import './editor.css'

type Model=import('monaco-editor').editor.ITextModel
type View=import('monaco-editor').editor.ICodeEditorViewState
type Doc={sourceDraft?:string,draftStored?:boolean,formatChanged?:boolean,draftTimer?:number,path:string,model:Model,base:string,format:TextFormat,version:string,readonly:boolean,conflict?:{text:string,version:string,format:TextFormat}|null,viewState?:View|null,err?:string,saving:boolean,draft:string,revision:number,draftPending?:Promise<unknown>}
type Draft={formatChanged?:boolean,path:string,base:string,text:string,version:string,encoding:TextFormat['encoding'],eol:TextFormat['eol']}
type Request={path:string,id:number}
type DefinitionView={doc:Doc,version:number,position:Position,session:LspSession,locations:languages.Location[]}
type CompletionView={doc:Doc,version:number,position:Position,session:LspSession,items:languages.CompletionItem[],incomplete?:boolean}
type Props={problemHost:HTMLDivElement|null,revealEditor:()=>void,track:(dir:string)=>void,remote:Remote,t:Words,lang:'ru'|'en',show:boolean,visible:boolean,request?:Request,dirty:RefObject<boolean>,root:string,onDocs?:(has:boolean)=>void,restore?:{id:number,editors:LayoutEditor[],active:string},onSnapshot?:(editors:LayoutEditor[],active:string)=>void,onRestoreDone?:()=>void}
const LIMIT=8<<20
const isDirty=(d:Doc)=>!!d.formatChanged||d.model.getValue()!==d.base
const text=(lang:'ru'|'en',ru:string,en:string)=>lang==='ru'?ru:en
const filename=(p:string)=>p.split('/').at(-1)??p
function modelFor(remote:Remote,path:string,value:string){
 const uri=monaco.Uri.from({scheme:'dg',authority:modelAuthority(remote),path})
 return monaco.editor.createModel(value,editorLanguage(path),uri)
}
async function load(remote:Remote,path:string,signal?:AbortSignal){
 const bytes=memorySink(LIMIT)
 const meta=await run<EditorRead>(remote,{action:'editor-open',path,mode:signal?'poll':''},{sink:bytes.sink,signal})
 return {...decodeText(new Uint8Array(await bytes.blob('application/octet-stream').arrayBuffer())),...meta}
}
function errorText(lang:'ru'|'en',e:unknown){
 const code=e instanceof Error?e.message:'IO_ERROR'
 return ({LSP_DOCUMENT_SCOPE_DENIED:text(lang,'LSP не смог привязать документ: путь вне проверенного пространства или изменился.','LSP could not attach the document: path changed or outside verified workspace.'),LSP_REQUEST_FAILED:text(lang,'Сервер языка отклонил запрос.','The language server rejected the request.'),UNVERIFIED_RENAME_TARGET:text(lang,'Переименование затрагивает неоткрытый или изменённый файл. Откройте его в редакторе и повторите запрос.','Rename touches an unopened or changed file. Open it in Editor and retry.'),METADATA_UNSAFE:text(lang,'Файл содержит ACL, расширенные атрибуты или жёсткие ссылки. Чтобы не потерять метаданные, используйте «Сохранить как».','File has ACLs, extended attributes or hardlinks. Use Save as to preserve its metadata.'),METADATA_UNAVAILABLE:text(lang,'Без безопасной проверки метаданных исходник не заменяется. Требуется системный /usr/bin/python3 на сервере. Используйте «Сохранить как».','Existing file cannot be replaced without a safe metadata probe. Server /usr/bin/python3 is required. Use Save as.'),BINARY:text(lang,'Двоичный файл. Используйте предпросмотр или скачивание.','Binary file. Use Preview or Download.'),UNSUPPORTED_ENCODING:text(lang,'Неизвестная кодировка. Скачайте файл вместо редактирования.','Unknown encoding. Download instead of editing.'),VAULT_LOCKED:text(lang,'Хранилище закрыто. Черновики не сохраняются.','Vault locked. Drafts are not saved.'),LIMIT:text(lang,'Лимит редактора 8 МиБ; скачайте файл.','Editor limit 8 MiB; download the file instead.'),MIXED_EOL:text(lang,'Выберите окончания строк перед записью.','Choose line endings before saving.'),CONFLICT:text(lang,'Файл изменён извне. Сравните версии.','File changed outside this editor. Compare versions.'),MISSING:text(lang,'Файл удалён. Локальный буфер сохранён.','File deleted. Local buffer retained.'),UNSAFE:text(lang,'Небезопасный путь.','Unsafe path.'),UNSUPPORTED:text(lang,'Недоступно для редактирования.','Cannot edit this file.'),DENIED:text(lang,'Нет прав на запись.','Write permission denied.'),DISCONNECTED:text(lang,'Соединение потеряно. Буфер сохранён.','Disconnected. Buffer retained.') } as Record<string,string>)[code]??code
}
export function Editor({problemHost,revealEditor,track,remote,t,lang,show,visible,request,dirty,root,onDocs,restore,onSnapshot,onRestoreDone}:Props){
 const [active,setActive]=useState<string>()
 const [error,setError]=useState('')
 const [closeIntent,setCloseIntent]=useState<Doc>()
 const [closing,setClosing]=useState(false)
 const draftRemote=useRef<Remote|undefined>(undefined)
 const nowDocs=useRef(onDocs);nowDocs.current=onDocs
 const snapshotRef=useRef(onSnapshot),restoreDone=useRef(onRestoreDone);snapshotRef.current=onSnapshot;restoreDone.current=onRestoreDone
 const [loading,setLoading]=useState(false)
 const [position,setPosition]=useState({lineNumber:1,column:1})
 const [autosave,setAutosave]=useState<'off'|'delay'|'blur'>('off')
 const [drafts,setDrafts]=useState(false)
 const [recovery,setRecovery]=useState<{id:string,path:string}[]>()
 const [snapshotDrafts,setSnapshotDrafts]=useState<LayoutEditor[]>([])
 const [compare,setCompare]=useState(false)
 const [markers,setMarkers]=useState<import('monaco-editor').editor.IMarker[]>([])
 const [problemPanel,setProblemPanel]=useState(false)
 const [lspStatus,setLspStatus]=useState('')
 const [completion,setCompletion]=useState<CompletionView>()
 const [definitions,setDefinitions]=useState<DefinitionView>()
 const [defining,setDefining]=useState(false)
 const definitionCancel=useRef<CancellationTokenSource|null>(null)
 const [completing,setCompleting]=useState(false)
 const completionCancel=useRef<CancellationTokenSource|null>(null)
 const [renamePreview,setRenamePreview]=useState<{doc:Doc,modelVersion:number,remoteVersion:string,edits:RenameEdit['edits']}[]>()
 const [spell,setSpell]=useState(false)
 const [spellStatus,setSpellStatus]=useState('')
 const [customWords,setCustomWords]=useState<string[]>([])
 const sessions=useRef(new Map<string,LspSession>())
 const spelling=useRef<Worker|null>(null)
 const spellID=useRef(0)
 const [,refresh]=useState(0)
 const redraw=()=>refresh(n=>n+1)
 const docs=useRef(new Map<string,Doc>())
 const host=useRef<HTMLDivElement>(null)
 const editor=useRef<import('monaco-editor').editor.IStandaloneCodeEditor|null>(null)
 const reveal=useRef(new RevealQueue<Model,IRange|IPosition>())
 const ready=remote.state==='ready'&&!remote.stale
 const selected=active?docs.current.get(active):undefined
 const lsp=selected?[...sessions.current.values()].find(x=>x.owns(selected.model)):undefined
 const lspSupported=selected&&lspLanguages.has(selected.model.getLanguageId())
 const builtin=selected&&['html','css','json'].includes(selected.model.getLanguageId())
 const current=useRef({remote,ready,active,drafts,autosave,lang,root,visible});current.current={remote,ready,active,drafts,autosave,lang,root,visible}
 const sync=()=>{dirty.current=[...docs.current.values()].some(isDirty);nowDocs.current?.(docs.current.size>0);redraw()}
 const openRef=useRef<(p:string)=>Promise<Doc|undefined>>(async()=>undefined);openRef.current=open
 function applyReveal(instance:MonacoEditor.ICodeEditor){
  if(!host.current?.clientWidth||!host.current.clientHeight)return
  const selection=reveal.current.take(instance.getModel());if(!selection)return
  if('startLineNumber' in selection){instance.setSelection(selection);instance.revealLineInCenter(selection.startLineNumber)}
  else{instance.setPosition(selection);instance.revealLineInCenter(selection.lineNumber)}
  instance.focus()
 }
 function requestReveal(d:Doc,selection:IRange|IPosition){
  reveal.current.request(d.model,selection);setActive(d.path)
  if(current.current.visible&&editor.current)applyReveal(editor.current)
 }
 async function editorAction(id:string){
  const instance=editor.current,model=instance?.getModel(),selection=instance?.getSelection()
  if(!instance||!model)return
  // Clicking a toolbar button moves focus away from Monaco. Its own actions
  // may then be disabled by editorTextFocus, despite a live LSP provider.
  instance.focus()
  if(selection)instance.setSelection(selection)
  await new Promise<void>(resolve=>requestAnimationFrame(()=>resolve()))
  if(instance.getModel()!==model)return
  const action=instance.getAction(id)
  if(!action||!action.isSupported()){setLspStatus(text(current.current.lang,'Действие редактора недоступно для этого файла.','Editor action unavailable for this file.'));return}
  try{await action.run()}catch{setLspStatus(errorText(current.current.lang,Error('LSP_REQUEST_FAILED')))}
 }
 function attach(d:Doc){for(const session of sessions.current.values())session.attach(d.model)}
 function detach(d:Doc){for(const session of sessions.current.values())session.detach(d.model)}
 function cancelDefinition(){
  definitionCancel.current?.cancel();definitionCancel.current?.dispose();definitionCancel.current=null
  setDefining(false);setDefinitions(undefined)
 }
 async function navigateDefinition(location:languages.Location,results:DefinitionView){
  const r=current.current.remote
  if(!current.current.ready||!results.session.active||!results.session.owns(results.doc.model)||results.doc.model.getVersionId()!==results.version||location.uri.scheme!=='dg'||location.uri.authority!==modelAuthority(r)||!results.session.contains(location.uri.path)){setLspStatus(t.CONFLICT);return}
  const target=await open(location.uri.path)
  if(!target||target.model.isDisposed()||current.current.remote.sid!==r.sid||current.current.remote.generation!==r.generation){setLspStatus(text(lang,'Не удалось открыть определение.','Unable to open definition.'));return}
  setDefinitions(undefined)
  requestReveal(target,location.range)
 }
 async function toolbarDefinition(){
  const d=selected,p=editor.current?.getPosition(),session=lsp
  if(!d||!p||!session)return
  cancelDefinition();const source=new monaco.CancellationTokenSource()
  definitionCancel.current=source;const version=d.model.getVersionId()
  setDefining(true);setLspStatus('')
  try{
   const locations=await session.definitionLocations(d.model,p,source.token)
   if(definitionCancel.current!==source||source.token.isCancellationRequested)return
   if(!locations){setLspStatus(text(lang,'Определение недоступно или документ изменился.','Definition unavailable or document changed.'));return}
   if(!locations.length){setLspStatus(text(lang,'Сервер языка не нашёл определения в этом пространстве.','Language server found no definition in this workspace.'));return}
   const view:DefinitionView={doc:d,version,position:p,session,locations}
   if(locations.length===1)await navigateDefinition(locations[0],view)
   else setDefinitions(view)
  }finally{if(definitionCancel.current===source){definitionCancel.current=null;source.dispose();setDefining(false)}}
 }
 function cancelCompletion(){
  completionCancel.current?.cancel();completionCancel.current?.dispose();completionCancel.current=null
  setCompleting(false);setCompletion(undefined)
 }
 async function semanticCompletion(){
  const d=selected,p=editor.current?.getPosition(),session=lsp
  if(!d||!p||!session||d.readonly)return
  cancelCompletion();const source=new monaco.CancellationTokenSource()
  completionCancel.current=source;const version=d.model.getVersionId()
  setCompleting(true);setLspStatus('')
  try{
   const result=await session.completionItems(d.model,p,1,undefined,source.token)
   if(completionCancel.current!==source||source.token.isCancellationRequested)return
   if(!result||!session.owns(d.model)||d.model.getVersionId()!==version){setLspStatus(text(lang,'Подсказки недоступны или документ изменился.','Completion unavailable or document changed.'));return}
   setCompletion({doc:d,version,position:p,session,items:result.suggestions,incomplete:result.incomplete})
  }finally{if(completionCancel.current===source){completionCancel.current=null;source.dispose();setCompleting(false)}}
 }
 function applyCompletion(item:languages.CompletionItem){
  const c=completion,instance=editor.current,p=instance?.getPosition()
  if(!c||!instance||!p||instance.getModel()!==c.doc.model||!c.session.owns(c.doc.model)||c.doc.readonly||c.doc.model.getVersionId()!==c.version||p.lineNumber!==c.position.lineNumber||p.column!==c.position.column){cancelCompletion();setLspStatus(t.CONFLICT);return}
  const r='replace' in item.range?item.range.replace:item.range
  if(!validCompletionRange(r,p,c.doc.model.getLineMaxColumn(p.lineNumber))){cancelCompletion();setLspStatus(t.CONFLICT);return}
  const model=c.doc.model,offset=model.getOffsetAt({lineNumber:r.startLineNumber,column:r.startColumn})
  model.pushStackElement();model.pushEditOperations([],[{range:monaco.Range.lift(r),text:item.insertText}],()=>null);model.pushStackElement()
  instance.setPosition(model.getPositionAt(offset+item.insertText.length));instance.focus();cancelCompletion()
 }
 function resolveSuggestion(item:languages.CompletionItem){
  const c=completion;if(!c)return
  void c.session.resolveCompletion(item).then(resolved=>{
   if(resolved===item)return
   setCompletion(now=>now&&now.doc===c.doc&&now.version===c.version?{...now,items:now.items.map(x=>x===item?resolved:x)}:now)
  })
 }
 useEffect(()=>{cancelCompletion();cancelDefinition()},[active,selected?.revision,selected?.model,position.lineNumber,position.column,ready])
 useEffect(()=>{editor.current?.updateOptions({wordBasedSuggestions:lsp?'off':'currentDocument'})},[lsp,selected?.model])
 const saveRef=useRef<()=>void>(()=>{});saveRef.current=()=>{if(selected)void save(selected)}
 const autosaveRef=useRef<()=>void>(()=>{});autosaveRef.current=()=>{if(selected&&autosave==='blur'&&isDirty(selected)&&!selected.conflict&&selected.conflict!==null)void save(selected,undefined,true)}
 useEffect(()=>{
  if(!host.current)return
  const instance=monaco.editor.create(host.current,{automaticLayout:true,minimap:{enabled:false},fontSize:13,tabSize:4,insertSpaces:true,scrollBeyondLastLine:false,model:null,ariaLabel:'Remote text editor',readOnly:true,wordBasedSuggestions:'currentDocument',renderWhitespace:'selection',wordWrap:'off'})
  editor.current=instance
  instance.addCommand(monaco.KeyMod.CtrlCmd|monaco.KeyCode.KeyS,()=>saveRef.current())
  const opener=monaco.editor.registerEditorOpener({openCodeEditor:async(source,resource,selection)=>{
   if(source!==instance||resource.scheme!=='dg'||resource.authority!==modelAuthority(current.current.remote)||![...sessions.current.values()].some(s=>s.active&&s.contains(resource.path)))return false
   const d=await openRef.current(resource.path);if(!d)return false
   if(selection)requestReveal(d,selection);else instance.focus()
   return true
  }})
  const cursor=instance.onDidChangeCursorPosition(e=>setPosition(e.position))
  const blur=instance.onDidBlurEditorText(()=>autosaveRef.current())
  const stopFont=observeFont(fontSize=>instance.updateOptions({fontSize}))
  const theme=new MutationObserver(()=>monaco.editor.setTheme(document.documentElement.dataset.theme==='dark'?'vs-dark':'vs'))
  theme.observe(document.documentElement,{attributes:true,attributeFilter:['data-theme']})
  monaco.editor.setTheme(document.documentElement.dataset.theme==='dark'?'vs-dark':'vs')
  const problems=monaco.editor.onDidChangeMarkers(()=>setMarkers([...docs.current.values()].flatMap(d=>monaco.editor.getModelMarkers({resource:d.model.uri})).slice(0,200)))
  return ()=>{definitionCancel.current?.cancel();definitionCancel.current?.dispose();completionCancel.current?.cancel();completionCancel.current?.dispose();opener.dispose();for(const session of sessions.current.values())void session.stop();sessions.current.clear();spelling.current?.terminate();for(const d of docs.current.values())clearTimeout(d.draftTimer);problems.dispose();stopFont();theme.disconnect();cursor.dispose();blur.dispose();instance.dispose();for(const d of docs.current.values())d.model.dispose();docs.current.clear();dirty.current=false}
 },[])
 useLayoutEffect(()=>{
  const e=editor.current;if(!e)return
  if(e.getModel()!==selected?.model){
   const old=[...docs.current.values()].find(d=>d.model===e.getModel())
   if(old)old.viewState=e.saveViewState()
   e.setModel(selected?.model??null)
   if(selected?.viewState)e.restoreViewState(selected.viewState)
  }
  if(selected)attach(selected)
  e.updateOptions({readOnly:!remote.identityVerified||!selected||selected.readonly||!!closeIntent,ariaLabel:selected?.path??'Remote text editor'})
  setPosition(e.getPosition()??{lineNumber:1,column:1});setCompare(false)
 },[active,selected?.model])
 useEffect(()=>{editor.current?.updateOptions({readOnly:!remote.identityVerified||!selected||selected.readonly||!!closeIntent})},[selected?.readonly,closeIntent])
 useLayoutEffect(()=>{
  const node=host.current,instance=editor.current
  if(!visible||compare||!node||!instance)return
  const revealVisible=()=>{
   if(!node.clientWidth||!node.clientHeight)return
   instance.layout()
   applyReveal(instance)
  }
  const observer=new ResizeObserver(revealVisible)
  observer.observe(node);revealVisible()
  return ()=>observer.disconnect()
 },[visible,compare,selected?.model])
 useEffect(()=>{if(request)void open(request.path)},[request?.id])
 // Persist descriptors only. No model content, undo/redo, arbitrary Monaco view
 // contributions or live LSP information crosses this snapshot boundary.
 const descriptorKey=JSON.stringify([...docs.current.values()].map(d=>{const p=editor.current?.getModel()===d.model?position:d.viewState?.cursorState[0]?.position??{lineNumber:1,column:1};return {path:d.path,line:p.lineNumber,column:p.column,...(isDirty(d)&&(d.sourceDraft||d.draftStored)?{draft:d.sourceDraft??d.draft}:{})}}).concat(snapshotDrafts.filter(d=>!docs.current.has(d.path))).slice(0,16))
 useEffect(()=>snapshotRef.current?.(JSON.parse(descriptorKey) as LayoutEditor[],active??''),[descriptorKey,active])
 useEffect(()=>{
  if(!restore||!ready)return
  const r=remote,ctrl=new AbortController(),valid=()=>!ctrl.signal.aborted&&current.current.ready&&current.current.remote.sid===r.sid&&current.current.remote.generation===r.generation
  void(async()=>{let missing=0;const draftRefs:{id:string,path:string}[]=[]
   try{
    setLoading(true)
    for(const item of restore.editors){
     if(!valid())return
     if(docs.current.has(item.path))continue // never replace a live/dirty buffer
     if(item.draft){draftRefs.push({id:item.draft,path:item.path});continue}
     if(docs.current.size>=16){missing++;continue}
     try{const v=await load(r,item.path,ctrl.signal);if(!valid())return;if(docs.current.has(item.path))continue;const d=add(item.path,v.text,v.text,v.format,v.version,v.readonly);const p=d.model.validatePosition({lineNumber:item.line,column:item.column});d.viewState={cursorState:[{inSelectionMode:false,selectionStart:p,position:p}],viewState:{scrollTop:0,scrollLeft:0,firstPosition:p,firstPositionDeltaTop:0},contributionsState:{}}}catch{missing++}
    }
    if(!valid())return
    const d=docs.current.get(restore.active)??[...docs.current.values()].at(-1);if(d){setActive(d.path);const p=d.viewState?.cursorState[0]?.position;if(p&&show)requestReveal(d,p)}
    if(draftRefs.length){setSnapshotDrafts(restore.editors.filter(d=>d.draft&&!docs.current.has(d.path)));setRecovery(draftRefs);setError(text(lang,'Защищённые черновики требуют явного восстановления через хранилище.','Protected drafts require explicit recovery from the vault.'))}
    else if(missing)setError(text(lang,`Пропущено недоступных файлов: ${missing}`,`Unavailable files omitted: ${missing}`))
   }finally{if(valid()){setLoading(false);restoreDone.current?.()}}
  })();return()=>ctrl.abort()
 },[restore?.id,ready,remote.sid,remote.generation])

 useEffect(()=>{
  if(!ready){for(const session of sessions.current.values())void session.stop();sessions.current.clear();setLspStatus('');redraw()}
  return ()=>{for(const session of sessions.current.values())void session.stop();sessions.current.clear()}
 },[ready,remote.sid,remote.generation])
 useEffect(()=>{
  if(!ready||!remote.identityVerified)return
  const r=remote
  void run(r,{action:'draft-grant'}).then(()=>{if(current.current.remote.subject===r.subject&&current.current.remote.sid===r.sid&&current.current.remote.generation===r.generation)draftRemote.current=r}).catch(()=>{})
 },[ready,remote.sid,remote.generation])
 useEffect(()=>{if(drafts)for(const d of docs.current.values())scheduleDraft(d)},[drafts,ready])
 useEffect(()=>{
  const warn=(e:BeforeUnloadEvent)=>{if(dirty.current){e.preventDefault();e.returnValue=''}}
  window.addEventListener('beforeunload',warn);return ()=>window.removeEventListener('beforeunload',warn)
 },[])
 function add(path:string,base:string,value:string,format:TextFormat,version:string,readonly:boolean,draft:string=crypto.randomUUID()){
  const model=modelFor(current.current.remote,path,base)
  if(value!==base)model.setValue(value)
  const d:Doc={path,model,base,format,version,readonly,saving:false,draft,revision:0}
  model.onDidChangeContent(()=>{d.revision++;sync();scheduleDraft(d)})
  docs.current.set(path,d);attach(d);setActive(path);sync();return d
 }
 async function open(path:string){
  if(docs.current.has(path)){setActive(path);return docs.current.get(path)}
  if(!current.current.ready||loading)return
  if(docs.current.size>=16){setError(text(lang,'Не более 16 вкладок.','Maximum 16 tabs.'));return}
  setLoading(true);setError('')
  try{const r=current.current.remote,v=await load(r,path);if((current.current.remote.sid!==r.sid||current.current.remote.generation!==r.generation))throw Error('DISCONNECTED');if(!docs.current.has(path))return add(path,v.text,v.text,v.format,v.version,v.readonly);return docs.current.get(path)}
  catch(e){setError(errorText(lang,e))}
  finally{setLoading(false)}
 }
 async function check(d:Doc,signal?:AbortSignal){
  if(!current.current.ready||d.saving)return
  const r=current.current.remote,version=d.version
  try{
   const next=await load(r,d.path,signal)
   if(signal?.aborted||!docs.current.has(d.path)||(r.sid!==current.current.remote.sid||r.generation!==current.current.remote.generation)||d.saving||d.version!==version)return
   if(next.version===d.version)return
   if(isDirty(d)){d.conflict={text:next.text,version:next.version,format:next.format};d.err=errorText(current.current.lang,Error('CONFLICT'))}
   else{
    const e=editor.current,view=e?.getModel()===d.model?e.saveViewState():undefined
    d.base=next.text;d.version=next.version;d.format=next.format;d.formatChanged=false;d.readonly=next.readonly;d.conflict=undefined;d.err=undefined
    if(d.model.getValue()!==next.text)d.model.setValue(next.text)
    if(view)e?.restoreViewState(view)
   }
   sync()
  }catch(e){if(signal?.aborted)return;if(e instanceof Error&&e.message==='MISSING'){d.conflict=null;d.err=errorText(current.current.lang,e);redraw()}else if(e instanceof Error&&['UNSAFE','UNSUPPORTED','BINARY','UNSUPPORTED_ENCODING','LIMIT'].includes(e.message)){d.conflict=null;d.err=errorText(current.current.lang,e);redraw()}}
 }
 useEffect(()=>{
  if(!show||!selected||!ready)return
  track(parent(selected.path))
  const ctrl=new AbortController(),stop=adaptive(remote,5000,signal=>check(selected,signal))
  void check(selected,ctrl.signal)
  return ()=>{ctrl.abort();stop();track('')}
 },[show,active,ready,remote.sid,remote.generation])
 function draftQueue(d:Doc,operation:()=>Promise<unknown>){
  const next=(d.draftPending??Promise.resolve()).catch(()=>{}).then(operation)
  d.draftPending=next
  return next
 }
 async function removeDraft(d:Doc,force=false){
  if(!force&&isDirty(d))return
  clearTimeout(d.draftTimer)
  const revision=d.revision,r=draftRemote.current??current.current.remote
  if(!r.identityVerified||r.subject!==current.current.remote.subject)return
  try{
   await draftQueue(d,async()=>{
    if(!force&&(d.revision!==revision||!d.model.isDisposed()&&isDirty(d)))return
    await run(r,{action:'draft-delete',token:d.draft});d.draftStored=false;redraw()
    if(d.sourceDraft){await run(r,{action:'draft-delete',token:d.sourceDraft});d.sourceDraft=undefined}
   })
  }catch(e){if(force)throw e}
 }
 async function save(d:Doc,dest?:string,automatic=false,overwrite?:string){
  if(d.saving||!current.current.ready||!current.current.remote.identityVerified||!dest&&d.readonly)return
  if(!dest&&(d.conflict!==undefined&&!overwrite||!isDirty(d)&&!overwrite))return
  const value=d.model.getValue(),format={...d.format},r=current.current.remote,revision=d.revision
  if(format.eol==='mixed'){
   if(automatic)return
   if(!confirm(text(lang,'Смешанные окончания строк: преобразовать в LF?','Mixed line endings: convert to LF?')))return
   format.eol='LF'
  }
  if(dest&&(docs.current.has(dest)||!dest.startsWith('/')||dest.includes('/../')||dest.includes('/./'))){setError(t.INVALID);return}
  d.saving=true;d.err=undefined;redraw()
  try{
   const data=encodeText(value,format)
   if(data.length>LIMIT)throw Error('LIMIT')
   const res=await run<EditorSave>(r,{action:'editor-save',path:dest??d.path,mode:dest?'new':'',version:dest?'':overwrite??d.version,size:data.length},{file:new File([data],'buffer')})
   if(r.sid!==current.current.remote.sid||r.generation!==current.current.remote.generation)throw Error('DISCONNECTED')
   if(dest){
    const old=d.model;detach(d);const view=editor.current?.getModel()===old?editor.current.saveViewState():d.viewState
    const newer=old.getValue()
    docs.current.delete(d.path);d.model=modelFor(r,dest,value);if(newer!==value)d.model.setValue(newer)
    d.model.onDidChangeContent(()=>{d.revision++;sync();scheduleDraft(d)});d.path=dest;d.viewState=view;d.readonly=false;docs.current.set(dest,d);attach(d);setActive(dest);old.dispose()
   }
   d.base=value;d.version=res.version;if(d.revision===revision){d.format=format;d.formatChanged=false};d.conflict=undefined;d.err=undefined
   for(const session of sessions.current.values())session.saved(d.model,value)
   if(!isDirty(d))void removeDraft(d)
  }catch(e){d.err=errorText(lang,e);if(e instanceof Error&&['CONFLICT','MISSING'].includes(e.message)&&!dest){d.saving=false;await check(d);return}}
  finally{d.saving=false;sync()}
 }
 function saveAs(d:Doc){
  const dest=prompt(text(lang,'Новый абсолютный путь (файл не должен существовать)','New absolute path (file must not exist)'),parent(d.path)+'/')
  if(dest)void save(d,dest)
 }
 function disposeDoc(d:Doc){
  if(renamePreview?.some(x=>x.doc===d))setRenamePreview(undefined)
  clearTimeout(d.draftTimer);detach(d);reveal.current.clear(d.model);const keys=[...docs.current.keys()],i=keys.indexOf(d.path)
  strip.closing(i);docs.current.delete(d.path);if(active===d.path)setActive(keys[i+1]??keys[i-1])
  if(editor.current?.getModel()===d.model)editor.current.setModel(null)
  d.model.dispose();sync();setCloseIntent(undefined)
 }
 function close(d:Doc){
  if(d.saving)return
  if(isDirty(d)){setCloseIntent(d);return}
  void removeDraft(d);disposeDoc(d)
 }
 async function completeClose(action:'save'|'discard'|'keep'){
  const d=closeIntent;if(!d||closing)return
  setClosing(true);const revision=d.revision
  try{
   if(action==='save'){await save(d);if(isDirty(d))return}
   else if(action==='keep'){await flushDraft(d);if(d.revision!==revision)throw Error('CONFLICT')}
   else{
    // Discard the encrypted copy only when the user explicitly chooses Discard.
    if(drafts||d.sourceDraft||d.draftPending)await removeDraft(d,true)
    if(d.revision!==revision)throw Error('CONFLICT')
   }
   disposeDoc(d)
  }catch(e){setError(errorText(lang,e))}
  finally{setClosing(false)}
 }
 function reload(d:Doc){
  if(isDirty(d)&&!confirm(text(lang,'Отбросить локальные изменения и загрузить файл?','Discard local changes and reload?')))return
  if(!current.current.ready)return
  const revision=d.revision,version=d.version,r=current.current.remote,model=d.model
  void load(r,d.path).then(v=>{
   if(model.isDisposed()||d.model!==model||current.current.remote.generation!==r.generation||current.current.remote.sid!==r.sid)return
   if(d.revision!==revision||d.version!==version||d.saving){d.conflict={text:v.text,version:v.version,format:v.format};d.err=errorText(current.current.lang,Error('CONFLICT'));redraw();return}
   d.base=v.text;d.format=v.format;d.formatChanged=false;d.version=v.version;d.readonly=v.readonly;d.conflict=undefined;d.err=undefined;d.model.setValue(v.text);void removeDraft(d);sync()
  }).catch(e=>{if(!model.isDisposed()&&d.model===model){d.err=errorText(lang,e);redraw()}})
 }
 useEffect(()=>{
  if(!selected||!ready||autosave!=='delay'||selected.saving||selected.readonly||selected.conflict!==undefined||!isDirty(selected))return
  const id=window.setTimeout(()=>void save(selected,undefined,true),1500);return ()=>clearTimeout(id)
 },[active,selected?.revision,autosave,ready,selected?.conflict,selected?.saving])
 function flushDraft(d:Doc){
  clearTimeout(d.draftTimer)
  const r=draftRemote.current??current.current.remote
  if(!r.identityVerified||r.subject!==current.current.remote.subject)return Promise.reject(Error('IDENTITY_UNVERIFIED'))
  if(d.model.isDisposed())return Promise.reject(Error('CANCELED'))
  const value:Draft={path:d.path,base:d.base,text:d.model.getValue(),version:d.version,...d.format,formatChanged:!!d.formatChanged}
  const file=new File([JSON.stringify(value)],'draft')
  return draftQueue(d,async()=>{
   await run(r,{action:'draft-put',token:d.draft,size:file.size},{file});d.draftStored=true;redraw()
   if(d.sourceDraft){await run(r,{action:'draft-delete',token:d.sourceDraft});d.sourceDraft=undefined}
  })
 }
 function scheduleDraft(d:Doc){
  clearTimeout(d.draftTimer)
  if(!current.current.drafts||!isDirty(d))return
  d.draftTimer=window.setTimeout(()=>{
   if(!current.current.drafts||d.model.isDisposed()||!isDirty(d))return
   void flushDraft(d).catch(e=>{setError(errorText(current.current.lang,e));if(e instanceof Error&&e.message==='VAULT_LOCKED')setDrafts(false)})
  },450)
 }
 async function startLsp(){
  const d=selected;if(!d||!ready||!remote.identityVerified||!lspSupported)return
  const proposed=root&&d.path.startsWith(root+'/')?root:parent(d.path)
  const workspace=prompt(text(lang,'Корень рабочего пространства LSP (абсолютная папка)','LSP workspace root (absolute directory)'),proposed)
  if(!workspace||!workspace.startsWith('/')||workspace==='/'||!d.path.startsWith(workspace+'/'))return
  const key=workspace+'\x00'+lspFamily(d.model.getLanguageId())
  const existing=sessions.current.get(key)
  if(existing?.active){existing.attach(d.model);redraw();return}
  if(!confirm(text(lang,'Разрешить доверенному серверу языка запускаться под текущим SSH-пользователем? LSP может выполнять проектный код.','Trust this workspace and run the language server as the current SSH user? A language server may execute project code.')+'\n'+workspace))return
  setLspStatus(text(lang,'Запуск LSP…','Starting LSP…'))
  const session=new LspSession(remote,workspace,d.model.getLanguageId(),(status,fatal)=>{
   if(fatal)sessions.current.delete(key)
   setLspStatus(status==='ready'||status==='STOPPED'?'':errorText(current.current.lang,Error(status)))
   redraw()
  })
  sessions.current.set(key,session)
  try{await session.ready;for(const doc of docs.current.values())session.attach(doc.model);redraw()}catch(e){setLspStatus(errorText(lang,e))}
 }
 async function renameSymbol(){
  const d=selected,p=editor.current?.getPosition();if(!d||!p||!lsp||d.readonly)return
  const name=prompt(text(lang,'Новое имя символа','New symbol name'),d.model.getWordAtPosition(p)?.word??'')
  if(!name||name.length>200)return
  const sourceVersion=d.model.getVersionId(),r=current.current.remote
  try{
   // Load referenced files *before* asking the server for edits. An unversioned
   // edit can then only target a known, verified and unchanged model snapshot.
   const refs=await lsp.referencePaths(d.model,p),unopened=refs.filter(path=>!docs.current.has(path))
   if(unopened.length){
    if(docs.current.size+unopened.length>16)throw Error('LIMIT')
    if(!confirm(text(lang,'Открыть затронутые файлы для проверки переименования?','Open referenced files to verify rename?')+'\n'+unopened.join('\n')))return
    for(const path of unopened){if(!await open(path))throw Error('UNVERIFIED_RENAME_TARGET')}
   }
   const known=new Map<string,{doc:Doc,modelVersion:number,remoteVersion:string}>()
   for(const doc of docs.current.values()){
    if(!lsp.contains(doc.path)||doc.readonly||doc.conflict!==undefined)continue
    const modelVersion=doc.model.getVersionId(),remoteVersion=doc.version
    const latest=await load(r,doc.path)
    if(latest.version!==remoteVersion||doc.model.getVersionId()!==modelVersion)throw Error('CONFLICT')
    known.set(doc.path,{doc,modelVersion,remoteVersion})
   }
   if(d.model.getVersionId()!==sourceVersion||(current.current.remote.sid!==r.sid||current.current.remote.generation!==r.generation))throw Error('CONFLICT')
   const proposed=await lsp.rename(d.model,p,name)
   const edits:{doc:Doc,modelVersion:number,remoteVersion:string,edits:RenameEdit['edits']}[]=[]
   for(const item of proposed){
    const snapshot=known.get(item.path)
    if(!snapshot||snapshot.doc.model.isDisposed()||snapshot.doc.model.getVersionId()!==snapshot.modelVersion||snapshot.doc.version!==snapshot.remoteVersion||item.version!==undefined&&item.version!==snapshot.modelVersion)throw Error('UNVERIFIED_RENAME_TARGET')
    const doc=snapshot.doc
    const ranges:{start:number,end:number}[]=[]
    for(const e of item.edits){
     const valid=doc.model.validateRange(e.range)
     for(const key of ['startLineNumber','startColumn','endLineNumber','endColumn'] as const)if(valid[key]!==e.range[key])throw Error('INVALID')
     ranges.push({start:doc.model.getOffsetAt(valid.getStartPosition()),end:doc.model.getOffsetAt(valid.getEndPosition())})
    }
    ranges.sort((a,b)=>a.start-b.start)
    if(ranges.some((a,i)=>i>0&&a.start<=ranges[i-1].start||i>0&&a.start<ranges[i-1].end))throw Error('INVALID')
    edits.push({...snapshot,edits:item.edits})
   }
   setActive(d.path);setRenamePreview(edits)
  }catch(e){setError(errorText(lang,e))}
 }
 async function applyRename(){
  if(!renamePreview||!ready)return
  const r=current.current.remote
  if(renamePreview.some(x=>x.doc.model.isDisposed()||x.doc.model.getVersionId()!==x.modelVersion||x.doc.version!==x.remoteVersion||x.doc.readonly||x.doc.conflict!==undefined)){setError(t.CONFLICT);setRenamePreview(undefined);return}
  try{
   for(const x of renamePreview){const snapshot=await load(r,x.doc.path);if(snapshot.version!==x.remoteVersion||x.doc.model.getVersionId()!==x.modelVersion)throw Error('CONFLICT')}
   if(current.current.remote.generation!==r.generation||current.current.remote.sid!==r.sid||!current.current.ready||renamePreview.some(x=>x.doc.model.isDisposed()||x.doc.model.getVersionId()!==x.modelVersion||x.doc.version!==x.remoteVersion||x.doc.conflict!==undefined))throw Error('CONFLICT')
  }catch(e){setError(errorText(lang,e));setRenamePreview(undefined);return}
  for(const x of renamePreview){
   x.doc.model.pushStackElement();x.doc.model.pushEditOperations([],x.edits.map(e=>({range:monaco.Range.lift(e.range),text:e.text})),()=>null);x.doc.model.pushStackElement()
  }
  setRenamePreview(undefined);sync()
 }
 useEffect(()=>{
  if(!spell||!selected){if(selected)monaco.editor.setModelMarkers(selected.model,'spell',[]);return}
  const doc=selected,version=doc.model.getVersionId(),id=++spellID.current
  const timer=window.setTimeout(()=>{
   const value=doc.model.getValue().slice(0,262144)
   const lines=value.split('\n'),language=doc.model.getLanguageId(),segments:SpellSegment[]=[]
   if(language==='plaintext'||language==='markdown'){
    let fence=false
    lines.forEach((line,i)=>{
     if(language==='markdown'&&/^\s*(?:```|~~~)/.test(line)){fence=!fence;return}
     if(fence)return
     const masked=language==='markdown'?line.replace(/`[^`]*`|https?:\/\/[^\s)]+/g,m=>' '.repeat(m.length)):line
     segments.push({line:i+1,column:1,text:masked})
    })
   }else{
    const tokens=monaco.editor.tokenize(value,language)
    tokens.forEach((line,i)=>line.forEach((token,j)=>{
     if(/comment|string/.test(token.type))segments.push({line:i+1,column:token.offset+1,text:lines[i].slice(token.offset,line[j+1]?.offset??lines[i].length)})
    }))
   }
   if(!spelling.current)spelling.current=new SpellWorker()
   spelling.current.onmessage=(event:MessageEvent<{id:number,mistakes?:SpellWord[],error?:string}>)=>{
    if(event.data.id!==id||spellID.current!==id||doc.model.isDisposed()||doc.model.getVersionId()!==version)return
    if(event.data.error){setSpellStatus(event.data.error);return}
    monaco.editor.setModelMarkers(doc.model,'spell',(event.data.mistakes??[]).map(w=>({startLineNumber:w.line,endLineNumber:w.line,startColumn:w.column,endColumn:w.column+w.word.length,message:text(lang,'Проверьте написание: ','Check spelling: ')+w.word,severity:monaco.MarkerSeverity.Hint,source:'Spell RU/EN'})))
    setSpellStatus(doc.model.getValueLength()>262144?text(lang,'Первые 256 КиБ','First 256 KiB'):'')
   }
   spelling.current.postMessage({id,segments,custom:customWords})
  },800)
  return ()=>{clearTimeout(timer);spellID.current++}
 },[spell,active,selected?.revision,customWords,lang])
 function addWord(){
  const word=prompt(text(lang,'Добавить слово в словарь текущей сессии','Add a word to this session’s dictionary'))
  if(word&&/^[A-Za-zА-Яа-яЁё'’]{3,60}$/.test(word))setCustomWords(v=>[...new Set([...v,word])].slice(0,200))
 }
 async function recoverList(){
  try{setRecovery(await run<{id:string,path:string}[]>(draftRemote.current??remote,{action:'draft-list'}));setDrafts(true);setError('')}catch(e){setError(errorText(lang,e))}
 }
 async function recover(id:string){
  try{
   const bytes=memorySink(20<<20);await run(draftRemote.current??remote,{action:'draft-open',token:id},{sink:bytes.sink})
   const d=JSON.parse(await bytes.blob('application/json').text()) as Draft
   const expected=recovery?.find(x=>x.id===id);if(expected&&expected.path!==d.path)throw Error('CONFLICT')
   if(docs.current.size>=16||docs.current.has(d.path)){setError(text(lang,'Файл уже открыт. Закройте вкладку перед восстановлением.','File already open. Close it before recovery.'));return}
   const recovered=add(d.path,d.base,d.text,{encoding:d.encoding,eol:d.eol},d.version,false);recovered.sourceDraft=id;setSnapshotDrafts(old=>old.filter(x=>x.draft!==id));recovered.formatChanged=!!d.formatChanged;setError('');sync();scheduleDraft(recovered);await check(recovered);setRecovery(undefined)
  }catch(e){setError(errorText(lang,e))}
 }
 const strip=useTabList(t.files)
 const diagnostics=<div className="editorProblems">{markers.length===0?t.empty:markers.map((m,i)=><button key={i} onClick={()=>{const d=[...docs.current.values()].find(d=>d.model.uri.toString()===m.resource.toString());if(!d)return;setCompare(false);revealEditor();requestReveal(d,{lineNumber:m.startLineNumber,column:m.startColumn})}}>{m.source??'Monaco'} · {filename(m.resource.path)}:{m.startLineNumber}:{m.startColumn} · {m.message}</button>)}</div>
 return <div className="remoteEditor" hidden={!show}>
  <div className="editorTabs" {...strip.list}>{[...docs.current.values()].map(d=><div key={d.path} className={d.path===active?'active':''}><button role="tab" aria-selected={d.path===active} title={d.path} onClick={()=>setActive(d.path)}>{filename(d.path)}{isDirty(d)?' •':''}{d.conflict!==undefined?' !':''}</button><button disabled={d.saving} aria-label={t.close+' '+filename(d.path)} onClick={()=>close(d)}>×</button></div>)}</div>
  <div className="bar editorCommands">
   <button disabled={!selected||!ready||!remote.identityVerified||selected.saving||selected.readonly||selected.conflict!==undefined||!isDirty(selected)} onClick={()=>selected&&void save(selected)}>{t.saved} <small>⌘/Ctrl S</small></button>
   <button disabled={!selected||!ready||!remote.identityVerified||selected.saving} onClick={()=>selected&&saveAs(selected)}>{text(lang,'Сохранить как…','Save as…')}</button>
   <button disabled={!selected||!ready||selected.saving} onClick={()=>selected&&reload(selected)}>{t.reload}</button>
   <select disabled={!remote.identityVerified} aria-label={text(lang,'Автосохранение','Autosave')} value={autosave} onChange={e=>setAutosave(e.target.value as typeof autosave)}><option value="off">{text(lang,'Автосохранение выкл.','Autosave off')}</option><option value="delay">{text(lang,'После паузы','After delay')}</option><option value="blur">{text(lang,'При выходе из поля','On blur')}</option></select>
   <label title={text(lang,'Хранить код только в зашифрованном vault','Store code only in encrypted vault')}><input type="checkbox" disabled={!remote.identityVerified} checked={drafts} onChange={e=>{if(e.target.checked)void recoverList();else setDrafts(false)}}/>{text(lang,'Черновики','Drafts')}</label>
   <button disabled={!remote.identityVerified} onClick={()=>void recoverList()}>{text(lang,'Восстановить','Recover')}</button>
  </div>
  {selected&&<div className="bar editorCommands lspTools">
   <span title={lsp?.root}>{lsp?'Remote LSP · '+lsp.version:builtin?text(lang,'Встроенные подсказки Monaco','Monaco built-in intelligence'):text(lang,'Подсветка Monaco · LSP не активен','Monaco syntax · LSP inactive')}</span>
   {lsp?<button onClick={()=>void lsp.stop()}>{text(lang,'Остановить LSP','Stop LSP')}</button>:<button disabled={!ready||!remote.identityVerified||!lspSupported||!![...sessions.current.values()].find(x=>!x.active)} onClick={()=>void startLsp()}>{text(lang,'Подключить LSP','Connect LSP')}</button>}
   {lsp&&<>
    <button disabled={!lsp.capabilities.completionProvider} onClick={()=>void semanticCompletion()}>{text(lang,'Подсказки','Complete')}</button>
    <button disabled={!lsp.capabilities.hoverProvider} onClick={()=>void editorAction('editor.action.showHover')}>Hover</button>
    <button disabled={!lsp.capabilities.definitionProvider} onClick={()=>void toolbarDefinition()}>{text(lang,'Определение','Definition')}</button>
    <button disabled={!lsp.capabilities.referencesProvider} onClick={()=>void editorAction('editor.action.referenceSearch.trigger')}>{text(lang,'Ссылки','References')}</button>
    <button disabled={!lsp.capabilities.signatureHelpProvider} onClick={()=>void editorAction('editor.action.triggerParameterHints')}>{text(lang,'Сигнатура','Signature')}</button>
    <button disabled={selected.readonly||!lsp.capabilities.documentFormattingProvider} onClick={()=>void editorAction('editor.action.formatDocument')}>{text(lang,'Формат','Format')}</button>
    <button disabled={selected.readonly||!lsp.capabilities.renameProvider} onClick={()=>void renameSymbol()}>{text(lang,'Имя символа','Rename symbol')}</button>
   </>}
   <label><input type="checkbox" checked={spell} onChange={e=>setSpell(e.target.checked)}/>Spell RU/EN</label>
   {spell&&<button onClick={addWord}>{text(lang,'Моё слово','Custom word')}</button>}
   {spellStatus&&<span>{spellStatus}</span>}
  </div>}
  {(defining||definitions)&&<div className="semanticCompletion" aria-label={text(lang,'Определения сервера языка','Remote language server definitions')}>
   <div className="bar"><strong>{text(lang,'Определения','Definitions')} {definitions?'('+definitions.locations.length+')':''}</strong><button onClick={cancelDefinition}>{t.close}</button></div>
   {defining?<p role="status">{text(lang,'Запрос к серверу языка…','Requesting language server…')}</p>:definitions?.locations.map((location,i)=><button key={i} title={location.uri.path} onClick={()=>void navigateDefinition(location,definitions)}><strong>{filename(location.uri.path)}:{location.range.startLineNumber}:{location.range.startColumn}</strong><small>{location.uri.path}</small></button>)}
  </div>}
  {(completing||completion)&&<div className="semanticCompletion" aria-label={text(lang,'Подсказки сервера языка','Remote language server suggestions')}>
   <div className="bar"><strong>{text(lang,'Remote LSP · Подсказки','Remote LSP · Completions')} {completion?'('+completion.items.length+')':''}</strong>
    <button onClick={cancelCompletion}>{t.close}</button>
   </div>
   {completing?<p role="status">{text(lang,'Запрос к серверу языка…','Requesting language server…')}</p>:completion?.items.length?<>
    {completion.items.slice(0,100).map((item,i)=><button key={i} title={item.detail} onFocus={()=>resolveSuggestion(item)} onMouseEnter={()=>resolveSuggestion(item)} onClick={()=>applyCompletion(item)}>
     <strong>{typeof item.label==='string'?item.label:item.label.label}</strong>{item.detail&&<small>{item.detail}</small>}
    </button>)}
    {completion.items.length>100&&<small>{text(lang,'Первые 100 результатов','First 100 results')}</small>}
   </>:<p>{text(lang,'Сервер не вернул подсказок в этой позиции.','The language server returned no suggestions at this position.')}</p>}
  </div>}
  {lspStatus&&<div className="editorAlert" role="status">{lspStatus}</div>}
  {renamePreview&&<div className="renamePreview">
   <strong>{text(lang,'Предпросмотр переименования (только буферы, сохраните отдельно)','Rename preview (buffers only; save separately)')}</strong>
   {renamePreview.map((x,i)=><div key={i}><b>{x.doc.path}</b>{x.edits.map((e,j)=><div key={j}>{e.range.startLineNumber}:{e.range.startColumn} <del>{x.doc.model.getValueInRange(e.range)}</del> → <ins>{e.text}</ins></div>)}</div>)}
   <div className="bar"><button disabled={!ready} onClick={()=>void applyRename()}>{text(lang,'Применить к буферам','Apply to buffers')}</button><button onClick={()=>setRenamePreview(undefined)}>{t.cancel}</button></div>
  </div>}
  {closeIntent&&<div className="editorAlert" role="dialog" aria-label={text(lang,'Несохранённый файл','Unsaved file')}>
   <strong>{filename(closeIntent.path)} · {text(lang,'Есть несохранённые изменения','Unsaved changes')}</strong>
   <button disabled={closing||!ready||closeIntent.readonly||closeIntent.conflict!==undefined} onClick={()=>void completeClose('save')}>{t.saved}</button>
   <button disabled={closing} onClick={()=>void completeClose('keep')}>{text(lang,'Оставить защищённый черновик','Keep protected draft')}</button>
   <button disabled={closing} onClick={()=>void completeClose('discard')}>{text(lang,'Не сохранять','Discard')}</button>
   <button disabled={closing} onClick={()=>setCloseIntent(undefined)}>{t.cancel}</button>
  </div>}
  {recovery&&<div className="editorAlert">{text(lang,'Защищённые черновики:','Protected drafts:')} {recovery.length===0? t.empty : recovery.map(d=><button key={d.id} title={d.path} onClick={()=>void recover(d.id)}>{filename(d.path)}</button>)} <button onClick={()=>setRecovery(undefined)}>×</button></div>}
  {(error||selected?.err)&&<div className="editorAlert" role="alert">{error||selected?.err}<button onClick={()=>{setError('');if(selected){selected.err=undefined;redraw()}}}>×</button></div>}
  {selected&&selected.conflict!==undefined&&<div className="editorAlert">
   {text(lang,'Конфликт. Изменения не будут перезаписаны автоматически.','Conflict. Changes will not be overwritten automatically.')}
   {selected.conflict&&<><button onClick={()=>setCompare(!compare)}>{text(lang,'Сравнить','Compare')}</button><button disabled={!ready||selected.saving} onClick={()=>{const v=selected.conflict?.version;if(v&&confirm(text(lang,'Заменить именно просмотренную версию? Внешнее изменение ещё раз вызовет конфликт.','Replace the exact reviewed version? A newer external change conflicts again.')))void save(selected,undefined,false,v)}}>{text(lang,'Перезаписать','Overwrite')}</button></>}
  </div>}
  {!selected&&<p>{loading?t.loading:text(lang,'Откройте текстовый файл в проводнике.','Open a text file from Explorer.')}</p>}
  {compare&&selected?.conflict&&<ConflictView doc={selected} lang={lang}/>}
  <div {...strip.panel} ref={host} className="editorSurface" hidden={!selected||compare}/>
  {selected&&<div className="bar editorStatus"><button onClick={()=>setProblemPanel(!problemPanel)}>{text(lang,'Проблемы','Problems')} ({markers.length}){lsp&&!lsp.hasDiagnostics(selected.model)?' · '+text(lang,'ожидание LSP','awaiting LSP'):''}</button><span className="editorPath" title={selected.path}>{selected.path}</span><span>{position.lineNumber}:{position.column} · {selected.model.getLanguageId()} · {selected.readonly?text(lang,'Только чтение','Read only'):ready?'':t.stale}</span>
   <select aria-label="Encoding" value={selected.format.encoding} onChange={e=>{selected.format.encoding=e.target.value as TextFormat['encoding'];selected.formatChanged=true;selected.revision++;sync();scheduleDraft(selected)}}>{['UTF-8','UTF-8 BOM','UTF-16 LE','UTF-16 BE'].map(x=><option key={x}>{x}</option>)}</select>
   <select aria-label="EOL" value={selected.format.eol} onChange={e=>{selected.format.eol=e.target.value as TextFormat['eol'];selected.formatChanged=true;selected.revision++;sync();scheduleDraft(selected)}}>{['LF','CRLF','CR','mixed'].map(x=><option key={x}>{x}</option>)}</select>
  </div>}
  {problemPanel&&diagnostics}
  {problemHost&&createPortal(diagnostics,problemHost)}
 </div>
}
function ConflictView({doc,lang}:{doc:Doc,lang:'ru'|'en'}){
 const host=useRef<HTMLDivElement>(null)
 const [remote,setRemote]=useState(true)
 useEffect(()=>{
  if(!host.current||!doc.conflict)return
  const base=monaco.editor.createModel(doc.base,doc.model.getLanguageId())
  const changed=monaco.editor.createModel(remote?doc.conflict.text:doc.model.getValue(),doc.model.getLanguageId())
  const diff=monaco.editor.createDiffEditor(host.current,{automaticLayout:true,readOnly:true,originalEditable:false,minimap:{enabled:false}})
  const stopFont=observeFont(fontSize=>diff.updateOptions({fontSize}))
  diff.setModel({original:base,modified:changed})
  return ()=>{stopFont();diff.dispose();base.dispose();changed.dispose()}
 },[doc.conflict,remote,doc])
 return <div className="comparePanel"><div className="bar"><button aria-pressed={remote} onClick={()=>setRemote(true)}>{text(lang,'Исходный / Сервер','Base / Remote')}</button><button aria-pressed={!remote} onClick={()=>setRemote(false)}>{text(lang,'Исходный / Локальный','Base / Local')}</button></div><div className="editorSurface" ref={host}/></div>
}
