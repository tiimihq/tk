import {useRef,useState,type DragEvent,type KeyboardEvent} from 'react';
import type {Issue,Status,Teammate,TiimiClient} from '../../../../packages/client';
import {DROPPABLE,inColumn,planKey,planMove,runBulk,visibleColumns,type Key,type Placement,type Plan} from '../../../../packages/ui/board';
import {errorCode,errorText} from '../../../../packages/ui/format';
import {Badge,Button,Notice} from '../ui';
import {STATUS_LABELS} from './labels';

interface Problem {text:string;missing?:{field:string;message:string}[];issueId?:string}
const missingOf=(e:unknown)=>((e as {details?:{missing?:{field:string;message:string}[]}})?.details?.missing)??[];
const KEYS:Record<string,Key>={ArrowUp:'up',ArrowDown:'down',ArrowLeft:'left',ArrowRight:'right'};

/**
 * The board. A card moves by dragging, or from the keyboard with Alt+arrow keys (up/down reorder inside
 * the priority group, left/right change column). Every move is decided by the same planner, asked of the
 * service with the revision that was read, and shown only after the service has agreed.
 */
export function Board({client,issues,team,filtered,canEdit,onUpdated,onRefresh,onOpen}:{client:TiimiClient;issues:Issue[];team:Teammate[];filtered:boolean;canEdit:boolean;onUpdated:(updated:Issue[])=>void;onRefresh:()=>void;onOpen:(i:Issue)=>void}){
 const [busy,setBusy]=useState<string|null>(null),[problem,setProblem]=useState<Problem|null>(null),[announce,setAnnounce]=useState('');
 const [dragging,setDragging]=useState<string|null>(null),[over,setOver]=useState<{status:Status;neighborId?:string;pos?:'before'|'after'}|null>(null);
 const [selected,setSelected]=useState<Set<string>>(new Set()),[summary,setSummary]=useState<string|null>(null),[failed,setFailed]=useState<{issue:Issue;error:string;missing:{field:string;message:string}[]}[]>([]);
 const latest=useRef(issues);latest.current=issues;
 const flight=useRef(false);
 const names=new Map(team.map(t=>[t.id,t.name]));
 const columns=visibleColumns(issues);
 const find=(id:string)=>latest.current.find(i=>i.id===id);

 /** Ask the service for one issue's move; returns every changed copy. Throws the service's error. */
 async function perform(id:string,plan:Plan):Promise<Issue[]>{
  let cur=find(id)!;const changed:Issue[]=[];
  const to=plan.transition;
  if(plan.transition){cur=await client.transition({operationId:crypto.randomUUID(),id,expectedRevision:cur.revision,to:plan.transition});changed.push(cur)}
  if(plan.reorder){
   try{cur=await client.reorder({operationId:crypto.randomUUID(),id,expectedRevision:cur.revision,...plan.reorder});changed.push(cur)}
   catch(e){if(errorCode(e)!=='no_change'){if(changed.length){onUpdated(changed);throw Object.assign(new Error(errorText(e)),{code:errorCode(e),partial:to})}throw e}}
  }
  return changed;
 }
 function explain(id:string,e:unknown):Problem{
  const issue=find(id),code=errorCode(e);
  const partial=(e as {partial?:Status}).partial;
  if(partial)return {text:`${issue?.identifier??'That issue'} moved to ${STATUS_LABELS[partial]}, but could not be placed there: ${errorText(e)}. The status did change.`};
  if(code==='revision_conflict'){client.get(id).then(i=>onUpdated([i])).catch(()=>{});return {text:`${issue?.identifier??'That issue'} was changed elsewhere. The board has been refreshed; try the move again.`}}
  if(code==='rank_conflict'){onRefresh();return {text:'The card you placed it next to has changed. The board has been refreshed; try again.'}}
  if(code==='readiness_failed')return {text:`${issue?.identifier??'That issue'} is not ready yet, so it stayed where it was.`,missing:missingOf(e),issueId:id};
  return {text:errorText(e)};
 }
 async function execute(id:string,plan:Plan){
  const issue=find(id);if(!issue)return;
  if(flight.current){setAnnounce('Still saving the last move; try again in a moment.');return}
  setProblem(null);
  if(plan.refusal){setProblem({text:plan.refusal});setAnnounce(plan.refusal);return}
  if(plan.noop)return;
  setBusy(id);flight.current=true;
  try{
   const changed=await perform(id,plan);onUpdated(changed);
   const msg=plan.transition?`${issue.identifier} moved to ${STATUS_LABELS[plan.transition]}${plan.reorder?' and placed':''}.`:`${issue.identifier} moved.`;
   setAnnounce(msg);if(plan.note)setProblem({text:plan.note});
  }catch(e){const p=explain(id,e);setProblem(p);setAnnounce(p.text)}
  finally{setBusy(null);flight.current=false}
 }

 function onKey(i:Issue,e:KeyboardEvent){
  const key=KEYS[e.key];
  if(!e.altKey||!key||!canEdit)return;
  e.preventDefault();
  void execute(i.id,planKey(latest.current,i.id,key));
 }
 function drop(status:Status,placement:Placement,e:DragEvent){
  e.preventDefault();e.stopPropagation();
  const id=dragging??e.dataTransfer?.getData('text/plain');setDragging(null);setOver(null);
  if(id&&canEdit)void execute(id,planMove(latest.current,id,{status,placement}));
 }
 function hover(status:Status,neighborId:string|undefined,e:DragEvent){
  if(!dragging||!canEdit)return;
  e.preventDefault();
  if(neighborId)e.stopPropagation(); // the card is the more specific target; the column must not overwrite it
  let pos:'before'|'after'|undefined;
  if(neighborId){const r=(e.currentTarget as HTMLElement).getBoundingClientRect();pos=e.clientY<r.top+r.height/2?'before':'after'}
  setOver({status,neighborId,pos});
 }

 async function bulk(to:Status){
  setProblem(null);setSummary(null);setFailed([]);
  const ids=[...selected].filter(id=>find(id));
  const updated:Issue[]=[];
  const r=await runBulk(ids,async id=>{
   const plan=planMove(latest.current,id,{status:to,placement:{kind:'end'}});
   if(plan.refusal)throw new Error(plan.refusal);
   if(plan.noop)return;
   updated.push(...await perform(id,plan));
  },e=>errorText(e));
  if(updated.length)onUpdated(updated);
  setSelected(new Set(r.failed.map(f=>f.issueId)));
  setFailed(r.failed.map(f=>({issue:find(f.issueId)!,error:f.error,missing:[]})).filter(f=>f.issue));
  setSummary(`${r.moved.length} moved to ${STATUS_LABELS[to]}${r.failed.length?`, ${r.failed.length} could not move and stay selected.`:'.'}`);
  setAnnounce(`${r.moved.length} moved, ${r.failed.length} could not move.`);
 }
 // Readiness reasons are richer than the message; bulk failures are explained from the service's own words.
 const toggle=(id:string)=>setSelected(s=>{const n=new Set(s);n.has(id)?n.delete(id):n.add(id);return n});

 return <div>
  <div className="sr-only" role="status" aria-live="polite">{announce}</div>
  {canEdit&&<p className="muted">Drag a card to move it. From the keyboard, focus a card and press Alt+↑ ↓ to reorder within its priority group, or Alt+← → to change column.{filtered&&' Filtered view: a card is placed right next to the one you choose, and the cards hidden by the filter keep their order.'}</p>}
  {problem&&<Notice kind="alert">{problem.text}{problem.missing&&problem.missing.length>0&&<ul className="bullets">{problem.missing.map(m=><li key={m.field}>{m.message}</li>)}</ul>}
   {problem.issueId&&<Button onClick={()=>{const i=find(problem.issueId!);if(i)onOpen(i)}}>OPEN IT TO FIX</Button>} <Button onClick={()=>setProblem(null)}>DISMISS</Button></Notice>}
  {canEdit&&selected.size>0&&<div className="bulkbar" role="toolbar" aria-label="Bulk actions"><strong>{selected.size} selected</strong>
   {DROPPABLE.map(s=><Button key={s} tone={s==='canceled'?'danger':'plain'} onClick={()=>bulk(s)}>{s==='canceled'?'CANCEL':`MOVE TO ${STATUS_LABELS[s].toUpperCase()}`}</Button>)}
   <Button onClick={()=>{setSelected(new Set());setFailed([])}}>CLEAR</Button></div>}
  {summary&&<Notice kind="status">{summary}{failed.length>0&&<ul className="bullets">{failed.map(f=><li key={f.issue.id}><span className="mono">{f.issue.identifier}</span> {f.error}</li>)}</ul>}</Notice>}
  <div className="board">{columns.map(status=>{
   const cards=inColumn(issues,status),droppable=DROPPABLE.includes(status);
   return <section key={status} aria-label={STATUS_LABELS[status]} data-status={status} className={`column${over?.status===status&&!over.neighborId?' drop-here':''}`}
    onDragOver={e=>hover(status,undefined,e)} onDrop={e=>drop(status,{kind:'end'},e)}>
    <h2 className="colhead">{STATUS_LABELS[status]} <small>{cards.length}</small></h2>
    {!cards.length&&<p className="muted">{droppable?'Drop a card here.':'Nothing here.'}</p>}
    {cards.map(i=><div key={i.id} className={`card-wrap${over?.neighborId===i.id?` over-${over.pos}`:''}${dragging===i.id?' dragging':''}`} onDragOver={e=>hover(status,i.id,e)} onDrop={e=>drop(status,{kind:over?.neighborId===i.id&&over.pos==='after'?'after':'before',neighborId:i.id},e)}>
     {canEdit&&<input type="checkbox" className="pick" aria-label={`Select ${i.identifier}`} checked={selected.has(i.id)} onChange={()=>toggle(i.id)}/>}
     <button className="card" draggable={canEdit} aria-busy={busy===i.id||undefined} data-id={i.id} onClick={()=>onOpen(i)} onKeyDown={e=>onKey(i,e)}
      onDragStart={e=>{setDragging(i.id);e.dataTransfer.effectAllowed='move';e.dataTransfer.setData('text/plain',i.id)}} onDragEnd={()=>{setDragging(null);setOver(null)}}>
      <span className="mono">{i.identifier} · {i.type}</span>
      <strong>{i.title}</strong>
      <span className="meta inline"><Badge tone={i.priority==='urgent'||i.priority==='high'?'rose':'neutral'}>{i.priority}</Badge><span className="muted">{i.executorId?`Executor: ${names.get(i.executorId)??'someone'}`:'Executor unassigned'}</span></span>
     </button>
    </div>)}
   </section>})}</div>
 </div>;
}
