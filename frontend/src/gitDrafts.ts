export type CommitDraft={message:string,description:string}

// One map per Git pane. Keep the sixteen most recently edited repositories.
export function saveDraft(old:ReadonlyMap<string,CommitDraft>,key:string,draft:CommitDraft){
 const next=new Map(old)
 next.delete(key)
 if(key&&(draft.message||draft.description))next.set(key,draft)
 if(next.size>16){
  const oldest=next.keys().next().value
  if(oldest!==undefined)next.delete(oldest)
 }
 return next
}

export function clearDraft(old:Map<string,CommitDraft>,key:string,submitted:CommitDraft|undefined){
 if(!submitted||old.get(key)!==submitted)return old
 const next=new Map(old)
 next.delete(key)
 return next
}
