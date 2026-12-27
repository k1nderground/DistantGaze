// The same declarations drive OpenAPI and the browser's typed transport.
import { readFileSync, writeFileSync } from 'node:fs'
const event = JSON.parse(readFileSync('../contracts/events.schema.json'))
const string = {type:'string'}, boolean = {type:'boolean'}, integer = {type:'integer'}
const choice = (...values) => ({enum:values})
const ref = name => ({$ref:'#/components/schemas/'+name})
const object = (properties, required=Object.keys(properties)) =>
  ({type:'object',properties,required,additionalProperties:false})
const list = name => object({items:{type:'array',items:ref(name)}, nextCursor:{type:['string','null']}})
const prefs = {language:choice('ru','en'),theme:choice('light','dark'),scale:choice(100,125,150),density:choice('comfortable','compact'),reducedMotion:boolean}
const config={name:string,host:string,port:integer,username:string,authMode:choice('password','agent','key'),startingPath:string,keepAliveSec:integer,connectTimeoutSec:integer,autoConnect:boolean,autoReconnect:boolean}
const array=items=>({type:'array',items})
const revision={expectedRevision:integer}
const streamActions=['transfer','monitor','tunnel','browser','browser-stream','sync','logs','agent-status','agent-plan','agent-install','agent-rollback','agent-stop','agent-start','agent-remove','audit-list','audit-read','audit-plan','audit-enable','audit-remove','docker','docker-exec','git-discover','git-status','git-diff','git-history','git-refs','git-conflict','git-action',"draft-grant","lsp","draft-list","draft-put","draft-open","draft-delete","editor-open","editor-save",'list','stat','search','size','create','mkdir','move','copy','trash','delete','chmod','undo','redo','history','restore','upload','download','preview','thumbnail','archive','extract','manifest','overwrite','confirm','terminal','activity','load','save']
const gitOperations=choice('init','clone','stage','unstage','applyHunk','commit','amend','checkout','createBranch','renameBranch','deleteBranch','stashCreate','stashApply','stashPop','stashDrop','tagCreate','tagDelete','tagPush','remoteAdd','remoteEdit','remoteRemove','fetch','pull','push','merge','rebase','cherryPick','revert','reset','restorePath','resolveConflict','continue','abort')
const githubExpected={expectedRevision:string,expectedLogin:string}
const schemas = {
 MonitorMemory:object({total:{type:['string','null']},available:{type:['string','null']},used:{type:['string','null']},reason:string}),
 MonitorDisk:object({mount:string,fs:string,total:{type:['string','null']},used:{type:['string','null']},available:{type:['string','null']},reason:string}),
 MonitorNetwork:object({name:string,rx:string,tx:string,rxRate:{type:['number','null']},txRate:{type:['number','null']},reason:string}),
 MonitorTemperature:object({sensor:string,celsius:{type:'number'}}),
 MonitorSample:object({sampledAt:string,source:string,cpu:{type:['number','null']},cpuReason:string,memory:ref('MonitorMemory'),disks:array(ref('MonitorDisk')),diskReason:string,network:array(ref('MonitorNetwork')),networkReason:string,uptime:{type:['number','null']},uptimeReason:string,temperatures:array(ref('MonitorTemperature')),temperatureReason:string}),
 TransferRequest:object({op:choice('list','inspect','enqueue','configure','retry','cancel','skip','forget'),id:string,direction:choice('upload','download'),path:string,version:string,size:integer,expected:string,parallel:integer,confirm:boolean},['op']),
 TransferInfo:object({id:string,direction:choice('upload','download'),path:string,version:string,size:integer,state:choice('queued','running','succeeded','failed','cancel_requested','canceled','unknown','paused','skipped'),bytes:integer,sha256:string,code:string,createdAt:integer,updatedAt:integer}),
 TransferList:object({items:array(ref('TransferInfo')),parallel:integer}),
 TransferInspect:object({exists:boolean,entry:ref('Entry')},['exists']),
 TunnelRequest:object({op:choice('list','start','stop'),id:string,host:string,port:integer,localPort:integer,confirm:boolean},['op']),
 TunnelInfo:object({id:string,host:string,port:integer,localPort:integer,bind:{const:'127.0.0.1'},openedAt:string,listening:boolean,active:integer,connections:integer,tx:string,rx:string,problem:string}),
 TunnelList:object({items:array(ref('TunnelInfo'))}),
 BrowserState:object({profiles:array(string),session:string,profile:string,downloads:string,uid:string,memory:integer,cpus:integer,remaining:integer,problem:string}),
 BrowserPlan:object({revision:string,token:string}),
 BrowserClipboard:object({text:string}),
 BrowserClipboardWrite:object({written:boolean}),
 SyncCursor:object({running:boolean,epoch:string,sequence:integer,changed:boolean,gap:boolean}),
 LogPage:object({dates:array(string),active:array(string),lines:array(string)}),
 AuditPolicy:object({key:string,reader:integer,uid:integer,user:string,collector:integer,directory:string,source:choice('auditd','shell','agent')}),
 Tracking:object({name:string,policy:ref('AuditPolicy')}),
 AgentStatus:object({arch:string,directory:string,running:boolean,capabilities:array(string),installed:boolean,version:string,rollback:boolean,available:boolean,manual:boolean,digest:string}),
 AgentPlan:object({token:string,file:string,nextVersion:string,size:integer,sha256:string},['token','file','nextVersion','size','sha256']),
 ComposePreview:object({digest:string,services:array(string),networks:array(string),volumes:array(string),warnings:array(string),resources:array(string)}),
 DockerRequest:object({context:string,daemon:string,op:choice('recover','contexts','inventory','events','stats','logs','inspect','exec','create','recreate','start','stop','restart','remove','update','build','pull','tag','image-remove','volume-create','volume-remove','network-create','network-remove','connect','disconnect','services','compose-build','compose-pull','compose-start','compose-stop','compose-restart','compose-up','compose-down','compose-orphans','compose-volumes'),resource:string,target:string,version:string,project:string,file:string,image:string,name:string,restart:string,network:string,memory:string,cpu:string,command:array(string),env:array(string),ports:array(string),mounts:array(string),confirm:boolean,timestamps:boolean,follow:boolean},['op']),
 DockerContainer:object({id:string,name:string,image:string,state:string,health:string,project:string,service:string,ports:array(object({IP:string,Type:string,PrivatePort:integer,PublicPort:integer})),mounts:array(object({Name:string,Destination:string}))}),
 DockerInventory:object({uncertain:boolean,recovery:string,daemon:string,api:string,engine:string,compose:string,rootless:boolean,version:string,containers:array(ref('DockerContainer')),images:array(object({ID:string,RepoTags:array(string),Size:integer})),volumes:array(object({Name:string,CreatedAt:string,Driver:string})),networks:array(object({ID:string,Name:string,Driver:string}))}),
 GitHubState:object({connected:boolean,revision:string,locked:boolean,login:string,scopes:array(string),verifiedAt:string}),
 GitHubExpected:object(githubExpected),GitHubToken:object({token:string,...githubExpected}),
 GitHubRepo:object({fullName:string,private:boolean,defaultBranch:string,cloneURL:string,sshURL:string,htmlURL:string}),
 GitHubRepos:object({items:array(ref('GitHubRepo')),nextPage:integer}),
 GitHubPage:object({page:integer,...githubExpected}),
 GitHubPublish:object({name:string,visibility:choice('private','public'),confirm:boolean,...githubExpected}),
 GitHubPull:object({number:integer,title:string,state:string,head:string,base:string,htmlURL:string}),
 GitHubPulls:object({items:array(ref('GitHubPull')),nextPage:integer}),
 GitHubPullQuery:object({owner:string,repo:string,page:integer,...githubExpected}),
 GitHubPullCreate:object({owner:string,repo:string,head:string,base:string,title:string,body:string,confirm:boolean,...githubExpected}),
 GitHubWorkspacePublish:object({name:string,visibility:choice('private','public'),confirm:boolean,...githubExpected,sid:string,generation:integer}),
 GitHubWorkspacePullCreate:object({owner:string,repo:string,head:string,base:string,title:string,body:string,confirm:boolean,...githubExpected,sid:string,generation:integer}),
 MutationReceipt:object({id:string,module:choice('git','docker','github'),action:string,result:choice('running','succeeded','failed','unknown'),generation:integer,createdAt:string}),
 MutationReceipts:object({items:array(ref('MutationReceipt')),warning:boolean}),
 DismissReceipt:object({generation:integer,receipt:string}),
 GitRequest:object({repo:string,operation:gitOperations,path:string,expected:string,ref:string,remote:string,name:string,message:string,description:string,url:string,dest:string,mode:string,hunk:string,line:integer,offset:integer,limit:integer,parent:string,expectedRemote:string,expectedRef:string,confirm:boolean,trust:boolean},[]),
 GitRepo:object({id:string,root:string,gitDir:string,commonDir:string,bare:boolean}),
 GitDiscovery:object({items:array(ref('GitRepo')),partial:boolean}),
 GitEntry:object({path:string,oldPath:string,index:string,worktree:string,kind:choice('tracked','rename','conflict','untracked','ignored'),submodule:string}),
 GitStatus:object({repo:ref('GitRepo'),head:string,branch:string,upstream:string,ahead:integer,behind:integer,unborn:boolean,detached:boolean,operation:string,entries:array(ref('GitEntry')),revision:string,mutationReady:boolean,nestedUnknown:boolean,gitlinks:array(string),author:string}),
 GitHunk:object({id:string,text:string}),
 GitDiff:object({text:string,binary:boolean,hunks:array(ref('GitHunk')),revision:string}),
 GitCommit:object({sha:string,parents:array(string),author:string,email:string,date:string,subject:string,body:string}),
 GitHistory:object({items:array(ref('GitCommit')),offset:integer,more:boolean,revision:string}),
 GitRef:object({name:string,sha:string,upstream:string,track:string,current:boolean}),
 GitRemote:object({name:string,url:string,pushURL:string,safe:boolean}),
 GitStash:object({name:string,sha:string,subject:string}),
 GitReferences:object({refs:array(ref('GitRef')),remotes:array(ref('GitRemote')),stashes:array(ref('GitStash')),revision:string}),
 GitConflict:object({operation:string,revision:string,base:{type:['string','null']},ours:{type:['string','null']},theirs:{type:['string','null']}}),
 GitActionResult:object({code:string,exit:integer,status:ref('GitStatus'),repo:ref('GitRepo')},['code','exit']),
 EditorRead:object({sha256:string,version:string,readonly:boolean}), EditorSave:object({sha256:string,version:string}),
  DownloadInput:object({sid:string,generation:integer,path:string,version:string,size:integer,transferId:string},['sid','generation','path','version','size']),
  Grant:object({id:string}),DownloadState:object({state:string,bytes:integer,sha256:string}),
  TrashEntry:object({id:string,path:string,at:integer,unknown:boolean}),
  FileHistory:object({undo:integer,redo:integer,trash:array(ref('TrashEntry'))}),
  FileConfirmation:object({token:string}),
  Entry:object({name:string,path:string,type:choice('directory','file','link','special'),size:string,mode:string,uid:integer,gid:integer,modified:integer,access:integer,version:string,target:string},['name','path','type','size','mode','uid','gid','modified','access','version']),
  LayoutEditor:object({path:string,line:integer,column:integer,draft:string},['path','line','column']), LayoutTerminal:object({id:integer,path:string,mode:string}), LayoutTool:object({id:string,kind:choice('browser','docker','git'),context:string,project:string,profile:string},['id','kind']),
  Layout:object({editorWidth:integer,editorHeight:integer,section:choice('editor','logs','monitor'),columns:object({extension:boolean,size:boolean,modified:boolean}),browserTabs:integer,bashConsent:boolean,path:string,gitPinned:string,favorites:array(string),hidden:boolean,view:choice('table','list','grid'),sort:choice('name','size','modified','extension'),reverse:boolean,width:integer,height:integer,schemaVersion:integer,revision:integer,focus:string,collapsed:string,tool:string,tools:array(ref('LayoutTool')),editors:array(ref('LayoutEditor')),activeEditor:string,terminals:array(ref('LayoutTerminal')),terminalSplit:choice('single','horizontal','vertical'),activeTerminal:integer},['browserTabs','bashConsent','path','gitPinned','favorites','hidden','view','sort','reverse','width','height']),
  StreamRequest:object({id:string,action:choice(...streamActions),path:string,dest:string,version:string,token:string,query:string,clipboard:string,mode:string,size:integer,offset:integer,cols:integer,rows:integer,layout:ref('Layout'),docker:ref('DockerRequest'),git:ref('GitRequest'),tunnel:ref('TunnelRequest'),transferId:string,transfer:ref('TransferRequest')},['action','id']),
  StreamHello:object({csrf:string,generation:integer,request:ref('StreamRequest')}),
  Directory:object({items:array(ref('Entry')),path:string,cursor:string,home:string}),
  Config:object(config),
  Profile:object({...config,id:string,revision:integer,remembered:boolean,tab:boolean,width:integer,active:boolean,position:integer}),
  Profiles:object({items:array(ref('Profile')),agent:boolean,unlocked:boolean}),
  Secret:object({password:string,key:string,passphrase:string}),
  SaveProfile:object({...revision,config:ref('Config'),remember:boolean,credential:ref('Secret')}),
  Disconnect:object({generation:integer,subject:string},[]),
 Remote:object({sid:string,profileId:string,state:string,code:{type:'string',description:'SSH_TIMEOUT for the network budget, CHALLENGE_EXPIRED for a user prompt, CANCELED for cancellation, HOST_KEY_CHANGED for a pin mismatch.'},jobId:string,challengeId:{type:'string',description:'One use, 300 seconds per prompt. Bound to owner, sid, generation, endpoint and SHA-256 host fingerprint. Empty outside a pending prompt.'},algorithm:string,fingerprint:string,subject:string,identityVerified:boolean,capabilities:{type:'object',additionalProperties:string},stale:boolean,generation:integer}),
  Sessions:object({items:array(ref('Remote'))}),
  Revision:object({...revision,action:choice('delete','reset-trust')}), Confirmation:object({confirmationToken:string,fingerprint:string,endpoint:string}),
  Confirm:object({...revision,confirmationToken:string,fingerprint:string}),
  Undo:object({undoId:string,expires:integer}), Restore:object({undoId:string}),
  Connect:object({...revision,credential:ref('Secret')}),
  Trust:object({challengeId:string,accept:boolean,fingerprint:string}),
  Credentials:object({challengeId:string,credential:ref('Secret')}),
  Import:object({text:string}), Preview:object({items:array(ref('Config')),warnings:array(integer)}),
  Unlock:object({master:string}), Workspace:object({...revision,width:integer,close:boolean,move:integer},['expectedRevision','width','close']),
  Ready:object({ready:boolean}), Empty:object({}), Ticket:object({ticket:string}),
  Session:object({csrf:string}), Settings:object({...prefs,revision:integer,storage:choice('system','portable')}),
  Patch:object({...prefs,expectedRevision:integer},['expectedRevision']),
  Job:object({jobId:string,status:event.allOf[3].then.properties.payload.properties.status}),
  Jobs:list('Job'), Notice:object({id:string,messageKey:choice('saved'),createdAt:string,read:boolean}),
  Notices:list('Notice'), Meta:object({requestId:string,version:choice('1'),observedAt:string,stale:boolean}),
  Failure:object({error:object({code:string,messageKey:string,requestId:string,retryable:boolean,requiresAction:boolean,args:object({})})})
}
const routes = [
 ['githubState','get','/github/account','GitHubState'],
 ['githubConnect','post','/github/connect','GitHubState','GitHubToken'],
 ['githubRefresh','post','/github/refresh','GitHubState','GitHubExpected'],
 ['githubLogout','post','/github/logout','Empty','GitHubExpected'],
 ['githubRepos','post','/github/repos','GitHubRepos','GitHubPage'],
 ['githubPublish','post','/github/publish','GitHubRepo','GitHubPublish'],
 ['githubPulls','post','/github/pulls','GitHubPulls','GitHubPullQuery'],
 ['githubPullCreate','post','/github/pull-create','GitHubPull','GitHubPullCreate'],
 ['githubWorkspacePublish','post','/github/workspace-publish','GitHubRepo','GitHubWorkspacePublish'],
 ['githubWorkspacePullCreate','post','/github/workspace-pull-create','GitHubPull','GitHubWorkspacePullCreate'],
 ['receipts','get','/receipts/{id}','MutationReceipts'],
 ['dismissReceipt','post','/receipts/{id}/dismiss','Empty','DismissReceipt'],
 ['grant','post','/downloads','Grant','DownloadInput'],['downloadState','get','/downloads/{id}','DownloadState'],['cancelDownload','post','/downloads/{id}/cancel','Empty','Empty'],
 ['profiles','get','/profiles','Profiles'],['profile','get','/profiles/{id}','Profile'],
 ['create','post','/profiles','Profile','SaveProfile'],['edit','patch','/profiles/{id}','Profile','SaveProfile'],
 ['preview','post','/profiles/import-ssh','Preview','Import'],['test','post','/profiles/test','Remote','SaveProfile'],
 ['confirm','post','/profiles/{id}/confirm','Confirmation','Revision'],['reset','post','/profiles/{id}/reset-trust','Empty','Confirm'],
 ['remove','delete','/profiles/{id}','Undo','Confirm'],['restore','post','/profiles/{id}/restore','Empty','Restore'],
 ['connect','post','/profiles/{id}/connect','Remote','Connect'],['sessions','get','/connections','Sessions'],
 ['connection','get','/connections/{id}','Remote'],['capabilities','get','/connections/{id}/capabilities','Remote'],
 ['trust','post','/connections/{id}/host-key','Empty','Trust'],['credentials','post','/connections/{id}/credentials','Empty','Credentials'],
 ['reconnect','post','/connections/{id}/reconnect','Remote','Empty'],['disconnect','post','/connections/{id}/disconnect','Empty','Disconnect'],['resume','post','/connections/restore','Empty','Empty'],
 ['workspace','put','/workspaces/{id}','Empty','Workspace'],
 ['unlock','post','/vault/unlock','Empty','Unlock'],['lock','post','/vault/lock','Empty','Empty'],
 ['health','get','/health','Ready'],['exchange','post','/auth/exchange','Session','Ticket'],
 ['session','get','/auth/session','Session'],['activity','post','/auth/activity','Empty','Empty'],['logout','post','/auth/logout','Empty','Empty'],
 ['settings','get','/settings','Settings'],['save','patch','/settings','Settings','Patch'],
 ['notices','get','/notifications','Notices'],['read','post','/notifications/{id}/read','Empty','Empty'],
 ['jobs','get','/jobs','Jobs'],['job','get','/jobs/{id}','Job'],
 ['cancel','post','/jobs/{id}/cancel','Job','Empty'],['shutdown','post','/shutdown','Empty','Empty']
]
const content = schema => ({'application/json':{schema}})
const paths = {}
let client = 'export function client(send: <T>(method:string,path:string,body?:object)=>Promise<T>) { return {\n'
for(const [name,method,path,output,input] of routes){
  const mutation = input && name!=='exchange'
  const params = []
  if(path.includes('{id}')) params.push({name:'id',in:'path',required:true,schema:string})
  if(mutation) params.push({name:'Idempotency-Key',in:'header',required:true,schema:{type:'string',format:'uuid'}})
  paths[path] ??= {}
  paths[path][method] = {
    operationId:name,parameters:params,
    security:['exchange','health'].includes(name)?[]:[mutation?{cookie:[],csrf:[]}:{cookie:[]}],
    requestBody:input?{required:true,content:content(ref(input))}:undefined,
    responses:{200:{description:'Success',content:content(object({data:ref(output),meta:ref('Meta')}))},
      default:{description:'Failure',content:content(ref('Failure'))}}
  }
  const args = [path.includes('{id}')?'id:string':'',input?'body:'+input:''].filter(Boolean)
  client += '  '+name+': ('+args.join(', ')+') => send<'+output+'>("'+method.toUpperCase()+'", `'+path.replace('{id}','${encodeURIComponent(id)}')+'`'+(input?', body':'')+'),\n'
}
paths['/downloads/{id}/bytes']={get:{operationId:'attachment',security:[{cookie:[]}],
 parameters:[{name:'id',in:'path',required:true,schema:{type:'string',format:'uuid'}}],
 description:'Same-origin browser navigation only. CSRF-protected grant expires after 60 seconds, single use by the same browser session and live SSH generation. Same path, version and SHA-256 checks as WS. Poll downloadState for Core bytes, digest and errors. A failed transfer aborts the response before the final block. delivered does not imply local persistence.',
 responses:{200:{description:'Attachment',headers:{'Content-Disposition':{schema:string},'X-Content-SHA256':{schema:string}},content:{'application/octet-stream':{schema:{type:'string',format:'binary'}}}},default:{description:'Rejected before streaming',content:content(ref('Failure'))}}}}
paths['/ws']={get:{operationId:'events',security:[{cookie:[]}],
 description:'Exact Origin. Within 5s send {type:"hello",csrf}, then {type:"subscribe",subscriptionId,sid:null,topics:["jobs","notifications"],cursor?}. Cursor {epoch,seq}. One subscription per socket. Unsubscribe by subscriptionId. Re-fetch on resync.required.',
 responses:{101:{description:'WebSocket v1. See events.schema.json'},default:{description:'Rejected'}}}}
paths['/connections/{sid}/streams/{id}']={get:{operationId:'workspaceStream',security:[{cookie:[]}],
 parameters:['sid','id'].map(name=>({name,in:'path',required:true,schema:{type:'string',format:'uuid'}})),
 description:'Authenticated WebSocket v1. Send StreamHello within 5s with matching request id. One operation per stream. JSON data or error. Upload replies to pull with binary chunks up to 256 KiB then SHA-256 hex. Download acknowledges each binary frame with byte 1. Terminal uses binary PTY with JSON ack after each output frame, plus resize and cwd controls. Close to cancel. Cookie, Origin, CSRF, owner and live SSH generation required. Absolute POSIX path and source version for existing entries. copy/move use dest, upload uses path and size. overwrite with query copy/move/upload and identical parameters issues a single-use token bound to the current target for 60 seconds. confirm with query delete/chmod binds version and mode. Restore uses trash id as token and requires absolute dest for unknown origins. ZIP only.',
 'x-layout':'Version 2 explicit workspace snapshot, server-verified SSH profile/account/fingerprint/UID scope, revision CAS, no commands or plaintext content. Restoring is explicit; tool descriptors never launch PTY/browser or reconnect automatically.', 'x-transfer':'Scoped queue metadata, FIFO by actual request admission, bounded streaming; serialized upload writes may wait, actual acknowledged bytes and SHA. inspect current source/destination, enqueue, configure 1–4, retry requires expected terminal state and explicit consent; overwrite requires separate one-use token. No auto resume or replay unknown. Native delivered means server bytes, not local save.', 'x-monitor':'MonitorSample reads bounded procfs, statvfs and sysfs under active SSH identity; CPU and network deltas are null until actual interval, bytes decimal strings, no automatic agent or shell. Frontend bounded ring and visible cadence.', 'x-tunnel':'TunnelRequest list/start/stop; explicit confirm and target host/port, localPort=0 auto, strict IPv4 loopback listener bound to live SID/generation. Local socket has no app authentication; separate service auth, no automatic open/reconnect, no credential injection. Returns TunnelList; close on disconnect/logout. Browser open link uses localhost distinct from Core host 127.0.0.1.', 'x-browser':'browser mode status/create/start/stop/resize/clipboard/clipboard-write/plan/delete. query profile, dest session, size MiB, offset CPUs, version resolution or purge revision, token single-use purge consent. Returns BrowserState or BrowserPlan for plan. Explicit clipboard returns BrowserClipboard; clipboard-write takes clipboard UTF-8 text up to 16 KiB, sends after helper verifies owner through SSH stdin, returns BrowserClipboardWrite only after read-back. RFB clipboard is disabled. Start sends job first, status exposes only accepted owned session; BROWSER_UNKNOWN after acceptance means fetch status before retrying. browser-stream mode attach requires verified UID/profile/session and query and dest, raw binary RFB after authorized hello. Close detaches.', 'x-hello':ref('StreamHello'),'x-docker':{description:'docker + docker.op. contexts lists remote context names. inventory binds context to daemon and returns the version. Mutations require confirm and current inventory version, unique stream id, live generation and daemon. inspect returns a masked config and digest required as target for update/recreate. services requires name=compose action, explicit project/file and version. Single-use digest is target for that action only, within 120s. The same daemon, inventory version, resource ownership, file and immutable configuration are required. Confirmed requests announce {type: job, jobId} before progress. Cancel via POST /jobs/{id}/cancel. DOCKER_UNKNOWN blocks competing writes with DOCKER_BUSY. After independent reconciliation recover requires confirm, current version and inventory.recovery as target. Unlock never establishes cancellation. Build and pull send sanitized binary progress lines with byte 1 ACK. events waits for invalidation. logs sends binary chunks with byte 1 ACK, last 500 lines then optional follow. Close to cancel and reconcile unknown writes. docker-exec uses PTY frames with docker.resource ID and target shell.',inventory:ref('DockerInventory'),services:ref('ComposePreview')},'x-sync':'sync uses token epoch and offset sequence. Reload on change or gap. logs uses query day, offset, 250 lines. audit-read uses query policy and path day. agent-plan takes mode action and issues a single-use token for 60 s. agent-start takes JSON roots in query. Agent stdio uses uint32 big-endian JSON frames up to 65536 bytes, v1, 32 watch roots per SSH process.', 'x-data':{sync:ref('SyncCursor'),logs:ref('LogPage'),'agent-status':ref('AgentStatus'),'agent-plan':ref('AgentPlan'),'audit-list':array(ref('Tracking')),'audit-read':ref('LogPage'),history:ref('FileHistory'),confirm:ref('FileConfirmation'),overwrite:ref('FileConfirmation'),'git-discover':ref('GitDiscovery'),'git-status':ref('GitStatus'),'git-diff':ref('GitDiff'),'git-history':ref('GitHistory'),'git-refs':ref('GitReferences'),'git-conflict':ref('GitConflict'),'git-action':ref('GitActionResult')},responses:{101:{description:'Workspace socket'},default:{description:'Rejected'}}}}
const spec = {openapi:'3.1.0',info:{title:'DistantGaze Local Core',version:'1.0.0'},servers:[{url:'/api/v1'}],paths,
 components:{schemas,securitySchemes:{cookie:{type:'apiKey',in:'cookie',name:'dg'},csrf:{type:'apiKey',in:'header',name:'X-CSRF-Token'}}}}
writeFileSync('../contracts/openapi.json',JSON.stringify(spec,null,2)+'\n')
function type(s){
  if(s.$ref) return s.$ref.split('/').pop()
  if(s.enum) return s.enum.map(v=>JSON.stringify(v)).join(' | ')
  if('const' in s) return JSON.stringify(s.const)
  if(Array.isArray(s.type)) return s.type.map(t=>type({...s,type:t})).join(' | ')
  if(s.type==='array') return 'Array<'+type(s.items)+'>'
  if(s.type==='object') return s.properties?'{' + Object.entries(s.properties).map(([k,v])=>k+(s.required.includes(k)?'':'?')+': '+type(v)).join(', ')+'}':s.additionalProperties?.type==='string'?'Record<string,string>':'Record<string,unknown>'
  return s.type==='integer'?'number':s.type
}
writeFileSync('src/generated.ts','// Generated by generate.mjs\n'+Object.entries({...schemas,CoreEvent:event}).map(([k,v])=>'export type '+k+' = '+type(v)+'\n').join('')+client+'} }\n')
