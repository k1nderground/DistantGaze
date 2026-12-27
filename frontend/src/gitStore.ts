import type {Remote,GitStatus} from './generated.ts'
// Repo IDs include verified SSH subject, canonical worktree and gitdir.
// Duplicate views share authoritative snapshots, never another subject's data.
const stores=new Map<string,GitStatus>()
const listeners=new Map<string,Set<(state:GitStatus)=>void>>()
type Subject=Pick<Remote,'sid'|'generation'>
const key=(r:Subject,id:string)=>JSON.stringify([r.sid,r.generation,id])
// Only a still-current read may publish. Revisions are opaque; delayed reads
// must not overwrite a mutation or a newer read in another tool instance.
const readers=new Map<string,symbol>()
export const currentGit=(r:Subject,repo:string)=>stores.get(key(r,repo))
export function beginGitRead(r:Subject,repo:string){
 const id=key(r,repo),ticket=Symbol()
 readers.set(id,ticket)
 const current=()=>readers.get(id)===ticket
 return {current,finish:()=>{if(current())readers.delete(id)},publish:(state:GitStatus)=>{if(!current()||state.repo.id!==repo)return false;publishGit(r,state);return true}}
}
// New repositories are identities, not snapshots with an established ordering.
export function publishGitAction(ticket:ReturnType<typeof beginGitRead>|undefined,state:GitStatus|undefined){
 return !!state&&!!ticket?.publish(state)
}
export function publishGit(r:Subject,state:GitStatus){
 const id=key(r,state.repo.id)
 readers.delete(id);stores.delete(id);stores.set(id,state)
 while(stores.size>64){const oldest=stores.keys().next().value;if(oldest)stores.delete(oldest);else break}
 for(const listener of listeners.get(id)??[])listener(state)
}
export function subscribeGit(r:Subject,repo:string,listener:(state:GitStatus)=>void,replay=true){
 const id=key(r,repo)
 let set=listeners.get(id)
 if(!set){set=new Set();listeners.set(id,set)}
 set.add(listener);const existing=stores.get(id);if(replay&&existing)listener(existing)
 return ()=>{set.delete(listener);if(!set.size)listeners.delete(id)}
}
