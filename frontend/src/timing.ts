export type Action={label:string,expires:number,run:()=>Promise<void>}
export type ToastItem={
 id:string, title:string, level:'error'|'warning'|'success'|'info',action?:Action
}
export function duration(item:ToastItem){
 if(item.level==='error')return Infinity
 return item.action||item.level==='warning'?8000:5000
}
export function remaining(previous:number,delta:number,paused:boolean){
 return paused?previous:Math.max(0,previous-delta)
}
export function clamp(value:number,min:number,max:number){
 return Math.max(min,Math.min(max,value))
}
