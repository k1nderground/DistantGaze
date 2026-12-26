// The same declarations drive OpenAPI and the browser's typed transport.
import { readFileSync, writeFileSync } from 'node:fs'
const event = JSON.parse(readFileSync('../contracts/events.schema.json'))
const string = {type:'string'}, boolean = {type:'boolean'}, integer = {type:'integer'}
const choice = (...values) => ({enum:values})
const ref = name => ({$ref:'#/components/schemas/'+name})
const object = (properties, required=Object.keys(properties)) =>
  ({type:'object',properties,required,additionalProperties:false})
const list = name => object({items:{type:'array',items:ref(name)}, nextCursor:{type:['string','null']}})
const prefs = {language:choice('ru','en'),theme:choice('light','dark'),scale:choice(100,125,150)}
const config={name:string,host:string,port:integer,username:string,authMode:choice('password','agent','key'),startingPath:string,keepAliveSec:integer,connectTimeoutSec:integer,autoConnect:boolean,autoReconnect:boolean}
const array=items=>({type:'array',items})
const revision={expectedRevision:integer}
const streamActions=['list','stat','search','size','create','mkdir','move','copy','trash','delete','chmod','undo','redo','history','restore','upload','download','preview','thumbnail','archive','extract','manifest','confirm','terminal','activity','load','save']
const schemas = {
  Entry:object({name:string,path:string,type:choice('directory','file','link','special'),size:string,mode:string,uid:integer,gid:integer,modified:integer,access:integer,version:string,target:string},['name','path','type','size','mode','uid','gid','modified','access','version']),
  Layout:object({path:string,favorites:array(string),hidden:boolean,view:choice('table','list','grid'),sort:choice('name','size','modified','extension'),reverse:boolean,width:integer,height:integer}),
  StreamRequest:object({id:string,action:choice(...streamActions),path:string,dest:string,version:string,token:string,query:string,mode:string,size:integer,offset:integer,cols:integer,rows:integer,layout:ref('Layout')},['action','id']),
  StreamHello:object({csrf:string,generation:integer,request:ref('StreamRequest')}),
  Directory:object({items:array(ref('Entry')),path:string,cursor:string,home:string}),
  Config:object(config),
  Profile:object({...config,id:string,revision:integer,remembered:boolean,tab:boolean,width:integer,active:boolean}),
  Profiles:object({items:array(ref('Profile')),agent:boolean,unlocked:boolean}),
  Secret:object({password:string,key:string,passphrase:string}),
  SaveProfile:object({...revision,config:ref('Config'),remember:boolean,credential:ref('Secret')}),
  Remote:object({sid:string,profileId:string,state:string,code:{type:'string',description:'SSH_TIMEOUT for the network budget, CHALLENGE_EXPIRED for a user prompt, CANCELED for cancellation, HOST_KEY_CHANGED for a pin mismatch.'},jobId:string,challengeId:{type:'string',description:'One use, 300 seconds per prompt. Bound to owner, sid, generation, endpoint and SHA-256 host fingerprint. Empty outside a pending prompt.'},algorithm:string,fingerprint:string,capabilities:{type:'object',additionalProperties:string},stale:boolean,generation:integer}),
  Sessions:object({items:array(ref('Remote'))}),
  Revision:object({...revision,action:choice('delete','reset-trust')}), Confirmation:object({confirmationToken:string,fingerprint:string,endpoint:string}),
  Confirm:object({...revision,confirmationToken:string,fingerprint:string}),
  Undo:object({undoId:string,expires:integer}), Restore:object({undoId:string}),
  Connect:object({...revision,credential:ref('Secret')}),
  Trust:object({challengeId:string,accept:boolean,fingerprint:string}),
  Credentials:object({challengeId:string,credential:ref('Secret')}),
  Import:object({text:string}), Preview:object({items:array(ref('Config')),warnings:array(integer)}),
  Unlock:object({master:string}), Workspace:object({...revision,width:integer,close:boolean}),
  Ready:object({ready:boolean}), Empty:object({}), Ticket:object({ticket:string}),
  Session:object({csrf:string}), Settings:object({...prefs,revision:integer,storage:choice('system','portable')}),
  Patch:object({...prefs,expectedRevision:integer},['expectedRevision']),
  Job:object({jobId:string,status:event.allOf[3].then.properties.payload.properties.status}),
  Jobs:list('Job'), Notice:object({id:string,messageKey:choice('saved'),createdAt:string,read:boolean}),
  Notices:list('Notice'), Meta:object({requestId:string,version:choice('1'),observedAt:string,stale:boolean}),
  Failure:object({error:object({code:string,messageKey:string,requestId:string,retryable:boolean,requiresAction:boolean,args:object({})})})
}
const routes = [
 ['profiles','get','/profiles','Profiles'],['profile','get','/profiles/{id}','Profile'],
 ['create','post','/profiles','Profile','SaveProfile'],['edit','patch','/profiles/{id}','Profile','SaveProfile'],
 ['preview','post','/profiles/import-ssh','Preview','Import'],['test','post','/profiles/test','Remote','SaveProfile'],
 ['confirm','post','/profiles/{id}/confirm','Confirmation','Revision'],['reset','post','/profiles/{id}/reset-trust','Empty','Confirm'],
 ['remove','delete','/profiles/{id}','Undo','Confirm'],['restore','post','/profiles/{id}/restore','Empty','Restore'],
 ['connect','post','/profiles/{id}/connect','Remote','Connect'],['sessions','get','/connections','Sessions'],
 ['connection','get','/connections/{id}','Remote'],['capabilities','get','/connections/{id}/capabilities','Remote'],
 ['trust','post','/connections/{id}/host-key','Empty','Trust'],['credentials','post','/connections/{id}/credentials','Empty','Credentials'],
 ['reconnect','post','/connections/{id}/reconnect','Remote','Empty'],['disconnect','post','/connections/{id}/disconnect','Empty','Empty'],['resume','post','/connections/restore','Empty','Empty'],
 ['workspace','put','/workspaces/{id}','Empty','Workspace'],
 ['unlock','post','/vault/unlock','Empty','Unlock'],['lock','post','/vault/lock','Empty','Empty'],
 ['health','get','/health','Ready'],['exchange','post','/auth/exchange','Session','Ticket'],
 ['session','get','/auth/session','Session'],['logout','post','/auth/logout','Empty','Empty'],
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
paths['/ws']={get:{operationId:'events',security:[{cookie:[]}],
 description:'Exact Origin. Within 5s send {type:"hello",csrf}, then {type:"subscribe",subscriptionId,sid:null,topics:["jobs","notifications"],cursor?}. Cursor {epoch,seq}. One subscription per socket. Unsubscribe by subscriptionId. Re-fetch on resync.required.',
 responses:{101:{description:'WebSocket v1. See events.schema.json'},default:{description:'Rejected'}}}}
paths['/connections/{sid}/streams/{id}']={get:{operationId:'workspaceStream',security:[{cookie:[]}],
 parameters:['sid','id'].map(name=>({name,in:'path',required:true,schema:{type:'string',format:'uuid'}})),
 description:'Authenticated WebSocket v1. Send StreamHello within 5s with matching request id. One operation per stream. JSON data or error. Upload replies to pull with binary chunks up to 256 KiB then SHA-256 hex. Download acknowledges each binary frame with byte 1. Terminal uses binary PTY with JSON ack after each output frame, plus resize and cwd controls. Close to cancel.',
 'x-hello':ref('StreamHello'),responses:{101:{description:'Workspace socket'},default:{description:'Rejected'}}}}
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
