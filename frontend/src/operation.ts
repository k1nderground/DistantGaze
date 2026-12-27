import {createContext} from 'react'

// One lease per independent action (Git and GitHub can overlap).
export const Operation=createContext<()=>()=>void>(()=>()=>{})
export function reserve(active:Map<string,number>,key:string){
 active.set(key,(active.get(key)??0)+1)
 let released=false
 return ()=>{
  if(released)return
  released=true
  const n=active.get(key)!-1
  if(n)active.set(key,n)
  else active.delete(key)
 }
}
export function observeFont(set:(size:number)=>void){
 const root=document.documentElement
 const update=()=>set(13*(parseFloat(root.style.fontSize)||100)/100)
 const observer=new MutationObserver(update)
 observer.observe(root,{attributes:true,attributeFilter:['style']})
 update()
 return ()=>observer.disconnect()
}
