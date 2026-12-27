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
