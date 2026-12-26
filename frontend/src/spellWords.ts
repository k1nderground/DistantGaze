export type SpellSegment={line:number,column:number,text:string}
export type SpellWord={line:number,column:number,word:string}
export function findWords(parts:SpellSegment[]){
 const words:SpellWord[]=[]
 for(const part of parts){
  for(const m of part.text.matchAll(/[A-Za-zА-Яа-яЁё]+(?:['’][A-Za-zА-Яа-яЁё]+)?/g)){
   const word=m[0],start=m.index??0
   if(word.length<3||word.length>60||/[a-zа-яё][A-ZА-ЯЁ]/.test(word)||/^[A-ZА-ЯЁ]+$/.test(word)||/[A-Za-z]/.test(word)&&/[А-Яа-яЁё]/.test(word))continue
   if(/[_\d]/.test(part.text[start-1]??'')||/[_\d]/.test(part.text[start+word.length]??''))continue
   words.push({line:part.line,column:part.column+start,word})
   if(words.length>=20000)return words
  }
 }
 return words
}
