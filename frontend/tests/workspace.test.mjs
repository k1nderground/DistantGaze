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
