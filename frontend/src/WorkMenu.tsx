import {Icon} from './Icon.tsx'
import {createContext,useId,useRef,type ReactNode} from 'react'

export const AppLinks=createContext<{settings:()=>void,notices:()=>void,unread:number}|null>(null)

export function WorkMenu({label,icon,children,keep=false}:{label:string,icon:string,children:ReactNode,keep?:boolean}){
 const id=useId(),button=useRef<HTMLButtonElement>(null)
 return <>
  <button type="button" ref={button} title={label} aria-label={label} popoverTarget={id}><Icon symbol={icon}/></button>
  <div popover="auto" id={id} role="group" aria-label={label} className="workMenu"
   onToggle={e=>{
    const el=e.currentTarget,anchor=button.current
    if(!anchor||!el.matches(':popover-open'))return
    const box=anchor.getBoundingClientRect()
    el.style.left=Math.max(6,Math.min(box.left,innerWidth-el.offsetWidth-8))+'px'
    el.style.top=Math.max(6,box.bottom+el.offsetHeight+6<innerHeight?box.bottom+3:box.top-el.offsetHeight-3)+'px'
    el.querySelector<HTMLElement>('button:enabled,input:enabled,select:enabled')?.focus()
   }}
   onClick={e=>{if(!keep&&(e.target as Element).closest('button')){
     e.currentTarget.hidePopover()
     if(document.activeElement===document.body)button.current?.focus()
    }}}
   onKeyDown={e=>{
    if(e.key==='Escape'){e.preventDefault();e.currentTarget.hidePopover();button.current?.focus();return}
    if(!['ArrowDown','ArrowUp'].includes(e.key)||!(e.target instanceof HTMLButtonElement))return
    const choices=Array.from(e.currentTarget.querySelectorAll<HTMLButtonElement>('button:enabled'))
    e.preventDefault();choices[(choices.indexOf(e.target)+(e.key==='ArrowDown'?1:-1)+choices.length)%choices.length]?.focus()
   }}>{children}</div>
 </>
}

const paths={
 home:'M3 10 12 3 21 10V21H15V14H9V21H3Z',
 editor:'M9 6 3 12 9 18 M15 6 21 12 15 18 M14 3 10 21',
 logs:'M5 3H19V21H5Z M9 8H15 M9 12H15 M9 16H13',
 monitor:'M2 13H7L10 4 14 20 17 10 19 13H22',
 notices:'M4 17H20L18 14V9A6 6 0 0 0 6 9V14Z M10 20Q12 23 14 20',
 settings:'M3 7H8 M12 7H21 M3 17H13 M17 17H21 M12 7A2 2 0 1 1 8 7A2 2 0 1 1 12 7 M17 17A2 2 0 1 1 13 17A2 2 0 1 1 17 17',
 disconnect:'M12 3V12 M6 6A9 9 0 1 0 18 6'
}
export function RailItem({kind,label,run,current,disabled}:{kind:keyof typeof paths,label:string,run:()=>void,current?:boolean,disabled?:boolean}){
 return <button aria-label={label} title={label} disabled={disabled} onClick={run} aria-current={current?'page':undefined}>
 <svg viewBox="0 0 24 24" width="21" height="21" fill="none" stroke="currentColor" strokeWidth="1.7" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><path d={paths[kind]}/></svg>
 <span>{label}</span>{kind==='notices'&&label.includes(' · ')&&<b aria-hidden="true" className="unreadDot">{label.split(' · ').at(-1)}</b>}</button>
}
