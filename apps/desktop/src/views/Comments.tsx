import {useEffect,useId,useLayoutEffect,useRef,useState,type KeyboardEvent} from 'react';
import type {Comment,Issue,Teammate,TiimiClient} from '../../../../packages/client';
import {ago,errorText} from '../../../../packages/ui/format';
import {ActorName,Badge,Button,Notice} from '../ui';
import {MarkdownView} from './Markdown';

/**
 * An issue's comments (B042), oldest first. Typing @ suggests teammates; choosing one writes their name and records
 * them as a mention, so they are told in their inbox. Only the names still in the text when it is posted are mentions.
 */

/** The @word the caret is in, if any: the start of the @ and the letters typed after it. */
export function mentionAt(text:string,caret:number):{start:number;query:string}|null{
 const m=/(^|\s)@([\p{L}\p{N}._-]{0,30})$/u.exec(text.slice(0,caret));
 return m?{start:caret-m[2].length-1,query:m[2]}:null;
}

/** The mentions a comment carries: chosen teammates whose @name is still in the text. */
export function mentionsIn(text:string,chosen:Map<string,string>):string[]{
 return [...chosen].filter(([name])=>new RegExp(`(^|\\s)@${name.replace(/[.*+?^${}()|[\]\\]/g,'\\$&')}(?![\\p{L}\\p{N}])`,'u').test(text)).map(([,id])=>id);
}

export function Comments({client,issue,team,tick,canComment,selfId}:{client:TiimiClient;issue:Issue;team:Teammate[];tick:number;canComment:boolean;selfId?:string}){
 const [list,setList]=useState<Comment[]|null>(null),[error,setError]=useState('');
 useEffect(()=>{let alive=true;client.comments(issue.id).then(c=>{if(alive)setList(c)}).catch(e=>{if(alive)setError(errorText(e))});return()=>{alive=false}},[client,issue.id,tick]);
 const who=(id:string)=>team.find(t=>t.id===id);
 return <section className="comments" aria-labelledby={`comments-${issue.id}`}>
  <div className="section-title" id={`comments-${issue.id}`}>Comments{list&&list.length>0?` (${list.length})`:''}</div>
  {error&&<Notice kind="alert">{error}</Notice>}
  {list===null?<p className="muted">Loading comments…</p>:!list.length?<p className="muted">No comments yet.</p>:
   <ol className="comment-list">{list.map(c=><li key={c.id} className="comment">
    <div className="comment-head"><ActorName name={who(c.authorId)?.name??'Someone'} kind={who(c.authorId)?.kind??'human'}/> <span className="muted">{ago(c.at,Date.now())} ago</span>{c.origin==='import'&&<Badge>imported</Badge>}
     {c.mentions.length>0&&<span className="muted"> · mentioned {c.mentions.map(id=>who(id)?.name??'someone').join(', ')}</span>}</div>
    <MarkdownView source={c.body} client={client}/>
   </li>)}</ol>}
  {canComment&&<Composer client={client} issue={issue} team={team.filter(t=>t.active&&t.id!==selfId)} onPosted={c=>setList(l=>[...(l??[]),c])}/>}
 </section>;
}

function Composer({client,issue,team,onPosted}:{client:TiimiClient;issue:Issue;team:Teammate[];onPosted:(c:Comment)=>void}){
 const [text,setText]=useState(''),[chosen,setChosen]=useState<Map<string,string>>(new Map()),[busy,setBusy]=useState(false),[error,setError]=useState('');
 const [at,setAt]=useState<{start:number;query:string}|null>(null),[active,setActive]=useState(0);
 const box=useRef<HTMLTextAreaElement>(null),op=useRef<{sig:string;id:string}|null>(null),listId=useId();
 // Where the caret goes after a mention is chosen: placed as soon as the new text is in the box, before any later
 // keystroke can land, so typing straight on never jumps back to the old place.
 const nextCaret=useRef<number|null>(null);
 useLayoutEffect(()=>{const p=nextCaret.current,b=box.current;if(p!=null&&b){nextCaret.current=null;b.focus();b.setSelectionRange(p,p)}},[text]);
 const options=at?team.filter(t=>t.name.toLowerCase().startsWith(at.query.toLowerCase())).slice(0,6):[];
 const read=(el:HTMLTextAreaElement)=>{setAt(mentionAt(el.value,el.selectionStart));setActive(0)};
 function choose(t:Teammate){
  if(!at||!box.current)return;
  const caret=box.current.selectionStart,next=text.slice(0,at.start)+'@'+t.name+' '+text.slice(caret);
  setText(next);setChosen(m=>new Map(m).set(t.name,t.id));setAt(null);
  nextCaret.current=at.start+t.name.length+2;
 }
 async function post(){
  const body=text.trim();if(!body||busy)return;
  const mentions=mentionsIn(body,chosen),sig=JSON.stringify([body,mentions]);
  if(op.current?.sig!==sig)op.current={sig,id:crypto.randomUUID()};
  setBusy(true);setError('');
  try{onPosted(await client.addComment({operationId:op.current.id,issueId:issue.id,body,mentions}));setText('');setChosen(new Map());op.current=null}
  catch(e){setError(errorText(e))}finally{setBusy(false)}
 }
 function keys(e:KeyboardEvent<HTMLTextAreaElement>){
  if(options.length){
   if(e.key==='ArrowDown'){e.preventDefault();setActive(a=>(a+1)%options.length);return}
   if(e.key==='ArrowUp'){e.preventDefault();setActive(a=>(a-1+options.length)%options.length);return}
   if(e.key==='Enter'||e.key==='Tab'){e.preventDefault();choose(options[Math.min(active,options.length-1)]);return}
   if(e.key==='Escape'){e.preventDefault();e.stopPropagation();setAt(null);return}
  }
  if(e.key==='Enter'&&(e.metaKey||e.ctrlKey)){e.preventDefault();void post()}
 }
 const mentions=mentionsIn(text,chosen);
 return <div className="comment-composer">
  {error&&<Notice kind="alert">{error}</Notice>}
  <label htmlFor={`${listId}-box`}>Add a comment</label>
  <textarea id={`${listId}-box`} ref={box} rows={3} maxLength={20000} value={text} disabled={busy} placeholder="Markdown. Type @ to mention a teammate; ⌘↩ posts."
   aria-controls={options.length?listId:undefined} aria-activedescendant={options.length?`${listId}-${options[Math.min(active,options.length-1)].id}`:undefined}
   onChange={e=>{setText(e.target.value);read(e.target)}} onKeyDown={keys} onClick={e=>read(e.currentTarget)} onBlur={()=>setTimeout(()=>setAt(null),150)}/>
  {options.length>0&&<ul id={listId} role="listbox" aria-label="Teammates to mention" className="mention-list">
   {options.map((t,n)=><li key={t.id} id={`${listId}-${t.id}`} role="option" aria-selected={n===active} className={n===active?'active':undefined}
    onMouseDown={e=>{e.preventDefault();choose(t)}}><ActorName name={t.name} kind={t.kind}/>{t.role?<span className="muted"> · {t.role}</span>:null}</li>)}
  </ul>}
  <p className="sr-only" aria-live="polite">{options.length?`${options.length} ${options.length===1?'teammate':'teammates'} to mention; up and down to choose, Enter to pick`:''}</p>
  <div className="actions">
   <Button tone="primary" busy={busy} disabled={!text.trim()} onClick={()=>void post()}>POST</Button>
   {mentions.length>0&&<span className="muted">Tells {mentions.map(id=>team.find(t=>t.id===id)?.name).join(', ')} in their inbox.</span>}
  </div>
 </div>;
}
