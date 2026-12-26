// LSP can return Location, Location[] or LocationLink[]. For a LocationLink
// navigate to the symbol's selection, not the beginning of its enclosing range.
export function definitionEntries(value:any){
 const items=Array.isArray(value)?value:value?[value]:[]
 return items.slice(0,500).flatMap(item=>{
  const uri=item?.targetUri??item?.uri
  const range=item?.targetSelectionRange??item?.range??item?.targetRange
  return typeof uri==='string'&&range?[{uri,range}]:[]
 })
}
