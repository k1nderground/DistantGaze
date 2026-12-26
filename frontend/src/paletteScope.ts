// Application shortcuts never consume an embedded remote terminal/editor or
// RFB keystroke. The visible toolbar button is the universal fallback.
export function allowsPaletteShortcut(e:Pick<KeyboardEvent,'key'|'shiftKey'|'ctrlKey'|'metaKey'|'altKey'|'isComposing'|'defaultPrevented'>,target:Element|null){
 return !e.defaultPrevented&&!e.isComposing&&!e.altKey&&e.shiftKey&&(e.ctrlKey||e.metaKey)&&e.key.toLowerCase()==='p'&&!target?.closest('.xterm,.monaco-editor,.remoteEditor,.browserPane,.remoteBrowser,.remoteChrome,.rfbScreen,[contenteditable=true],dialog')
}
