import {useEffect,useId,useRef,useState} from 'react'
import type {Profile,Remote,TunnelInfo,TunnelList,TunnelRequest} from './generated.ts'
import {run} from './files.ts'
import {metricBytes} from './MonitorPane.tsx'
import './extras.css'

type Props={remote:Remote,profile:Profile,lang:'ru'|'en',show:boolean,active:boolean}
type Pending={sid:string,generation:number,request:TunnelRequest}
export function TunnelsPane({remote,profile,lang,show,active}:Props){
 const l=(ru:string,en:string)=>lang==='ru'?ru:en
 const [items,setItems]=useState<TunnelInfo[]>([]),[host,setHost]=useState('127.0.0.1'),[port,setPort]=useState('8080'),[local,setLocal]=useState('0')
 const [error,setError]=useState(''),[busy,setBusy]=useState(false),[revision,refresh]=useState(0),[pending,setPending]=useState<Pending>()
 const dialog=useRef<HTMLDialogElement>(null),dialogID=useId(),opener=useRef<HTMLElement|null>(null)
 const ready=!remote.stale&&['ready','readyLimited'].includes(remote.state),identity=remote.sid+'\0'+remote.generation
 const previous=useRef(identity),latest=useRef({remote,ready,show});latest.current={remote,ready,show}
 const scoped=ready&&previous.current===identity?items:[]
 const valid=!!host.trim()&&/^\d+$/.test(port)&&+port>=1&&+port<=65535&&/^\d+$/.test(local)&&+local<=65535
 const err=(e:string)=>({TUNNEL_PORT_IN_USE:l('Локальный порт занят. Выберите другой или 0.','Local port is occupied. Choose another or 0.'),TUNNEL_BIND_FAILED:l('Не удалось открыть локальный порт.','Unable to bind local port.'),TUNNEL_REMOTE_REJECTED:l('Сервер отклонил подключение к удалённой цели.','Server rejected the connection to the remote target.'),TUNNEL_REMOTE_TIMEOUT:l('Удалённая цель не ответила вовремя.','Remote target did not respond in time.'),TUNNEL_CONNECTION_LIMIT:l('Достигнут лимит активных подключений.','Active connection limit reached.'),DENIED:l('Нет разрешения для этой сессии.','Not authorized for this session.'),INVALID:l('Некорректный адрес или порт.','Invalid host or port.'),LIMIT:l('Достигнут лимит туннелей.','Tunnel limit reached.'),DISCONNECTED:l('SSH отключён, локальные порты закрыты.','SSH disconnected; local ports closed.')} as Record<string,string>)[e]||e
 useEffect(()=>{if(previous.current!==identity){previous.current=identity;setItems([]);setError('');setPending(undefined)}},[identity])
 useEffect(()=>{if(!ready){setItems([]);setPending(undefined)}},[ready])
 useEffect(()=>{
  if(!show||!active||!ready||busy)return
  const abort=new AbortController();let timer=0
  async function poll(){try{const v=await run<TunnelList>(remote,{action:'tunnel',tunnel:{op:'list'}},{signal:abort.signal});if(!abort.signal.aborted)setItems(v.items)}catch(e){if(!abort.signal.aborted)setError((e as Error).message)}finally{if(!abort.signal.aborted)timer=window.setTimeout(poll,document.hidden?15000:2500)}}
  void poll();return ()=>{abort.abort();clearTimeout(timer)}
 },[show,active,ready,identity,busy,revision])
 useEffect(()=>{if(!pending||!show)return;const d=dialog.current;if(d&&!d.open)d.showModal();return ()=>{if(d?.open)d.close()}},[pending,show])
 function dismiss(){dialog.current?.close();setPending(undefined);requestAnimationFrame(()=>opener.current?.isConnected&&opener.current.focus())}
 async function act(req:TunnelRequest){if(!ready||busy)return;const generation=remote.generation,sid=remote.sid;setBusy(true);setError('');try{const v=await run<TunnelList>(remote,{action:'tunnel',tunnel:req});if(latest.current.remote.sid===sid&&latest.current.remote.generation===generation&&latest.current.ready)setItems(v.items)}catch(e){setError((e as Error).message)}finally{setBusy(false)}}
 function preview(){if(!ready||!valid||busy)return;opener.current=document.activeElement instanceof HTMLElement?document.activeElement:null;setPending({sid:remote.sid,generation:remote.generation,request:{op:'start',host:host.trim(),port:+port,localPort:+local,confirm:true}})}
 function confirm(){const p=pending;dismiss();if(p&&latest.current.ready&&p.sid===latest.current.remote.sid&&p.generation===latest.current.remote.generation)void act(p.request);else setError('DISCONNECTED')}
 return <div className="extrasPane" hidden={!show}>
  <div className="bar extrasHead"><strong>{l('Локальные SSH-туннели','Local SSH tunnels')}</strong><span>{profile.username}@{profile.host}</span><button disabled={!ready||busy} onClick={()=>{setError('');refresh(n=>n+1)}}>↻ {l('Обновить','Refresh')}</button></div>
  <p className="extrasHint">{l('Слушатель доступен только на 127.0.0.1, но любой локальный процесс может подключиться к нему. Используйте аутентификацию самого сервиса. DistantGaze не передаёт свои данные входа и не открывает ссылки автоматически.','The listener is IPv4 loopback only, but any local process may connect. Use the forwarded service’s own authentication. DistantGaze does not inject credentials or open links automatically.')}</p>
  {!ready&&<p role="status" className="extrasHint">{err('DISCONNECTED')}</p>}{error&&<p role="alert" className="extrasHint">{err(error)}</p>}
  <fieldset className="tunnelInputs" disabled={!ready||busy}><legend>{l('Новый туннель','New tunnel')}</legend>
   <label>{l('Хост со стороны SSH-сервера','Host from SSH server')}<input value={host} onChange={e=>setHost(e.target.value)} maxLength={253} placeholder="127.0.0.1 / ::1 / host"/></label>
   <label>{l('Удалённый порт','Remote port')}<input inputMode="numeric" value={port} onChange={e=>setPort(e.target.value)} maxLength={5}/></label>
   <label>{l('Локальный порт (0 = авто)','Local port (0 = auto)')}<input inputMode="numeric" value={local} onChange={e=>setLocal(e.target.value)} maxLength={5}/></label>
   <button disabled={!valid||scoped.length>=8} onClick={preview}>＋ {l('Создать','Create')}</button>
  </fieldset>
  {scoped.map(t=><div key={t.id} className="tunnelItem"><strong>{t.host.includes(':')?'['+t.host+']':t.host}:{t.port}</strong><span> ← {t.bind}:{t.localPort}</span><small>{t.listening?l('Слушает','Listening'):l('Закрыт','Closed')} · {t.active} {l('активно','active')} · {t.connections} {l('всего','connections')} · ↑ {metricBytes(t.tx,lang)} ↓ {metricBytes(t.rx,lang)}</small>{t.problem&&<small role="alert">{err(t.problem)}</small>}
   <div className="bar">{t.listening&&<><a href={'http://localhost:'+t.localPort+'/'} target="_blank" rel="noreferrer noopener">HTTP ↗</a><a href={'https://localhost:'+t.localPort+'/'} target="_blank" rel="noreferrer noopener">HTTPS ↗</a></>}<button disabled={busy||!ready} onClick={()=>void act({op:'stop',id:t.id,confirm:true})}>{t.listening?l('Остановить','Stop'):l('Убрать','Dismiss')}</button></div>
  </div>)}
  {!scoped.length&&<p className="extrasHint">{l('Нет локальных подключений.','No local forwards.')}</p>}
  <small className="extrasHint">{l('Открывайте веб-сервис только по ссылке localhost. Не подставляйте 127.0.0.1 в этом браузере: cookies Core привязаны к хосту, а не к порту. Cookies других localhost-сервисов регулирует браузер. Остановка закрывает локальные соединения; удалённый сервис не останавливается.','Use only the localhost web links. Do not substitute 127.0.0.1 in this browser: Core cookies are host-scoped, not port-scoped. Other localhost cookies are browser-managed. Stop closes local connections; it does not stop the remote service.')}</small>
  <dialog ref={dialog} className="browserDialog" aria-labelledby={dialogID} onCancel={e=>{e.preventDefault();dismiss()}}>{pending&&<div><h2 id={dialogID}>{l('Открыть локальный порт?','Open local port?')}</h2><p>{profile.username}@{profile.host} → {pending.request.host}:{pending.request.port}</p><p>127.0.0.1:{pending.request.localPort||l('авто','auto')}</p><p>{l('Любое локальное приложение сможет подключиться к этой цели до остановки туннеля.','Any local application can connect to this target until the tunnel is stopped.')}</p><div className="bar"><button onClick={dismiss}>{l('Отмена','Cancel')}</button><button onClick={confirm}>{l('Создать туннель','Create tunnel')}</button></div></div>}</dialog>
 </div>
}
