// Run from the repository root after building the frontend. Never reuse
// a previous bundle: portable data may be present there.
import {mkdirSync,writeFileSync,copyFileSync,readFileSync,readdirSync} from 'node:fs'
import {join} from 'node:path'
import {execFileSync} from 'node:child_process'
import {createHash} from 'node:crypto'

const os={win32:'windows',linux:'linux',darwin:'darwin'}[process.platform]
const arch={x64:'amd64',arm64:'arm64'}[process.arch]
if(!os||!arch)throw new Error('Unsupported target')
mkdirSync('dist',{recursive:true})
const name='DistantGaze-'+os+'-'+arch+'-'+Date.now()
const dir=join('dist',name)
mkdirSync(dir)
const app=join(dir,'app')
mkdirSync(app)
for(const file of ['LICENSE','THIRD_PARTY_NOTICES.md','README.md','README.ru.md'])copyFileSync(file,join(app,file))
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
let launcher=join(dir,os==='windows'?'Start.exe':'Start')
if(os==='darwin'){
 const contents=join(dir,'Start.app/Contents')
 mkdirSync(join(contents,'MacOS'),{recursive:true})
 copyFileSync('packaging/Info.plist',join(contents,'Info.plist'))
 execFileSync('go',['build','-trimpath','-o',join(contents,'MacOS/Start'),'./core/cmd/maclauncher'],{stdio:'inherit'})
 launcher=join(app,'DistantGazeCore')
}
const flags=os==='windows'?['-ldflags=-H=windowsgui']:[]
execFileSync('go',['build','-trimpath',...flags,'-o',launcher,'./core/cmd/distantgaze'],{stdio:'inherit',env:{...process.env,CGO_ENABLED:'0'}})
const archive=name+(os==='linux'?'.tar.gz':'.zip')
if(os==='linux')execFileSync('tar',['-czf','../'+archive,'Start','app'],{cwd:dir})
else if(os==='darwin')execFileSync('/usr/bin/zip',['-q','-r','-X','../'+archive,'Start.app','app','-x','*.DS_Store','*/._*','._*'],{cwd:dir})
else execFileSync('tar.exe',['-a','-cf','../'+archive,'Start.exe','app'],{cwd:dir})
const sum=createHash('sha256').update(readFileSync(join('dist',archive))).digest('hex')
writeFileSync(join('dist',archive+'.sha256'),sum+'  '+archive+'\n')
console.log(dir)
