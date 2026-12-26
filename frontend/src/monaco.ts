import * as monaco from 'monaco-editor'
import Worker from 'monaco-editor/editor/editor.worker.js?worker'
import JSWorker from 'monaco-editor/language/typescript/ts.worker.js?worker'
import JSONWorker from 'monaco-editor/language/json/json.worker.js?worker'
import HTMLWorker from 'monaco-editor/language/html/html.worker.js?worker'
import CSSWorker from 'monaco-editor/language/css/css.worker.js?worker'

// Local, bundled module workers. No external scripts or compiler downloads.
globalThis.MonacoEnvironment={getWorker(_id,label){
 switch(label){
 case 'typescript': case 'javascript':return new JSWorker()
 case 'json':return new JSONWorker()
 case 'html':return new HTMLWorker()
 case 'css':case 'scss':case 'less':return new CSSWorker()
 default:return new Worker()
 }
}}
// The standard TS worker is shared globally by Monaco. Disable project
// intelligence to avoid combining models from different SSH subjects.
// Tokenization remains local; trusted remote LSP supplies project semantics.
for(const defaults of [monaco.typescript.typescriptDefaults,monaco.typescript.javascriptDefaults]){
 defaults.setModeConfiguration({completionItems:false,hovers:false,definitions:false,references:false,documentHighlights:false,rename:false,diagnostics:false,documentSymbols:false,signatureHelp:false,codeActions:false,inlayHints:false})
}
export default monaco
