import {test} from 'node:test'
import assert from 'node:assert/strict'
import {delay,scope} from '../src/sync.ts'
test('T29 adaptive fallback and reconnect',()=>{
 assert.ok(delay(3000,false,0,true)>delay(3000,false,0,false))
 assert.equal(delay(12000,true,9,false),60000)
 assert.notEqual(scope({sid:'one',generation:1}),scope({sid:'one',generation:2}))
})
