import type {Remote,Profile} from './generated.ts'

// The stable subject is the server-verified profile/endpoint/login/key/UID hash.
// Monaco's URI serializer normalizes authorities to lowercase. Use a
// lossless lowercase representation of both session and opaque subject.
export function workspaceIdentity(remote:Pick<Remote,'sid'|'subject'>){return remote.sid+'\x00'+remote.subject}
export function sameWorkspace(a:Pick<Remote,'subject'|'sid'|'generation'>,b:Pick<Remote,'subject'|'sid'|'generation'>){
 return !!a.subject&&a.subject===b.subject&&a.sid===b.sid&&a.generation===b.generation
}
export function modelAuthority(remote:Pick<Remote,'sid'|'subject'>){
 return Array.from(new TextEncoder().encode(workspaceIdentity(remote)),b=>b.toString(16).padStart(2,'0')).join('')
}

export type WorkspaceView={key:string,remote:Remote,profile:Profile}
export function reconcileWorkspaceViews(previous:WorkspaceView[],sessions:Remote[],profiles:Profile[],retained:Set<string>,leased:Map<string,number>){
 const next=new Map<string,WorkspaceView>()
 for(const remote of sessions){
  if(!remote.subject||(!remote.state.startsWith('ready')&&!remote.stale))continue
  const key=workspaceIdentity(remote),old=previous.find(w=>w.key===key),profile=old?.profile??profiles.find(p=>p.id===remote.profileId)
  if(profile)next.set(key,{key,remote,profile})
 }
 for(const old of previous)if(!next.has(old.key)&&(retained.has(old.key)||leased.has(old.profile.id))){
  // Keep the exact old generation and verified grant for offline documents.
  // Never replace these with the view of a different verified UID.
  next.set(old.key,{...old,remote:{...old.remote,state:'disconnected',stale:true}})
 }
 return [...next.values()]
}
