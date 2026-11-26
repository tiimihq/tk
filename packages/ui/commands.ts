// Commands and shortcuts (B020). One table of every keyboard shortcut in the app, with the scope it works in, so a
// test can prove no two collide and none takes a key macOS or the text fields need. Handlers live in the screens; this
// file only says which key means what, where, and how a key press is read.

/** Where a shortcut works. Inner scopes win over outer ones only where SHADOWS says so, with the reason. */
export type Scope='app'|'list'|'issue'|'editor'|'palette'|'system';

export interface Shortcut {
 id:string;
 title:string;
 /** "Mod" is ⌘ on a Mac and Ctrl elsewhere; keys are joined with +, e.g. "Mod+K", "Shift+?", "c". */
 keys:string;
 scope:Scope;
 /** A key with no modifier never fires while a person is typing in a field. */
 note?:string;
}

export const SHORTCUTS:readonly Shortcut[]=[
 {id:'palette.open',title:'Open the command palette',keys:'Mod+K',scope:'app'},
 {id:'issue.new',title:'New issue',keys:'c',scope:'app'},
 {id:'search.focus',title:'Search issues',keys:'/',scope:'app'},
 {id:'help.shortcuts',title:'Show keyboard shortcuts',keys:'Shift+?',scope:'app'},
 {id:'capture.open',title:'Capture an issue from anywhere (system-wide while Tiimi runs)',keys:'Ctrl+Alt+T',scope:'system'},
 {id:'list.down',title:'Next issue',keys:'ArrowDown',scope:'list'},
 {id:'list.up',title:'Previous issue',keys:'ArrowUp',scope:'list'},
 {id:'list.first',title:'First issue',keys:'Home',scope:'list'},
 {id:'list.last',title:'Last issue',keys:'End',scope:'list'},
 {id:'list.open',title:'Open the issue',keys:'Enter',scope:'list'},
 {id:'search.clear',title:'Clear the search',keys:'Escape',scope:'list'},
 {id:'list.select',title:'Select the issue (Backlog)',keys:'x',scope:'list'},
 {id:'list.moveUp',title:'Move the issue up, within its priority (Backlog)',keys:'Alt+ArrowUp',scope:'list'},
 {id:'list.moveDown',title:'Move the issue down, within its priority (Backlog)',keys:'Alt+ArrowDown',scope:'list'},
 {id:'editor.bold',title:'Bold',keys:'Mod+B',scope:'editor'},
 {id:'editor.italic',title:'Italic',keys:'Mod+I',scope:'editor'},
 {id:'editor.code',title:'Code',keys:'Mod+E',scope:'editor'},
 {id:'editor.link',title:'Link',keys:'Mod+K',scope:'editor'},
 {id:'palette.close',title:'Close the palette',keys:'Escape',scope:'palette'},
 {id:'palette.run',title:'Run the chosen command',keys:'Enter',scope:'palette'},
];

/** Deliberate overlaps: the inner scope wins while focus is in it, and the outer one works everywhere else. */
export const SHADOWS:readonly {inner:string;outer:string;why:string}[]=[
 {inner:'editor.link',outer:'palette.open',why:'In the description editor ⌘K inserts a link, as in other editors; anywhere else it opens the palette.'},
 {inner:'search.clear',outer:'palette.close',why:'Escape clears the search box in the list and closes the palette while it is open; they are never focused together.'},
 {inner:'list.open',outer:'palette.run',why:'Enter opens the focused issue in the list and runs the chosen command in the palette; they are never focused together.'},
];

/** Keys macOS, the window or text fields own (including the View menu's zoom and full screen). A shortcut may never take one. */
export const RESERVED:readonly string[]=['Mod+Q','Mod+W','Mod+H','Mod+M','Mod+C','Mod+V','Mod+X','Mod+Z','Mod+Shift+Z','Mod+A','Mod+,','Mod+R','Mod+Tab','Mod+Space','Mod+=','Mod+-','Mod+0','Mod+Ctrl+f','Tab','Shift+Tab','Space','Backspace'];

const MOD_ORDER=['Mod','Ctrl','Alt','Shift'];

/** A canonical form, so "shift+mod+k" and "Mod+Shift+K" are the same shortcut. */
export function normalizeKeys(keys:string):string{
 const parts=keys.split('+').map(p=>p.trim()).filter(Boolean);
 const mods=parts.slice(0,-1).map(m=>{const l=m.toLowerCase();return l==='cmd'||l==='meta'||l==='mod'?'Mod':l==='control'||l==='ctrl'?'Ctrl':l==='option'||l==='opt'||l==='alt'?'Alt':l==='shift'?'Shift':m});
 let key=parts.at(-1)??'';
 if(key.length===1)key=key.toLowerCase();
 if(key==='?')mods.includes('Shift')||mods.push('Shift');
 return [...[...new Set(mods)].sort((a,b)=>MOD_ORDER.indexOf(a)-MOD_ORDER.indexOf(b)),key].join('+');
}

/** The shortcut a key press is, in the same canonical form. On a Mac ⌘ is Mod; elsewhere Ctrl is. */
export function eventKeys(e:{key:string;metaKey:boolean;ctrlKey:boolean;altKey:boolean;shiftKey:boolean},mac=true):string{
 const mods:string[]=[];
 if(mac?e.metaKey:e.ctrlKey)mods.push('Mod');
 if(mac&&e.ctrlKey)mods.push('Ctrl');
 if(e.altKey)mods.push('Alt');
 if(e.shiftKey)mods.push('Shift');
 return normalizeKeys([...mods,e.key].join('+'));
}

const overlaps=(a:Scope,b:Scope)=>a===b||a==='app'||b==='app';

/** Pairs of shortcuts that would both answer the same key in the same place, minus the declared shadows. */
export function conflicts(list:readonly Shortcut[]=SHORTCUTS,shadows=SHADOWS):string[]{
 const out:string[]=[];
 for(let i=0;i<list.length;i++)for(let j=i+1;j<list.length;j++){
  const a=list[i],b=list[j];
  if(a.scope==='system'||b.scope==='system')continue;
  if(normalizeKeys(a.keys)!==normalizeKeys(b.keys)||!overlaps(a.scope,b.scope))continue;
  if(shadows.some(s=>(s.inner===a.id&&s.outer===b.id)||(s.inner===b.id&&s.outer===a.id)))continue;
  out.push(`${a.id} and ${b.id} both use ${normalizeKeys(a.keys)}`);
 }
 return out;
}

/** Shortcuts that take a key macOS or text editing needs. */
export function reservedUses(list:readonly Shortcut[]=SHORTCUTS):string[]{
 const reserved=new Set(RESERVED.map(normalizeKeys));
 return list.filter(s=>reserved.has(normalizeKeys(s.keys))).map(s=>`${s.id} takes ${normalizeKeys(s.keys)}`);
}

/** Whether a key press happens where a person is typing (a field, a text area, an editable element). */
export function typingIn(target:EventTarget|null):boolean{
 const el=target as HTMLElement|null;
 if(!el||!el.tagName)return false;
 if(el.isContentEditable)return true;
 if(el.tagName==='TEXTAREA'||el.tagName==='SELECT')return true;
 if(el.tagName==='INPUT'){const t=(el as HTMLInputElement).type;return !['checkbox','radio','button','submit','reset','range','color','file'].includes(t)}
 return false;
}

/** Whether a shortcut may fire for a key press: a bare key never fires while typing; a modified one may. */
export function mayFire(keys:string,target:EventTarget|null):boolean{
 const bare=!/^(Mod|Ctrl|Alt)\+/.test(normalizeKeys(keys));
 return !(bare&&typingIn(target));
}

/** How a shortcut is written for a person on a Mac: ⌘K, ⇧?, ⌃⌥T. */
export function displayKeys(keys:string):string{
 const sym:Record<string,string>={Mod:'⌘',Ctrl:'⌃',Alt:'⌥',Shift:'⇧',ArrowDown:'↓',ArrowUp:'↑',Enter:'↩',Escape:'Esc',Home:'Home',End:'End'};
 return normalizeKeys(keys).split('+').map(p=>sym[p]??p.toUpperCase()).join('');
}

/** Ranks how well a command title matches typed words (0 means no match): every word must appear, earlier is better. */
export function matchScore(title:string,query:string):number{
 const words=query.toLowerCase().split(/\s+/).filter(Boolean);
 if(!words.length)return 1;
 const t=title.toLowerCase();
 let score=0;
 for(const w of words){const at=t.indexOf(w);if(at<0)return 0;score+=at===0||t[at-1]===' '?3:1}
 return score;
}
