import {useEffect,useLayoutEffect,useRef,useState,type KeyboardEvent} from 'react';
import type {Issue,Match,Segment} from '../../../../packages/client';
import {nextIndex,ROW_HEIGHT,windowRange} from '../../../../packages/ui/search';
import {Badge,Button} from '../ui';
import {STATUS_LABELS} from './labels';

/** Matched words are drawn with <mark>; the text is always text. */
export function Marked({segments,fallback}:{segments?:Segment[];fallback:string}){
 if(!segments?.length)return <>{fallback}</>;
 return <>{segments.map((s,i)=>s.hit?<mark key={i}>{s.text}</mark>:<span key={i}>{s.text}</span>)}</>;
}

/** Moving rows by dragging or with Alt+↑ ↓: only where canMove allows (the backlog keeps moves within a priority). */
export interface ListReorder {canMove:(dragged:Issue,target:Issue)=>boolean;onMove:(dragged:Issue,where:{beforeId?:string;afterId?:string})=>void}

/**
 * The issue list (B016). Only the rows in view (and a few beyond) are drawn, so a long list stays quick; each row has a
 * fixed height. Arrow keys, Page Up/Down, Home and End move between rows; Enter opens one. Scrolling near the end asks
 * for more, and a button does the same for anyone not scrolling.
 */
export function IssueList({issues,matches,who,onOpen,hasMore,loading,onMore,label='Issues',selected,onToggle,reorder,current}:{issues:Issue[];matches:Map<string,Match>;who:(i:Issue)=>string;onOpen:(i:Issue)=>void;hasMore:boolean;loading:boolean;onMore:()=>void;label?:string;
 /** With onToggle, each row has a checkbox and x selects the focused row (the backlog's bulk actions). */selected?:Set<string>;onToggle?:(i:Issue)=>void;reorder?:ListReorder;/** The issue shown beside the list. */current?:string}){
 const [drag,setDrag]=useState<number|null>(null),[drop,setDrop]=useState<{n:number;after:boolean}|null>(null);
 const box=useRef<HTMLDivElement>(null);
 const [scrollTop,setScrollTop]=useState(0),[viewport,setViewport]=useState(600),[focus,setFocus]=useState(-1);
 const pendingFocus=useRef<number|null>(null);
 useLayoutEffect(()=>{const h=box.current?.clientHeight;if(h)setViewport(h)},[issues.length]);
 const {start,end}=windowRange(scrollTop,viewport,ROW_HEIGHT,issues.length);
 // Near the end, ask for the next page once.
 useEffect(()=>{if(hasMore&&!loading&&end>=issues.length-5&&issues.length>0)onMore()},[end,issues.length,hasMore,loading,onMore]);
 useEffect(()=>{setFocus(f=>Math.min(f,issues.length-1))},[issues.length]);
 useEffect(()=>{
  const n=pendingFocus.current;if(n==null)return;
  const el=box.current?.querySelector<HTMLElement>(`[data-index="${n}"]`);
  if(el){el.focus();pendingFocus.current=null}
 });
 function move(e:KeyboardEvent<HTMLDivElement>){
  const at=issues[focus];
  if(at&&onToggle&&e.key==='x'&&!e.metaKey&&!e.ctrlKey&&!e.altKey){e.preventDefault();onToggle(at);return}
  // Alt+↑ ↓ moves the focused issue past its neighbour, where that is allowed; focus follows it.
  if(at&&reorder&&e.altKey&&(e.key==='ArrowUp'||e.key==='ArrowDown')){
   e.preventDefault();
   const other=issues[focus+(e.key==='ArrowUp'?-1:1)];
   if(other&&reorder.canMove(at,other)){reorder.onMove(at,e.key==='ArrowUp'?{beforeId:other.id}:{afterId:other.id});const n=focus+(e.key==='ArrowUp'?-1:1);setFocus(n);pendingFocus.current=n}
   return;
  }
  const n=nextIndex(focus,e.key,issues.length,Math.max(1,Math.floor(viewport/ROW_HEIGHT)));
  if(n==null)return;
  e.preventDefault();
  setFocus(n);pendingFocus.current=n;
  const b=box.current;
  if(b){const top=n*ROW_HEIGHT;if(top<b.scrollTop)b.scrollTop=top;else if(top+ROW_HEIGHT>b.scrollTop+viewport)b.scrollTop=top+ROW_HEIGHT-viewport;setScrollTop(b.scrollTop)}
 }
 return <>
  <div ref={box} className="issue-list virtual" role="list" aria-label={label} onScroll={e=>setScrollTop(e.currentTarget.scrollTop)} onKeyDown={move}>
   <div style={{height:issues.length*ROW_HEIGHT,position:'relative'}}>
    {issues.slice(start,end).map((i,k)=>{const n=start+k,m=matches.get(i.id);
     const allowed=reorder&&drag!=null&&drag!==n&&reorder.canMove(issues[drag],i);
     return <div role="listitem" key={i.id} className={`vrow${onToggle?' selectable':''}${drop?.n===n?(drop.after?' drop-after':' drop-before'):''}${drag===n?' dragging':''}`} style={{top:n*ROW_HEIGHT,height:ROW_HEIGHT}}
      onDragOver={e=>{if(!allowed)return;e.preventDefault();const r=e.currentTarget.getBoundingClientRect();setDrop({n,after:e.clientY>r.top+r.height/2})}}
      onDragLeave={()=>setDrop(d=>d?.n===n?null:d)}
      onDrop={e=>{e.preventDefault();if(allowed&&drag!=null&&drop)reorder!.onMove(issues[drag],drop.after?{afterId:i.id}:{beforeId:i.id});setDrag(null);setDrop(null)}}>
     {onToggle&&<label className="row-pick"><input type="checkbox" tabIndex={-1} aria-label={`Select ${i.identifier}`} checked={!!selected?.has(i.id)} onChange={()=>onToggle(i)}/></label>}
     <button className="row" data-index={n} tabIndex={n===(focus<0?0:focus)?0:-1} aria-setsize={issues.length} aria-posinset={n+1} aria-current={current===i.id?'true':undefined} aria-keyshortcuts={[onToggle&&'x',reorder&&'Alt+ArrowUp Alt+ArrowDown'].filter(Boolean).join(' ')||undefined}
      draggable={!!reorder} onDragStart={e=>{setDrag(n);e.dataTransfer.effectAllowed='move';e.dataTransfer.setData('text/plain',i.identifier)}} onDragEnd={()=>{setDrag(null);setDrop(null)}}
      onFocus={()=>setFocus(n)} onClick={()=>onOpen(i)}>
      <span className="mono">{i.identifier}</span>
      <span className="grow"><strong><Marked segments={m?.title} fallback={i.title}/></strong>{m?.snippet&&<span className="snippet muted"><Marked segments={m.snippet} fallback=""/></span>}</span>
      <Badge>{i.type}</Badge>{i.priority!=='unprioritized'&&<Badge>{i.priority}</Badge>}<Badge>{STATUS_LABELS[i.status]??i.status}</Badge><span className="muted">{who(i)||'Unassigned'}</span>
     </button></div>})}
   </div>
  </div>
  {hasMore&&<div className="actions"><Button busy={loading} onClick={onMore}>LOAD MORE</Button></div>}
 </>;
}
