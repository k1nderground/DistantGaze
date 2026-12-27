// Explicit opt-in. The input directory is the fresh output of make candidates.
import test from 'node:test'
import assert from 'node:assert/strict'
import {createHash} from 'node:crypto'
import {readFileSync} from 'node:fs'

const prefix=process.env.DG_CANDIDATE_COMMIT
test('T45 unsigned candidate inventory and checksums',{skip:!prefix},()=>{
 assert.match(prefix,/^[a-f0-9]{12}$/)
 const read=name=>readFileSync(new URL('../../dist/candidate-'+prefix+'-all/'+name,import.meta.url))
 const digest=name=>createHash('sha256').update(read(name)).digest('hex')
 const m=JSON.parse(read('manifest.json'))
 assert.equal(m.commit.slice(0,12),prefix)
 assert.equal(m.signed,false)
 assert.equal(m.agentTrust,'disabled')
 const expected=new Set(['manifest.json'])
 for(const target of ['windows-amd64','darwin-amd64','darwin-arm64','linux-amd64','linux-arm64']){
  const linux=target.startsWith('linux-')
  const client='DistantGaze-'+target
  expected.add(client+(linux?'.tar.gz':'.zip'))
  expected.add(client+'.cdx.json')
  if(linux){
   const agent='dg-agent-'+target
   for(const suffix of ['','.json','.cdx.json'])expected.add(agent+suffix)
   const meta=JSON.parse(read(agent+'.json'))
   assert.equal(meta.sha256,digest(agent))
   assert.equal(meta.size,read(agent).length)
   assert.equal('linux-'+meta.arch,target)
  }
  assert.equal(m.acceptance['native-launch-'+target],'pending')
 }
 assert.equal(m.artifacts.length,expected.size-1)
 const sums=String(read('SHA256SUMS')).trim().split('\n')
 assert.equal(sums.length,expected.size)
 for(const name of expected){
  const checksum=digest(name)
  assert.ok(sums.includes(checksum+'  '+name))
  if(name!=='manifest.json')assert.equal(m.artifacts.find(a=>a.file===name)?.sha256,checksum)
  if(name.endsWith('.cdx.json')){
   const bom=JSON.parse(read(name))
   assert.equal(bom.bomFormat,'CycloneDX')
   assert.equal(bom.metadata.component.version,m.commit)
   assert.ok(bom.components.every(c=>c.name&&c.version))
   if(name.startsWith('DistantGaze-'))assert.ok(bom.components.some(c=>c.name==='@novnc/novnc'))
  }
 }
})
