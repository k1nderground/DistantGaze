import type {GitHubState,GitHubExpected} from './generated.ts'
export const githubBinding=(state?:GitHubState):GitHubExpected=>({expectedRevision:state?.revision??'',expectedLogin:state?.login??''})
export const sameGitHubBinding=(expected:GitHubExpected,current?:GitHubState)=>expected.expectedRevision===(current?.revision??'')&&expected.expectedLogin===(current?.login??'')
