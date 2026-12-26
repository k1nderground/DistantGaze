import {test} from 'node:test'
import assert from 'node:assert/strict'
import {dockerScope,watchDocker,invalidateDocker} from '../src/dockerScope.ts'
import {run} from '../src/files.ts'

test('T26 T29 T46 invalidate only matching tabs and detach without mutations',()=>{
 const remote={sid:'one',generation:1}
 const scope=dockerScope(remote,'default','daemon')
 let a=0,b=0
 const close=watchDocker(scope,()=>a++)
 const dispose=watchDocker(scope,()=>b++)
 for(const other of [dockerScope({...remote,sid:'two'},'default','daemon'),dockerScope({...remote,generation:2},'default','daemon'),dockerScope(remote,'other','daemon'),dockerScope(remote,'default','replacement')])invalidateDocker(other)
 assert.deepEqual([a,b],[0,0])
 invalidateDocker(scope)
 close()
 invalidateDocker(scope)
 assert.deepEqual([a,b],[1,2])
 dispose()
})

test('T28 T43 cancel log subscription closes only its stream',async t=>{
 const previous=globalThis.WebSocket
 let closed=0
 globalThis.WebSocket=class{close(){closed++}send(){assert.fail('unexpected write')}}
 globalThis.location={host:'127.0.0.1'}
 t.after(()=>{globalThis.WebSocket=previous;delete globalThis.location})
 const ctrl=new AbortController()
 const stream=run({sid:'test',generation:1},{action:'docker',docker:{op:'logs',follow:true}},{signal:ctrl.signal})
 ctrl.abort()
 await assert.rejects(stream,/CANCELED/)
 assert.equal(closed,1)
})

import {bytes,filterLogs,fields,shortIdentifier} from '../src/dockerPresentation.ts'
test('Docker logs copy exactly the displayed lines including Unicode',()=>{
 const text='info\nПроба 1\nошибка\nПРОБА 2'
 assert.equal(filterLogs(text,'проба'),'Проба 1\nПРОБА 2')
 assert.equal(filterLogs(text,''),text)
 assert.equal(filterLogs(text,'no match'),'')
})
test('Docker details preserve missing metrics and distinguish measured zero',()=>{
 assert.equal(bytes(1024**3,'en'),'1 GiB')
 assert.deepEqual(fields({'RAM B':null,'RX B':0},'en'),[['RAM','—'],['RX','0 B']])
 assert.deepEqual(fields({Config:{Name:'demo'}},'ru'),[['Конфигурация · Имя','demo']])
})

test('Docker identifiers compact image digests while preserving their repository',()=>{
 const digest='a'.repeat(64)
 assert.equal(shortIdentifier('alpine@sha256:'+digest),'alpine@sha256:'+'a'.repeat(12)+'…')
 assert.equal(shortIdentifier(digest),'a'.repeat(12)+'…')
 assert.equal(shortIdentifier('alpine:3'),'alpine:3')
})

test('Docker job announcement does not complete the stream or convert an unknown outcome to success',async t=>{
 const previous=globalThis.WebSocket
 let socket,task,closed=false
 globalThis.WebSocket=class{constructor(){socket=this}close(){closed=true}}
 globalThis.location={host:'127.0.0.1'}
 t.after(()=>{globalThis.WebSocket=previous;delete globalThis.location})
 const pending=run({sid:'demo',generation:1},{action:'docker',docker:{op:'build',confirm:true}},{onJob:id=>task=id})
 await socket.onmessage({data:JSON.stringify({type:'job',jobId:'synthetic'})})
 assert.equal(task,'synthetic')
 assert.equal(closed,false)
 await socket.onmessage({data:JSON.stringify({error:'DOCKER_UNKNOWN'})})
 await assert.rejects(pending,/DOCKER_UNKNOWN/)
 assert.equal(closed,true)
})
