import type {Remote,GitStatus} from './generated.ts'
// Repo IDs include verified SSH subject, canonical worktree and gitdir.
// Duplicate views share authoritative snapshots, never another subject's data.
const stores=new Map<string,GitStatus>()
const listeners=new Map<string,Set<(state:GitStatus)=>void>>()
type Subject=Pick<Remote,'sid'|'generation'>
const key=(r:Subject,id:string)=>JSON.stringify([r.sid,r.generation,id])
export function publishGit(r:Subject,state:GitStatus){
 const id=key(r,state.repo.id)
 stores.delete(id);stores.set(id,state)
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
