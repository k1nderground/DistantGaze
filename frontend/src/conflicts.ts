import {join,parent,run,type Command} from './files.ts'
import type {Remote,FileConfirmation} from './generated.ts'
import type {Words} from './words.ts'

export async function resolveConflict(remote:Remote,cmd:Command,t:Words,options:Parameters<typeof run>[2],execute=run){
 for(;;){
  try{await execute(remote,cmd,options);return true}
  catch(e){
   if(cmd.token||!(e instanceof Error)||e.message!=='CONFLICT'||!['move','copy','upload'].includes(cmd.action))throw e
   const dest=(cmd.action==='upload'?cmd.path:cmd.dest)!
   const choice=prompt([dest,t.CONFLICT,'1 · '+t.skip,'2 · '+t.move,'3 · '+t.overwrite,t.cancel].join('\n'))
   if(choice==='1')return false
   if(choice==='2'){
    const name=prompt(t.move,dest.slice(dest.lastIndexOf('/')+1))
    if(name===null)throw Error('CANCELED')
    if(!name||name.includes('/')||name.includes('\0')||name==='.'||name==='..')throw Error('INVALID')
    cmd={...cmd,[cmd.action==='upload'?'path':'dest']:join(parent(dest),name)}
   }else if(choice==='3'){
    const {token}=await execute<FileConfirmation>(remote,{...cmd,query:cmd.action,action:'overwrite'},{signal:options?.signal})
    if(!confirm(dest+'\n'+t.overwrite+'?'))throw Error('CANCELED')
    cmd={...cmd,token}
   }else throw Error('CANCELED')
  }
 }
}
