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
export default monaco
