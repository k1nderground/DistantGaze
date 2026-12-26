import test from 'node:test'
import assert from 'node:assert/strict'
import {client} from '../src/generated.ts'
import {sshLabels} from '../src/sshLabels.ts'
test('connection labels and request scoping',async()=>{
 assert.deepEqual(Object.keys(sshLabels.ru).sort(),Object.keys(sshLabels.en).sort())
 const api=client(async(...args)=>args)
 const proof={challengeId:'challenge',accept:true,fingerprint:'fixture'}
 assert.deepEqual(await api.trust('scope/1',proof),['POST','/connections/scope%2F1/host-key',proof])
 const secret={password:'fixture',passphrase:'',key:''}
 const [,path,body]=await api.credentials('session',{challengeId:'one',credential:secret})
 assert.equal(path,'/connections/session/credentials')
 assert.deepEqual(body.credential,secret)
})
