import {test} from 'node:test'
import assert from 'node:assert/strict'
import {readFileSync} from 'node:fs'
import {gitGraph} from '../src/gitGraph.ts'
import {beginGitRead,currentGit,publishGit,publishGitAction,subscribeGit} from '../src/gitStore.ts'
const commit=(sha,parents)=>({sha,parents,author:'fixture',email:'fixture@example.invalid',date:'',subject:sha,body:''})
test('T22 real merge lanes, pending parent frontier survives pagination',()=>{
 const first=[commit('merge',['a','b']),commit('a',['root'])]
 const partial=gitGraph(first)
 assert.deepEqual(new Set(partial.frontier),new Set(['root','b']))
 assert.equal(partial.rows[0].edges.length,2)
 const all=gitGraph([...first,commit('b',['root']),commit('root',[])])
 assert.deepEqual(all.rows.slice(0,2),partial.rows)
 assert.deepEqual(all.frontier,[])
 assert.equal(all.rows.length,4)
 assert.equal(new Set(all.rows.map(r=>r.commit.sha)).size,4)
})
test('T20 scoped Git shared snapshots do not update a different selected repository',()=>{
 const subject={sid:'one',generation:1}
 const a=[],b=[],A=subscribeGit(subject,'repo-A',s=>a.push(s.revision)),B=subscribeGit(subject,'repo-B',s=>b.push(s.revision))
 publishGit(subject,{repo:{id:'repo-A'},revision:'same'})
 publishGit(subject,{repo:{id:'repo-B'},revision:'same'})
 publishGit(subject,{repo:{id:'repo-A'},revision:'later-A'})
 assert.deepEqual(a,['same','later-A'])
 assert.deepEqual(b,['same'])
 A();B()
})
test('Git transport contract names actions and exact revision/SHA preconditions',()=>{
 const openapi=JSON.parse(readFileSync(new URL('../../contracts/openapi.json',import.meta.url)))
 const schemas=openapi.components.schemas
 for(const name of ['git-discover','git-status','git-diff','git-history','git-refs','git-conflict','git-action'])assert.ok(schemas.StreamRequest.properties.action.enum.includes(name))
 for(const name of ['expected','expectedRef','expectedRemote','trust','confirm'])assert.ok(schemas.GitRequest.properties[name])
 assert.ok(schemas.GitHistory.properties.revision)
 assert.ok(schemas.GitReferences.properties.revision)
})

import {githubBinding,sameGitHubBinding} from '../src/githubScope.ts'
test('GitHub late response and confirmed account are scoped to exact opaque revision',()=>{
 const first={login:'account-a',revision:'rev-a'},second={login:'account-b',revision:'rev-b'}
 const expected=githubBinding(first)
 assert.equal(sameGitHubBinding(expected,first),true)
 assert.equal(sameGitHubBinding(expected,second),false)
 assert.equal(sameGitHubBinding(expected,{login:'account-a',revision:'refreshed-a'}),false)
 assert.equal(sameGitHubBinding(expected,undefined),false)
})

test('same repository events never cross SSH sessions or generations',()=>{
 const r={sid:'one',generation:10},seen=[]
 const stop=subscribeGit(r,'repo',v=>seen.push(v.revision))
 for(const subject of [{...r,sid:'two'},{...r,generation:9},r])
  publishGit(subject,{repo:{id:'repo'},revision:subject.sid+subject.generation})
 stop()
 assert.deepEqual(seen,['one10'])
})

test('observer resubscription must not replay old Git cache over fresh polling',()=>{
 const r={sid:'watch',generation:1},seen=[]
 publishGit(r,{repo:{id:'r'},revision:'old'})
 const stop=subscribeGit(r,'r',s=>seen.push(s.revision),false)
 publishGit(r,{repo:{id:'r'},revision:'new'})
 stop()
 assert.deepEqual(seen,['new'])
})

test('in-flight status in another tool cannot publish over a completed stage',()=>{
 const r={sid:'lease',generation:3},id='fixture'
 const older=beginGitRead(r,id),newer=beginGitRead(r,id)
 assert.equal(older.current(),false)
 older.finish()
 assert.equal(newer.current(),true)
 const staged={repo:{id},revision:'opaque-1'}
 publishGit(r,staged)
 assert.equal(newer.current(),false)
 newer.finish()
 assert.equal(currentGit(r,id),staged)
})

test('delayed write and unscoped init/clone snapshot cannot replace newer sibling state',()=>{
 const r={sid:'mutation-order',generation:1},repo='new-repo'
 const old={repo:{id:repo},revision:'opaque-old'},current={repo:{id:repo},revision:'opaque-new'}
 const older=beginGitRead(r,repo),newer=beginGitRead(r,repo)
 assert.equal(publishGitAction(newer,current),true)
 assert.equal(publishGitAction(older,old),false)
 assert.equal(publishGitAction(undefined,old),false)
 const wrongRepo=beginGitRead(r,'other')
 assert.equal(publishGitAction(wrongRepo,old),false)
 wrongRepo.finish()
 assert.equal(currentGit(r,repo),current)
})

import {saveDraft,clearDraft} from '../src/gitDrafts.ts'
test('Follow Explorer keeps independent bounded drafts and clears only the submitted edit',()=>{
 const a={message:' A ',description:'line 1\nline 2\n'}
 const b={message:'B',description:''}
 let drafts=saveDraft(new Map(),'A',a)
 drafts=saveDraft(drafts,'B',b)
 assert.equal(drafts.get('A'),a)
 assert.deepEqual([...clearDraft(drafts,'A',a)],[['B',b]])
 drafts=saveDraft(drafts,'A',{...a,message:'edited'})
 assert.equal(clearDraft(drafts,'A',a).get('A').message,'edited')
 for(let i=0;i<15;i++)drafts=saveDraft(drafts,String(i),b)
 assert.equal(drafts.size,16)
 assert.ok(!drafts.has('B')&&drafts.has('A'))
})
