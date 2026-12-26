import type {IRange,IPosition} from 'monaco-editor'

// Completion edits must be a plain-text change on the line and at the exact
// cursor that requested them. Do not silently clamp a server's stale range.
export function validCompletionRange(range:IRange,caret:IPosition,maxColumn:number){
 return range.startLineNumber===caret.lineNumber&&range.endLineNumber===caret.lineNumber&&
  Number.isSafeInteger(range.startColumn)&&Number.isSafeInteger(range.endColumn)&&
  range.startColumn>=1&&range.startColumn<=caret.column&&range.endColumn>=caret.column&&range.endColumn<=maxColumn
}
