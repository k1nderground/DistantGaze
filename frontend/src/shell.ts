export function shellMode(mode:string,shell:string|undefined,consent:boolean,ask:()=>boolean){
 if(mode!=='auto'&&mode!=='bash')return mode
 if(!shell?.endsWith('/bash')||(!consent&&!ask()))return ''
 return 'bash'
}
