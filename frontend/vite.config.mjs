// xterm 6 creates three style elements without a nonce option. Keep the
// adaptation local to this pinned module and fail closed on upstream changes.
export default {
 plugins:[{
 name:'monaco-style-nonce', enforce:'pre', transform(code,id){
  if(!id.includes('/monaco-editor/esm/vs/')||!/(domStylesheets|contextview)\.js$/.test(id))return
  return code.replace(/(?:document|owner\.ownerDocument)\.createElement\('style'\)/g,expr=>`Object.assign(${expr},{nonce:document.querySelector('meta[name=dg-style]').content})`)
 }
 },{
  name:'terminal-style-nonce',
  enforce:'pre',
  transform(code,id){
   if(!id.endsWith('/@xterm/xterm/lib/xterm.mjs'))return
   let count=0
   const output=code.replace(/(?:this\._document|\w+\.mainDocument)\.createElement\("style"\)/g,expr=>{
    count++
    return `Object.assign(${expr},{nonce:document.querySelector('meta[name=dg-style]').content})`
   })
   if(count!==3)throw new Error('Review terminal style creation before updating xterm')
   return output
  }
 }]
}
