import type {TransferInfo} from './generated.ts'
// A local browser source is ephemeral; no persisted queue row can launch on
// its own after reconnect, or retry a pre-claim failure in a tight loop.
export function eligibleTransfers(items:TransferInfo[],sources:ReadonlyMap<string,unknown>,running:ReadonlyMap<string,unknown>,blocked:ReadonlySet<string>,parallel:number){return items.filter(x=>x.state==='queued'&&sources.has(x.id)&&!running.has(x.id)&&!blocked.has(x.id)).slice(0,Math.max(0,parallel-running.size))}
export function transferReceipt(x:TransferInfo,localError?:string){if(x.state!=='succeeded'||x.direction!=='download')return x.state;return localError?'local-failed':'delivered'}
