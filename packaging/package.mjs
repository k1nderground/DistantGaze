// Run from the repository root after building the frontend. Never reuse
// a previous bundle: portable data may be present there.
import {mkdirSync,writeFileSync,copyFileSync,readFileSync,readdirSync} from 'node:fs'
import {join} from 'node:path'
import {execFileSync} from 'node:child_process'
import {createHash,createPublicKey,verify} from 'node:crypto'

const os={win32:'windows',linux:'linux',darwin:'darwin'}[process.platform]
const arch={x64:'amd64',arm64:'arm64'}[process.arch]
if(!os||!arch)throw new Error('Unsupported target')
mkdirSync('dist',{recursive:true})
const name='DistantGaze-'+os+'-'+arch+'-'+Date.now()
const dir=join('dist',name)
mkdirSync(dir)
const app=join(dir,'app')
mkdirSync(app)
for(const file of ['LICENSE','THIRD_PARTY_NOTICES.md','README.md','README.ru.md','AGENT.md'])copyFileSync(file,join(app,file))
const licenseDir=join(app,'licenses')
mkdirSync(licenseDir)
const modules=execFileSync('go',['list','-m','-f','{{if .Dir}}{{.Path}} {{.Dir}}{{end}}','all'],{encoding:'utf8'})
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
 execFileSync('go',['build','-trimpath','-o',join(contents,'MacOS/Start'),'./core/cmd/maclauncher'],{stdio:'inherit'})
 launcher=join(app,'DistantGazeCore')
}
const linker=os==='windows'?['-H=windowsgui']:[]
const key=process.env.DG_AGENT_PUBLIC_KEY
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
execFileSync('go',['build','-trimpath',...flags,'-o',launcher,'./core/cmd/distantgaze'],{stdio:'inherit',env:{...process.env,CGO_ENABLED:'0'}})
const archive=name+(os==='linux'?'.tar.gz':'.zip')
if(os==='linux')execFileSync('tar',['-czf','../'+archive,'Start','app'],{cwd:dir})
else if(os==='darwin')execFileSync('/usr/bin/zip',['-q','-r','-X','../'+archive,'Start.app','app','-x','*.DS_Store','*/._*','._*'],{cwd:dir})
else execFileSync('tar.exe',['-a','-cf','../'+archive,'Start.exe','app'],{cwd:dir})
const sum=createHash('sha256').update(readFileSync(join('dist',archive))).digest('hex')
writeFileSync(join('dist',archive+'.sha256'),sum+'  '+archive+'\n')
console.log(dir)
