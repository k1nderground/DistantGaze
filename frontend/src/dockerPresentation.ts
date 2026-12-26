export function shortIdentifier(id:string){
 const digest=id.match(/^(.*@sha256:|sha256:)?([a-f0-9]{64})$/i)
 if(digest)return (digest[1]??"")+digest[2].slice(0,12)+"…"
 return id.length>24?id.slice(0,24)+"…":id
}
export function bytes(n:number,lang:string){
 const scale=Math.min(5,Math.max(0,Math.floor(Math.log2(Math.max(1,n))/10)))
 return (n/1024**scale).toLocaleString(lang,{maximumFractionDigits:2})+' '+['B','KiB','MiB','GiB','TiB','PiB'][scale]
}
export function filterLogs(text:string,query:string){
 if(!query)return text
 const needle=query.toLowerCase()
 return text.split('\n').filter(line=>line.toLowerCase().includes(needle)).join('\n')
}
export function fields(value:unknown,lang:string,key=''):Array<[string,string]>{
 if(value!==null&&typeof value==='object')return Object.entries(value).flatMap(([k,v])=>fields(v,lang,[key,k].filter(Boolean).join(' · ')))
 const ru=lang==='ru'
 const labels:Record<string,string>={'RAM limit B':'Лимит памяти','RAM B':'Память','Block read B':'Чтение','Block write B':'Запись','RX B':'Получено','TX B':'Отправлено',Name:'Имя',Image:'Образ',User:'Пользователь',NetworkMode:'Сеть',Privileged:'Привилегии',Memory:'Память',RestartPolicy:'Перезапуск',Destination:'Назначение',Mounts:'Подключения',WorkingDir:'Рабочая папка',Config:'Конфигурация',Type:'Тип'}
 const label=key.split(' · ').map(k=>ru?labels[k]??k:k.replace(/ B$/,'')).join(' · ')
 const formatted=value==null||value===''?'—':typeof value==='number'?(/ B$|Memory$/.test(key)?bytes(value,lang):value.toLocaleString(lang,{maximumFractionDigits:2})):typeof value==='boolean'?(value?(ru?'Да':'Yes'):(ru?'Нет':'No')):String(value)
 return [[label,formatted]]
}
