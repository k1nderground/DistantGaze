import {test} from 'node:test'
import assert from 'node:assert/strict'
import {words} from '../src/words.ts'
import {join,parent,memorySink,ref} from '../src/files.ts'
import {readFileSync} from 'node:fs'

test('T07 / T40 preserve POSIX basenames and version',()=>{
 const name="- Файл ' $()\n.txt"
 assert.equal(join('/',name),'/'+name)
 assert.equal(parent('/a/b/'+name),'/a/b')
 assert.equal(parent('/'),'/')
 assert.deepEqual(ref({path:'/a',version:'v',name}),{path:'/a',version:'v'})
})
test('T11 / T13 enforce browser memory bound',async()=>{
 const mem=memorySink(8)
 await mem.sink.write(new Uint8Array(8))
 await assert.rejects(mem.sink.write(new Uint8Array(1)))
 await mem.sink.abort()
 assert.equal(mem.blob('text/plain').size,0)
})
test('T14 / T16 UI resources and transport schema',()=>{
 for(const lang of ['ru','en'])for(const label of Object.values(words(lang)))assert.ok(label.length)
 const spec=JSON.parse(readFileSync(new URL('../../contracts/openapi.json',import.meta.url)))
 const actions=spec.components.schemas.StreamRequest.properties.action.enum
 for(const op of ['terminal','activity','download','upload','list','trash','restore'])assert.ok(actions.includes(op))
 assert.deepEqual(spec.paths['/connections/{sid}/streams/{id}'].get.security,[{cookie:[]}])
})

import {Navigation} from '../src/navigation.ts'
import {resolveConflict} from '../src/conflicts.ts'
import {shellMode} from '../src/shell.ts'
import {attachment} from '../src/attachment.ts'
import {api} from '../src/api.ts'

test('denied transitions and superseded responses preserve the committed path and stacks',async()=>{
 const nav=new Navigation(),controller=new AbortController()
 let current='/home'
 const visit=async(request,dir)=>{
  const page=await nav.load(request,controller.signal,current,dir)
  if(page)current=page.path
 }
 await visit(async()=>({path:'/home/work'}),'push')
 await assert.rejects(visit(async()=>{throw Error('DENIED')},'back'))
 assert.equal(current,'/home/work')
 assert.deepEqual(nav.back,['/home'])
 assert.deepEqual(nav.forward,[])
 await visit(async()=>{controller.abort();return {path:'/stale'}},'push')
 assert.equal(current,'/home/work')
 assert.deepEqual(nav.back,['/home'])
})

test('conflicts require a fresh grant before overwrite and never retry a stale grant',async t=>{
 for(const action of ['copy','move','upload']){
  const cmd=action==='upload'?{action,path:'/dst'}:{action,path:'/src',dest:'/dst',version:'old'}
  for(const choice of ['1','2','3',null]){
   const answers=[choice,'alternate']
   globalThis.prompt=()=>answers.shift()
   globalThis.confirm=()=>true
   t.after(()=>{delete globalThis.prompt;delete globalThis.confirm})
   const calls=[]
   const op=resolveConflict({},cmd,words('en'),{},async(_,request)=>{
    calls.push(request)
    if(calls.length===1)throw Error('CONFLICT')
    if(request.action==='overwrite')return {token:'grant'}
   })
   if(choice===null)await assert.rejects(op,/CANCELED/)
   else assert.equal(await op,choice!=='1')
   if(choice==='2')assert.equal(calls[1][action==='upload'?'path':'dest'],'/alternate')
   else if(choice==='3'){
    assert.equal(calls[1].query,action)
    assert.equal(calls[2].token,'grant')
   }else assert.equal(calls.length,1)
  }
 }
})

test('Auto remembers explicit Bash opt-in and does not integrate other shells',()=>{
 assert.equal(shellMode('auto','/bin/bash',false,()=>false),'')
 assert.equal(shellMode('auto','/bin/bash',false,()=>true),'bash')
 assert.equal(shellMode('auto','/bin/bash',true,assert.fail),'bash')
 assert.equal(shellMode('auto','/bin/zsh',true,assert.fail),'')
})

test('native download without picker sends neither path nor credentials in URL',async t=>{
 const size=30<<20
 const a={click(){assert.equal(this.href,'/api/v1/downloads/opaque/bytes')},remove(){}}
 globalThis.document={body:{append(){}},createElement:()=>a}
 t.after(()=>{delete globalThis.document})
 t.mock.method(api,'grant',async body=>{assert.equal(body.size,size);return {id:'opaque'}})
 t.mock.method(api,'downloadState',async()=>({state:'delivered',bytes:size}))
 let sent=0
 await attachment({sid:'sid',generation:2},{size,path:'/private',version:'v'},new AbortController().signal,n=>sent=n,assert.fail)
 assert.equal(sent,size)
})

import {run,UnknownMutation} from '../src/files.ts'
test('batch cancellation distinguishes unsent, unconfirmed and definitive responses',async t=>{
 const previous=globalThis.WebSocket
 let socket,sends=0
 globalThis.WebSocket=class{
  constructor(){socket=this}
  send(){sends++}
  close(){}
 }
 globalThis.location={host:'127.0.0.1'}
 t.after(()=>{globalThis.WebSocket=previous;delete globalThis.location})
 const start=signal=>run({sid:'fixture',generation:1},{action:'move',path:'/a',dest:'/b'},{signal,trackMutation:true})
 const before=new AbortController()
 const skipped=start(before.signal)
 before.abort()
 socket.onopen?.()
 await assert.rejects(skipped,/CANCELED/)
 assert.equal(sends,0)
 const after=new AbortController()
 const attempted=start(after.signal)
 socket.onopen()
 after.abort()
 await assert.rejects(attempted,e=>e instanceof UnknownMutation&&e.target==='/a → /b')
 const lost=start()
 socket.onopen()
 socket.onclose()
 await assert.rejects(lost,UnknownMutation)
 const denied=start()
 socket.onopen()
 socket.onmessage({data:JSON.stringify({error:'PERMISSION'})})
 await assert.rejects(denied,/PERMISSION/)
 assert.equal(sends,3)
})
