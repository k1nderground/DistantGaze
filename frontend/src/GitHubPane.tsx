import {Operation} from './operation.ts'
import {useContext} from 'react'
import {useEffect,useRef,useState} from 'react'
import {api} from './api.ts'
import {githubBinding,sameGitHubBinding} from './githubScope.ts'
import type {GitHubState,GitHubRepo,GitHubPull,Remote} from './generated.ts'
type Props={remote:Remote,lang:'ru'|'en',branch:string,canAdd:boolean,onClone:(url:string)=>void,onAdd:(url:string)=>void}
export function GitHubPane({remote,lang,branch,canAdd,onClone,onAdd}:Props){
 const acquire=useContext(Operation)
 const t=(ru:string,en:string)=>lang==='ru'?ru:en
 const [account,setAccount]=useState<GitHubState>()
 const accountRef=useRef<GitHubState|undefined>(undefined),selectedRef=useRef<GitHubRepo|undefined>(undefined),busyRef=useRef(false),statusEpoch=useRef(0)
 const [token,setToken]=useState('')
 const [busy,setBusy]=useState(false)
 const [error,setError]=useState('')
 const [repos,setRepos]=useState<GitHubRepo[]>([])
 const [page,setPage]=useState(1),[next,setNext]=useState(0)
 const [selected,setSelected]=useState<GitHubRepo>()
 const [pulls,setPulls]=useState<GitHubPull[]>([])
 const [pullPage,setPullPage]=useState(1),[pullNext,setPullNext]=useState(0)
 const [repoName,setRepoName]=useState('')
 const [visibility,setVisibility]=useState<'private'|'public'>('private')
 const [head,setHead]=useState(branch),[base,setBase]=useState('main'),[title,setTitle]=useState(''),[body,setBody]=useState('')
 function updateAccount(next:GitHubState){
  if(!sameGitHubBinding(githubBinding(accountRef.current),next)){
   setRepos([]);setSelected(undefined);selectedRef.current=undefined;setPulls([]);setPage(1);setNext(0);setPullPage(1);setPullNext(0)
  }
  accountRef.current=next;setAccount(next)
 }
 const binding=()=>githubBinding(account)
 useEffect(()=>{
  let stopped=false
  async function check(){if(busyRef.current)return;const epoch=++statusEpoch.current;try{const next=await api.githubState();if(!stopped&&!busyRef.current&&epoch===statusEpoch.current)updateAccount(next)}catch(e){if(!stopped&&!busyRef.current&&epoch===statusEpoch.current)setError(code(e))}}
  void check();const timer=window.setInterval(()=>void check(),15000)
  return ()=>{stopped=true;statusEpoch.current++;clearInterval(timer)}
 },[])
 function code(e:unknown){
  const v=e instanceof Error?e.message:String(e)
  return ({VAULT_LOCKED:t('Разблокируйте локальный vault на странице подключений.','Unlock the local vault on Connections.'),GITHUB_UNAUTHORIZED:t('Токен отклонён или отозван GitHub.','Token rejected or revoked by GitHub.'),GITHUB_FORBIDDEN:t('Нет разрешения токена для этого действия.','Token permissions do not authorize this action.'),GITHUB_RATE_LIMITED:t('GitHub ограничил частоту запросов.','GitHub rate limit reached.'),GITHUB_REJECTED:t('GitHub отклонил параметры или состояние объекта.','GitHub rejected parameters or resource state.'),GITHUB_UNAVAILABLE:t('GitHub API недоступен.','GitHub API unavailable.'),RECEIPT_LIMIT:t('Просмотрите и закройте завершённые записи GitHub этого рабочего пространства.','Review and dismiss completed GitHub receipts for this workspace.'),GITHUB_UNCERTAIN:t('Неизвестный результат. Проверьте GitHub перед повтором.','Outcome unknown. Check GitHub before retrying.'),STALE_STATE:t('Аккаунт GitHub изменился в другой панели. Обновите локальный статус.','GitHub account changed in another pane. Refresh local status.'),INPUT_INVALID:t('Проверьте параметры.','Check parameters.') } as Record<string,string>)[v]??v
 }
 async function perform(fn:()=>Promise<void>,mutation?:string){if(busyRef.current)return;const release=acquire();busyRef.current=true;statusEpoch.current++;setBusy(true);setError('');try{await fn()}catch(e){if(mutation&&(e instanceof TypeError||e instanceof DOMException||e instanceof SyntaxError||e instanceof Error&&e.message==='GITHUB_UNCERTAIN')){setError(code(Error('GITHUB_UNCERTAIN')))}else setError(code(e))}finally{release();busyRef.current=false;setBusy(false)}}
 function pick(r:GitHubRepo){selectedRef.current=r;setSelected(r);setPulls([]);setPullPage(1);setPullNext(0);setBase(r.defaultBranch||'main');setHead(branch)}
 async function loadRepos(n:number){const expected=binding();await perform(async()=>{const result=await api.githubRepos({page:n,...expected});if(sameGitHubBinding(expected,accountRef.current)){setRepos(result.items);setPage(n);setNext(result.nextPage)}})}
 async function loadPulls(n:number){
  if(!selected)return
  const full=selected.fullName,[owner,repo]=full.split('/'),expected=binding()
  await perform(async()=>{const result=await api.githubPulls({owner,repo,page:n,...expected});if(sameGitHubBinding(expected,accountRef.current)&&selectedRef.current?.fullName===full){setPulls(result.items);setPullPage(n);setPullNext(result.nextPage)}})
 }
 return <div className="githubPane">
  <div className="bar"><strong>GitHub API</strong><button disabled={busy} onClick={()=>void perform(async()=>updateAccount(await api.githubState()))}>{t('Локальный статус','Local status')}</button></div>
  {error&&<div role="alert" className="gitNotice">{error}</div>}
  {account?.locked?<p>{t('Vault закрыт. Войдите в локальное хранилище, чтобы использовать GitHub.','Vault locked. Unlock local storage to use GitHub.')}</p>:account?.connected?<>
   <div className="bar"><b>@{account.login}</b><button disabled={busy} onClick={()=>void perform(async()=>updateAccount(await api.githubRefresh(binding())))}>{t('Проверить токен','Verify token')}</button><button disabled={busy} onClick={()=>{if(confirm(t('Удалить локальный токен? На GitHub он не отзывается автоматически.','Forget the local token? It is not automatically revoked on GitHub.')))void perform(async()=>{await api.githubLogout(binding());updateAccount(await api.githubState());setRepos([]);setSelected(undefined);selectedRef.current=undefined;setPulls([])})}}>{t('Выйти локально','Forget token')}</button></div>
   <small>{t('Проверено','Verified')}: {account.verifiedAt} · {account.scopes.length?account.scopes.join(', '):t('Scopes не сообщены GitHub (возможен fine-grained PAT)','Scopes not reported (possibly fine-grained PAT)')}</small>
   <p>{t('Токен не передаётся по SSH и не используется Git. Для clone/push нужны отдельные учётные данные сервера.','The token is never forwarded over SSH or used by Git. Clone/push use the server’s own credentials.')}</p>
   <div className="bar"><button disabled={busy} onClick={()=>void loadRepos(1)}>{t('Репозитории аккаунта','Account repositories')}</button>{page>1&&<button disabled={busy} onClick={()=>void loadRepos(page-1)}>←</button>}{next>0&&<button disabled={busy} onClick={()=>void loadRepos(next)}>→</button>}</div>
   {repos.map(r=><button className="githubRepoChoice" disabled={busy} key={r.fullName} aria-pressed={selected?.fullName===r.fullName} onClick={()=>pick(r)}>{r.fullName} · {r.private?'Private':'Public'}</button>)}
   <fieldset disabled={busy} className="githubFields"><legend>{t('Создать репозиторий','Create repository')}</legend>
    <input aria-label={t('Имя репозитория','Repository name')} value={repoName} onChange={e=>setRepoName(e.target.value)} placeholder={t('Имя','Name')}/>
    <select aria-label={t('Видимость','Visibility')} value={visibility} onChange={e=>setVisibility(e.target.value as 'private'|'public')}><option value="private">Private</option><option value="public">Public</option></select>
    <button disabled={!repoName.trim()||remote.stale||remote.state!=='ready'} onClick={()=>{const expected=binding();if(confirm(t('Создать репозиторий в аккаунте ','Create repository in account ')+account.login+'/'+repoName+' · '+visibility+'\n'+t('Код автоматически не отправляется.','Code will not be pushed automatically.')))void perform(async()=>{const r=await api.githubWorkspacePublish({name:repoName,visibility,confirm:true,...expected,sid:remote.sid,generation:remote.generation});if(!sameGitHubBinding(expected,accountRef.current))return;setRepos(old=>[r,...old.filter(x=>x.fullName!==r.fullName)]);pick(r);setRepoName('')},account.login+'/'+repoName)}}>{t('Создать на GitHub','Create on GitHub')}</button>
   </fieldset>
   {selected&&<div className="githubSelected">
    <strong>{selected.fullName}</strong> · {selected.private?'Private':'Public'} <a href={selected.htmlURL} target="_blank" rel="noopener noreferrer">↗ GitHub</a>
    <div className="bar"><button disabled={busy} onClick={()=>onClone(selected.sshURL)}>{t('Клонировать SSH','Clone SSH')}</button><button disabled={busy} onClick={()=>onClone(selected.cloneURL)}>{t('Клонировать HTTPS','Clone HTTPS')}</button><button disabled={busy||!canAdd} onClick={()=>onAdd(selected.sshURL)}>{t('Добавить remote SSH','Add SSH remote')}</button><button disabled={busy||!canAdd} onClick={()=>onAdd(selected.cloneURL)}>{t('Добавить remote HTTPS','Add HTTPS remote')}</button></div>
    <div className="bar"><button disabled={busy} onClick={()=>void loadPulls(1)}>{t('Открытые Pull Requests','Open Pull Requests')}</button>{pullPage>1&&<button disabled={busy} onClick={()=>void loadPulls(pullPage-1)}>←</button>}{pullNext>0&&<button disabled={busy} onClick={()=>void loadPulls(pullNext)}>→</button>}</div>
    {pulls.map(p=><a className="githubPull" key={p.number} href={p.htmlURL} target="_blank" rel="noopener noreferrer">#{p.number} {p.title} · {p.head} → {p.base} ↗</a>)}
    <fieldset disabled={busy} className="githubFields"><legend>{t('Предпросмотр нового PR','Preview new PR')}</legend>
     <label>Head <input value={head} onChange={e=>setHead(e.target.value)}/></label>
     <label>Base <input value={base} onChange={e=>setBase(e.target.value)}/></label>
     <input aria-label={t('Заголовок PR','PR title')} placeholder={t('Заголовок','Title')} value={title} onChange={e=>setTitle(e.target.value)}/>
     <textarea aria-label={t('Описание PR','PR body')} value={body} onChange={e=>setBody(e.target.value)}/>
     <button disabled={!title.trim()||!head||!base||head===base||remote.stale||remote.state!=='ready'} onClick={()=>{const full=selected.fullName,[owner,repo]=full.split('/'),expected=binding();if(confirm(selected.fullName+'\n'+head+' → '+base+'\n'+title+'\n'+body+'\n'+t('Создать Pull Request?','Create Pull Request?')))void perform(async()=>{const pr=await api.githubWorkspacePullCreate({owner,repo,head,base,title,body,confirm:true,...expected,sid:remote.sid,generation:remote.generation});if(!sameGitHubBinding(expected,accountRef.current)||selectedRef.current?.fullName!==full)return;setPulls(old=>[pr,...old]);setTitle('');setBody('')},full+' · PR · '+head+' → '+base)}}>{t('Создать PR','Create PR')}</button>
    </fieldset>
   </div>}
  </>:<fieldset disabled={busy} className="githubFields"><legend>{t('Подключить аккаунт с PAT','Connect with PAT')}</legend>
   <p>{t('Создайте personal access token с минимальными правами на необходимые репозитории. Токен хранится только в локальном зашифрованном vault.','Create a personal access token with the minimum permissions for the necessary repositories. Stored only in the encrypted local vault.')}</p>
   <input type="password" autoComplete="off" aria-label="GitHub personal access token" placeholder="github_pat_… / ghp_…" value={token} onChange={e=>setToken(e.target.value)}/>
   <button disabled={!token.trim()} onClick={()=>{const value=token.trim();setToken('');void perform(async()=>updateAccount(await api.githubConnect({token:value,...binding()})))}}>{t('Проверить и подключить','Verify and connect')}</button>
  </fieldset>}
  <p><a href="https://github.com/settings/personal-access-tokens" target="_blank" rel="noopener noreferrer">{t('Управление fine-grained PAT / отзыв','Manage / revoke fine-grained PAT')} ↗</a> · <a href="https://github.com/settings/tokens" target="_blank" rel="noopener noreferrer">Classic PAT ↗</a></p>
  {busy&&<p role="status">{t('Запрос GitHub…','GitHub request…')}</p>}
 </div>
}
