import assert from 'node:assert/strict'

export async function matrix({send,js,click,until}){
 const form='.workspace .form'
 async function preference(selector,value,condition){
  const target=JSON.stringify(form+' '+selector)
  await until('settings enabled',()=>js('document.querySelector('+target+')?.matches(":enabled")'))
  if(!await js(condition)){
   await js(`(()=>{const el=document.querySelector(${target});${value===null?'el.click()':"el.value="+JSON.stringify(value)+";el.dispatchEvent(new Event('change',{bubbles:true}))"}})()`)
   await until('saved preference',()=>js(condition))
  }
 }
 const glyph=selector=>js(`(()=>{const n=document.querySelector('${selector}');if(!n)return 0;const r=new Range();r.selectNodeContents(n);return r.getBoundingClientRect().height})()`)
 for(const width of [721,720,390]){
  await send('Emulation.setDeviceMetricsOverride',{width,height:800,deviceScaleFactor:1,mobile:false})
  await until('visible inspector and console at '+width,()=>js(`(()=>{
   const rect=s=>document.querySelector(s).getBoundingClientRect()
   const top=rect('.inspector'),bottom=rect('.console')
   return innerWidth===${width}&&top.height>64&&bottom.height>64&&top.bottom<=bottom.top+1&&rect('.console .xterm').height>16
  })()`))
 }
 for(const [width,height] of [[1024,768],[1440,900]]){
  await send('Emulation.setDeviceMetricsOverride',{width,height,deviceScaleFactor:1,mobile:false})
  for(const lang of ['ru','en'])for(const theme of ['light','dark']){
   let prevCell=0,prevGlyph=0,prevDiff=0
   for(const scale of [100,125,150]){
    await click('.studioRail button:nth-of-type(6)')
    await preference('label:first-child select',lang,`document.documentElement.lang==='${lang}'`)
    await preference('button[title]',null,`document.documentElement.dataset.theme==='${theme}'`)
    await preference('label:nth-of-type(2) select',String(scale),`document.documentElement.style.fontSize==='${scale}%'`)
    await click('.workspace > button')
    await until('larger terminal cells',()=>js(`window.shellNode.isConnected&&window.shellNode.querySelector('.xterm-rows>div').getBoundingClientRect().height>${prevCell}`))
    prevCell=await js("window.shellNode.querySelector('.xterm-rows>div').getBoundingClientRect().height")
    assert.ok(await js(`(()=>{
     const box=s=>document.querySelector(s).getBoundingClientRect()
     const left=box('.explorerPane'),right=box('.inspector'),bottom=box('.console'),rail=box('.studioRail')
     return left.width>0&&right.width>0&&bottom.height>0&&left.right<=right.left+1&&right.bottom<=bottom.top+1&&right.right<=rail.left+1&&rail.right<=innerWidth+1
    })()`))
    const pane='.gitPane:not([hidden])'
    if(!await js(`document.querySelector('${pane} .diffLines code')?.offsetWidth>0`)){
     await until('staged row available',()=>js(`!!document.querySelector('${pane} button[title$="note.txt"]')`))
     await click(pane+' button[title$="note.txt"]')
     await js(`[...document.querySelectorAll('${pane} .gitDetail button')].find(b=>b.textContent==='Index').click();true`)
    }
    prevDiff=await until('larger real diff text',async()=>{
     const size=await glyph(pane+' .diffLines code')
     return size>prevDiff&&size
    })
    await click('.studioRail button:nth-of-type(2)')
    prevGlyph=await until('larger Monaco glyphs',async()=>{
     const size=await glyph('.remoteEditor .view-line span span')
     return size>prevGlyph&&size
    })
    await click('.studioRail button')
   }
  }
 }
 await send('Emulation.clearDeviceMetricsOverride')
}

// Only the named disposable fixture, already running with /bin/sh.
export async function execContinuity({send,js,click,until}){
 const pane='.dockerPane:not([hidden])'
 await until('fixture container',()=>js(`[...document.querySelectorAll('${pane} .containerName:enabled')].some(b=>b.textContent==='dg-e11-exec')`))
 await js(`[...document.querySelectorAll('${pane} .containerName')].find(b=>b.textContent==='dg-e11-exec').click();true`)
 const bar=pane+' fieldset>.bar'
 await click(bar+' button:last-child')
 const screen=pane+' .execHost .xterm-rows'
 const read=()=>js(`document.querySelector('${screen}')?.textContent||''`)
 await until('Exec ready',async()=>!!(await read()).trim())
 async function line(text){
  await js(`document.querySelector('${pane} .execHost textarea').focus();true`)
  await send('Input.insertText',{text})
  await send('Input.dispatchKeyEvent',{type:'keyDown',key:'Enter',code:'Enter',windowsVirtualKeyCode:13,text:'\r'})
  await send('Input.dispatchKeyEvent',{type:'keyUp',key:'Enter',code:'Enter',windowsVirtualKeyCode:13})
 }
 await line('export DG_E11=alive; echo FIRST-$$')
 const pid=await until('shell PID',async()=>/FIRST-(\d+)/.exec(await read())?.[1])
 for(const n of [3,2,4,5])await click(bar+' button:nth-of-type('+n+')')
 await line('echo SECOND-$$-$DG_E11')
 await until('same PID and exported variable',async()=>(await read()).includes('SECOND-'+pid+'-alive'))
 assert.ok((await read()).includes('FIRST-'+pid))
}

// Hold delivery of the actual stage response in the disposable renderer.
// Forward all sends immediately. Never print or return protocol frames.
export async function delayedStage({js,until,dir}){
 const row='.gitPane:not([hidden]) .gitRow:has(button[title$="note.txt"])'
 await until('stage ready',()=>js(`!!document.querySelector('${row} button:nth-child(2):enabled')`))
 const form='.gitPane:not([hidden]) .gitCommit'
 const readDraft=()=>js(`[...document.querySelectorAll('${form} input,${form} textarea')].map(el=>el.value)`)
 const editDraft=async values=>{
  await js(`(()=>{
   const values=${JSON.stringify(values)}
   document.querySelectorAll('${form} input,${form} textarea').forEach((el,i)=>{
    Object.getOwnPropertyDescriptor(Object.getPrototypeOf(el),'value').set.call(el,values[i])
    el.dispatchEvent(new Event('input',{bubbles:true}))
   })
  })()`)
  assert.deepEqual(await readDraft(),values)
 }
 const original=['draft A','line 1\nline 2']
 await editDraft(original)
 await js(`(()=>{
  const send=WebSocket.prototype.send,ask=window.confirm
  window.stageCalls=0
  WebSocket.prototype.send=function(data){
   if(typeof data==='string'&&data.includes('"action":"git-action"')){
    window.stageCalls++
    const message=this.onmessage,close=this.onclose
    const queue=[]
    this.onmessage=e=>queue.push(()=>message.call(this,e))
    this.onclose=e=>queue.push(()=>close.call(this,e))
    window.releaseStage=()=>{
     this.onmessage=message;this.onclose=close
     WebSocket.prototype.send=send
     queue.forEach(deliver=>deliver())
    }
    window.receivedStage=()=>queue.length>0
   }
   return send.call(this,data)
  }
  try{
   window.confirm=text=>text.startsWith('stage')&&text.includes('/home/dg_e08_alice/dg-')
   document.querySelector('${row} button:nth-child(2)').click()
  }finally{window.confirm=ask}
 })()`)
 await until('stage response pending',()=>js('!!window.receivedStage?.()'))
 assert.ok(await js(`(()=>{
  const close=document.querySelector('.toolStrip [aria-selected=true]+button')
  const server=document.querySelector('.ssh .tabs [aria-selected=true]+button')
  const rail=document.querySelector('.studioRail button:last-child')
  if(!server.disabled||!rail.disabled)return false
  server.click();rail.click();close.click()
  return close.disabled&&close.isConnected&&window.stageCalls===1
 })()`))
 const navigate=path=>js(`(()=>{
  const el=document.querySelector('.explorerPane .bar input')
  Object.getOwnPropertyDescriptor(HTMLInputElement.prototype,'value').set.call(el,${JSON.stringify(path)})
  el.dispatchEvent(new Event('input',{bubbles:true}))
  el.dispatchEvent(new KeyboardEvent('keydown',{key:'Enter',bubbles:true}))
 })()`)
 await navigate(dir+'/repo-b')
 await until('Explorer B',()=>js("document.querySelector('.crumbs').textContent.includes('repo-b')"))
 await js('window.releaseStage();true')
 await until('actual stage result',()=>js("document.querySelector('.gitPane:not([hidden])').textContent.includes('git · stage')&&!document.querySelector('.toolStrip [aria-selected=true]+button').disabled"))
 assert.equal(await js('window.stageCalls'),1)
 await until('follow B after A settles',()=>js(`document.querySelector('.gitPane:not([hidden]) .gitToolbar select').title===${JSON.stringify(dir+'/repo-b')}`))
 assert.ok(await js(`document.querySelector('.gitPane:not([hidden]) .gitNotice').textContent.includes(${JSON.stringify(dir)})`))
 await until('B commit form',async()=>(await readDraft()).length===2)
 assert.deepEqual(await readDraft(),['',''])
 await editDraft(['draft B','other description'])
 await navigate(dir)
 await until('back to A',()=>js("!!document.querySelector('.fileRow[title$=\"/note.txt\"]')"))
 await until('A restores its own draft',async()=>(await readDraft())[0]===original[0])
 assert.deepEqual(await readDraft(),original)
}
