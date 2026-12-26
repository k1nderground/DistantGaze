import type {Remote} from './generated.ts'

// Monaco's URI serializer normalizes authorities to lowercase. Use a
// lossless lowercase representation, rather than lowercasing the host-key
// fingerprint itself (which would collide for distinct base64 data).
export function modelAuthority(remote:Pick<Remote,'sid'|'fingerprint'>){
 const identity=Array.from(new TextEncoder().encode(remote.fingerprint),b=>b.toString(16).padStart(2,'0')).join('')
 return remote.sid.toLowerCase()+'-'+identity
}
