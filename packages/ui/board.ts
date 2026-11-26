// Board movement as pure functions. A move is decided here (what to ask the service for, or why it
// is refused) and executed elsewhere, so every rule is testable without a screen.
import type {Issue,Priority,Status} from '../client';
import {offeredMoves} from './draft';

export const PRIORITY_ORDER:Priority[]=['urgent','high','medium','low','unprioritized'];
const prio=(p:Priority)=>PRIORITY_ORDER.indexOf(p);
const rankOf=(i:Issue)=>{const n=Number(i.rank);return Number.isFinite(n)?n:0};

/** The order the service uses for the board: priority group first, then rank inside the group. */
export function sortIssues(list:Issue[]):Issue[]{
 return [...list].sort((a,b)=>prio(a.priority)-prio(b.priority)||rankOf(a)-rankOf(b)||a.id.localeCompare(b.id));
}

/** Statuses a card can be dropped on. Work reaches in progress, in review and done by being claimed and reviewed. */
export const DROPPABLE:Status[]=['draft','triage','ready','canceled'];
export const COLUMN_ORDER:Status[]=['draft','triage','ready','in_progress','in_review','done','canceled'];

/** Columns to show: the places work can be put are always there, the others only when something is in them. */
export function visibleColumns(list:Issue[]):Status[]{
 return COLUMN_ORDER.filter(s=>(DROPPABLE.includes(s)&&s!=='canceled')||list.some(i=>i.status===s));
}
export const inColumn=(list:Issue[],status:Status)=>sortIssues(list.filter(i=>i.status===status));

export type Placement={kind:'before'|'after';neighborId:string}|{kind:'end'};
export interface Plan {
 /** Nothing to do (dropped where it already is). */
 noop?:boolean;
 /** Why this cannot be done, in words for the person. */
 refusal?:string;
 transition?:Status;
 /** Place relative to a card in the same priority group. */
 reorder?:{beforeId?:string;afterId?:string};
 /** A move that changes status and cannot also be placed: the status change still happens. */
 note?:string;
}

const WHY_NOT:Record<string,string>={
 in_progress:'Work starts by being claimed, not by moving a card.',
 in_review:'Work reaches review when an agent or person submits it with evidence.',
 done:'Work is done when a person accepts it in Reviews.',
};

/**
 * Decide a move. `target` is where the card was put: a column and, optionally, next to a card in it.
 * Order is kept inside a priority group, so placing a card next to one of a different priority changes
 * the column but not the order, and says so.
 */
export function planMove(list:Issue[],moverId:string,target:{status:Status;placement:Placement}):Plan{
 const mover=list.find(i=>i.id===moverId);
 if(!mover)return {refusal:'That issue is no longer on this page.'};
 const sameColumn=mover.status===target.status;
 const plan:Plan={};
 if(!sameColumn){
  if(!DROPPABLE.includes(target.status))return {refusal:WHY_NOT[target.status]??'That column cannot be moved into.'};
  if(!offeredMoves(mover.status).includes(target.status))return {refusal:mover.status==='done'?'Finished work is reopened from Reviews.':`${mover.identifier} cannot move there from here.`};
  plan.transition=target.status;
 }
 const p=target.placement;
 if(p.kind==='end'){
  // Dropped on the empty part of a column: the status changes, the order does not.
  if(!plan.transition)return {noop:true};
  return plan;
 }
 if(p.neighborId===moverId)return plan.transition?plan:{noop:true};
 const neighbor=list.find(i=>i.id===p.neighborId);
 if(!neighbor||neighbor.status!==target.status)return plan.transition?{...plan,note:'The status changed; it was not placed next to that card.'}:{refusal:'That card moved; try again.'};
 if(neighbor.priority!==mover.priority){
  const why=`Order is kept inside a priority group. ${mover.identifier} is ${mover.priority} and ${neighbor.identifier} is ${neighbor.priority}; change the priority to move it across.`;
  return plan.transition?{...plan,note:why}:{refusal:why};
 }
 // Already exactly there? (adjacent in the right direction)
 if(!plan.transition){
  const col=inColumn(list,target.status),mi=col.findIndex(i=>i.id===moverId),ni=col.findIndex(i=>i.id===p.neighborId);
  if(p.kind==='before'&&mi===ni-1)return {noop:true};
  if(p.kind==='after'&&mi===ni+1)return {noop:true};
 }
 plan.reorder=p.kind==='before'?{beforeId:p.neighborId}:{afterId:p.neighborId};
 return plan;
}

export type Key='up'|'down'|'left'|'right';
/** Keyboard moves: up/down reorder inside the priority group, left/right change column. */
export function planKey(list:Issue[],moverId:string,key:Key):Plan{
 const mover=list.find(i=>i.id===moverId);
 if(!mover)return {refusal:'That issue is no longer on this page.'};
 if(key==='up'||key==='down'){
  const col=inColumn(list,mover.status),at=col.findIndex(i=>i.id===moverId),n=col[key==='up'?at-1:at+1];
  if(!n)return {refusal:`${mover.identifier} is already ${key==='up'?'first':'last'} in ${mover.status.replace('_',' ')}.`};
  return planMove(list,moverId,{status:mover.status,placement:{kind:key==='up'?'before':'after',neighborId:n.id}});
 }
 // Neighbouring columns follow the full workflow, not just the ones on screen, so the refusal can say why.
 const at=COLUMN_ORDER.indexOf(mover.status),to=COLUMN_ORDER[key==='left'?at-1:at+1];
 if(to===undefined)return {refusal:`There is no column to the ${key}.`};
 return planMove(list,moverId,{status:to,placement:{kind:'end'}});
}

export interface BulkResult {issueId:string;ok:boolean;error?:string}
export interface BulkSummary {moved:string[];failed:{issueId:string;error:string}[]}
/**
 * Run one operation per issue, independently and in order. A failure never undoes what already
 * succeeded and never stops the rest; the summary says which is which so the person can fix the failures.
 */
export async function runBulk(ids:string[],op:(id:string)=>Promise<void>,describe:(e:unknown)=>string):Promise<BulkSummary>{
 const out:BulkSummary={moved:[],failed:[]};
 for(const id of ids){
  try{await op(id);out.moved.push(id)}catch(e){out.failed.push({issueId:id,error:describe(e)})}
 }
 return out;
}

/** Replace issues with newer copies (the service's answers), keeping everything else. */
export function applyIssues(list:Issue[],updated:Issue[]):Issue[]{
 const by=new Map(updated.map(i=>[i.id,i]));
 return sortIssues(list.map(i=>by.get(i.id)??i));
}
