import {test} from 'node:test'
import assert from 'node:assert/strict'
import {allowsPaletteShortcut,dismissPalette} from '../src/paletteScope.ts'
import {eligibleTransfers,transferReceipt} from '../src/transferPlan.ts'
import {readFileSync} from 'node:fs'

const event={key:'p',shiftKey:true,ctrlKey:true,metaKey:false,altKey:false,isComposing:false,defaultPrevented:false}
test('T37 palette preserves terminal/Monaco/noVNC keyboard ownership',()=>{
 assert.equal(allowsPaletteShortcut(event,null),true)
 assert.equal(allowsPaletteShortcut({...event,ctrlKey:false,metaKey:true},null),true)
 for(const field of ['altKey','isComposing','defaultPrevented'])assert.equal(allowsPaletteShortcut({...event,[field]:true},null),false)
 for(const selector of ['.xterm','.monaco-editor','.rfbScreen','.remoteChrome','dialog'])assert.equal(allowsPaletteShortcut(event,{closest:s=>s.includes(selector)?{}:null}),false)
 assert.equal(allowsPaletteShortcut({...event,key:'c'},null),false)
 assert.equal(allowsPaletteShortcut({...event,shiftKey:false},null),false)
})
test('T37 transfers queue only local explicit sources with bounded request order and no failed replay',()=>{
 const items=['a','b','c','d','e'].map(id=>({id,state:id==='e'?'unknown':'queued',direction:'download'}))
 const sources=new Map(items.map(x=>[x.id,{}])),blocked=new Set(['b']),running=new Map([['a',{}]])
 assert.deepEqual(eligibleTransfers(items,sources,running,blocked,2).map(x=>x.id),['c'])
 assert.deepEqual(eligibleTransfers(items,new Map(),new Map(),new Set(),2),[])
 assert.deepEqual(eligibleTransfers(items,sources,new Map(),blocked,2).map(x=>x.id),['a','c'])
 assert.equal(transferReceipt({state:'succeeded',direction:'download'},'IO_ERROR'),'local-failed')
 assert.equal(transferReceipt({state:'succeeded',direction:'download'}),'delivered')
 assert.equal(transferReceipt({state:'unknown',direction:'upload'}),'unknown')
})
test('T38 snapshot and transfer wire contract contain no persisted content or live grants',()=>{
 const {components:{schemas}}=JSON.parse(readFileSync(new URL('../../contracts/openapi.json',import.meta.url)))
 assert.deepEqual(Object.keys(schemas.LayoutEditor.properties).sort(),['column','draft','line','path'])
 assert.deepEqual(Object.keys(schemas.LayoutTerminal.properties).sort(),['id','mode','path'])
 assert.deepEqual(Object.keys(schemas.LayoutTool.properties).sort(),['context','id','kind','profile','project'])
 assert.equal(schemas.Layout.additionalProperties,false)
 assert.ok(schemas.TransferInfo.properties.state.enum.includes('unknown'))
 assert.ok(schemas.TransferInfo.properties.state.enum.includes('paused'))
 assert.ok(!schemas.TransferRequest.properties.op.enum.includes('resume'))
})

test('palette dismisses on Escape or toggle inside its dialog',()=>{
 const escape={...event,key:'Escape',ctrlKey:false,shiftKey:false}
 assert.equal(dismissPalette(escape),true)
 assert.equal(dismissPalette(event),true)
 assert.equal(dismissPalette({...event,ctrlKey:false,metaKey:true}),true)
 assert.equal(dismissPalette({...escape,isComposing:true}),false)
 assert.equal(dismissPalette({...event,defaultPrevented:true}),false)
 assert.equal(dismissPalette({...escape,key:'Enter'}),false)
})
