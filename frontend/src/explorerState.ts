export type BatchResult={total:number,succeeded:number,errors:string[],canceled:boolean}
export function batchCounts(result:BatchResult){
 const {total,succeeded,errors}=result
 return {total,succeeded,failed:errors.length,skipped:total-succeeded-errors.length}
}

export function selectionRange(rows:{path:string}[],anchor:string,cursor:number){
 const start=rows.findIndex(row=>row.path===anchor)
 if(start<0)return [rows[cursor].path]
 return rows.slice(Math.min(start,cursor),Math.max(start,cursor)+1).map(row=>row.path)
}
