import {useEffect,useRef,useState} from 'react'
import {api} from './api.ts'
import type {Remote,MutationReceipt} from './generated.ts'

// Human labels for the server-validated action enums. Unknown future values stay generic.
const actions:Record<string,Record<string,[string,string]>>={
 git:{
  "init":["Инициализация","Initialize repository"],
  "clone":["Клонирование","Clone repository"],
  "stage":["Добавление в индекс","Stage"],
  "unstage":["Убрать из индекса","Unstage"],
  "applyHunk":["Применить фрагмент","Apply hunk"],
  "commit":["Коммит","Commit"],
  "amend":["Изменить коммит","Amend commit"],
  "checkout":["Переключение ветки","Checkout"],
  "createBranch":["Создать ветку","Create branch"],
  "renameBranch":["Переименовать ветку","Rename branch"],
  "deleteBranch":["Удалить ветку","Delete branch"],
  "stashCreate":["Сохранить в stash","Create stash"],
  "stashApply":["Применить stash","Apply stash"],
  "stashPop":["Извлечь stash","Pop stash"],
  "stashDrop":["Удалить stash","Drop stash"],
  "tagCreate":["Создать тег","Create tag"],
  "tagDelete":["Удалить тег","Delete tag"],
  "tagPush":["Отправить тег","Push tag"],
  "remoteAdd":["Добавить удалённый репозиторий","Add remote"],
  "remoteEdit":["Изменить удалённый репозиторий","Edit remote"],
  "remoteRemove":["Удалить удалённый репозиторий","Remove remote"],
  "fetch":["Получить изменения","Fetch"],
  "pull":["Объединить изменения","Pull"],
  "push":["Отправить изменения","Push"],
  "merge":["Слияние","Merge"],
  "rebase":["Перебазирование","Rebase"],
  "cherryPick":["Перенос коммита","Cherry-pick"],
  "revert":["Отменить коммит","Revert commit"],
  "reset":["Сброс","Reset"],
  "restorePath":["Восстановить файл","Restore file"],
  "resolveConflict":["Разрешить конфликт","Resolve conflict"],
  "continue":["Продолжить операцию","Continue operation"],
  "abort":["Прервать операцию","Abort operation"],
 },
 docker:{
  "recover":["Восстановить","Recover"],
  "create":["Создать контейнер","Create container"],
  "recreate":["Пересоздать контейнер","Recreate container"],
  "start":["Запустить контейнер","Start container"],
  "stop":["Остановить контейнер","Stop container"],
  "restart":["Перезапустить контейнер","Restart container"],
  "remove":["Удалить контейнер","Remove container"],
  "update":["Обновить контейнер","Update container"],
  "build":["Собрать образ","Build image"],
  "pull":["Загрузить образ","Pull image"],
  "tag":["Добавить тег","Tag image"],
  "image-remove":["Удалить образ","Remove image"],
  "volume-create":["Создать том","Create volume"],
  "volume-remove":["Удалить том","Remove volume"],
  "network-create":["Создать сеть","Create network"],
  "network-remove":["Удалить сеть","Remove network"],
  "connect":["Подключить к сети","Connect network"],
  "disconnect":["Отключить от сети","Disconnect network"],
  "compose-build":["Compose: собрать","Compose build"],
  "compose-pull":["Compose: загрузить образы","Compose pull"],
  "compose-start":["Compose: запустить","Compose start"],
  "compose-stop":["Compose: остановить","Compose stop"],
  "compose-restart":["Compose: перезапустить","Compose restart"],
  "compose-up":["Compose: поднять","Compose up"],
  "compose-down":["Compose: остановить и удалить","Compose down"],
  "compose-orphans":["Compose: удалить лишние контейнеры","Compose remove orphans"],
  "compose-volumes":["Compose: удалить тома","Compose remove volumes"],
 },
 github:{
  "publish":["Опубликовать репозиторий","Publish repository"],
  "pull-create":["Создать pull request","Create pull request"],
 },
}
const actionLabel=(row:MutationReceipt,lang:'ru'|'en')=>actions[row.module]?.[row.action]?.[lang==='ru'?0:1]??(lang==='ru'?'Операция':'Operation')
const moduleLabel=(m:MutationReceipt['module'])=>({git:'Git',docker:'Docker',github:'GitHub'})[m]

export function MutationReceipts({remote,active,lang}:{remote:Remote,active:boolean,lang:'ru'|'en'}){
 const [rows,setRows]=useState<MutationReceipt[]>([]),[error,setError]=useState(false),[warning,setWarning]=useState(false)
 const scope=remote.sid+':'+remote.generation+':'+remote.fingerprint
 const live=remote.identityVerified&&active&&remote.state==='ready'&&!remote.stale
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
 <summary>{l('Результаты операций','Operation outcomes')} · {rows.length} {rows.filter(r=>r.result==='unknown').length>0&&' · '+l('Неизвестных: ','Unknown: ')+rows.filter(r=>r.result==='unknown').length} {rows[0]&&' · '+moduleLabel(rows[0].module)+' · '+actionLabel(rows[0],lang)+': '+label(rows[0].result)} {warning&&' · '+l('Не удалось сохранить результат','Receipt not saved')}</summary>
 {warning&&<div role="alert">{l('Не удалось завершить запись результата. Проверьте фактическое состояние; не повторяйте операцию автоматически.','Could not finalize record. Verify actual state; do not retry automatically.')}</div>}
 {rows.map(row=><div key={row.id} role={row.result==='unknown'?'alert':'status'}><strong>{label(row.result)}</strong> · {moduleLabel(row.module)} · {actionLabel(row,lang)} · #{row.generation} · <time>{new Date(row.createdAt).toLocaleTimeString(lang)}</time>
 {row.result==='unknown'&&' · '+l('Проверьте перед повтором.','Verify before retrying.')}
 {row.result!=='running'&&<button onClick={()=>void dismiss(row.id)}>{l('Прочитано','Dismiss')}</button>}</div>)}
 </details>
}
