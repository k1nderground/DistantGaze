import {useId,useRef,useLayoutEffect,type KeyboardEvent} from 'react'

// A shared panel displays the active tab. Only events from tab buttons participate.
export function useTabList(label:string){
 const id=useId(),root=useRef<HTMLDivElement>(null)
 const pending=useRef<{closed:HTMLButtonElement|undefined,index:number,last:boolean}|null>(null),restore=useRef<HTMLButtonElement|null>(null)
 const buttons=()=>Array.from(root.current?.querySelectorAll<HTMLButtonElement>('button[role=tab]')??[])
 useLayoutEffect(()=>{
  const items=buttons(),selected=items.find(b=>b.getAttribute('aria-selected')==='true')
  items.forEach((b,i)=>{
   b.id=id+'-'+i
   b.tabIndex=b===(selected??items[0])?0:-1
   b.setAttribute('aria-controls',id)
  })
  const panel=document.getElementById(id)
  if(selected)panel?.setAttribute('aria-labelledby',selected.id)
  else panel?.removeAttribute('aria-labelledby')
  const closing=pending.current
  if(closing&&!closing.closed?.isConnected){
   const next=(!closing.last?(closing.closed?.getAttribute('aria-selected')==='true'?selected:undefined)??items[Math.min(items.length-1,closing.index)]:undefined)??root.current?.querySelector<HTMLButtonElement>('button:enabled')
    ??root.current?.closest('.work')?.querySelector<HTMLButtonElement>('.studioRail button:nth-of-type(2)')
   restore.current=next??null;pending.current=null
  }
  if(restore.current&&!restore.current.matches(':disabled')){
   restore.current.focus();restore.current=null
  }
 })
 function onKeyDown(e:KeyboardEvent<HTMLDivElement>){
  if(e.ctrlKey||e.altKey||e.metaKey||e.shiftKey)return
  const items=buttons(),index=items.indexOf(e.target as HTMLButtonElement)
  if(index<0)return
  const next=({ArrowLeft:index-1,ArrowRight:index+1,Home:0,End:items.length-1} as Record<string,number>)[e.key]
  if(next===undefined)return
  e.preventDefault();e.stopPropagation()
  const b=items[(next+items.length)%items.length]
  restore.current=b;b.focus();b.click()
 }
 return {
  list:{ref:root,role:'tablist','aria-label':label,onKeyDown},
  tab:(selected:boolean)=>({role:'tab','aria-selected':selected,tabIndex:selected?0:-1}),
  panel:{role:'tabpanel',id,'aria-label':label},
  closing:(index:number,last=false)=>{pending.current={closed:buttons()[index],index,last}}
 }
}
