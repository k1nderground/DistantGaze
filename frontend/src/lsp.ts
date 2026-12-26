import monaco from './monaco.ts'
import {workspaceSocket} from './api.ts'
import {modelAuthority} from './editorIdentity.ts'
import {lspInitialize} from './lspInitialize.ts'
import {validCompletionRange} from './editorCompletion.ts'
import {definitionEntries} from './editorDefinition.ts'
export {modelAuthority} from './editorIdentity.ts'
import type {Remote} from './generated.ts'
import type {editor,languages,Position,CancellationToken,IDisposable,IRange} from 'monaco-editor'
type Model=editor.ITextModel
type Pending={resolve:(value:any)=>void,reject:(err:Error)=>void,timer:number,cancel?:IDisposable}
type OpenModel={model:Model,uri:string,change:IDisposable,timer:number,sentVersion:number,diagnosticsReceived:boolean}
export type RenameEdit={path:string,version?:number,edits:{range:IRange,text:string}[]}
export type Capabilities={completionProvider?:{triggerCharacters?:string[],resolveProvider?:boolean},hoverProvider?:boolean|object,definitionProvider?:boolean|object,referencesProvider?:boolean|object,signatureHelpProvider?:{triggerCharacters?:string[]},documentFormattingProvider?:boolean|object,renameProvider?:boolean|object,positionEncoding?:string}
const MAX=8<<20
export const lspLanguages=new Set(['python','javascript','typescript','c','cpp','rust','go','html','css','json','yaml','shell'])
export const lspFamily=(lang:string)=>lang==='javascript'?'typescript':lang==='c'?'cpp':lang
export const position=(p:Position)=>({line:p.lineNumber-1,character:p.column-1}) // Monaco columns are UTF-16.
const fileUri=(path:string)=>monaco.Uri.from({scheme:'file',path}).toString()
function range(r:any):IRange|undefined{
 if(!r?.start||!r?.end)return
 const nums=[r.start.line,r.start.character,r.end.line,r.end.character]
 if(nums.some(n=>!Number.isSafeInteger(n)||n<0||n>0x7ffffffe))return
 return {startLineNumber:nums[0]+1,startColumn:nums[1]+1,endLineNumber:nums[2]+1,endColumn:nums[3]+1}
}
const message=(value:any):string=>typeof value==='string'?value.slice(0,10000):typeof value?.value==='string'?value.value.slice(0,10000):''
const markdown=(value:any)=>({value:message(value).replace(/[<>\[\]]/g,c=>'\\'+c),isTrusted:false,supportHtml:false})
function edit(x:any){const r=range(x?.range);return r&&typeof x.newText==='string'&&x.newText.length<=MAX?{range:r,text:x.newText}:undefined}
const array=(x:any)=>Array.isArray(x)?x.slice(0,500):[]

export class LspSession {
 readonly remote:Remote
 readonly root:string
 readonly language:string
 private ws:WebSocket
 private pending=new Map<number,Pending>()
 private models=new Map<string,OpenModel>()
 private providers:IDisposable[]=[]
 private completions=new WeakMap<languages.CompletionItem,{raw:any,model:Model,version:number}>()
 private next=0
 private stopped=false
 private startResolve?:()=>void
 private startReject?:(e:Error)=>void
 private startTimer=0
 readonly ready:Promise<void>
 capabilities:Capabilities={}
 version='unknown'
 active=false
 constructor(remote:Remote,root:string,lang:string,private status:(value:string,fatal?:boolean)=>void){
  this.remote=remote;this.root=root;this.language=lspFamily(lang)
  this.ws=workspaceSocket(remote.sid,remote.generation,{action:'lsp',mode:'trust',path:root,query:lang})
  this.ready=new Promise((resolve,reject)=>{this.startResolve=resolve;this.startReject=reject})
  this.startTimer=window.setTimeout(()=>this.fail('LSP_TIMEOUT'),30000)
  this.ws.onmessage=e=>this.receive(e.data)
  this.ws.onclose=()=>this.fail('DISCONNECTED')
  this.ws.onerror=()=>this.fail('DISCONNECTED')
 }
 private fail(code:string){
  if(this.stopped)return
  this.stopped=true;this.active=false;clearTimeout(this.startTimer)
  this.startReject?.(Error(code));this.startReject=undefined;this.startResolve=undefined
  for(const p of this.pending.values()){clearTimeout(p.timer);p.cancel?.dispose();p.reject(Error(code))}this.pending.clear()
  for(const x of this.models.values()){clearTimeout(x.timer);x.change.dispose();monaco.editor.setModelMarkers(x.model,'remote-lsp',[])}
  this.models.clear();for(const d of this.providers)d.dispose();this.providers=[]
  this.ws.close();this.status(code,true)
 }
 private send(method:string,params?:object,id?:number){
  if(this.stopped||this.ws.readyState!==WebSocket.OPEN)throw Error('DISCONNECTED')
  const json=JSON.stringify({jsonrpc:'2.0',method,...(params?{params}:{}),...(id!==undefined?{id}:{})})
  if(new TextEncoder().encode(json).length>MAX||this.ws.bufferedAmount>MAX)throw Error('LIMIT')
  this.ws.send(json)
 }
 private notify(method:string,params?:object){try{this.send(method,params)}catch{this.fail('LSP_SEND_FAILED')}}
 request(method:string,params?:object,token?:CancellationToken):Promise<any>{
  if(this.pending.size>=64||token?.isCancellationRequested)return Promise.reject(Error('CANCELED'))
  return new Promise((resolve,reject)=>{
   const id=++this.next
   const cancel=()=>{
    if(!this.pending.has(id))return
    const p=this.pending.get(id)!;this.pending.delete(id);clearTimeout(p.timer);p.cancel?.dispose()
    try{this.send('$/cancelRequest',{id})}catch{}
    reject(Error('CANCELED'))
   }
   const timer=window.setTimeout(cancel,20000)
   const disposal=token?.onCancellationRequested(cancel)
   this.pending.set(id,{resolve,reject,timer,cancel:disposal})
   try{this.send(method,params,id)}catch(e){this.pending.delete(id);disposal?.dispose();clearTimeout(timer);reject(e)}
  })
 }
 private async initialize(data:any){
  try{
   this.version=String(data.version??'unknown').slice(0,100)
   const rootUri=fileUri(this.root)
   const result=await this.request('initialize',lspInitialize(this.root,rootUri))
   if(!result?.capabilities||result.capabilities.positionEncoding&&result.capabilities.positionEncoding!=='utf-16')throw Error('UNSUPPORTED')
   this.capabilities=result.capabilities
   this.version=String(result.serverInfo?.version??this.version).slice(0,100)
   this.notify('initialized',{});this.active=true;clearTimeout(this.startTimer);this.register()
   this.status('ready');this.startResolve?.();this.startResolve=undefined;this.startReject=undefined
  }catch(e){this.fail(e instanceof Error?e.message:'LSP_FAILED')}
 }
 private receive(raw:unknown){
  if(typeof raw!=='string'||raw.length>MAX){this.fail('LIMIT');return}
  let x:any;try{x=JSON.parse(raw)}catch{this.fail('INVALID');return}
  if(x.type==='ready'){void this.initialize(x);return}
  if(x.error&&x.id===undefined){this.fail(String(x.error).slice(0,80));return}
  if(x.method==='textDocument/publishDiagnostics'){
   const target=typeof x.params?.uri==='string'?this.target(x.params.uri):undefined
   const doc=target?this.models.get(fileUri(target.path)):undefined
   if(!doc||typeof x.params?.version==='number'&&x.params.version!==doc.sentVersion||doc.model.getVersionId()!==doc.sentVersion)return
   const markers:editor.IMarkerData[]=[]
   for(const d of array(x.params?.diagnostics)){
    const r=range(d.range);if(!r||typeof d.message!=='string')continue
    markers.push({...r,severity:({1:monaco.MarkerSeverity.Error,2:monaco.MarkerSeverity.Warning,3:monaco.MarkerSeverity.Info,4:monaco.MarkerSeverity.Hint} as Record<number,number>)[d.severity]??monaco.MarkerSeverity.Info,message:d.message.slice(0,2000),source:'LSP '+String(d.source??this.language).slice(0,30),code:d.code===undefined?undefined:String(d.code)})
   }
   doc.diagnosticsReceived=true;monaco.editor.setModelMarkers(doc.model,'remote-lsp',markers);this.status('ready');return
  }
  const p=this.pending.get(x.id);if(!p)return
  this.pending.delete(x.id);clearTimeout(p.timer);p.cancel?.dispose()
  x.error?p.reject(Error('LSP_REQUEST_FAILED')):p.resolve(x.result)
 }
 contains(path:string){return path===this.root||path.startsWith(this.root+'/')}
 target(raw:string){
  try{
   const u=monaco.Uri.parse(raw)
   if(u.scheme!=='file'||u.authority||u.query||u.fragment||!this.contains(u.path)||u.path.split('/').some(p=>p==='.'||p==='..'||p==='.distantgaze-trash'||p.startsWith('.dg-stage-')||p.startsWith('.dg-shell-')))return
   return monaco.Uri.from({scheme:'dg',authority:modelAuthority(this.remote),path:u.path})
  }catch{return}
 }
 hasDiagnostics(model:Model){return this.models.get(fileUri(model.uri.path))?.diagnosticsReceived===true}
 owns(model:Model){return this.active&&this.models.get(fileUri(model.uri.path))?.model===model}
 attach(model:Model){
  if(!this.active||model.uri.authority!==modelAuthority(this.remote)||!this.contains(model.uri.path)||lspFamily(model.getLanguageId())!==this.language)return
  const uri=fileUri(model.uri.path)
  if(this.models.get(uri)?.model===model)return
  const version=model.getVersionId()
  const x:OpenModel={model,uri,timer:0,sentVersion:version,diagnosticsReceived:false,change:model.onDidChangeContent(()=>{
   x.diagnosticsReceived=false;monaco.editor.setModelMarkers(model,'remote-lsp',[])
   clearTimeout(x.timer);x.timer=window.setTimeout(()=>this.flush(model),180)
  })}
  this.models.set(uri,x)
  this.notify('textDocument/didOpen',{textDocument:{uri,languageId:model.getLanguageId()==='shell'?'shellscript':model.getLanguageId(),version,text:model.getValue()}})
 }
 flush(model:Model){
  const x=this.models.get(fileUri(model.uri.path))
  if(!x||x.model!==model)return
  clearTimeout(x.timer)
  const version=model.getVersionId()
  if(x.sentVersion!==version){x.sentVersion=version;this.notify('textDocument/didChange',{textDocument:{uri:x.uri,version},contentChanges:[{text:model.getValue()}]})}
 }
 saved(model:Model,value:string){if(this.owns(model))this.notify('textDocument/didSave',{textDocument:{uri:fileUri(model.uri.path)},text:value})}
 detach(model:Model){
  const uri=fileUri(model.uri.path),x=this.models.get(uri);if(!x||x.model!==model)return
  clearTimeout(x.timer);x.change.dispose();this.models.delete(uri);monaco.editor.setModelMarkers(model,'remote-lsp',[])
  this.notify('textDocument/didClose',{textDocument:{uri}})
 }
 async stop(){
  if(!this.active){this.fail('STOPPED');return}
  for(const x of [...this.models.values()])this.detach(x.model)
  const timeout=window.setTimeout(()=>this.fail('STOPPED'),2500)
  try{await this.request('shutdown');this.notify('exit')}catch{}
  finally{clearTimeout(timeout);this.fail('STOPPED')}
 }
 private async forModel(method:string,model:Model,params:object,token?:CancellationToken){
  if(!this.owns(model))return undefined
  this.flush(model)
  const version=model.getVersionId()
  try{
   const value=await this.request(method,{textDocument:{uri:fileUri(model.uri.path)},...params},token)
   return !model.isDisposed()&&this.owns(model)&&model.getVersionId()===version?value:undefined
  }catch(e){if(e instanceof Error&&e.message!=='CANCELED'&&this.owns(model))this.status(e.message);return undefined}
 }
 // Shared real completion path for Monaco and the explicit toolbar list.
 async completionItems(model:Model,p:Position,triggerKind=1,triggerCharacter?:string,token?:CancellationToken):Promise<languages.CompletionList|undefined>{
  if(!this.capabilities.completionProvider)return undefined
  const value=await this.forModel('textDocument/completion',model,{position:position(p),context:{triggerKind,triggerCharacter}},token)
  if(value===undefined)return undefined
  if(!value)return {suggestions:[],incomplete:false}
  const word=model.getWordUntilPosition(p),fallback={startLineNumber:p.lineNumber,endLineNumber:p.lineNumber,startColumn:word.startColumn,endColumn:word.endColumn}
  const suggestions:languages.CompletionItem[]=[]
  const kind=monaco.languages.CompletionItemKind
  const kinds=[kind.Text,kind.Method,kind.Function,kind.Constructor,kind.Field,kind.Variable,kind.Class,kind.Interface,kind.Module,kind.Property,kind.Unit,kind.Value,kind.Enum,kind.Keyword,kind.Snippet,kind.Color,kind.File,kind.Reference,kind.Folder,kind.EnumMember,kind.Constant,kind.Struct,kind.Event,kind.Operator,kind.TypeParameter]
  for(const x of array(Array.isArray(value)?value:value.items)){
   if(typeof x.label!=='string'||x.label.length>500||x.insertTextFormat===2)continue
   const target=x.textEdit?range(x.textEdit.range??x.textEdit.replace):fallback
   if(!target||!validCompletionRange(target,p,model.getLineMaxColumn(p.lineNumber)))continue
   const insertText=typeof x.textEdit?.newText==='string'?x.textEdit.newText:typeof x.insertText==='string'?x.insertText:x.label
   if(insertText.length>65536)continue
   const candidate:languages.CompletionItem={label:x.label,kind:kinds[(x.kind??1)-1]??kind.Text,insertText,range:target,detail:message(x.detail),documentation:markdown(x.documentation),sortText:typeof x.sortText==='string'?x.sortText.slice(0,500):undefined,filterText:typeof x.filterText==='string'?x.filterText.slice(0,500):undefined}
   // Never carry server-supplied commands, snippets or implicit cross-file edits.
   this.completions.set(candidate,{raw:x,model,version:model.getVersionId()});suggestions.push(candidate)
  }
  return {suggestions,incomplete:!!value.isIncomplete}
 }
 async resolveCompletion(item:languages.CompletionItem,token?:CancellationToken):Promise<languages.CompletionItem>{
  const record=this.completions.get(item)
  if(!record||!this.capabilities.completionProvider?.resolveProvider)return item
  const {raw,model,version}=record
  try{const x=await this.request('completionItem/resolve',raw,token);if(this.owns(model)&&model.getVersionId()===version)return {...item,detail:message(x?.detail)||item.detail,documentation:markdown(x?.documentation)}}catch{}
  return item
 }
 private register(){
  const cap=this.capabilities
  const selector=[...lspLanguages].filter(l=>lspFamily(l)===this.language).map(language=>({language,scheme:'dg'}))
  if(cap.completionProvider)this.providers.push(monaco.languages.registerCompletionItemProvider(selector,{
   triggerCharacters:cap.completionProvider.triggerCharacters,
   provideCompletionItems:(model,p,context,token)=>this.completionItems(model,p,context.triggerKind+1,context.triggerCharacter,token),
   resolveCompletionItem:(item,token)=>this.resolveCompletion(item,token)
  }))
  if(cap.hoverProvider)this.providers.push(monaco.languages.registerHoverProvider(selector,{provideHover:async(model,p,token)=>{
   const x=await this.forModel('textDocument/hover',model,{position:position(p)},token)
   if(!x?.contents)return undefined
   return {contents:(Array.isArray(x.contents)?x.contents:[x.contents]).map(markdown),range:range(x.range)}
  }}))
  if(cap.definitionProvider)this.providers.push(monaco.languages.registerDefinitionProvider(selector,{provideDefinition:(model,p,token)=>this.definitionLocations(model,p,token)}))
  if(cap.referencesProvider)this.providers.push(monaco.languages.registerReferenceProvider(selector,{provideReferences:async(model,p,context,token)=>this.locationResults(await this.forModel('textDocument/references',model,{position:position(p),context},token))}))
  if(cap.signatureHelpProvider)this.providers.push(monaco.languages.registerSignatureHelpProvider(selector,{
   signatureHelpTriggerCharacters:cap.signatureHelpProvider.triggerCharacters,
   provideSignatureHelp:async(model,p,token)=>{
    const x=await this.forModel('textDocument/signatureHelp',model,{position:position(p)},token)
    if(!Array.isArray(x?.signatures))return
    const signatures:languages.SignatureInformation[]=array(x.signatures).filter(s=>typeof s.label==='string').map(s=>({label:s.label,documentation:markdown(s.documentation),parameters:array(s.parameters).filter(p=>typeof p.label==='string'||Array.isArray(p.label)).map(p=>({label:p.label,documentation:markdown(p.documentation)}))}))
    return {value:{signatures,activeSignature:x.activeSignature??0,activeParameter:x.activeParameter??0},dispose(){}}
   }
  }))
  if(cap.documentFormattingProvider)this.providers.push(monaco.languages.registerDocumentFormattingEditProvider(selector,{displayName:'Remote LSP',provideDocumentFormattingEdits:async(model,options,token)=>array(await this.forModel('textDocument/formatting',model,{options},token)).map(edit).filter((x):x is NonNullable<ReturnType<typeof edit>>=>!!x)}))
 }
 private locationResults(value:any):languages.Location[]{
  const out:languages.Location[]=[]
  for(const entry of definitionEntries(value)){
   const uri=this.target(entry.uri),r=range(entry.range)
   if(uri&&r)out.push({uri,range:r})
  }
  return out
 }
 async definitionLocations(model:Model,p:Position,token?:CancellationToken):Promise<languages.Location[]|undefined>{
  if(!this.capabilities.definitionProvider||!this.owns(model))return undefined
  const value=await this.forModel('textDocument/definition',model,{position:position(p)},token)
  return value===undefined?undefined:this.locationResults(value)
 }
 async referencePaths(model:Model,p:Position):Promise<string[]>{
  if(!this.capabilities.referencesProvider)return []
  const result=await this.forModel('textDocument/references',model,{position:position(p),context:{includeDeclaration:true}})
  const paths=new Set<string>()
  for(const item of array(result)){const uri=this.target(item.uri??item.targetUri);if(uri)paths.add(uri.path)}
  return [...paths]
 }
 async rename(model:Model,p:Position,newName:string):Promise<RenameEdit[]>{
  if(!this.capabilities.renameProvider||!this.owns(model))throw Error('UNSUPPORTED')
  const version=model.getVersionId()
  const x=await this.forModel('textDocument/rename',model,{position:position(p),newName})
  if(!x||model.getVersionId()!==version)throw Error('LSP_REQUEST_FAILED')
  const result:RenameEdit[]=[]
  const seen=new Set<string>()
  if(x.changes&&x.documentChanges)throw Error('UNSUPPORTED')
  function append(path:string,edits:any,version?:number){
   if(seen.has(path))throw Error('UNSUPPORTED');seen.add(path)
   if(!Array.isArray(edits)||edits.length>500)throw Error('LIMIT')
   const parsed=edits.map(edit);if(parsed.some(e=>!e))throw Error('UNSUPPORTED')
   result.push({path,version,edits:parsed as RenameEdit['edits']})
  }
  if(x.changes&&typeof x.changes==='object'){
   for(const [uri,edits] of Object.entries(x.changes)){const target=this.target(uri);if(!target)throw Error('UNSAFE');append(target.path,edits)}
  }
  if(x.documentChanges){
   if(!Array.isArray(x.documentChanges)||x.documentChanges.length>16)throw Error('LIMIT')
   for(const v of x.documentChanges){
    if(v.kind||!v.textDocument)throw Error('UNSUPPORTED')
    const target=this.target(v.textDocument.uri);if(!target)throw Error('UNSAFE')
    append(target.path,v.edits,typeof v.textDocument.version==='number'?v.textDocument.version:undefined)
   }
  }
  if(result.length>16||result.reduce((a,x)=>a+x.edits.length,0)>500)throw Error('LIMIT')
  return result
 }
}
