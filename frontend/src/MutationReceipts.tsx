import {useEffect,useRef,useState} from 'react'
import {api} from './api.ts'
import type {Remote,MutationReceipt} from './generated.ts'

export function MutationReceipts({remote,active,lang}:{remote:Remote,active:boolean,lang:'ru'|'en'}){
 const [rows,setRows]=useState<MutationReceipt[]>([]),[error,setError]=useState(false),[warning,setWarning]=useState(false)
 const scope=remote.sid+':'+remote.generation+':'+remote.fingerprint
 const live=active&&remote.state==='ready'&&!remote.stale
 const observed=useRef(''),current=useRef(scope);current.current=scope
 const l=(ru:string,en:string)=>lang==='ru'?ru:en
 useEffect(()=>{
  let stopped=false,timer=0
  setRows([]);setError(false);setWarning(false);observed.current=''
  if(!live)return
  async function poll(){
   try{
    const result=await api.receipts(remote.sid)
    if(!stopped&&current.current===scope){observed.current=scope;setRows(result.items);setWarning(result.warning);setError(false)}
   }catch{if(!stopped&&current.current===scope){setRows([]);setError(true)}}
   if(!stopped)timer=window.setTimeout(poll,1200)
  }
  void poll()
  return ()=>{stopped=true;clearTimeout(timer)}
 },[scope,live])
 async function dismiss(id:string){
  try{
   await api.dismissReceipt(remote.sid,{generation:remote.generation,receipt:id})
   if(current.current===scope)setRows(old=>old.filter(row=>row.id!==id))
  }catch{if(current.current===scope)setError(true)}
 }
 if(!live)return null
 if(error)return <small role="status">{l('Не удалось проверить результаты операций.','Could not check operation outcomes.')}</small>
 if(observed.current!==scope||!rows.length&&!warning)return null
 const label=(v:MutationReceipt['result'])=>({running:l('Выполняется','Pending'),succeeded:l('Успех','Succeeded'),failed:l('Ошибка','Failed'),unknown:l('Результат не подтверждён','Outcome unconfirmed')})[v]
 return <details className="mutationReceipt gitNotice">
 <summary>{l('Результаты операций','Operation outcomes')} · {rows.length} {rows.filter(r=>r.result==='unknown').length>0&&' · '+l('Неизвестных: ','Unknown: ')+rows.filter(r=>r.result==='unknown').length} {rows[0]&&' · '+rows[0].module+' '+rows[0].action+': '+label(rows[0].result)} {warning&&' · '+l('Не удалось сохранить результат','Receipt not saved')}</summary>
 {warning&&<div role="alert">{l('Не удалось завершить запись результата. Проверьте фактическое состояние; не повторяйте операцию автоматически.','Could not finalize record. Verify actual state; do not retry automatically.')}</div>}
 {rows.map(row=><div key={row.id} role={row.result==='unknown'?'alert':'status'}><strong>{label(row.result)}</strong> · {row.module} · {row.action} · #{row.generation} · <time>{new Date(row.createdAt).toLocaleTimeString(lang)}</time>
 {row.result==='unknown'&&' · '+l('Проверьте перед повтором.','Verify before retrying.')}
 {row.result!=='running'&&<button onClick={()=>void dismiss(row.id)}>{l('Прочитано','Dismiss')}</button>}</div>)}
 </details>
}
