// Run from the repository root after building the frontend. Never reuse
// a previous bundle: portable data may be present there.
import {mkdirSync,writeFileSync,copyFileSync,readFileSync,readdirSync} from 'node:fs'
import {join} from 'node:path'
import {execFileSync} from 'node:child_process'
import {createHash,createPublicKey,verify} from 'node:crypto'

const targets=['windows-amd64','darwin-amd64','darwin-arm64','linux-amd64','linux-arm64']
const native={win32:'windows',linux:'linux',darwin:'darwin'}[process.platform]+'-'+({x64:'amd64',arm64:'arm64'}[process.arch])
const all=process.argv.includes('--all')
const selected=all?targets:[native]
if(!targets.includes(selected[0]))throw Error('Unsupported target')
const text=(cmd,args,env=process.env)=>execFileSync(cmd,args,{encoding:'utf8',env}).trim()
const commit=text('git',['rev-parse','HEAD'])
if(text('git',['status','--porcelain','--untracked-files=normal']))throw Error('Package from a clean checkout')
const runner=process.platform+'-'+process.arch
const tools={go:text('go',['env','GOVERSION']),node:process.versions.node,npm:process.platform==='win32'?text('cmd.exe',['/d','/c','npm --version']):text('npm',['--version'])}
const pkg=JSON.parse(readFileSync('frontend/package.json'))
if(tools.go!=='go1.27.5'||tools.node!==pkg.engines.node||tools.npm!==pkg.engines.npm)throw Error('Use the pinned Go, Node and npm versions')
const digest=file=>createHash('sha256').update(readFileSync(file)).digest('hex')
const locks=Object.fromEntries(['go.mod','go.sum','frontend/package-lock.json'].map(f=>[f,digest(f)]))
const root=join('dist','candidate-'+commit.slice(0,12)+'-'+(all?'all':native))
mkdirSync('dist',{recursive:true})
mkdirSync(root)
const json=(path,data)=>writeFileSync(path,JSON.stringify(data,null,2)+'\n')
const artifacts=[]
function record(file,target,kind){
 const sha256=digest(join(root,file))
 artifacts.push({file,target,kind,sha256})
}
function environment(os,arch){
 return {...process.env,GOOS:os,GOARCH:arch,CGO_ENABLED:'0',GOAMD64:'v1',GOARM64:'v8.0',GOWORK:'off',GOFLAGS:'',GOTOOLCHAIN:'local'}
}
function build(os,arch,path,command,flags=[]){
 execFileSync('go',['build','-mod=readonly','-trimpath','-buildvcs=false',...flags,'-o',path,'./core/cmd/'+command],{stdio:'inherit',env:environment(os,arch)})
}
const lock=JSON.parse(readFileSync('frontend/package-lock.json'))
function inventory(os,arch,commands,ui){
 const lines=text('go',['list','-mod=readonly','-deps','-f','{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}}{{end}}{{end}}',...commands.map(c=>'./core/cmd/'+c)],environment(os,arch))
 const components=[{type:'framework',name:'Go',version:tools.go}]
 for(const row of [...new Set(lines.split(/\r?\n/).filter(Boolean))].sort()){
  const [name,version]=row.split(' ')
  components.push({type:'library',name,version,purl:'pkg:golang/'+name+'@'+version})
 }
 if(ui)for(const [path,v] of Object.entries(lock.packages)){
  if(!path||v.dev)continue
  const name=path.split('node_modules/').pop()
  components.push({type:'library',name,version:v.version,purl:'pkg:npm/'+name.replace('@','%40')+'@'+v.version})
 }
 return {bomFormat:'CycloneDX',specVersion:'1.5',version:1,metadata:{component:{type:'application',name:ui?'DistantGaze':'dg-agent',version:commit}},components}
}
if(all)for(const arch of ['amd64','arm64']){
 const target='linux-'+arch,file='dg-agent-'+target
 build('linux',arch,join(root,file),'dg-agent')
 record(file,target,'unsigned-agent')
 json(join(root,file+'.json'),{arch,protocol:1,version:'0.7.0',size:readFileSync(join(root,file)).length,sha256:artifacts.at(-1).sha256})
 record(file+'.json',target,'agent-manifest')
 json(join(root,file+'.cdx.json'),inventory('linux',arch,['dg-agent'],false))
 record(file+'.cdx.json',target,'sbom')
}
for(const target of selected){
 const [os,arch]=target.split('-')
 const name='DistantGaze-'+target
 const dir=join(root,name)
 mkdirSync(dir)
 const app=join(dir,'app')
 mkdirSync(app)
 for(const file of ['LICENSE','THIRD_PARTY_NOTICES.md','README.md','README.ru.md','GUIDE.md','GUIDE.ru.md','AGENT.md','SECURITY.md'])copyFileSync(file,join(app,file))
 const mediaDir=join(app,'site','assets')
 mkdirSync(mediaDir,{recursive:true})
 for(const file of ['banner.svg','download-en.svg','website-en.svg','community-en.svg','download-ru.svg','website-ru.svg','community-ru.svg','workspace-git.png','monitor-dark.png','terminal-narrow.png'])copyFileSync(join('site','assets',file),join(mediaDir,file))
 const licenseDir=join(app,'licenses')
 mkdirSync(licenseDir)
 const modules=execFileSync('go',['list','-mod=readonly','-m','-f','{{if .Dir}}{{.Path}} {{.Dir}}{{end}}','all'],{encoding:'utf8'})
 function licenses(name,folder){
  const files=readdirSync(folder).filter(file=>/^(license|licence|notice|copying)([.-].*)?$/i.test(file))
  for(const file of files)copyFileSync(join(folder,file),join(licenseDir,name.replaceAll('/','_')+'-'+file))
 }
 for(const line of modules.trim().split(/\r?\n/)){
  if(!line)continue
  const i=line.indexOf(' ')
  licenses(line.slice(0,i),line.slice(i+1))
 }
 licenses('Go',execFileSync('go',['env','GOROOT'],{encoding:'utf8'}).trim())
 for(const name of ['react','react-dom','scheduler','@xterm/xterm','@xterm/addon-fit','@xterm/addon-search','@noble/hashes','monaco-editor','@vscode/diff','dompurify','marked','nspell','is-buffer','dictionary-en','dictionary-ru'])licenses(name,join('frontend/node_modules',name))
 licenses('@novnc/novnc','frontend/node_modules/@novnc/novnc')
 licenses('novnc-components','frontend/node_modules/@novnc/novnc/docs')
 copyFileSync('frontend/node_modules/@novnc/novnc/AUTHORS',join(licenseDir,'novnc-AUTHORS'))
 let launcher=join(dir,os==='windows'?'Start.exe':'Start')
 if(os==='darwin'){
  const contents=join(dir,'Start.app/Contents')
  mkdirSync(join(contents,'MacOS'),{recursive:true})
  copyFileSync('packaging/Info.plist',join(contents,'Info.plist'))
  build(os,arch,join(contents,'MacOS/Start'),'maclauncher')
  launcher=join(app,'DistantGazeCore')
 }
 const linker=os==='windows'?['-H=windowsgui']:[]
 const key=process.argv.includes('--signed-agent')?process.env.DG_AGENT_PUBLIC_KEY:undefined
 if(process.argv.includes('--signed-agent')&&!key)throw Error('Missing trusted agent public key')
 if(key){
  const raw=Buffer.from(key,'base64')
  if(raw.length!==32||raw.toString('base64')!==key)throw new Error('Invalid Ed25519 public key')
  const publicKey=createPublicKey({format:'der',type:'spki',key:Buffer.concat([Buffer.from('302a300506032b6570032100','hex'),raw])})
  mkdirSync(join(app,'agent'))
  for(const target of ['amd64','arm64']){
   const name='dg-agent-linux-'+target
   const path=join('dist','agent',name)
   const manifest=readFileSync(path+'.json'),sig=readFileSync(path+'.sig')
   if(manifest.length>4096||!verify(null,manifest,publicKey,sig))throw new Error('Invalid signed manifest')
   const info=JSON.parse(manifest),binary=readFileSync(path)
   if(info.arch!==target||info.protocol!==1||!/^\d+\.\d+\.\d+$/.test(info.version)||binary.length!==info.size||binary.length>32*1024*1024||binary.length===0||createHash('sha256').update(binary).digest('hex')!==info.sha256)throw new Error('Invalid agent artifact')
   for(const [suffix,bytes] of [['',binary],['.json',manifest],['.sig',sig]])writeFileSync(join(app,'agent',name+suffix),bytes)
  }
  linker.push('-X','github.com/k1nderground/DistantGaze/core/internal/workspace.AgentPublicKey='+key)
 }
 const flags=linker.length?['-ldflags='+linker.join(' ')]:[]
 build(os,arch,launcher,'distantgaze',flags)
 const sbom=inventory(os,arch,os==='darwin'?['distantgaze','maclauncher']:['distantgaze'],true)
 json(join(app,'sbom.cdx.json'),sbom)
 json(join(root,name+'.cdx.json'),sbom)
 record(name+'.cdx.json',target,'sbom')
 const archive=name+(os==='linux'?'.tar.gz':'.zip')
 execFileSync('go',['run','./packaging',dir,os==='darwin'?'Start.app':os==='windows'?'Start.exe':'Start',join(root,archive)],{stdio:'inherit'})
 record(archive,target,'client')
}
// Cross-compilation supplies no evidence for these independent acceptance gates.
const gates=[
 ...targets.map(t=>'native-launch-'+t),
 'windows-credential-manager','macos-keychain','linux-secret-service',
 ...['firefox','chrome','edge','safari'].flatMap(b=>['browser-'+b,'native-picker-'+b]),
 'agent-native-amd64','agent-native-arm64','additional-lsp','spellcheck-ru','spellcheck-en',
 'github-authorized-account','production-signing','performance','known-limitations',
 'license-review','security-review','upgrade-and-recovery'
]
const acceptance=Object.fromEntries(gates.map(g=>[g,'pending']))
json(join(root,'manifest.json'),{commit,acceptance,channel:'candidate',signed:false,agentTrust:process.argv.includes('--signed-agent')?'verified-bundle':'disabled',runner,tools,locks,created:new Date().toISOString(),artifacts})
const sums=[...artifacts,{file:'manifest.json',sha256:digest(join(root,'manifest.json'))}]
writeFileSync(join(root,'SHA256SUMS'),sums.map(x=>x.sha256+'  '+x.file+'\n').join(''))
console.log(root)
