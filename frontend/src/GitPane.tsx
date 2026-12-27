import {clearDraft,saveDraft,type CommitDraft} from './gitDrafts.ts'
import {Icon} from './Icon.tsx'
import {useTabList} from './tabList.ts'
import {Operation} from './operation.ts'
import {useContext} from 'react'
import {WorkMenu} from './WorkMenu.tsx'
import {adaptive} from './sync.ts'
import {useEffect,useMemo,useRef,useState} from 'react'
import type {Remote,GitRepo,GitStatus,GitDiscovery,GitEntry,GitDiff,GitHistory,GitCommit,GitReferences,GitRequest,GitActionResult,GitConflict,GitRef} from './generated.ts'
import {run,join} from './files.ts'
import {gitGraph} from './gitGraph.ts'
import {GitHubPane} from './GitHubPane.tsx'
import {beginGitRead,currentGit,publishGit,publishGitAction,subscribeGit} from './gitStore.ts'
import './git.css'

type Op=NonNullable<GitRequest['operation']>
type Props={remote:Remote,path:string,lang:'ru'|'en',show:boolean,active:boolean,pinned:string,onPin:(p:string)=>void,edit:(p:string)=>void}
const name=(p:string)=>p.split('/').at(-1)??p
const short=(sha:string)=>sha.slice(0,8)
const label=(lang:'ru'|'en',ru:string,en:string)=>lang==='ru'?ru:en
const local=(r:GitRef)=>r.name.startsWith('refs/heads/')
const branchName=(r:GitRef)=>r.name.replace(/^refs\/(heads|remotes|tags)\//,'')
const emptyRefs:GitReferences={refs:[],remotes:[],stashes:[],revision:''}
const tabs=['changes','history','graph','branches','stashes','remotes'] as const
const errorLabels:Record<string,[string,string]>={
 GIT_UNKNOWN:['Нет подтверждённого кода завершения Git. Проверьте результат перед повтором.','Git exit was not confirmed. Verify outcome before retrying.'],
 GIT_NOT_DISPATCHED:['Команда Git не была запущена.','Git command was not dispatched.'],
 RECEIPT_LIMIT:['Достигнут лимит неподтверждённых записей этого рабочего пространства. Просмотрите результаты операций.','Operation receipt limit for this workspace. Review and dismiss completed results.'],
 GIT_FAILED:['Git завершился с ошибкой. Проверьте состояние перед повтором.','Git exited with an error. Reconcile status before retrying.'],
 GIT_UNSAFE_CONFIG:['Небезопасный Git-фильтр или конфигурация транспорта. Операция не выполнена.','Unsafe Git filter or transport configuration. Operation not performed.'],
 GIT_IDENTITY_MISSING:['Настройте user.name и user.email в Git на сервере.','Configure Git user.name and user.email on the server.'],
 GIT_NESTED_UNKNOWN:['Состояние вложенных submodule не проверено. Откройте их отдельно; операция запрещена.','Nested submodule state is unverified. Open it separately; operation refused.'],
 CONFLICT:['Состояние изменилось. Обновите список перед повтором.','Repository changed. Refresh before retrying.'],
 DENIED:['Недостаточно прав или нет согласия.','Permission or consent missing.'],
 UNSAFE:['Небезопасный путь или параметры.','Unsafe path or parameters.'],
 LIMIT:['Ограничение объёма или времени.','Size or time limit.'],
 MISSING:['Git или репозиторий не найден.','Git or repository not found.'],
 UNSUPPORTED:['Эта операция недоступна для данного репозитория.','Operation not supported for this repository.'],
 INVALID:['Проверьте параметры.','Check parameters.'],
 DISCONNECTED:['Соединение потеряно. Проверьте результат перед повтором.','Disconnected. Reconcile before retrying.'],
 CANCELED:['Отменено. Не повторяйте, не проверив состояние.','Cancelled. Reconcile before retrying.']
}
function err(lang:'ru'|'en',e:unknown){const code=e instanceof Error?e.message:String(e);return errorLabels[code]?.[lang==='ru'?0:1]??code}
export function GitPane({remote,path,lang,show,active,pinned,onPin,edit}:Props){
 const acquire=useContext(Operation)
 const t=(ru:string,en:string)=>label(lang,ru,en)
 const [repos,setRepos]=useState<GitRepo[]>([])
 const [repo,setRepo]=useState<GitRepo>()
 const [status,setStatus]=useState<GitStatus>()
 const [verified,setVerified]=useState('')
 const [refs,setRefs]=useState<GitReferences>(emptyRefs)
 const [tab,setTab]=useState<typeof tabs[number]>('changes')
 const [warning,setWarning]=useState('')
 const [outcome,setOutcome]=useState('')
 const [busy,setBusy]=useState(false)
 const [discovering,setDiscovering]=useState(false)
 const [partial,setPartial]=useState(false)
 const [rootConsent,setRootConsent]=useState(false)
 const [picked,setPicked]=useState<GitEntry>()
 const [diff,setDiff]=useState<GitDiff>()
 const [diffMode,setDiffMode]=useState<'worktree'|'index'>('worktree')
 const [split,setSplit]=useState(false)
 const [drafts,setDrafts]=useState(()=>new Map<string,CommitDraft>())
 const [commits,setCommits]=useState<GitCommit[]>([])
 const [more,setMore]=useState(false)
 const [historyRevision,setHistoryRevision]=useState('')
 const [commit,setCommit]=useState<GitCommit>()
 const [commitParent,setCommitParent]=useState('')
 const [historyFilter,setHistoryFilter]=useState('')
 const [conflict,setConflict]=useState<{path:string,repoID:string,data:GitConflict}>()
 const action=useRef<AbortController|null>(null),read=useRef<AbortController|null>(null),diffRead=useRef<AbortController|null>(null),historyRead=useRef<AbortController|null>(null),conflictRead=useRef<AbortController|null>(null)
 const selection=useRef<{kind:'file'|'commit',id:string}|undefined>(undefined)
 const current=useRef({remote,repo,status,path,lang,show,active,pinned});current.current={remote,repo,status,path,lang,show,active,pinned}
 const ready=remote.state==='ready'&&!remote.stale
 const selectedPath=pinned||path
 const labels={changes:t('Изменения','Changes'),history:t('История','History'),graph:t('Граф','Graph'),branches:t('Ветки','Branches'),stashes:t('Стэши','Stashes'),remotes:t('Remotes / Теги','Remotes / tags')}
 const staged=status?.entries.filter(x=>x.kind!=='ignored'&&x.kind!=='untracked'&&x.index!=='.').length??0
 const scopeKey=repo?remote.sid+'\x00'+remote.generation+'\x00'+repo.id:''
 const submitted=drafts.get(scopeKey)
 const {message,description}=submitted??{message:'',description:''}
 function changeDraft(value:CommitDraft){setDrafts(old=>saveDraft(old,scopeKey,value))}
 const known=ready&&!discovering&&!!repo&&verified===scopeKey&&status?.repo.id===repo.id&&currentGit(remote,repo.id)===status
 const writable=known&&!busy&&!!status?.mutationReady&&!repo.bare
 const refsReady=writable&&refs.revision===status?.revision
 const matches=(target:GitRepo,r:Remote)=>!current.current.remote.stale&&current.current.remote.state==="ready"&&current.current.repo?.id===target.id&&current.current.remote.sid===r.sid&&current.current.remote.generation===r.generation
 function chooseRepo(next?:GitRepo){
  if(current.current.repo?.id!==next?.id){
   setVerified('');setStatus(undefined);setRefs(emptyRefs);setPicked(undefined);setDiff(undefined);setConflict(undefined);selection.current=undefined
   diffRead.current?.abort();historyRead.current?.abort();conflictRead.current?.abort()
  }
  setRepo(next)
 }
 function accept(state:GitStatus,r:Remote){
  if(current.current.repo?.id!==state.repo.id||current.current.remote.sid!==r.sid||current.current.remote.generation!==r.generation)return
  if(!matches(state.repo,r))return
  publishGit(r,state)
  setVerified(r.sid+'\x00'+r.generation+'\x00'+state.repo.id);setStatus(state);
 }
 async function discover(forceRoot=false){
  if(action.current||!ready||!selectedPath)return
  if(selectedPath==='/'&&!forceRoot&&!rootConsent){setRepos([]);chooseRepo(undefined);setWarning(t('Поиск от / требует отдельного согласия и ограничен.','Scanning / requires consent and is bounded.'));return}
  read.current?.abort();const ctrl=new AbortController();read.current=ctrl
  setDiscovering(true);setWarning('')
  try{
   const result=await run<GitDiscovery>(remote,{action:'git-discover',path:selectedPath,mode:forceRoot||rootConsent?'confirmed':''},{signal:ctrl.signal})
   if(ctrl.signal.aborted)return
   setRepos(result.items);setPartial(result.partial)
   chooseRepo(result.items.find(x=>x.id===current.current.repo?.id)??result.items[0])
   if(!result.items.length){setStatus(undefined);}
  }catch(e){if(!ctrl.signal.aborted){setWarning(err(lang,e));setRepos([]);chooseRepo(undefined);}}
  finally{if(read.current===ctrl){setDiscovering(false);read.current=null}}
 }
 async function refresh(target=repo,signal?:AbortSignal,quiet=false){
  if(!target||!ready)return
  const r=current.current.remote,read=beginGitRead(r,target.id)
  let accepted:GitStatus|undefined
  try{
   const state=await run<GitStatus>(r,{action:'git-status',path:target.root,git:{repo:target.id}},{signal})
   if(signal?.aborted||!read.current()||!matches(target,r))return
   accept(state,r);accepted=state;if(!quiet)setWarning('')
   if(!quiet||show){
    const data=await run<GitReferences>(r,{action:'git-refs',path:target.root,git:{repo:target.id,expected:state.revision}},{signal})
    if(!signal?.aborted&&matches(target,r)&&currentGit(r,target.id)===state&&data.revision===state.revision)setRefs(data)
   }
  }catch(e){if(!signal?.aborted&&matches(target,r)&&(read.current()||!!accepted&&accepted===currentGit(r,target.id))){setWarning(err(lang,e));setStatus(old=>old?{...old,mutationReady:false}:old)}}finally{read.finish()}
 }
 useEffect(()=>{
  if(busy||!ready||!active||!selectedPath)return

  void discover()
  return ()=>{read.current?.abort()}
 },[remote.sid,remote.generation,ready,active,selectedPath,busy])
 useEffect(()=>{
  setVerified('');setStatus(undefined);setRefs(emptyRefs);diffRead.current?.abort();historyRead.current?.abort();conflictRead.current?.abort();selection.current=undefined
  if(!repo||!ready)return
  setPicked(undefined);setDiff(undefined);setConflict(undefined);setCommits([]);setCommit(undefined);setWarning('')
  const unsubscribe=subscribeGit(remote,repo.id,st=>{if(matches(st.repo,remote)){setVerified(remote.sid+'\x00'+remote.generation+'\x00'+st.repo.id);setStatus(st)}},false)
  const ctrl=new AbortController()
  if(ready)void refresh(repo,ctrl.signal)
  return ()=>{ctrl.abort();unsubscribe()}
 },[repo?.id,remote.sid,remote.generation,ready])
 useEffect(()=>{
  if(!ready||!repo||!active)return
  return adaptive(remote,12000,async signal=>{if(!current.current.status?.repo.bare&&!action.current)await refresh(repo,signal,true)})
 },[repo?.id,ready,remote.generation,active])
 useEffect(()=>()=>{action.current?.abort();read.current?.abort();diffRead.current?.abort();historyRead.current?.abort();conflictRead.current?.abort()},[])
 async function mutate(operation:Op,params:GitRequest={},explicit?:string){
  if(action.current||busy||!ready)return
  const newRepo=operation==='init'||operation==='clone',target=repo
  if(!newRepo&&(!target||!writable||status?.repo.id!==target.id)){setWarning(t('Нет проверенной версии репозитория. Обновите состояние.','No verified repository revision. Refresh.'));return}
  const dest=newRepo?path:target!.root,r=remote
  const describe=(explicit??operation)+'\n'+dest+(params.path?'\n'+JSON.stringify(params.path):'')+'\n'+t('Git выполнится на сервере от текущего SSH-пользователя; операции могут запускать доверенные хуки/фильтры. Продолжить?','Git runs on the server as the current SSH account; operations may execute trusted hooks/filters. Continue?')
  if(!confirm(describe))return
  read.current?.abort()
  const write=!newRepo&&target?beginGitRead(r,target.id):undefined
  const ctrl=new AbortController();const release=acquire();action.current=ctrl;setBusy(true);setWarning('');setOutcome('')
  try{
   const result=await run<GitActionResult>(r,{action:'git-action',path:dest,git:{repo:target?.id??'',operation,expected:status?.revision??'',trust:true,confirm:true,...params}},{signal:ctrl.signal})

   setOutcome('git · '+operation+' · '+t('код','exit')+' '+result.exit+' · '+dest+(result.code==='OK'?'':' · '+err(lang,result.code)))
   const stillCurrent=!newRepo&&target?matches(target,r):current.current.remote.sid===r.sid&&current.current.remote.generation===r.generation&&current.current.path===path
   if(!stillCurrent||current.current.remote.stale)return
   publishGitAction(write,result.status)
   if(result.repo){setRepos([result.repo]);chooseRepo(result.repo);if(pinned)onPin(result.repo.root)}

   if(result.code!=='OK')setWarning(err(lang,result.code)+(result.exit>0?' · '+t('Проверьте состояние перед повтором','Reconcile status before retrying'):''))
   if(result.code==='OK'){if(operation==='commit'||operation==='amend'){setDrafts(old=>clearDraft(old,scopeKey,submitted))}setDiff(undefined);setConflict(undefined)}
   if(!newRepo&&target)await refresh(target,ctrl.signal,result.code!=='OK')
   }catch(e){
   setOutcome('git · '+operation+' · '+dest+' · '+err(lang,e)+' · '+t('Проверьте результат перед повтором','Verify outcome before retrying'))
  }
  finally{write?.finish();release();if(action.current===ctrl){action.current=null;setBusy(false)}}
 }
 async function loadDiff(row?:GitEntry,mode=diffMode,c?:GitCommit,par=commitParent){
  if(!repo||!ready)return
  diffRead.current?.abort();const ctrl=new AbortController();diffRead.current=ctrl;const r=remote
  try{
   const args:GitRequest={repo:repo.id,path:row?.path??'',mode,ref:c?.sha??'',parent:c?par:''}
   const value=await run<GitDiff>(r,{action:'git-diff',path:repo.root,git:args},{signal:ctrl.signal})
   if(!ctrl.signal.aborted&&matches(repo,r)&&selection.current?.id===(c?.sha??row?.path))setDiff(value)
  }catch(e){if(!ctrl.signal.aborted)setWarning(err(lang,e))}
 }
 function choose(row:GitEntry){
  selection.current={kind:'file',id:row.path};setPicked(row);setDiff(undefined);setConflict(undefined);conflictRead.current?.abort();diffRead.current?.abort()
  const mode=row.index!=='.'&&row.worktree==='.'?'index':'worktree';setDiffMode(mode)
  if(row.kind==='untracked'||row.kind==='ignored'){setDiff(undefined);return}
  if(row.kind==='conflict'){void loadConflict(row);return}
  void loadDiff(row,mode)
 }
 async function loadConflict(row:GitEntry){
  if(!repo||!ready||status?.repo.id!==repo.id||!status.revision)return
  conflictRead.current?.abort();const ctrl=new AbortController();conflictRead.current=ctrl
  const r=remote,target=repo,revision=status.revision
  try{
   const data=await run<GitConflict>(r,{action:'git-conflict',path:target.root,git:{repo:target.id,path:row.path,expected:revision}},{signal:ctrl.signal})
   if(!ctrl.signal.aborted&&matches(target,r)&&selection.current?.id===row.path&&current.current.status?.revision===revision&&data.revision===revision){setConflict({path:row.path,repoID:target.id,data});setDiff(undefined)}
  }catch(e){if(!ctrl.signal.aborted&&matches(target,r))setWarning(err(lang,e))}
 }
 async function history(reset=false){
  if(!repo||!ready)return
  historyRead.current?.abort();const ctrl=new AbortController();historyRead.current=ctrl
  try{const data=await run<GitHistory>(remote,{action:'git-history',path:repo.root,git:{repo:repo.id,offset:reset?0:commits.length,limit:40,ref:historyFilter,expected:reset?'':historyRevision}},{signal:ctrl.signal});if(ctrl.signal.aborted||current.current.repo?.id!==repo.id)return;setCommits(old=>reset?data.items:[...old,...data.items.filter(x=>!old.some(c=>c.sha===x.sha))]);setMore(data.more);setHistoryRevision(data.revision)}
  catch(e){if(!ctrl.signal.aborted)setWarning(err(lang,e))}
 }
 useEffect(()=>{if(show&&(tab==='history'||tab==='graph')&&repo)void history(true)},[show,tab,repo?.id,historyFilter])
 const graph=useMemo(()=>gitGraph(commits),[commits])
 function selectCommit(c:GitCommit){selection.current={kind:'commit',id:c.sha};setCommit(c);setDiff(undefined);const p=c.parents[0]??'';setCommitParent(p);void loadDiff(undefined,'worktree',c,p)}
 function branchAction(operation:Op,branch:GitRef){
  const ref=branchName(branch)
  if(operation==='renameBranch'){const value=prompt(t('Новое имя ветки','New branch name'),ref);if(value)void mutate(operation,{ref,name:value,expectedRef:branch.sha});return}
  if(operation==='checkout'&&status?.entries.some(x=>x.kind!=='ignored')){setWarning(t('Рабочее дерево не чистое: сначала commit или stash.','Working tree dirty: commit or stash first.'));return}
  void mutate(operation,{ref:operation==='merge'||operation==='rebase'?branch.name:ref,expectedRef:branch.sha},operation+' '+ref)
 }
 function remoteAction(operation:'fetch'|'pull'|'push'|'tagPush',tag?:string,force=false,expectedRef?:string){
  if(!refsReady){setWarning(t('Обновите список refs.','Refresh refs snapshot.'));return}
  const remoteName=prompt(t('Имя remote','Remote name'),refs.remotes[0]?.name??'origin');if(!remoteName)return
  if(operation==='fetch'){void mutate('fetch',{remote:remoteName});return}
  const branch=tag??prompt(t('Ветка на удалённом сервере','Remote branch'),status?.branch??'');if(!branch)return
  let mode=operation==='pull'?'ff-only':''
  if(operation==='pull'){
   const v=prompt('ff-only / merge / rebase','ff-only');if(!v)return;mode=v
  }
  let expectedRemote=''
  if(force){const track=refs.refs.find(r=>r.name==='refs/remotes/'+remoteName+'/'+branch);if(!track){setWarning(t('Сначала fetch: нужно проверенное состояние remote.','Fetch first: expected remote SHA required.'));return};expectedRemote=track.sha;mode='force-with-lease'}
  if(operation==='push'&&!force&&confirm(t('Установить upstream для текущей ветки?','Set upstream for current branch?')))mode='upstream'
  void mutate(operation,{remote:remoteName,ref:branch,mode,expectedRemote,expectedRef},operation+' '+remoteName+'/'+branch+(expectedRemote?' · '+expectedRemote:''))
 }
 function newRepo(operation:'init'|'clone',providedURL?:string){
  if(operation==='init'){void mutate('init',{},t('Создать Git-репозиторий здесь','Initialize Git repository here'));return}
  const url=providedURL??prompt(t('HTTPS/SSH URL или абсолютный локальный путь','HTTPS/SSH URL or absolute local path'));if(!url)return
  const folder=prompt(t('Имя новой папки','New folder name'),url.split('/').at(-1)?.replace(/\.git$/,'')??'repo');if(!folder)return
  void mutate('clone',{url,dest:join(path,folder)},t('Клонировать в новую папку','Clone into a new directory')+' '+folder)
 }
 function hunkAction(id:string,line=0){
  if(!picked||!diff||diff.revision!==status?.revision){setWarning(t('Diff устарел — обновите','Diff is stale — refresh'));return}
  void mutate('applyHunk',{path:picked.path,hunk:id,line,mode:diffMode},(diffMode==='index'?'unstage':'stage')+' '+name(picked.path))
 }
 function openEditor(){if(picked)edit(picked.path)}
 const conflictCurrent=conflict&&picked?.path===conflict.path&&repo?.id===conflict.repoID&&status?.revision===conflict.data.revision?conflict.data:undefined
 const [visited,visit]=useState(false)
 useEffect(()=>{if(tab==='remotes')visit(true)},[tab])
 const strip=useTabList('Git')
 const activeEntries=known?status.entries.filter(x=>x.kind!=='ignored'):[]
 const names=new Set<string>(),duplicates=new Set<string>()
 for(const row of activeEntries){
  const base=name(row.path)
  if(names.has(base))duplicates.add(base)
  names.add(base)
 }
 const ignores=status?.entries.filter(x=>x.kind==='ignored').length??0
 const toolButton=(title:string,fn:()=>void,disabled=false)=><button disabled={disabled} onClick={fn}>{title}</button>
 return <div className="gitPane" hidden={!show}>
  <div className="bar gitToolbar">
   <strong>Git</strong><button disabled={discovering||busy||!ready} aria-label={t('Поиск репозиториев','Discover repositories')} onClick={()=>void discover()}><Icon symbol="↻"/></button>
   <select title={repo?.root??''} disabled={busy} aria-label={t('Репозиторий','Repository')} value={repo?.id??''} onChange={e=>{const next=repos.find(r=>r.id===e.target.value);chooseRepo(next);if(pinned)onPin(next?.root??'')}}><option value="">{t('Нет репозитория','No repository')}</option>{repos.map(r=><option key={r.id} value={r.id}>{r.root}{r.bare?' · bare':''}</option>)}</select>
   <button aria-pressed={!!pinned} disabled={busy||(!repo&&!pinned)} onClick={()=>onPin(pinned?'':repo!.root)}>{pinned?t('Закреплён','Pinned'):t('Следовать','Follow')}</button>
   {repo&&<select aria-label={t('Ветка','Branch')} disabled={!refsReady} value={refs.refs.find(r=>r.current)?.name??''}
    onChange={event=>{const ref=refs.refs.find(r=>local(r)&&r.name===event.target.value);if(ref&&!ref.current)branchAction('checkout',ref)}}>
    <option value="" disabled>{status?.branch||'HEAD'}</option>
    {refs.refs.filter(local).map(r=><option key={r.name} value={r.name}>{branchName(r)}</option>)}
   </select>}
   <WorkMenu icon="⋯" label={t('Действия Git','Git actions')}>
    {repo&&tabs.slice(3).map(x=><button key={x} onClick={()=>setTab(x)}>{labels[x]}</button>)}
   {toolButton(t('Init','Init'),()=>newRepo('init'),!ready||busy||!!repo)}{toolButton(t('Clone','Clone'),()=>newRepo('clone'),!ready||busy)}
   </WorkMenu>
   {toolButton(t('Fetch','Fetch'),()=>remoteAction('fetch'),!refsReady)}{toolButton(t('Pull','Pull'),()=>remoteAction('pull'),!refsReady)}{toolButton(t('Push','Push'),()=>remoteAction('push'),!refsReady)}
   {busy&&<button onClick={()=>action.current?.abort()}>{t('Отмена','Cancel')}</button>}
  </div>
  {selectedPath==='/'&&!rootConsent&&<div className="gitNotice"><button onClick={()=>{if(confirm(t('Ограниченный поиск Git-репозиториев от /?','Bounded Git discovery from /?'))){setRootConsent(true);void discover(true)}}}>{t('Разрешить поиск от /','Allow search from /')}</button></div>}
  {repo&&<div className="gitSummary"><span title={repo.root}>{repo.root}</span><b>{status?.unborn?'unborn':status?.detached?'detached '+short(status.head):status?.branch||'—'}</b><span>↑{known?status.ahead:'—'} ↓{known?status.behind:'—'} {status?.upstream??''}</span><button disabled={!ready||busy} onClick={()=>void refresh()}>{t('Обновить статус','Refresh status')}</button></div>}
  {(warning||outcome||partial)&&<div className="gitNotice" role={warning?'alert':'status'}>{[warning,outcome].filter(Boolean).join(' · ')||t('Поиск частичный (ограничен).','Partial discovery (bounded).')} <button onClick={()=>{setWarning('');setOutcome('')}}>×</button></div>}
  {status&&!status.mutationReady&&!repo?.bare&&<div className="gitNotice">{t('Версию нельзя безопасно вычислить (лимит или недоступный путь). Изменения заблокированы.','Cannot establish a safe revision (limit or inaccessible path). Mutations blocked.')}</div>}
  {status?.nestedUnknown&&<div className="gitNotice">{t('Вложенные submodule: состояние не проверено. Открывайте отдельно.','Nested submodules: state unverified. Open them separately.')}</div>}
  {status?.operation&&<div className="gitNotice gitConflict"><b>{t('В процессе','In progress')}: {status.operation}</b>{toolButton(t('Продолжить','Continue'),()=>void mutate('continue',{mode:status.operation}),!writable)}{toolButton(t('Отменить операцию','Abort operation'),()=>void mutate('abort',{mode:status.operation}),!writable)}</div>}
  {repo?<><div className="bar gitTabs" {...strip.list}>{tabs.filter((x,i)=>i<3||tab===x).map(x=><button key={x} role="tab" aria-selected={tab===x} aria-pressed={tab===x} onClick={()=>setTab(x)}>{labels[x]}</button>)}</div>
   <div className="gitBody" {...strip.panel}>
   {tab==='changes'&&<div className="gitChanges">
    <div className="gitFiles"><div className="bar"><span>{known?staged:'—'} staged · {known?activeEntries.length:'—'} {t('изменений','changes')} · {known?ignores:'—'} ignored</span></div>
     {!known&&<p role="status">{t('Статус не подтверждён','Status unverified')}</p>}
     {known&&activeEntries.length===0&&<p>{repo.bare?t('Bare: нет рабочего дерева','Bare: no worktree'):status?.nestedUnknown?t('Нет известных изменений; вложенные проекты не проверены','No known changes; nested projects unverified'):t('Рабочее дерево чистое','Working tree clean')}</p>}
     {activeEntries.map(row=><div key={row.path} className={'gitRow '+(picked?.path===row.path?'selected':'')}>
      <button title={row.path+(row.oldPath?' ← '+row.oldPath:'')} onClick={()=>choose(row)}><code>{row.index}{row.worktree}</code> {duplicates.has(name(row.path))?row.path.slice(repo.root==='/'?1:repo.root.length+1):name(row.path)} {row.kind==='rename'?'↔':row.kind==='conflict'?'!':''}</button>
      {row.index!=='.'&&row.kind!=='untracked'&&row.kind!=='conflict'&&<button disabled={!writable} aria-label={t('Убрать из индекса','unstage')+' '+row.path} onClick={()=>void mutate('unstage',{path:row.path})}>−</button>}
      {row.worktree!=='.'&&<button disabled={!writable} aria-label={t('Индексировать','stage')+' '+row.path} onClick={()=>void mutate('stage',{path:row.path})}>+</button>}
     </div>)}
     {!repo.bare&&<div className="gitCommit"><small>{status?.author||t('Git identity не задана','Git identity not configured')}</small><input aria-label={t('Сообщение коммита','Commit summary')} placeholder={t('Сообщение','Summary')} value={message} onChange={e=>changeDraft({message:e.target.value,description})}/><textarea aria-label={t('Описание','Description')} placeholder={t('Описание','Description')} value={description} onChange={e=>changeDraft({message,description:e.target.value})}/><div className="bar">{toolButton('Commit',()=>void mutate('commit',{message,description}),!writable||!message.trim()||staged===0)}{toolButton('Amend',()=>void mutate('amend',{message,description}),!writable||!message.trim())}{toolButton('Empty',()=>void mutate('commit',{message,description,mode:'allow-empty'}),!writable||!message.trim())}</div></div>}
    </div>
    <div className="gitDetail">{picked?<><div className="bar"><b title={picked.path}>{name(picked.path)}</b>{toolButton(t('Редактор','Editor'),openEditor,!ready)}{toolButton('Worktree',()=>{setDiffMode('worktree');void loadDiff(picked,'worktree')},picked.kind==='untracked'||picked.kind==='conflict')}{toolButton('Index',()=>{setDiffMode('index');void loadDiff(picked,'index')},picked.kind==='untracked'||picked.kind==='conflict')}{toolButton(t('Восстановить','Restore'),()=>void mutate('restorePath',{path:picked.path},t('Отбросить незакоммиченные правки рабочего файла (индекс сохранится)','Discard working file edits (index retained)')+' · '+picked.path),!writable||picked.kind==='untracked'||diffMode!=='worktree'||diff?.revision!==status?.revision)}</div>
     {conflictCurrent?<div className="gitConflictView">{(['base','ours','theirs'] as const).map(key=><div key={key}><b>{key}{conflictCurrent.operation==='rebase'&&key!=='base'?(key==='ours'?' · upstream':' · replayed commit'):''}</b>{key!=='base'&&toolButton(t('Выбрать','Choose'),()=>void mutate('resolveConflict',{path:picked.path,mode:key}),!writable)}<pre>{conflictCurrent[key]??t('Недоступно','Unavailable')}</pre></div>)}{toolButton(t('Пометить решённым (stage)','Mark resolved (stage)'),()=>void mutate('stage',{path:picked.path}),!writable)}</div>:diff?<DiffView {...{diff,split,setSplit,lang}} partialAction={writable?(id,line)=>hunkAction(id,line):undefined}/>:<p>{t('Откройте файл в редакторе или добавьте в индекс.','Open file in editor or stage it.')}</p>}</>:<p>{t('Выберите изменённый файл','Select a changed file')}</p>}</div>
   </div>}
   {(tab==='history'||tab==='graph')&&<div className="gitHistory"><div className="gitHistoryList"><div className="bar"><input aria-label={t('Фильтр ref','Ref filter')} placeholder={t('Ветка / SHA','Branch / SHA')} value={historyFilter} onChange={e=>setHistoryFilter(e.target.value)}/>{toolButton('↻',()=>void history(true),!ready)}</div>
    {tab==='graph'?graph.rows.map(row=><button key={row.commit.sha} className={'gitGraphRow '+(commit?.sha===row.commit.sha?'selected':'')} onClick={()=>selectCommit(row.commit)}><svg width={Math.min(420,row.width*14+12)} height="32" aria-hidden="true">{row.edges.map((edge,i)=><path key={i} d={`M ${edge.from*14+7} 16 L ${edge.to*14+7} 32`} stroke={colors[edge.color%colors.length]} fill="none" strokeWidth="2"/>)}{row.incoming.map(l=><path key={l.lane} d={`M ${l.lane*14+7} 0 V16`} stroke={colors[l.color%colors.length]} strokeWidth="2"/>)}<circle cx={row.lane*14+7} cy="16" r="4" fill={colors[row.color%colors.length]}/></svg><span><b>{row.commit.subject}</b><small>{short(row.commit.sha)} {refs.refs.filter(r=>r.sha===row.commit.sha).map(branchName).join(' · ')}</small></span></button>):commits.map(c=><button key={c.sha} className={'gitHistoryRow '+(commit?.sha===c.sha?'selected':'')} onClick={()=>selectCommit(c)}><b>{c.subject}</b><small>{short(c.sha)} · {c.author} · {c.date.slice(0,10)}</small></button>)}
    {more&&toolButton(t('Загрузить ещё','Load more'),()=>void history(),!ready)}
   </div><div className="gitDetail">{commit?<><div className="gitCommitInfo"><b>{commit.subject}</b><small>{commit.sha}</small><small>{commit.author} &lt;{commit.email}&gt; · {commit.date}</small><p>{commit.body}</p></div><div className="bar"><select aria-label={t('Родитель','Parent')} value={commitParent} onChange={e=>{setCommitParent(e.target.value);setDiff(undefined);void loadDiff(undefined,'worktree',commit,e.target.value)}}>{commit.parents.length?commit.parents.map(p=><option key={p}>{p}</option>):<option value="">root</option>}</select>
    {toolButton('Branch',()=>{const n=prompt(t('Имя ветки','Branch name'));if(n)void mutate('createBranch',{name:n,ref:commit.sha})},!writable)}{toolButton(t('Detached checkout','Detached checkout'),()=>void mutate('checkout',{ref:commit.sha,mode:'detached'},t('Переключиться на SHA вне ветки','Check out exact SHA outside a branch')+' '+commit.sha),!writable)}{toolButton('Cherry-pick',()=>void mutate('cherryPick',{ref:commit.sha}),!writable)}{toolButton('Revert',()=>void mutate('revert',{ref:commit.sha}),!writable)}{toolButton('Reset',()=>{const mode=prompt('soft / mixed / hard','soft');if(mode)void mutate('reset',{ref:commit.sha,mode},'reset --'+mode+' '+commit.sha+'\nHEAD '+status?.head+'\n'+(mode==='hard'?t('Будут отброшены правки индекса и отслеживаемых файлов.','Index and tracked working changes will be discarded.'):mode==='mixed'?t('Индекс будет заменён; рабочие файлы сохранятся.','Index is replaced; working files retained.'):t('Перемещается HEAD; индекс и рабочие файлы сохранятся.','HEAD moves; index and working files retained.')))},!writable)}</div>
    {diff&&<DiffView {...{diff,split,setSplit,lang}}/>}</>:<p>{t('Выберите коммит','Select a commit')}</p>}</div></div>}
   {tab==='branches'&&<div className="gitList"><div className="bar">{toolButton(t('Новая ветка','New branch'),()=>{const n=prompt(t('Имя ветки','Branch name'));if(n)void mutate('createBranch',{name:n})},!writable)}</div>
    {refs.refs.filter(r=>r.name.startsWith('refs/heads/')||r.name.startsWith('refs/remotes/')).map(r=><div className="gitListRow" key={r.name}><div><b>{r.current?'● ':''}{branchName(r)}</b><small>{short(r.sha)} {r.track} {r.upstream}</small></div>
     {local(r)&&!r.current&&toolButton(t('Переключить','Switch'),()=>branchAction('checkout',r),!refsReady)}{local(r)&&toolButton(t('Имя','Rename'),()=>branchAction('renameBranch',r),!refsReady)}{local(r)&&!r.current&&toolButton(t('Удалить','Delete'),()=>branchAction('deleteBranch',r),!refsReady)}
     {!r.current&&toolButton('Merge',()=>branchAction('merge',r),!refsReady)}{!r.current&&toolButton('Rebase',()=>branchAction('rebase',r),!refsReady)}</div>)}</div>}
   {tab==='stashes'&&<div className="gitList"><div className="bar">{toolButton(t('Создать stash','Create stash'),()=>{const message=prompt(t('Комментарий (необязательно)','Message (optional)'))??'';void mutate('stashCreate',{message,mode:confirm(t('Включить untracked файлы?','Include untracked files?'))?'untracked':''})},!writable)}</div>
    {refs.stashes.map(x=><div className="gitListRow" key={x.name}><div><b>{x.name}</b><small>{x.subject}</small></div>{toolButton('Apply',()=>void mutate('stashApply',{ref:x.name,expectedRef:x.sha}),!refsReady)}{toolButton('Pop',()=>void mutate('stashPop',{ref:x.name,expectedRef:x.sha}),!refsReady)}{toolButton('Drop',()=>void mutate('stashDrop',{ref:x.name,expectedRef:x.sha}),!refsReady)}</div>)}</div>}
   {tab==='remotes'&&<div className="gitList"><div className="bar">{toolButton(t('Добавить remote','Add remote'),()=>{const n=prompt('Remote','origin'),u=n&&prompt('URL');if(n&&u)void mutate('remoteAdd',{name:n,url:u})},!writable)}{toolButton('Force-with-lease',()=>remoteAction('push',undefined,true),!refsReady)}{toolButton(t('Новый тег','New tag'),()=>{const n=prompt('Tag');if(n)void mutate('tagCreate',{name:n})},!writable)}</div>
    {refs.remotes.map(r=><div className="gitListRow" key={r.name}><div><b>{r.name}{!r.safe?' ⚠':''}</b><small>{r.url}</small></div>{toolButton(t('Изменить','Edit'),()=>{const url=prompt('URL',r.url);if(url)void mutate('remoteEdit',{name:r.name,url})},!refsReady)}{toolButton(t('Удалить','Remove'),()=>void mutate('remoteRemove',{name:r.name}),!refsReady)}</div>)}
    {refs.refs.filter(r=>r.name.startsWith('refs/tags/')).map(r=><div className="gitListRow" key={r.name}><div><b>{branchName(r)}</b><small>{short(r.sha)}</small></div>{toolButton('Push tag',()=>remoteAction('tagPush',branchName(r),false,r.sha),!refsReady)}{toolButton(t('Удалить тег','Delete tag'),()=>void mutate('tagDelete',{ref:branchName(r),expectedRef:r.sha}),!refsReady)}</div>)}

   </div>}
   </div></>:<p>{discovering?t('Поиск репозитория…','Discovering repositories…'):t('Выберите папку с Git-репозиторием, Init или Clone.','Choose a folder with a Git repository, Init or Clone.')}</p>}
  {(visited||tab==='remotes')&&<div hidden={tab!=='remotes'} style={{overflow:'auto',maxHeight:'50%'}}>    <GitHubPane remote={remote} lang={lang} branch={status?.branch??''} canAdd={writable} onClone={url=>newRepo('clone',url)} onAdd={url=>{const n=prompt('Remote','origin');if(n)void mutate('remoteAdd',{name:n,url})}}/></div>}
 </div>
}
const colors=['#58b1a2','#ba7cdb','#f2ae6c','#749de8','#d96a85','#92ad57']
function DiffView({diff,split,setSplit,lang,partialAction}:{diff:GitDiff,split:boolean,setSplit:(v:boolean)=>void,lang:'ru'|'en',partialAction?:(id:string,line?:number)=>void}){
 const t=(ru:string,en:string)=>label(lang,ru,en)
 const rows=diff.text.split('\n')
 return <div className="gitDiff"><div className="bar"><button aria-pressed={!split} onClick={()=>setSplit(false)}>{t('Единый','Unified')}</button><button aria-pressed={split} onClick={()=>setSplit(true)}>{t('Рядом','Split')}</button>{diff.binary&&<span>{t('Двоичный diff — текст недоступен','Binary diff — no text')}</span>}</div>
  {!diff.binary&&<div className={'diffLines '+(split?'side':'')}>{rows.map((line,i)=><div key={i} className={line.startsWith('+')?'added':line.startsWith('-')?'removed':line.startsWith('@@')?'hunk':''}>
   {split?<><code>{line.startsWith('+')?'':line}</code><code>{line.startsWith('-')?'':line}</code></>:<code>{line||' '}</code>}</div>)}</div>}
  {partialAction&&diff.hunks.map((h,i)=><details key={h.id}><summary>{t('Фрагмент','Hunk')} {i+1} <button onClick={e=>{e.preventDefault();partialAction(h.id)}}>{t('Применить','Apply')}</button></summary>{h.text.split('\n').map((line,j)=>j>0&&(line.startsWith('+')||line.startsWith('-'))?<div className="diffLineAction" key={j}><code>{line}</code><button onClick={()=>partialAction(h.id,j)}>{t('Строка','Line')}</button></div>:null)}</details>)}
 </div>
}
