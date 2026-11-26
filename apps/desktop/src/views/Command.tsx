import {useEffect,useId,useRef,useState,type FormEvent,type KeyboardEvent,type ReactNode} from 'react';
import type {CaptureStatus,Issue,TiimiClient} from '../../../../packages/client';
import {displayKeys,matchScore,SHORTCUTS,type Scope} from '../../../../packages/ui/commands';
import {errorText} from '../../../../packages/ui/format';
import {Button,Notice} from '../ui';

/** A command the palette can run, available only where it makes sense (B020). */
export interface Command {id:string;title:string;group:string;keys?:string;run:()=>void|Promise<void>}

/**
 * A modal that keeps focus inside it while open and gives it back to where it came from when closed. Escape closes it.
 */
export function Dialog({label,onClose,children,className}:{label:string;onClose:()=>void;children:ReactNode;className?:string}){
 const box=useRef<HTMLDivElement>(null);
 // Where focus was when the dialog was asked for, read while rendering: by the time an effect runs, autoFocus has moved it.
 const [before]=useState(()=>document.activeElement as HTMLElement|null);
 useEffect(()=>{
  // Everything outside the dialog is inert while it is open, so Tab, the pointer and VoiceOver cannot wander behind it
  // (aria-modal alone is not honoured everywhere).
  const made:Element[]=[];
  for(let el:Element|null=box.current?.closest('.overlay')??box.current;el&&el!==document.body;el=el.parentElement){
   for(const sib of el.parentElement?.children??[])if(sib!==el&&!sib.hasAttribute('inert')&&sib.tagName!=='SCRIPT'){sib.setAttribute('inert','');made.push(sib)}
  }
  const first=box.current?.querySelector<HTMLElement>('[autofocus],input,textarea,button,[tabindex="0"]');
  first?.focus();
  return()=>{made.forEach(e=>e.removeAttribute('inert'));if(before?.isConnected)before.focus()};
 },[]); // eslint-disable-line react-hooks/exhaustive-deps
 function keys(e:KeyboardEvent<HTMLDivElement>){
  if(e.key==='Escape'){e.preventDefault();e.stopPropagation();onClose();return}
  if(e.key!=='Tab')return;
  const items=[...(box.current?.querySelectorAll<HTMLElement>('input,textarea,select,button:not(:disabled),a[href],[tabindex="0"]')??[])];
  if(!items.length)return;
  const i=items.indexOf(document.activeElement as HTMLElement);
  if(e.shiftKey&&i<=0){e.preventDefault();items.at(-1)!.focus()}
  else if(!e.shiftKey&&i===items.length-1){e.preventDefault();items[0].focus()}
 }
 return <div className="overlay" onMouseDown={e=>{if(e.target===e.currentTarget)onClose()}}>
  <div ref={box} role="dialog" aria-modal="true" aria-label={label} className={`dialog ${className??''}`} onKeyDown={keys}>{children}</div>
 </div>;
}

interface Option {id:string;title:string;group:string;keys?:string;run:()=>void|Promise<void>}

/**
 * The command palette: type to find a command, an issue, or to start a new issue with what was typed. It is a combobox
 * with a list of options, so a screen reader hears each option as it is chosen; arrow keys move, Enter runs.
 */
export function CommandPalette({client,commands,onClose,onOpenIssue,onCapture}:{client:TiimiClient;commands:Command[];onClose:()=>void;onOpenIssue:(i:Issue)=>void;onCapture:(title:string)=>void}){
 const [text,setText]=useState(''),[active,setActive]=useState(0),[issues,setIssues]=useState<Issue[]>([]),[error,setError]=useState('');
 const listId=useId();
 useEffect(()=>{
  const q=text.trim();
  if(q.length<2){setIssues([]);return}
  let alive=true;
  const t=setTimeout(()=>client.search({text:q,limit:6,offset:0}).then(r=>{if(alive)setIssues(r.issues)}).catch(()=>{if(alive)setIssues([])}),120);
  return()=>{alive=false;clearTimeout(t)};
 },[client,text]);
 const matched=commands.map(c=>({c,s:matchScore(c.title,text)})).filter(x=>x.s>0).sort((a,b)=>b.s-a.s).map(x=>x.c);
 const options:Option[]=[
  ...matched,
  ...issues.map(i=>({id:'issue:'+i.id,title:`${i.identifier} ${i.title}`,group:'Issues',run:()=>onOpenIssue(i)})),
  ...(text.trim()?[{id:'capture',title:`Create an issue: “${text.trim()}”`,group:'New',run:()=>onCapture(text.trim())}]:[]),
 ];
 useEffect(()=>{setActive(0)},[text,issues.length]);
 const current=options[Math.min(active,options.length-1)];
 async function run(o:Option|undefined){
  if(!o)return;
  try{await o.run();onClose()}catch(e){setError(errorText(e))}
 }
 function keys(e:KeyboardEvent<HTMLInputElement>){
  if(e.key==='ArrowDown'){e.preventDefault();setActive(a=>Math.min(options.length-1,a+1))}
  else if(e.key==='ArrowUp'){e.preventDefault();setActive(a=>Math.max(0,a-1))}
  else if(e.key==='Enter'){e.preventDefault();void run(current)}
 }
 let lastGroup='';
 return <Dialog label="Command palette" onClose={onClose} className="palette-dialog">
  <input autoFocus role="combobox" aria-expanded="true" aria-controls={listId} aria-autocomplete="list" aria-label="Type a command or search"
   aria-activedescendant={current?`${listId}-${current.id}`:undefined} placeholder="Type a command, an issue, or what to capture…" value={text} onChange={e=>setText(e.target.value)} onKeyDown={keys}/>
  {error&&<Notice kind="alert">{error}</Notice>}
  <ul id={listId} role="listbox" aria-label="Commands" className="palette-list">
   {options.length===0&&<li className="muted" role="presentation">Nothing matches.</li>}
   {options.map((o,i)=>{const head=o.group!==lastGroup;lastGroup=o.group;return <li key={o.id} role="presentation">
    {head&&<div className="palette-group" role="presentation">{o.group}</div>}
    <div id={`${listId}-${o.id}`} role="option" aria-selected={o===current} className={o===current?'palette-option active':'palette-option'} onMouseEnter={()=>setActive(i)} onClick={()=>void run(o)}>
     <span>{o.title}</span>{o.keys&&<kbd>{displayKeys(o.keys)}</kbd>}
    </div></li>})}
  </ul>
 </Dialog>;
}

/** Captures an issue quickly: a title and, if wanted, some context. It is filed as a draft, like any new issue. */
export function CaptureDialog({client,initial,onClose,onCreated}:{client:TiimiClient;initial?:{title:string;description:string};onClose:()=>void;onCreated:(i:Issue)=>void}){
 const [title,setTitle]=useState(initial?.title??''),[description,setDescription]=useState(initial?.description??''),[busy,setBusy]=useState(false),[error,setError]=useState('');
 const op=useRef<{sig:string;id:string}|null>(null);
 async function save(e:FormEvent){
  e.preventDefault();if(!title.trim()||busy)return;
  setBusy(true);setError('');
  const sig=JSON.stringify({title,description});
  if(op.current?.sig!==sig)op.current={sig,id:crypto.randomUUID()};
  try{onCreated(await client.create({operationId:op.current.id,title:title.trim(),description}))}catch(er){setError(errorText(er))}finally{setBusy(false)}
 }
 return <Dialog label="Capture an issue" onClose={onClose} className="capture-dialog">
  <form className="work-form" onSubmit={save}>
   <h2>Capture an issue</h2>
   {initial&&<p className="muted">Filled in from a link. Nothing is created until you save it.</p>}
   {error&&<Notice kind="alert">{error}</Notice>}
   <label>Title<input autoFocus required maxLength={500} value={title} onChange={e=>setTitle(e.target.value)}/></label>
   <label>Context (optional)<textarea rows={4} maxLength={100000} value={description} onChange={e=>setDescription(e.target.value)}/></label>
   <div className="actions"><Button tone="primary" type="submit" busy={busy} disabled={!title.trim()}>SAVE AS DRAFT</Button><Button onClick={onClose}>CANCEL</Button><span className="muted">It is filed as a draft you can finish later.</span></div>
  </form>
 </Dialog>;
}

const SCOPE_NAMES:Record<Scope,string>={app:'Anywhere in Tiimi',system:'From any app',list:'In the issue list',issue:'In an issue',editor:'In the description editor',palette:'In the command palette'};

/** Every shortcut, where it works, and whether the system-wide one could be registered. */
export function ShortcutsHelp({capture,onClose}:{capture:CaptureStatus|null;onClose:()=>void}){
 const scopes=[...new Set(SHORTCUTS.map(s=>s.scope))];
 return <Dialog label="Keyboard shortcuts" onClose={onClose} className="shortcuts-dialog">
  <div className="top"><h2>Keyboard shortcuts</h2><Button onClick={onClose}>CLOSE</Button></div>
  <p className="muted">Single-key shortcuts never fire while you are typing in a field.</p>
  {scopes.map(sc=><section key={sc} aria-label={SCOPE_NAMES[sc]}><h3>{SCOPE_NAMES[sc]}</h3>
   <table className="plain-table"><tbody>{SHORTCUTS.filter(s=>s.scope===sc).map(s=><tr key={s.id}><td>{s.title}</td><td className="num"><kbd>{displayKeys(s.keys)}</kbd>
    {s.id==='capture.open'&&capture&&<span className={capture.active?'muted':'keep-failed'}> {capture.active?'active':`not available: ${capture.problem??'unknown'}`}</span>}</td></tr>)}</tbody></table>
  </section>)}
 </Dialog>;
}

/** An address Tiimi does not have: said plainly, with a way back, instead of quietly showing the issue list. */
export function NotFound({path,onHome}:{path:string;onHome:()=>void}){
 return <section className="not-found" aria-labelledby="not-found-title">
  <div className="eyebrow">PAGE NOT FOUND</div>
  <h1 id="not-found-title" tabIndex={-1}>There is no page here.</h1>
  <p>Tiimi has no page at <span className="mono">#/{path}</span>. It may come from an older link or a typing slip.</p>
  <div className="actions"><Button tone="primary" onClick={onHome}>GO TO ISSUES</Button></div>
 </section>;
}

/** Asks before a link moves the window to another workspace; nothing switches until a person says so. */
export function SwitchForLink({from,to,onSwitch,onStay,busy,error}:{from:string;to:string;onSwitch:()=>void;onStay:()=>void;busy:boolean;error:string}){
 return <Dialog label="Open another workspace?" onClose={onStay}>
  <h2>Open {to}?</h2>
  <p>The link points into the workspace <strong>{to}</strong>. Opening it closes {from?<strong>{from}</strong>:'the current workspace'} in this window; nothing in either workspace changes.</p>
  {error&&<Notice kind="alert">{error}</Notice>}
  <div className="actions"><Button tone="primary" busy={busy} onClick={onSwitch}>OPEN {to.toUpperCase()}</Button><Button onClick={onStay}>STAY HERE</Button></div>
 </Dialog>;
}
