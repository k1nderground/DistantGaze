import {useEffect,useId,useRef,useState,type RefObject} from 'react'
export type PaletteAction={id:string,label:string,group:string,run:()=>void,disabled?:string,hint?:string}
import {allowsPaletteShortcut,dismissPalette} from './paletteScope.ts'
export function Palette({actions,lang,active,owner}:{actions:PaletteAction[],lang:'ru'|'en',active:boolean,owner:RefObject<HTMLDivElement|null>}){
 const l=(ru:string,en:string)=>lang==='ru'?ru:en
 const [open,setOpen]=useState(false),[query,setQuery]=useState(''),[cursor,setCursor]=useState(0)
 const dialog=useRef<HTMLDialogElement>(null),input=useRef<HTMLInputElement>(null),opener=useRef<HTMLElement|null>(null),id=useId()
 const latest=useRef({active,open});latest.current={active,open}
 const visible=()=>latest.current.active&&!!owner.current&&!owner.current.closest('[hidden]')
 function show(){if(!visible()||latest.current.open||document.querySelector('dialog[open]'))return;opener.current=document.activeElement instanceof HTMLElement?document.activeElement:null;setQuery('');setCursor(0);setOpen(true)}
 function close(focus=true){
  const previous=opener.current
  opener.current=null
  dialog.current?.close()
  setOpen(false)
  // Restore before running any command, which may move focus itself.
  if(focus&&previous?.isConnected&&!previous.closest('[hidden]'))previous.focus({preventScroll:true})
 }
 useEffect(()=>{
  const listener=(e:KeyboardEvent)=>{if(!e.repeat&&visible()&&!latest.current.open&&allowsPaletteShortcut(e,e.target instanceof Element?e.target:null)&&!document.querySelector('dialog[open]')){e.preventDefault();show()}}
  document.addEventListener('keydown',listener);return()=>document.removeEventListener('keydown',listener)
 },[])
 useEffect(()=>{if(!active&&open)close(false)},[active,open])
 useEffect(()=>{if(!open)return;dialog.current?.showModal();input.current?.focus();return()=>dialog.current?.close()},[open])
 const words=query.trim().toLocaleLowerCase().split(/\s+/).filter(Boolean)
 const items=actions.filter(a=>words.every(w=>`${a.label} ${a.group} ${a.hint??''}`.toLocaleLowerCase().includes(w)))
 const index=Math.min(cursor,Math.max(0,items.length-1))
 function choose(a:PaletteAction){if(a.disabled||!visible())return;close();a.run()}
 return <><button type="button" title="Ctrl/⌘ + Shift + P" aria-label={l('Палитра команд','Command palette')} onClick={show}>⌘ {l('Команды','Commands')}</button>
 <dialog ref={dialog} className="commandPalette" aria-labelledby={id} onKeyDownCapture={e=>{
  if(!dismissPalette(e.nativeEvent))return
  // Handle Escape before a populated search input clears its value.
  e.preventDefault()
  e.stopPropagation()
  if(!e.repeat)close()
 }} onCancel={e=>{e.preventDefault();close()}}>
  <div className="paletteHead"><h2 id={id}>{l('Палитра команд','Command palette')}</h2><button aria-label={l('Закрыть','Close')} onClick={()=>close()}>×</button></div>
  <input ref={input} type="search" role="combobox" aria-expanded={open} aria-controls={id+'-list'} aria-activedescendant={items[index]?id+'-'+items[index].id:undefined} value={query} aria-label={l('Поиск команд','Search commands')} placeholder={l('Название или действие…','Name or action…')} onChange={e=>{setQuery(e.target.value);setCursor(0)}} onKeyDown={e=>{if(e.key==='ArrowDown'||e.key==='ArrowUp'){e.preventDefault();const n=Math.max(0,Math.min(items.length-1,index+(e.key==='ArrowDown'?1:-1)));setCursor(n);dialog.current?.querySelector(`[data-palette-index="${n}"]`)?.scrollIntoView({block:'nearest'})}else if(e.key==='Enter'){e.preventDefault();if(items[index])choose(items[index])}}}/>
  <div className="paletteList" role="listbox" id={id+'-list'} aria-label={l('Доступные команды','Available commands')}>{items.length===0?<p>{l('Ничего не найдено','No commands found')}</p>:items.map((a,i)=><button type="button" key={a.id} role="option" tabIndex={-1} aria-selected={index===i} id={id+'-'+a.id} data-action={a.id} data-palette-index={i} className={index===i?'paletteSelected':''} aria-disabled={!!a.disabled} onMouseEnter={()=>setCursor(i)} onClick={()=>choose(a)}><span><small>{a.group}</small><strong>{a.label}</strong>{a.disabled&&<small>{a.disabled}</small>}</span>{a.hint&&<kbd>{a.hint}</kbd>}</button>)}</div>
  <small className="paletteHelp">↑ ↓ · Enter · Esc · {l('Действия относятся к текущему подключению.','Actions apply to the current connection.')}</small>
 </dialog></>
}
