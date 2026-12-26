import nspell from 'nspell'
import enAff from '../node_modules/dictionary-en/index.aff?raw'
import enDic from '../node_modules/dictionary-en/index.dic?raw'
import ruAff from '../node_modules/dictionary-ru/index.aff?raw'
import ruDic from '../node_modules/dictionary-ru/index.dic?raw'
import {findWords,type SpellSegment} from './spellWords.ts'
let english:ReturnType<typeof nspell>|undefined,russian:ReturnType<typeof nspell>|undefined
self.onmessage=(e:MessageEvent<{id:number,segments:SpellSegment[],custom:string[]}>)=>{
 try{
  const {id,segments,custom}=e.data
  const allowed=new Set(custom.map(w=>w.toLocaleLowerCase()))
  const mistakes=[]
  for(const word of findWords(segments)){
   if(allowed.has(word.word.toLocaleLowerCase()))continue
   const correct=/[А-Яа-яЁё]/.test(word.word)?(russian??=nspell(ruAff,ruDic)).correct(word.word):(english??=nspell(enAff,enDic)).correct(word.word)
   if(!correct)mistakes.push(word)
   if(mistakes.length>=200)break
  }
  self.postMessage({id,mistakes})
 }catch{self.postMessage({id:e.data.id,error:'SPELL_FAILED'})}
}
