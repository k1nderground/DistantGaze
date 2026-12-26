declare module '@novnc/novnc/lib/rfb.js' {
 export default class RFB extends EventTarget {
  constructor(target:HTMLElement, channel:WebSocket)
  scaleViewport:boolean
  focusOnClick:boolean
  focus():void
  blur():void
  disconnect():void
  clipboardPasteFrom(text:string):void
 }
}
