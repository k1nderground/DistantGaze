import type {GitCommit} from './generated.ts'
export type GraphEdge={from:number,to:number,color:number}
export type GraphRow={commit:GitCommit,lane:number,color:number,edges:GraphEdge[],incoming:{lane:number,color:number}[],width:number}
// A lane represents a real pending commit SHA. Every edge either continues
// that SHA or connects this commit to one of its actual parents; unrendered
// ancestors remain in frontier for pagination instead of invented commits.
export function gitGraph(commits:GitCommit[]){
 let lanes:{sha:string,color:number}[]=[],nextColor=0
 const rows:GraphRow[]=[]
 for(const commit of commits){
  if(!lanes.some(l=>l.sha===commit.sha))lanes.push({sha:commit.sha,color:nextColor++})
  const before=lanes.slice(),lane=before.findIndex(l=>l.sha===commit.sha),color=before[lane].color
  lanes=before.filter(l=>l.sha!==commit.sha)
  let insertion=Math.min(lane,lanes.length)
  for(const [i,sha] of commit.parents.entries()){
   if(lanes.some(l=>l.sha===sha))continue
   lanes.splice(insertion++,0,{sha,color:i===0?color:nextColor++})
  }
  const edges:GraphEdge[]=[]
  before.forEach((l,i)=>{if(l.sha!==commit.sha){const target=lanes.findIndex(x=>x.sha===l.sha);if(target>=0)edges.push({from:i,to:target,color:l.color})}})
  for(const sha of commit.parents){const target=lanes.findIndex(x=>x.sha===sha);if(target>=0)edges.push({from:lane,to:target,color:lanes[target].color})}
  rows.push({commit,lane,color,edges,incoming:before.map((l,i)=>({lane:i,color:l.color})),width:Math.max(before.length,lanes.length)})
 }
 return {rows,frontier:lanes.map(l=>l.sha)}
}
