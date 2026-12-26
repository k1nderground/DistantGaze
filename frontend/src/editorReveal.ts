// A tab switch and Monaco's setModel happen in separate React phases.
// Retain the requested location until that exact model is actually active.
export class RevealQueue<Model,Location>{
 private pending?:{model:Model,location:Location}
 request(model:Model,location:Location){this.pending={model,location}}
 take(model:Model|null):Location|undefined{
  if(!this.pending||this.pending.model!==model)return
  const result=this.pending.location
  this.pending=undefined
  return result
 }
 clear(model:Model){if(this.pending?.model===model)this.pending=undefined}
}
