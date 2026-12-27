// Local stroke icons for controls whose symbols are missing in minimal fonts.
const paths:Record<string,string>={
 '＋':'M12 4v16M4 12h16','↻':'M20 5v6h-6M20 11a8 8 0 1 0-2 7',
 '⋯':'M5 12h.2M12 12h.2M19 12h.2','★':'M12 2l3 6 7 1-5 5 1 7-6-3-6 3 1-7-5-5 7-1z',
 '▰':'M2 5h8l2 3h10v12H2zM2 10h20','▤':'M5 2h9l5 5v15H5zM14 2v6h5M8 12h8M8 16h6',
 '◇':'M12 2l10 10-10 10L2 12z','↗':'M5 19L19 5M8 5h11v11',
 '←':'M20 12H4l7-7M4 12l7 7','→':'M4 12h16l-7-7M20 12l-7 7',
 '↑':'M12 20V4l-7 7M12 4l7 7','↓':'M12 4v16l7-7M12 20l-7-7',
 '⌂':'M2 11l10-9 10 9M5 9v12h14V9M10 21v-7h4v7',
 '⌕':'M16 16l6 6M18 10a8 8 0 1 1-16 0 8 8 0 1 1 16 0',
 '☷':'M3 5h1m4 0h13M3 12h1m4 0h13M3 19h1m4 0h13',
 '↶':'M4 11a8 8 0 1 1 2 7M4 5v6h6','◫':'M2 4h20v16H2zM10 4v16M10 12h12'
}
export function Icon({symbol}:{symbol:string}){
 const path=paths[symbol]
 return path?<svg aria-hidden="true" width="1.15em" height="1.15em" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth={symbol==='⋯'?3.5:1.8} strokeLinecap="round" strokeLinejoin="round" style={{verticalAlign:'middle'}}><path d={path}/></svg>:<>{symbol}</>
}
