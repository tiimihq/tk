// The approved Notebook reference (B014), pinned. The reference is design/tiimi-agent-first-v1.html at the SHA-256 the
// build plan records. Its values are copied here, rule by rule, so the stylesheet can be checked against them without
// the design file (which is not part of this repository). A test reads notebook.css and checks every entry: our value
// must equal the reference's, translated to Tiimi's token names, unless the entry records an approved adjustment and
// why. When the design file is present next to the repository, the test also checks every pinned value is in it.

export const REFERENCE={file:'design/tiimi-agent-first-v1.html',sha256:'f696d63b8089b0ae465e8ebaa580da533a9e42b3591d363f884daf862ea04b7a'} as const;

/** The reference's custom properties and the token each became. Same colours; Tiimi names them by role. */
export const PALETTE:readonly {ref:string;value:string;token:string}[]=[
 {ref:'--paper',value:'#fff8e8',token:'--surface-paper'},{ref:'--cover',value:'#e5d5b9',token:'--surface-cover'},
 {ref:'--ink',value:'#493426',token:'--text-primary'},{ref:'--muted-ink',value:'#79664e',token:'--text-muted'},
 {ref:'--line',value:'#dfd1b8',token:'--border-default'},{ref:'--note',value:'#f9e7b1',token:'--state-notice'},
 {ref:'--blue',value:'#afd7df',token:'--action-primary'},{ref:'--blue',value:'#afd7df',token:'--state-info'},
 {ref:'--rose',value:'#f0ccba',token:'--state-alert'},{ref:'--sage',value:'#d7dfb9',token:'--state-ok'},
 {ref:'--white',value:'#fffdf5',token:'--surface-card'},{ref:'--shadow',value:'#49342624',token:'--elevation-shadow'},
];

/** Reference names to token names, for comparing declarations. --blue is the primary action; badges use the same colour as state-info. */
const RENAME:[RegExp,string][]=[[/var\(--paper\)/g,'var(--surface-paper)'],[/var\(--cover\)/g,'var(--surface-cover)'],[/var\(--ink\)/g,'var(--text-primary)'],
 [/var\(--muted-ink\)/g,'var(--text-muted)'],[/var\(--line\)/g,'var(--border-default)'],[/var\(--note\)/g,'var(--state-notice)'],[/var\(--blue\)/g,'var(--action-primary)'],
 [/var\(--rose\)/g,'var(--state-alert)'],[/var\(--sage\)/g,'var(--state-ok)'],[/var\(--white\)/g,'var(--surface-card)'],[/var\(--shadow\)/g,'var(--elevation-shadow)'],
 [/'Space Mono',monospace/g,'var(--font-mono)'],[/'Caveat',cursive/g,'var(--font-heading)'],[/'DM Sans',sans-serif/g,'var(--font-body)']];
export const translate=(v:string)=>RENAME.reduce((s,[re,to])=>s.replace(re,to),v);

export interface RefEntry {
 component:string;
 /** The selector and declaration in the reference (scoped under #eng there). */
 ref:{selector:string;prop:string;value:string};
 /** Where it lives in notebook.css; defaults to the same selector. */
 ours?:string;
 /** An approved deviation: the value notebook.css has instead, and why. */
 adjusted?:{value:string;why:string};
}

const SIZE='The reference uses small demo text; the build plan asks for readable production sizes and hit areas, recorded as token changes rather than a redesign.';
const SPACE='More room around production content and larger hit areas than the demo (build plan §2).';

export const ENTRIES:readonly RefEntry[]=[
 {component:'Base text',ref:{selector:'#eng',prop:'font',value:"13px 'DM Sans',sans-serif"},ours:':root',adjusted:{value:'14px var(--font-body)',why:SIZE}},
 {component:'Controls',ref:{selector:'select',prop:'color',value:'inherit'}},
 {component:'Controls',ref:{selector:'select',prop:'font',value:'inherit'}},
 {component:'Header',ref:{selector:'header',prop:'background',value:'var(--cover)'}},
 {component:'Header',ref:{selector:'header',prop:'border-bottom',value:'1px solid var(--muted-ink)'}},
 {component:'Header',ref:{selector:'header',prop:'padding',value:'13px 18px'},adjusted:{value:'16px 24px',why:SPACE}},
 {component:'Logo',ref:{selector:'.logo',prop:'font',value:"700 34px 'Caveat',cursive"},adjusted:{value:'600 38px var(--font-heading)',why:'Caveat at 600 is the bundled weight (one weight shipped offline); the size grows with the production header.'}},
 {component:'Logo',ref:{selector:'.logo',prop:'transform',value:'rotate(-5deg)'}},
 {component:'Tabs',ref:{selector:'nav',prop:'background',value:'var(--cover)'}},
 {component:'Tabs',ref:{selector:'nav',prop:'border-bottom',value:'1px solid var(--line)'}},
 {component:'Tabs',ref:{selector:'nav button',prop:'border-radius',value:'7px 9px 0 0'}},
 {component:'Tabs',ref:{selector:'nav button',prop:'background',value:'transparent'}},
 {component:'Tabs',ref:{selector:'nav button',prop:'padding',value:'9px 13px 12px'},adjusted:{value:'12px 15px',why:SPACE}},
 {component:'Tabs',ref:{selector:'nav button',prop:'font-size',value:'12px'},adjusted:{value:'13px',why:SIZE}},
 {component:'Tabs',ref:{selector:'nav button.active',prop:'background',value:'var(--paper)'},ours:'nav button[aria-current=page]'},
 {component:'Tabs',ref:{selector:'nav button.active',prop:'border-color',value:'var(--line)'},ours:'nav button[aria-current=page]'},
 {component:'Headings',ref:{selector:'h1',prop:'font',value:"600 34px 'Caveat',cursive"},adjusted:{value:'600 38px var(--font-heading)',why:SIZE}},
 {component:'Headings',ref:{selector:'h2',prop:'font',value:"600 25px 'Caveat',cursive"},adjusted:{value:'600 28px var(--font-heading)',why:SIZE}},
 {component:'Button',ref:{selector:'.raised',prop:'background',value:'var(--white)'}},
 {component:'Button',ref:{selector:'.raised',prop:'border',value:'1px solid var(--muted-ink)'}},
 {component:'Button',ref:{selector:'.raised',prop:'box-shadow',value:'0 3px 0 var(--muted-ink)'}},
 {component:'Button',ref:{selector:'.raised',prop:'border-radius',value:'8px 10px 7px 9px'}},
 {component:'Button',ref:{selector:'.raised',prop:'padding',value:'9px 12px'},adjusted:{value:'11px 14px',why:SPACE}},
 {component:'Button',ref:{selector:'.raised',prop:'font',value:"10px 'Space Mono',monospace"},adjusted:{value:'11px var(--font-mono)',why:SIZE}},
 {component:'Button',ref:{selector:'.raised.primary',prop:'background',value:'var(--blue)'}},
 {component:'Button (pressed)',ref:{selector:'.raised:active',prop:'transform',value:'translateY(2px)'},ours:'.raised:active:not(:disabled)'},
 {component:'Button (pressed)',ref:{selector:'.raised:active',prop:'box-shadow',value:'0 1px 0 var(--muted-ink)'},ours:'.raised:active:not(:disabled)'},
 {component:'Focus',ref:{selector:':focus-visible',prop:'outline',value:'2px solid var(--ink)'},adjusted:{value:'3px solid var(--text-primary)',why:'A thicker ring stays visible on every surface colour a theme may set.'}},
 {component:'Focus',ref:{selector:':focus-visible',prop:'outline-offset',value:'3px'}},
 {component:'Fields',ref:{selector:'input[type=search]',prop:'background',value:'var(--white)'},ours:'input'},
 {component:'Fields',ref:{selector:'input[type=search]',prop:'border',value:'1px solid var(--line)'},ours:'input'},
 {component:'Fields',ref:{selector:'input[type=search]',prop:'border-radius',value:'5px'},ours:'input'},
 {component:'Fields',ref:{selector:'select',prop:'background',value:'var(--white)'}},
 {component:'Fields',ref:{selector:'select',prop:'border',value:'1px solid var(--line)'}},
 {component:'Fields',ref:{selector:'select',prop:'border-radius',value:'5px'}},
 {component:'Segmented control',ref:{selector:'.seg button',prop:'background',value:'transparent'}},
 {component:'Segmented control',ref:{selector:'.seg button',prop:'border',value:'1px solid var(--line)'}},
 {component:'Segmented control',ref:{selector:'.seg button.active',prop:'background',value:'var(--cover)'},ours:'.seg [aria-pressed=true]'},
 {component:'Summary strip',ref:{selector:'.summary',prop:'border-block',value:'1px solid var(--line)'}},
 {component:'Column title',ref:{selector:'.colhead',prop:'font-size',value:'12px'},adjusted:{value:'13px',why:SIZE}},
 {component:'Column title',ref:{selector:'.colhead',prop:'margin',value:'0 0 14px'}},
 {component:'Column title',ref:{selector:'.colhead:after',prop:'height',value:'2px'}},
 {component:'Column title',ref:{selector:'.colhead:after',prop:'background',value:'var(--muted-ink)'}},
 {component:'Column title',ref:{selector:'.colhead:after',prop:'border-radius',value:'50%'}},
 {component:'Column title',ref:{selector:'.colhead:after',prop:'transform',value:'rotate(-3deg)'}},
 {component:'Card',ref:{selector:'.issue',prop:'background',value:'var(--white)'},ours:'.card'},
 {component:'Card',ref:{selector:'.issue',prop:'border',value:'1px solid var(--line)'},ours:'.card'},
 {component:'Card',ref:{selector:'.issue',prop:'border-radius',value:'3px 4px 7px 2px'},ours:'.card'},
 {component:'Card',ref:{selector:'.issue',prop:'box-shadow',value:'0 2px 0 var(--shadow)'},ours:'.card'},
 {component:'Badge',ref:{selector:'.badge',prop:'border',value:'1px solid var(--line)'}},
 {component:'Badge',ref:{selector:'.badge',prop:'background',value:'var(--white)'}},
 {component:'Badge',ref:{selector:'.badge',prop:'border-radius',value:'3px'},adjusted:{value:'4px',why:'Rounded a step with the larger production padding.'}},
 {component:'Badge',ref:{selector:'.badge',prop:'font-size',value:'10px'},adjusted:{value:'11px',why:SIZE}},
 {component:'Badge (blocked)',ref:{selector:'.blocked',prop:'background',value:'var(--rose)'},ours:'.badge.tone-rose'},
 {component:'Row',ref:{selector:'.row',prop:'border-bottom',value:'1px solid var(--line)'}},
 {component:'Sheet',ref:{selector:'.sheet',prop:'background',value:'var(--white)'}},
 {component:'Sheet',ref:{selector:'.sheet',prop:'border',value:'1px solid var(--line)'}},
 {component:'Sheet',ref:{selector:'.sheet',prop:'border-radius',value:'3px 7px 3px 4px'}},
 {component:'Sheet',ref:{selector:'.sheet',prop:'padding',value:'16px'},adjusted:{value:'22px',why:SPACE}},
 {component:'Meter',ref:{selector:'.track',prop:'background',value:'var(--line)'},ours:'.bar'},
 {component:'Meter',ref:{selector:'.track',prop:'border-radius',value:'6px'},ours:'.bar'},
 {component:'Meter',ref:{selector:'.track',prop:'height',value:'7px'},ours:'.bar',adjusted:{value:'10px',why:'A taller track is easier to read at production sizes.'}},
 {component:'Meter',ref:{selector:'.track span',prop:'background',value:'var(--muted-ink)'},ours:'.bar span'},
 {component:'Stat',ref:{selector:'.stat',prop:'font',value:"600 30px 'Caveat',cursive"},ours:'.stat-value'},
 {component:'Footer',ref:{selector:'footer',prop:'border-top',value:'1px solid var(--line)'}},
 {component:'Footer',ref:{selector:'footer',prop:'color',value:'var(--muted-ink)'}},
 {component:'Footer',ref:{selector:'footer',prop:'font',value:"9px 'Space Mono',monospace"},adjusted:{value:'10px var(--font-mono)',why:SIZE}},
];

// ---- a small CSS reader, enough for a flat stylesheet ----

/** The declarations each selector ends up with, outside media queries, later rules winning. */
export function declarations(css:string):Map<string,Map<string,string>>{
 const out=new Map<string,Map<string,string>>();
 const src=css.replace(/\/\*[\s\S]*?\*\//g,'').replace(/@import\s+url\([^)]*\)\s*;/g,'').replace(/@(import|charset)\s+['"][^'"]*['"][^;]*;/g,'');
 let i=0;
 const add=(sel:string,body:string)=>{
  const decls=body.split(';').map(d=>d.trim()).filter(Boolean).map(d=>{const k=d.indexOf(':');return [d.slice(0,k).trim(),d.slice(k+1).trim()] as const});
  for(const s of topLevel(sel).map(x=>x.trim().replace(/\s+/g,' '))){
   const m=out.get(s)??new Map<string,string>();
   for(const [k,v] of decls)m.set(k,norm(v));
   out.set(s,m);
  }
 };
 while(i<src.length){
  const open=src.indexOf('{',i);if(open<0)break;
  const head=src.slice(i,open).trim();
  if(head.startsWith('@')){ // skip a whole at-rule block, nested braces included
   let depth=1,j=open+1;while(j<src.length&&depth>0){if(src[j]==='{')depth++;else if(src[j]==='}')depth--;j++}
   i=j;continue;
  }
  const close=src.indexOf('}',open);
  add(head,src.slice(open+1,close));
  i=close+1;
 }
 return out;
}
export const norm=(v:string)=>v.replace(/\s+/g,' ').replace(/\s*,\s*/g,',').replace(/\s*!important/,'').trim();

/** Rule bodies outside :root, for checking that components use tokens and never colours. */
export function componentRules(css:string):{selector:string;body:string}[]{
 const src=css.replace(/\/\*[\s\S]*?\*\//g,'');
 const rules:{selector:string;body:string}[]=[];
 const re=/([^{}]+)\{([^{}]*)\}/g;
 let m:RegExpExecArray|null;
 while((m=re.exec(src))){
  const sel=m[1].replace(/^.*@media[^{]*$/,'').trim();
  if(sel===':root'||sel==='')continue;
  rules.push({selector:sel,body:m[2]});
 }
 return rules;
}

/** Splits a selector list at its top-level commas only, so `:is(a,b) c` stays one selector. */
export function topLevel(sel:string):string[]{
 const out:string[]=[];let depth=0,start=0;
 for(let i=0;i<sel.length;i++){const ch=sel[i];if(ch==='('||ch==='[')depth++;else if(ch===')'||ch===']')depth--;else if(ch===','&&depth===0){out.push(sel.slice(start,i));start=i+1}}
 out.push(sel.slice(start));
 return out;
}
