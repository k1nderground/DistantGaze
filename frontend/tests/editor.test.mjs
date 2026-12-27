import {test} from 'node:test'
import assert from 'node:assert/strict'
import {readFileSync} from 'node:fs'
import {decodeText,encodeText,editorLanguage} from '../src/editorEncoding.ts'
import {findWords} from '../src/spellWords.ts'
import nspell from 'nspell'

test('T17 roundtrip UTF-8/UTF-16 BOM, emoji, Cyrillic and all supported line endings',()=>{
 for(const encoding of ['UTF-8','UTF-8 BOM','UTF-16 LE','UTF-16 BE']){
  for(const eol of ['LF','CRLF','CR']){
   const text='Здравствуй, 😀!\nsecond\n'
   const raw=encodeText(text,{encoding,eol})
   const result=decodeText(raw)
   assert.equal(result.text,text)
   assert.deepEqual(result.format,{encoding,eol})
   assert.deepEqual(encodeText(result.text,result.format),raw)
  }
 }
})
test('T17 unsupported encoding, binary and mixed line endings never silently convert',()=>{
 assert.throws(()=>decodeText(Uint8Array.from([0xff,0xff])),/UNSUPPORTED_ENCODING/)
 assert.throws(()=>decodeText(Uint8Array.from([65,0,66])),/BINARY/)
 assert.throws(()=>decodeText(Uint8Array.from([0xff,0xfe,65])),/UNSUPPORTED_ENCODING/)
 const mixed=decodeText(new TextEncoder().encode('a\r\nb\nc\r'))
 assert.equal(mixed.format.eol,'mixed')
 assert.throws(()=>encodeText(mixed.text,mixed.format),/MIXED_EOL/)
})
test('T19 language mappings and local Russian/English spelling',()=>{
 for(const [path,lang] of Object.entries({'test.py':'python','app.ts':'typescript','app.js':'javascript','code.cpp':'cpp','code.c':'c','lib.rs':'rust','main.go':'go','a.html':'html','a.css':'css','a.json':'json','a.yaml':'yaml','run.sh':'shell','README.md':'markdown'}))assert.equal(editorLanguage(path),lang)
 const words=findWords([{line:7,column:5,text:'Hello Привет foo_bar camelCase ABC test123 writting'}])
 assert.deepEqual(words.map(w=>w.word),['Hello','Привет','writting'])
 assert.equal(words[0].column,5)
 const dictionaries=Object.fromEntries(['en','ru'].map(lang=>{
  const aff=readFileSync(new URL('../node_modules/dictionary-'+lang+'/index.aff',import.meta.url),'utf8')
  const dic=readFileSync(new URL('../node_modules/dictionary-'+lang+'/index.dic',import.meta.url),'utf8')
  return [lang,nspell(aff,dic)]
 }))
 assert.equal(dictionaries.en.correct('hello'),true)
 assert.equal(dictionaries.ru.correct('привет'),true)
 assert.equal(dictionaries.en.correct('zzzzmisspelt'),false)
 assert.equal(dictionaries.ru.correct('фффприввет'),false)
})
test('T17-19 generated stream contract lists editor, draft and LSP actions',()=>{
 const spec=JSON.parse(readFileSync(new URL('../../contracts/openapi.json',import.meta.url)))
 const actions=spec.components.schemas.StreamRequest.properties.action.enum
 for(const op of ['editor-open','editor-save','draft-grant','draft-list','draft-open','draft-put','draft-delete','lsp'])assert.ok(actions.includes(op))
})

import {modelAuthority,workspaceIdentity,sameWorkspace,reconcileWorkspaceViews} from '../src/editorIdentity.ts'
test('verified UID subject partitions workspace buffers while preserving same-identity reconnect',()=>{
 const profile={id:'fixture'}
 const before={sid:'a123',generation:1,subject:'a'.repeat(64),identityVerified:true,profileId:profile.id,state:'ready',stale:false}
 const same={...before,generation:2}
 const changed={...before,generation:2,subject:'b'.repeat(64)}
 assert.equal(modelAuthority(before),modelAuthority(same))
 assert.notEqual(modelAuthority(before),modelAuthority(changed))
 assert.match(modelAuthority(before),/^[a-z0-9-]+$/)
 assert.equal(sameWorkspace(before,same),false)
 assert.equal(sameWorkspace(changed,changed),true)
 assert.equal(workspaceIdentity(before),workspaceIdentity(same))
 assert.notEqual(workspaceIdentity(before),workspaceIdentity(changed))
 const old={key:workspaceIdentity(before),remote:before,profile},retained=new Set([old.key]),leases=new Map()
 const fresh={...before,sid:'A123'}
 const queued={sid:before.sid,generation:before.generation,subject:before.subject}
 const [live,offline]=reconcileWorkspaceViews([old],[fresh],[profile],retained,leases)
 assert.notEqual(live.key,offline.key)
 assert.notEqual(modelAuthority(live.remote),modelAuthority(offline.remote))
 assert.equal(sameWorkspace(queued,live.remote),false)
 assert.equal(sameWorkspace(queued,changed),false)
 assert.ok(offline.remote.stale&&sameWorkspace(queued,offline.remote))
 const reconnect=reconcileWorkspaceViews([old],[same],[profile],retained,leases)
 assert.equal(reconnect.length,1);assert.equal(reconnect[0].remote,same)
 const split=reconcileWorkspaceViews([old],[changed],[profile],retained,leases)
 assert.equal(split.length,2)
 assert.equal(split[0].remote,changed)
 assert.equal(split[1].remote.stale,true)
 assert.equal(split[1].remote.subject,before.subject)
 assert.equal(split[1].remote.generation,before.generation)
 assert.equal(sameWorkspace(changed,split[1].remote),false)
 const unknown1={...before,subject:'c'.repeat(64),identityVerified:false},unknown2={...unknown1,subject:'d'.repeat(64),generation:2}
 assert.notEqual(modelAuthority(unknown1),modelAuthority(unknown2))
 assert.notEqual(modelAuthority(unknown2),modelAuthority(changed))
})

import {lspInitialize} from '../src/lspInitialize.ts'
test('LSP initializes fixed workspace without unsupported dynamic folder requests',()=>{
 const init=lspInitialize('/home/dev/pkg','file:///home/dev/pkg')
 assert.equal(init.rootUri,'file:///home/dev/pkg')
 assert.equal(init.rootPath,'/home/dev/pkg')
 assert.deepEqual(init.workspaceFolders,[{uri:init.rootUri,name:'pkg'}])
 assert.equal(Object.hasOwn(init.capabilities.workspace,'workspaceFolders'),false)
 assert.equal(init.capabilities.workspace.configuration,true)
 assert.equal(init.capabilities.workspace.applyEdit,false)
 assert.deepEqual(init.capabilities.workspace.workspaceEdit.resourceOperations,[])
 assert.deepEqual(init.capabilities.general.positionEncodings,['utf-16'])
 assert.deepEqual(init.capabilities.textDocument.completion.completionItem.resolveSupport.properties,['documentation','detail'])
})

import {RevealQueue} from '../src/editorReveal.ts'
test('Definition and Problems navigation wait for the exact target model before consuming cursor position',()=>{
 const pending=new RevealQueue()
 const original={},target={},unrelated={}
 const position={lineNumber:2,column:9}
 pending.request(target,position)
 assert.equal(pending.take(original),undefined)
 assert.equal(pending.take(unrelated),undefined)
 assert.deepEqual(pending.take(target),position)
 assert.equal(pending.take(target),undefined)
 pending.request(target,position);pending.clear(target)
 assert.equal(pending.take(target),undefined)
})

import {validCompletionRange} from '../src/editorCompletion.ts'
test('Semantic completion only applies an exact same-line range at requested caret',()=>{
 const caret={lineNumber:7,column:8},valid={startLineNumber:7,endLineNumber:7,startColumn:8,endColumn:8}
 assert.equal(validCompletionRange(valid,caret,12),true)
 assert.equal(validCompletionRange({...valid,startColumn:5,endColumn:10},caret,12),true)
 assert.equal(validCompletionRange({...valid,endLineNumber:8},caret,20),false)
 assert.equal(validCompletionRange({...valid,startColumn:9,endColumn:10},caret,12),false)
 assert.equal(validCompletionRange({...valid,endColumn:50},caret,12),false)
})

import {definitionEntries} from '../src/editorDefinition.ts'
test('LSP definition toolbar and native provider share Location/LocationLink selection targets',()=>{
 const symbol={start:{line:2,character:8},end:{line:2,character:15}},container={start:{line:0,character:0},end:{line:5,character:0}}
 const uri='file:///home/dev/pkg/library.py'
 assert.deepEqual(definitionEntries([{targetUri:uri,targetRange:container,targetSelectionRange:symbol}]),[{uri,range:symbol}])
 assert.deepEqual(definitionEntries({uri,range:symbol}),[{uri,range:symbol}])
 assert.deepEqual(definitionEntries([{targetRange:container},{uri}]),[])
})
