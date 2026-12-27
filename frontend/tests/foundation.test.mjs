import {test} from 'node:test'
import assert from 'node:assert/strict'
import {messages} from '../src/language.ts'
import {clamp, duration, remaining} from '../src/timing.ts'
import {client} from '../src/generated.ts'

test('T38 labels and resize bounds',()=>{
 assert.deepEqual(Object.keys(messages.ru).sort(),Object.keys(messages.en).sort())
 assert.equal(clamp(-4,28,72),28)
 assert.equal(clamp(80,28,72),72)
})
test('T03 countdown pauses independently of action expiration',()=>{
 assert.equal(duration({level:'success'}),5000)
 assert.equal(duration({level:'info',action:{}}),8000)
 assert.equal(duration({level:'error'}),Infinity)
 assert.equal(remaining(1200,1500,true),1200)
 assert.equal(remaining(1200,1500,false),0)
})
test('generated client scopes opaque path segments and sends revision',async()=>{
 const api=client(async(...args)=>args)
 assert.deepEqual(await api.activity({}),['POST','/auth/activity',{}])
 assert.deepEqual(await api.cancel('one/two',{}),['POST','/jobs/one%2Ftwo/cancel',{}])
 const patch={theme:'dark',expectedRevision:1}
 assert.deepEqual(await api.save(patch),['PATCH','/settings',patch])
})
