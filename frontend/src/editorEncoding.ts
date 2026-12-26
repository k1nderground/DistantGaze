export type Encoding='UTF-8'|'UTF-8 BOM'|'UTF-16 LE'|'UTF-16 BE'
export type TextFormat={encoding:Encoding,eol:'LF'|'CRLF'|'CR'|'mixed'}
export function decodeText(bytes:Uint8Array):{text:string,format:TextFormat}{
 let encoding:Encoding='UTF-8',decoder='utf-8',start=0
 if(bytes[0]===0xef&&bytes[1]===0xbb&&bytes[2]===0xbf){encoding='UTF-8 BOM';start=3}
 else if(bytes[0]===0xff&&bytes[1]===0xfe){encoding='UTF-16 LE';decoder='utf-16le';start=2}
 else if(bytes[0]===0xfe&&bytes[1]===0xff){encoding='UTF-16 BE';decoder='utf-16be';start=2}
 let text:string
 try{text=new TextDecoder(decoder,{fatal:true,ignoreBOM:true}).decode(bytes.subarray(start))}catch{throw Error('UNSUPPORTED_ENCODING')}
 if(/[\x00-\x08\x0b\x0c\x0e-\x1f]/.test(text))throw Error('BINARY')
 const found=text.match(/\r\n|\n|\r/g)??[]
 const endings=new Set(found)
 const eol=endings.size>1?'mixed':found[0]==='\r\n'?'CRLF':found[0]==='\r'?'CR':'LF'
 return {text:text.replace(/\r\n|\r/g,'\n'),format:{encoding,eol}}
}
export function encodeText(text:string,format:TextFormat){
 if(format.eol==='mixed')throw Error('MIXED_EOL')
 const normalized=text.replace(/\r\n|\r/g,'\n').replace(/\n/g,format.eol==='CRLF'?'\r\n':format.eol==='CR'?'\r':'\n')
 if(format.encoding==='UTF-8')return new TextEncoder().encode(normalized)
 if(format.encoding==='UTF-8 BOM'){const body=new TextEncoder().encode(normalized);const out=new Uint8Array(body.length+3);out.set([0xef,0xbb,0xbf]);out.set(body,3);return out}
 const le=format.encoding==='UTF-16 LE',out=new Uint8Array(normalized.length*2+2)
 out.set(le?[0xff,0xfe]:[0xfe,0xff]);const view=new DataView(out.buffer)
 for(let i=0;i<normalized.length;i++)view.setUint16(2+i*2,normalized.charCodeAt(i),le)
 return out
}
export function editorLanguage(path:string){
 const ext=path.split('.').at(-1)?.toLowerCase()
 return ({py:'python',js:'javascript',jsx:'javascript',ts:'typescript',tsx:'typescript',c:'c',h:'cpp',cc:'cpp',hpp:'cpp',cpp:'cpp',rs:'rust',go:'go',html:'html',css:'css',json:'json',yaml:'yaml',yml:'yaml',sh:'shell',bash:'shell',md:'markdown',txt:'plaintext'} as Record<string,string>)[ext??'']??'plaintext'
}
