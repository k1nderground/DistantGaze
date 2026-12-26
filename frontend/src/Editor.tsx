import {useEffect,useRef,useState,type RefObject} from 'react'
import type {Remote,EditorRead,EditorSave} from './generated.ts'
import type {Words} from './words.ts'
import {run,memorySink,parent} from './files.ts'
import {decodeText,encodeText,editorLanguage,type TextFormat} from './editorEncoding.ts'
import monaco from './monaco.ts'
import './editor.css'

type Model=import('monaco-editor').editor.ITextModel
type View=import('monaco-editor').editor.ICodeEditorViewState
type Doc={path:string,model:Model,base:string,format:TextFormat,version:string,readonly:boolean,conflict?:{text:string,version:string,format:TextFormat}|null,viewState?:View|null,err?:string,saving:boolean,draft:string,revision:number,draftPending?:Promise<unknown>}
type Draft={path:string,base:string,text:string,version:string,encoding:TextFormat['encoding'],eol:TextFormat['eol']}
type Request={path:string,id:number}
type Props={remote:Remote,t:Words,lang:'ru'|'en',show:boolean,request?:Request,dirty:RefObject<boolean>,root:string}
const LIMIT=8<<20
const isDirty=(d:Doc)=>d.model.getValue()!==d.base
const text=(lang:'ru'|'en',ru:string,en:string)=>lang==='ru'?ru:en
const filename=(p:string)=>p.split('/').at(-1)??p
function modelFor(remote:Remote,path:string,value:string){
 const uri=monaco.Uri.from({scheme:'dg',authority:remote.sid,path})
 return monaco.editor.createModel(value,editorLanguage(path),uri)
}
async function load(remote:Remote,path:string,signal?:AbortSignal){
 const bytes=memorySink(LIMIT)
 const meta=await run<EditorRead>(remote,{action:'editor-open',path},{sink:bytes.sink,signal})
 return {...decodeText(new Uint8Array(await bytes.blob('application/octet-stream').arrayBuffer())),...meta}
}
function errorText(lang:'ru'|'en',e:unknown){
 const code=e instanceof Error?e.message:'IO_ERROR'
 return ({BINARY:text(lang,'Двоичный файл. Используйте предпросмотр или скачивание.','Binary file. Use Preview or Download.'),UNSUPPORTED_ENCODING:text(lang,'Неизвестная кодировка. Скачайте файл вместо редактирования.','Unknown encoding. Download instead of editing.'),VAULT_LOCKED:text(lang,'Хранилище закрыто. Черновики не сохраняются.','Vault locked. Drafts are not saved.'),LIMIT:text(lang,'Лимит редактора 8 МиБ; скачайте файл.','Editor limit 8 MiB; download the file instead.'),MIXED_EOL:text(lang,'Выберите окончания строк перед записью.','Choose line endings before saving.'),CONFLICT:text(lang,'Файл изменён извне. Сравните версии.','File changed outside this editor. Compare versions.'),MISSING:text(lang,'Файл удалён. Локальный буфер сохранён.','File deleted. Local buffer retained.'),UNSAFE:text(lang,'Небезопасный путь.','Unsafe path.'),UNSUPPORTED:text(lang,'Недоступно для редактирования.','Cannot edit this file.'),DENIED:text(lang,'Нет прав на запись.','Write permission denied.'),DISCONNECTED:text(lang,'Соединение потеряно. Буфер сохранён.','Disconnected. Buffer retained.') } as Record<string,string>)[code]??code
}
export function Editor({remote,t,lang,show,request,dirty,root}:Props){
 const [active,setActive]=useState<string>()
 const [error,setError]=useState('')
 const [loading,setLoading]=useState(false)
 const [position,setPosition]=useState({lineNumber:1,column:1})
 const [autosave,setAutosave]=useState<'off'|'delay'|'blur'>('off')
 const [drafts,setDrafts]=useState(false)
 const [recovery,setRecovery]=useState<{id:string,path:string}[]>()
 const [compare,setCompare]=useState(false)
 const [markers,setMarkers]=useState<import('monaco-editor').editor.IMarker[]>([])
 const [problemPanel,setProblemPanel]=useState(false)
 const [,refresh]=useState(0)
 const redraw=()=>refresh(n=>n+1)
 const docs=useRef(new Map<string,Doc>())
 const host=useRef<HTMLDivElement>(null)
 const editor=useRef<import('monaco-editor').editor.IStandaloneCodeEditor|null>(null)
 const ready=remote.state==='ready'&&!remote.stale
 const selected=active?docs.current.get(active):undefined
 const current=useRef({remote,ready,active,drafts,autosave,lang,root});current.current={remote,ready,active,drafts,autosave,lang,root}
 const sync=()=>{dirty.current=[...docs.current.values()].some(isDirty);redraw()}
 const saveRef=useRef<()=>void>(()=>{});saveRef.current=()=>{if(selected)void save(selected)}
 const autosaveRef=useRef<()=>void>(()=>{});autosaveRef.current=()=>{if(selected&&autosave==='blur'&&isDirty(selected)&&!selected.conflict&&selected.conflict!==null)void save(selected,undefined,true)}
 useEffect(()=>{
  if(!host.current)return
  const instance=monaco.editor.create(host.current,{automaticLayout:true,minimap:{enabled:false},fontSize:13,tabSize:4,insertSpaces:true,scrollBeyondLastLine:false,model:null,ariaLabel:'Remote text editor',readOnly:true,renderWhitespace:'selection',wordWrap:'off'})
  editor.current=instance
  instance.addCommand(monaco.KeyMod.CtrlCmd|monaco.KeyCode.KeyS,()=>saveRef.current())
  const cursor=instance.onDidChangeCursorPosition(e=>setPosition(e.position))
  const blur=instance.onDidBlurEditorText(()=>autosaveRef.current())
  const theme=new MutationObserver(()=>monaco.editor.setTheme(document.documentElement.dataset.theme==='dark'?'vs-dark':'vs'))
  theme.observe(document.documentElement,{attributes:true,attributeFilter:['data-theme']})
  monaco.editor.setTheme(document.documentElement.dataset.theme==='dark'?'vs-dark':'vs')
  const problems=monaco.editor.onDidChangeMarkers(()=>setMarkers([...docs.current.values()].flatMap(d=>monaco.editor.getModelMarkers({resource:d.model.uri})).slice(0,200)))
  return ()=>{problems.dispose();theme.disconnect();cursor.dispose();blur.dispose();instance.dispose();for(const d of docs.current.values())d.model.dispose();docs.current.clear();dirty.current=false}
 },[])
 useEffect(()=>{
  const e=editor.current;if(!e)return
  if(e.getModel()!==selected?.model){
   const old=[...docs.current.values()].find(d=>d.model===e.getModel())
   if(old)old.viewState=e.saveViewState()
   e.setModel(selected?.model??null)
   if(selected?.viewState)e.restoreViewState(selected.viewState)
  }
  e.updateOptions({readOnly:!selected||selected.readonly,ariaLabel:selected?.path??'Remote text editor'})
  setPosition(e.getPosition()??{lineNumber:1,column:1});setCompare(false)
 },[active,selected?.model])
 useEffect(()=>{editor.current?.updateOptions({readOnly:!selected||selected.readonly})},[selected?.readonly])
 useEffect(()=>{if(show)editor.current?.layout()},[show])
 useEffect(()=>{if(request)void open(request.path)},[request?.id])
 useEffect(()=>{
  const warn=(e:BeforeUnloadEvent)=>{if(dirty.current){e.preventDefault();e.returnValue=''}}
  window.addEventListener('beforeunload',warn);return ()=>window.removeEventListener('beforeunload',warn)
 },[])
 function add(path:string,base:string,value:string,format:TextFormat,version:string,readonly:boolean,draft:string=crypto.randomUUID()){
  const model=modelFor(current.current.remote,path,base)
  if(value!==base)model.setValue(value)
  const d:Doc={path,model,base,format,version,readonly,saving:false,draft,revision:0}
  model.onDidChangeContent(()=>{d.revision++;sync()})
  docs.current.set(path,d);setActive(path);sync();return d
 }
 async function open(path:string){
  if(docs.current.has(path)){setActive(path);return}
  if(!current.current.ready||loading)return
  if(docs.current.size>=16){setError(text(lang,'Не более 16 вкладок.','Maximum 16 tabs.'));return}
  setLoading(true);setError('')
  try{const r=current.current.remote,v=await load(r,path);if(current.current.remote.generation!==r.generation)throw Error('DISCONNECTED');if(!docs.current.has(path))add(path,v.text,v.text,v.format,v.version,v.readonly)}
  catch(e){setError(errorText(lang,e))}
  finally{setLoading(false)}
 }
 async function check(d:Doc,signal?:AbortSignal){
  if(!current.current.ready||d.saving)return
  const r=current.current.remote,version=d.version
  try{
   const next=await load(r,d.path,signal)
   if(signal?.aborted||!docs.current.has(d.path)||r.generation!==current.current.remote.generation||d.saving||d.version!==version)return
   if(next.version===d.version)return
   if(isDirty(d)){d.conflict={text:next.text,version:next.version,format:next.format};d.err=errorText(current.current.lang,Error('CONFLICT'))}
   else{
    const e=editor.current,view=e?.getModel()===d.model?e.saveViewState():undefined
    d.base=next.text;d.version=next.version;d.format=next.format;d.readonly=next.readonly;d.conflict=undefined;d.err=undefined
    if(d.model.getValue()!==next.text)d.model.setValue(next.text)
    if(view)e?.restoreViewState(view)
   }
   sync()
  }catch(e){if(signal?.aborted)return;if(e instanceof Error&&e.message==='MISSING'){d.conflict=null;d.err=errorText(current.current.lang,e);redraw()}else if(e instanceof Error&&['UNSAFE','UNSUPPORTED','BINARY','UNSUPPORTED_ENCODING','LIMIT'].includes(e.message)){d.conflict=null;d.err=errorText(current.current.lang,e);redraw()}}
 }
 useEffect(()=>{
  if(!show||!selected||!ready)return
  const ctrl=new AbortController(),timer=window.setInterval(()=>void check(selected,ctrl.signal),5000)
  void check(selected,ctrl.signal)
  return ()=>{ctrl.abort();clearInterval(timer)}
 },[show,active,ready,remote.generation])
 async function removeDraft(d:Doc){
  try{await d.draftPending;await run(current.current.remote,{action:'draft-delete',token:d.draft})}catch{}
 }
 async function save(d:Doc,dest?:string,automatic=false,overwrite?:string){
  if(d.saving||!current.current.ready||!dest&&d.readonly)return
  if(!dest&&(d.conflict!==undefined&&!overwrite||!isDirty(d)&&!overwrite))return
  const value=d.model.getValue(),format={...d.format},r=current.current.remote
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
   if(r.generation!==current.current.remote.generation)throw Error('DISCONNECTED')
   if(dest){
    const old=d.model,view=editor.current?.getModel()===old?editor.current.saveViewState():d.viewState
    const newer=old.getValue()
    docs.current.delete(d.path);d.model=modelFor(r,dest,value);if(newer!==value)d.model.setValue(newer)
    d.model.onDidChangeContent(()=>{d.revision++;sync()});d.path=dest;d.viewState=view;d.readonly=false;docs.current.set(dest,d);setActive(dest);old.dispose()
   }
   d.base=value;d.version=res.version;d.format=format;d.conflict=undefined;d.err=undefined
   if(!isDirty(d))void removeDraft(d)
  }catch(e){d.err=errorText(lang,e);if(e instanceof Error&&['CONFLICT','MISSING'].includes(e.message)&&!dest){d.saving=false;await check(d);return}}
  finally{d.saving=false;sync()}
 }
 function saveAs(d:Doc){
  const dest=prompt(text(lang,'Новый абсолютный путь (файл не должен существовать)','New absolute path (file must not exist)'),parent(d.path)+'/')
  if(dest)void save(d,dest)
 }
 function close(d:Doc){
  if(isDirty(d)&&!confirm(text(lang,'Закрыть несохранённый файл?','Close unsaved file?')))return
  if(d.saving)return
  if(!isDirty(d)||confirm(text(lang,'Удалить также защищённый черновик?','Delete protected draft too?')))void removeDraft(d)
  const keys=[...docs.current.keys()],i=keys.indexOf(d.path)
  docs.current.delete(d.path);if(active===d.path)setActive(keys[i+1]??keys[i-1]);if(editor.current?.getModel()===d.model)editor.current.setModel(null);d.model.dispose();sync()
 }
 function reload(d:Doc){
  if(isDirty(d)&&!confirm(text(lang,'Отбросить локальные изменения и загрузить файл?','Discard local changes and reload?')))return
  if(!current.current.ready)return
  void load(remote,d.path).then(v=>{d.base=v.text;d.format=v.format;d.version=v.version;d.readonly=v.readonly;d.conflict=undefined;d.err=undefined;d.model.setValue(v.text);void removeDraft(d);sync()}).catch(e=>{d.err=errorText(lang,e);redraw()})
 }
 useEffect(()=>{
  if(!selected||!ready||autosave!=='delay'||selected.readonly||selected.conflict!==undefined||!isDirty(selected))return
  const id=window.setTimeout(()=>void save(selected,undefined,true),1500);return ()=>clearTimeout(id)
 },[active,selected?.revision,autosave,ready,selected?.conflict])
 useEffect(()=>{
  if(!drafts||!ready||!selected||!isDirty(selected))return
  const d=selected
  const id=window.setTimeout(()=>{
   const value:Draft={path:d.path,base:d.base,text:d.model.getValue(),version:d.version,...d.format}
   const file=new File([JSON.stringify(value)],'draft')
   d.draftPending=(d.draftPending??Promise.resolve()).catch(()=>{}).then(()=>run(current.current.remote,{action:'draft-put',token:d.draft,size:file.size},{file})).catch(e=>setError(errorText(current.current.lang,e)))
  },450)
  return ()=>clearTimeout(id)
 },[drafts,ready,active,selected?.revision])
 async function recoverList(){
  if(!ready)return
  try{setRecovery(await run<{id:string,path:string}[]>(remote,{action:'draft-list'}));setDrafts(true);setError('')}catch(e){setError(errorText(lang,e))}
 }
 async function recover(id:string){
  try{
   const bytes=memorySink(20<<20);await run(remote,{action:'draft-open',token:id},{sink:bytes.sink})
   const d=JSON.parse(await bytes.blob('application/json').text()) as Draft
   if(docs.current.has(d.path)){setError(text(lang,'Файл уже открыт. Закройте вкладку перед восстановлением.','File already open. Close it before recovery.'));return}
   const recovered=add(d.path,d.base,d.text,{encoding:d.encoding,eol:d.eol},d.version,false,id);await check(recovered);setRecovery(undefined)
  }catch(e){setError(errorText(lang,e))}
 }
 return <div className="remoteEditor" hidden={!show}>
  <div className="editorTabs" role="tablist">{[...docs.current.values()].map(d=><div key={d.path} className={d.path===active?'active':''}><button role="tab" aria-selected={d.path===active} title={d.path} onClick={()=>setActive(d.path)}>{filename(d.path)}{isDirty(d)?' •':''}{d.conflict!==undefined?' !':''}</button><button aria-label={t.close+' '+filename(d.path)} onClick={()=>close(d)}>×</button></div>)}</div>
  <div className="bar editorCommands">
   <button disabled={!selected||!ready||selected.saving||selected.readonly||selected.conflict!==undefined||!isDirty(selected)} onClick={()=>selected&&void save(selected)}>{t.saved} <small>⌘/Ctrl S</small></button>
   <button disabled={!selected||!ready||selected.saving} onClick={()=>selected&&saveAs(selected)}>{text(lang,'Сохранить как…','Save as…')}</button>
   <button disabled={!selected||!ready||selected.saving} onClick={()=>selected&&reload(selected)}>{t.reload}</button>
   <select aria-label={text(lang,'Автосохранение','Autosave')} value={autosave} onChange={e=>setAutosave(e.target.value as typeof autosave)}><option value="off">{text(lang,'Автосохранение выкл.','Autosave off')}</option><option value="delay">{text(lang,'После паузы','After delay')}</option><option value="blur">{text(lang,'При выходе из поля','On blur')}</option></select>
   <label title={text(lang,'Хранить код только в зашифрованном vault','Store code only in encrypted vault')}><input type="checkbox" checked={drafts} onChange={e=>{if(e.target.checked)void recoverList();else setDrafts(false)}}/>{text(lang,'Черновики','Drafts')}</label>
   <button disabled={!ready} onClick={()=>void recoverList()}>{text(lang,'Восстановить','Recover')}</button>
  </div>
  {recovery&&<div className="editorAlert">{text(lang,'Защищённые черновики:','Protected drafts:')} {recovery.length===0? t.empty : recovery.map(d=><button key={d.id} title={d.path} onClick={()=>void recover(d.id)}>{filename(d.path)}</button>)} <button onClick={()=>setRecovery(undefined)}>×</button></div>}
  {(error||selected?.err)&&<div className="editorAlert" role="alert">{error||selected?.err}<button onClick={()=>{setError('');if(selected){selected.err=undefined;redraw()}}}>×</button></div>}
  {selected&&selected.conflict!==undefined&&<div className="editorAlert">
   {text(lang,'Конфликт. Изменения не будут перезаписаны автоматически.','Conflict. Changes will not be overwritten automatically.')}
   {selected.conflict&&<><button onClick={()=>setCompare(!compare)}>{text(lang,'Сравнить','Compare')}</button><button disabled={!ready||selected.saving} onClick={()=>{const v=selected.conflict?.version;if(v&&confirm(text(lang,'Заменить именно просмотренную версию? Внешнее изменение ещё раз вызовет конфликт.','Replace the exact reviewed version? A newer external change conflicts again.')))void save(selected,undefined,false,v)}}>{text(lang,'Перезаписать','Overwrite')}</button></>}
  </div>}
  {!selected&&<p>{loading?t.loading:text(lang,'Откройте текстовый файл в проводнике.','Open a text file from Explorer.')}</p>}
  {compare&&selected?.conflict&&<ConflictView doc={selected} lang={lang}/>}
  <div ref={host} className="editorSurface" hidden={!selected||compare}/>
  {selected&&<div className="bar editorStatus"><span title={selected.path}>{selected.path}</span><span>{position.lineNumber}:{position.column} · {selected.model.getLanguageId()} · {selected.readonly?text(lang,'Только чтение','Read only'):ready?'':t.stale}</span>
   <select aria-label="Encoding" value={selected.format.encoding} onChange={e=>{selected.format.encoding=e.target.value as TextFormat['encoding'];redraw()}}>{['UTF-8','UTF-8 BOM','UTF-16 LE','UTF-16 BE'].map(x=><option key={x}>{x}</option>)}</select>
   <select aria-label="EOL" value={selected.format.eol} onChange={e=>{selected.format.eol=e.target.value as TextFormat['eol'];redraw()}}>{['LF','CRLF','CR','mixed'].map(x=><option key={x}>{x}</option>)}</select>
   <button onClick={()=>setProblemPanel(!problemPanel)}>{text(lang,'Проблемы','Problems')} ({markers.length})</button>
  </div>}
  {problemPanel&&<div className="editorProblems">{markers.length===0?t.empty:markers.map((m,i)=><button key={i} onClick={()=>{const d=[...docs.current.values()].find(d=>d.model.uri.toString()===m.resource.toString());if(!d)return;setActive(d.path);requestAnimationFrame(()=>{editor.current?.setPosition({lineNumber:m.startLineNumber,column:m.startColumn});editor.current?.revealLineInCenter(m.startLineNumber);editor.current?.focus()})}}>{m.source??'Monaco'} · {filename(m.resource.path)}:{m.startLineNumber}:{m.startColumn} · {m.message}</button>)}</div>}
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
  diff.setModel({original:base,modified:changed})
  return ()=>{diff.dispose();base.dispose();changed.dispose()}
 },[doc.conflict,remote,doc])
 return <div className="comparePanel"><div className="bar"><button aria-pressed={remote} onClick={()=>setRemote(true)}>{text(lang,'Исходный / Сервер','Base / Remote')}</button><button aria-pressed={!remote} onClick={()=>setRemote(false)}>{text(lang,'Исходный / Локальный','Base / Local')}</button></div><div className="editorSurface" ref={host}/></div>
}
