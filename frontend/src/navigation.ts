export type Direction='push'|'back'|'forward'
export class Navigation {
 back:string[]=[]
 forward:string[]=[]
 async load<T extends {path:string}>(request:()=>Promise<T>,signal:AbortSignal,current:string,direction?:Direction){
  const next=await request()
  if(signal.aborted)return
  if(current&&current!==next.path&&direction){
   if(direction==='push'){this.back.push(current);this.forward=[]}
   else{
    this[direction].pop()
    this[direction==='back'?'forward':'back'].push(current)
   }
  }
  return next
 }
}
