import test from 'node:test'
import assert from 'node:assert/strict'
import {homeTool,restoredIds} from '../src/toolTabs.ts'

test('restoring tabs preserves live instances, including two views of one repo',()=>{
 const saved=[{kind:'git',id:'a',project:'/demo'},{kind:'git',id:'b',project:'/demo'},{kind:'docker',id:'c'}]
 assert.deepEqual(restoredIds('git',['live','a'],saved),['live','a','b'])
 assert.deepEqual(restoredIds('docker',[],saved),['c'])
 assert.deepEqual(restoredIds('browser',[],saved),[])
 assert.equal(homeTool('git-b',saved),'git-b')
 assert.equal(homeTool('git-c',saved),'properties')
 assert.equal(homeTool('git-b',saved.filter(x=>x.id!=='b')),'properties')
})
test('restoration respects per-kind quotas without evicting live tabs',()=>{
 for(const [kind,count] of [['git',4],['docker',6],['browser',4]]){
  const saved=Array.from({length:10},(_,i)=>({id:String(i),kind}))
  const result=restoredIds(kind,['live'],saved)
  assert.equal(result.length,count)
  assert.equal(result[0],'live')
 }
})

import {reserve} from '../src/operation.ts'
test('delayed Git, GitHub and Docker results survive close attempts without replay',async()=>{
 for(const key of ['git','docker']){
  const locks=new Map(),pending=Promise.withResolvers()
  let calls=0
  const run=async()=>{
   if(locks.has(key))return
   const release=reserve(locks,key)
   try{calls++;return await pending.promise}finally{release()}
  }
  const first=run()
  await run()
  assert.equal(locks.has(key),true)
  const github=reserve(locks,key)
  pending.resolve('unknown')
  assert.equal(await first,'unknown')
  assert.ok(locks.has(key))
  github()
  assert.equal(locks.size,0)
  assert.equal(calls,1)
 }
})

import {ext} from '../src/toolTabs.ts'
test('extension sort keys exclude dotfiles and extensionless names',()=>{
 assert.deepEqual(['README','Makefile','.gitignore','.env.local','archive.tar.gz'].map(ext),['','','','local','gz'])
})

import {terminalIntent} from '../src/toolTabs.ts'
test('terminal here is consumed once and cannot cross a fast reconnect',()=>{
 const owner={sid:'one',generation:4,stale:false}
 const request=terminalIntent(owner,'/demo')
 assert.equal(request(owner),'/demo')
 assert.equal(request(owner),undefined)
 for(const change of [{generation:5},{stale:true},{sid:'two'}]){
  const pending=terminalIntent(owner,'/demo')
  assert.equal(pending({...owner,...change}),undefined)
  assert.equal(pending(owner),undefined)
 }
})

import {batchCounts,selectionRange} from '../src/explorerState.ts'
test('range selection keeps the original path through reverse and reorder',()=>{
 const rows=['a','b','c','d'].map(path=>({path}))
 assert.deepEqual(selectionRange(rows,'b',3),['b','c','d'])
 assert.deepEqual(selectionRange(rows,'b',0),['a','b'])
 assert.deepEqual(selectionRange(rows.reverse(),'b',1),['c','b'])
})
test('partial cancellation accounts for every item including more than four failures',()=>{
 const errors=Array.from({length:6},(_,i)=>'error '+i)
 assert.deepEqual(batchCounts({total:11,succeeded:2,errors,unknown:["/pending"],canceled:true}),{total:11,succeeded:2,failed:6,unknown:1,skipped:2})
})
