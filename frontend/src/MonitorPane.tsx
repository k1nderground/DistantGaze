import {useEffect,useRef,useState} from 'react'
import type {MonitorSample,Remote} from './generated.ts'
import {run} from './files.ts'
import './extras.css'

type Props={remote:Remote,lang:'ru'|'en',show:boolean,active:boolean}
export function metricBytes(value:string|null|undefined,lang:'ru'|'en'){
 if(value==null)return '—'
 try{let n=BigInt(value),base=1n,i=0;const units=['B','KiB','MiB','GiB','TiB','PiB'];while(i<units.length-1&&n>=base*1024n){base*=1024n;i++};const rounded=Number(n*10n/base)/10;return rounded.toLocaleString(lang,{maximumFractionDigits:1})+' '+units[i]}catch{return '—'}
}
function speed(v:number|null,lang:'ru'|'en'){if(v===null||!Number.isFinite(v)||v<0)return '—';return metricBytes(String(Math.round(v)),lang)+'/s'}
function memoryPercent(s:MonitorSample){const total=Number(s.memory.total),used=Number(s.memory.used);return s.memory.total===null||s.memory.used===null||!total?null:used*100/total}
function Spark({values,max,label}:{values:(number|null)[],max:number,label:string}){
 const lines:string[][]=[];let current:string[]=[];for(let i=0;i<values.length;i++){const value=values[i];if(value===null||!Number.isFinite(value)){if(current.length)lines.push(current);current=[];continue};current.push(`${i*240/Math.max(1,values.length-1)},${48-Math.max(0,Math.min(max,value))*48/Math.max(1,max)}`)}if(current.length)lines.push(current)
 return <svg className="monitorSpark" viewBox="0 0 240 48" preserveAspectRatio="none" role="img" aria-label={label}><path d="M0 24H240 M0 47H240" className="monitorGridline"/>{lines.map((p,i)=>p.length>1?<polyline key={i} points={p.join(' ')} className="monitorTrace"/>:<circle key={i} cx={p[0].split(',')[0]} cy={p[0].split(',')[1]} r="1.7" className="monitorDot"/>)}</svg>
}
export function MonitorPane({remote,lang,show,active}:Props){
 const l=(ru:string,en:string)=>lang==='ru'?ru:en
 const [samples,setSamples]=useState<MonitorSample[]>([]),[error,setError]=useState(''),[revision,refresh]=useState(0)
 const [pending,setPending]=useState(false),[now,setNow]=useState(Date.now())
 const identity=remote.sid+'\0'+remote.generation,previous=useRef(identity)
 const ready=!remote.stale&&['ready','readyLimited'].includes(remote.state)
 useEffect(()=>{if(previous.current!==identity){previous.current=identity;setSamples([]);setError('')}},[identity])
 useEffect(()=>{
  if(!show||!active||!ready)return
  const abort=new AbortController();let timer=0,failures=0
  async function poll(){setPending(true);try{const sample=await run<MonitorSample>(remote,{action:'monitor'},{signal:abort.signal});if(abort.signal.aborted)return;setSamples(old=>(old.at(-1)?.sampledAt===sample.sampledAt?old:[...old,sample]).slice(-300));setError('');failures=0}catch(e){if(!abort.signal.aborted){setError((e as Error).message);failures++}}finally{if(!abort.signal.aborted){setPending(false);setNow(Date.now());timer=window.setTimeout(poll,document.hidden?20000:Math.min(30000,3000*2**Math.min(3,failures)))}}}
  void poll();const tick=window.setInterval(()=>setNow(Date.now()),1000)
  return ()=>{abort.abort();clearTimeout(timer);clearInterval(tick);setPending(false)}
 },[show,active,ready,identity,revision])
 const scoped=previous.current===identity?samples:[],s=scoped.at(-1),stale=!ready||!!error||!!s&&now-Date.parse(s.sampledAt)>10000
 const reason=(r:string)=>({FIRST_SAMPLE:l('Нужны два замера','Two samples needed'),COUNTER_RESET:l('Счётчик сброшен','Counter reset'),NO_INTERVAL:l('Нет интервала','No sample interval'),MEMAVAILABLE_UNAVAILABLE:l('MemAvailable не доступен','MemAvailable unavailable'),STATVFS_UNAVAILABLE:l('SFTP statvfs не поддерживается','SFTP statvfs unsupported'),DENIED:l('Доступ не подтверждён','Access not verified'),UNAVAILABLE:l('Нет данных','Unavailable')} as Record<string,string>)[r]||r
 const percent=(v:number|null)=>v===null?'—':v.toLocaleString(lang,{maximumFractionDigits:1})+' %'
 const uptime=(v:number|null)=>v===null?'—':`${Math.floor(v/86400)} ${l('д','d')} ${Math.floor(v%86400/3600)} ${l('ч','h')} ${Math.floor(v%3600/60)} ${l('м','min')}`
 const aggregate=(sample:MonitorSample)=>{const rates=sample.network.map(n=>n.rxRate===null||n.txRate===null?null:n.rxRate+n.txRate);return rates.length&&rates.every(r=>r!==null)?rates.reduce<number>((sum,r)=>sum+(r??0),0):null}
 const networkValues=scoped.map(aggregate),networkMax=Math.max(1,...networkValues.filter((v):v is number=>v!==null))
 return <div className="extrasPane" hidden={!show}>
  <div className="bar extrasHead"><strong>{l('Монитор сервера','Server monitor')}</strong><span role="status">{stale?l('Устарело / нет связи','Stale / offline'):pending?l('Замер','Sampling'):l('Актуально','Live')}</span><button disabled={!ready||pending} onClick={()=>refresh(n=>n+1)}>↻ {l('Обновить','Refresh')}</button></div>
  {s&&<small className="extrasHint">{l('Источник','Source')}: {s.source} · {new Date(s.sampledAt).toLocaleString(lang)} · {scoped.length}/300</small>}
  {error&&<div role="alert" className="extrasHint">{l('Замер недоступен','Sample unavailable')}: {error}</div>}
  {!s?<p className="extrasHint">{pending?l('Получаем измерения сервера…','Reading server metrics…'):l('Нет доступных измерений.','No available samples.')}</p>:<>
   <div className="monitorCards">
    <div><small>CPU</small><strong>{percent(s.cpu)}</strong><Spark values={scoped.map(v=>v.cpu)} max={100} label={'CPU '+percent(s.cpu)}/>{s.cpuReason&&<small>{reason(s.cpuReason)}</small>}</div>
    <div><small>RAM</small><strong>{percent(memoryPercent(s))}</strong><Spark values={scoped.map(memoryPercent)} max={100} label={'RAM '+percent(memoryPercent(s))}/><small>{metricBytes(s.memory.used,lang)} / {metricBytes(s.memory.total,lang)} · {l('Доступно','Available')} {metricBytes(s.memory.available,lang)}</small>{s.memory.reason&&<small>{reason(s.memory.reason)}</small>}</div>
    <div><small>{l('Сеть · RX + TX','Network · RX + TX')}</small><strong>{speed(aggregate(s),lang)}</strong><Spark values={networkValues} max={networkMax} label={l('Общий сетевой трафик','Aggregate network rate')+' '+speed(aggregate(s),lang)}/><small>{l('Шкала','Scale')} {speed(networkMax,lang)}</small></div>
    <div><small>{l('Время работы','Uptime')}</small><strong>{uptime(s.uptime)}</strong>{s.uptimeReason&&<small>{reason(s.uptimeReason)}</small>}<small>{l('Температура','Temperature')}</small>{s.temperatures.length?s.temperatures.map(v=><span key={v.sensor}>{v.sensor}: {v.celsius.toLocaleString(lang,{maximumFractionDigits:1})} °C</span>):<small>— · {reason(s.temperatureReason)}</small>}</div>
   </div>
   <h3>{l('Файловые системы','Filesystems')}</h3>{s.diskReason&&<small className="extrasHint">{reason(s.diskReason)}</small>}
   <small className="extrasHint">{l('Показаны только локальные файловые системы; доступ через одни лишь группы/ACL консервативно не предполагается.','Local filesystems only; group-only/ACL access is conservatively not assumed.')}</small>
   <div className="extrasTableScroll"><table className="extrasTable"><thead><tr><th>{l('Точка / тип','Mount / type')}</th><th>{l('Занято','Used')}</th><th>{l('Всего','Total')}</th><th>{l('Доступно','Available')}</th></tr></thead><tbody>{s.disks.map(d=><tr key={d.mount}><td title={d.mount}>{d.mount}<small>{d.fs}{d.reason?' · '+reason(d.reason):''}</small></td><td>{metricBytes(d.used,lang)}</td><td>{metricBytes(d.total,lang)}</td><td>{metricBytes(d.available,lang)}</td></tr>)}</tbody></table></div>
   <h3>{l('Сетевые интерфейсы','Network interfaces')}</h3>{s.networkReason&&<small className="extrasHint">{reason(s.networkReason)}</small>}
   <div className="extrasTableScroll"><table className="extrasTable"><thead><tr><th>{l('Интерфейс','Interface')}</th><th>RX</th><th>TX</th><th>RX/s</th><th>TX/s</th></tr></thead><tbody>{s.network.map(n=><tr key={n.name}><td>{n.name}{n.reason&&<small>{reason(n.reason)}</small>}</td><td title={n.rx+' B'}>{metricBytes(n.rx,lang)}</td><td title={n.tx+' B'}>{metricBytes(n.tx,lang)}</td><td>{speed(n.rxRate,lang)}</td><td>{speed(n.txRate,lang)}</td></tr>)}</tbody></table></div>
  </>}
 </div>
}
