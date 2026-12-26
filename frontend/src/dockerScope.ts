import type {Remote} from './generated.ts'

// Never broadcast snapshots, credentials or command arguments between tabs.
// Each subscriber reconciles through its own authenticated stream.
const changes=new EventTarget()
export function dockerScope(remote:Remote,context:string,daemon:string){
 return JSON.stringify([remote.sid,remote.generation,context,daemon])
}
export function watchDocker(scope:string,refresh:()=>void){
 changes.addEventListener(scope,refresh)
 return ()=>changes.removeEventListener(scope,refresh)
}
export function invalidateDocker(scope:string){changes.dispatchEvent(new Event(scope))}
