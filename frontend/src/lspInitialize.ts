// Fixed, explicitly trusted workspace. Do not advertise dynamic workspace
// folder support (workspace/workspaceFolders and folder-change events are
// intentionally not routed). Pyright waits for that unimplemented protocol
// when the flag is true, preventing actual diagnostics and language requests.
export function lspInitialize(root:string,rootUri:string){
 return {
  processId:null,rootUri,rootPath:root,
  workspaceFolders:[{uri:rootUri,name:root.split('/').at(-1)??'workspace'}],
  clientInfo:{name:'DistantGaze'},
  capabilities:{
   general:{positionEncodings:['utf-16']},
   workspace:{applyEdit:false,workspaceEdit:{documentChanges:true,resourceOperations:[]},configuration:true},
   textDocument:{
    synchronization:{didSave:true,dynamicRegistration:false},
    completion:{completionItem:{snippetSupport:false,documentationFormat:['plaintext','markdown'],resolveSupport:{properties:['documentation','detail']}}},
    hover:{contentFormat:['plaintext','markdown']},
    publishDiagnostics:{versionSupport:true},
    definition:{linkSupport:true},
    signatureHelp:{signatureInformation:{parameterInformation:{labelOffsetSupport:true}}},
    rename:{prepareSupport:false}
   }
  }
 }
}
