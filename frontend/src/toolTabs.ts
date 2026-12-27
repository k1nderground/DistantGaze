import type {LayoutTool} from './generated.ts'
export const limits={git:4,browser:4,docker:6}
export function restoredIds(kind:LayoutTool['kind'],live:string[],saved:LayoutTool[]){
 return [...new Set([...live,...saved.filter(t=>t.kind===kind).map(t=>t.id)])].slice(0,limits[kind])
}
export function homeTool(previous:string,tools:LayoutTool[]){
 return tools.some(t=>t.kind+'-'+t.id===previous)?previous:'properties'
}
export function ext(path:string){
 const name=path.slice(path.lastIndexOf('/')+1),dot=name.lastIndexOf('.')
 return dot>0?name.slice(dot+1).toLowerCase():''
}

type Connection={sid:string,generation:number,stale:boolean}
export function terminalIntent(owner:Connection,path:string){
 const {sid,generation}=owner
 let pending=true
 return (current:Connection)=>{
  const allowed=pending&&!current.stale&&current.sid===sid&&current.generation===generation
  pending=false
  return allowed?path:undefined
 }
}
