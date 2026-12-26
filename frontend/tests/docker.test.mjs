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
