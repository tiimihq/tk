import {useEffect,useState} from 'react';
import type {Budget,BudgetStatus,Issue,Readiness,SprintDetail,SprintMember,Status,Teammate,TiimiClient} from '../../../../packages/client';
import {against} from '../../../../packages/ui/sprint';
import {errorProblems,hrefFor} from '../../../../packages/ui/format';
import {Badge,Button,Notice} from '../ui';
import {STATUS_LABELS} from './labels';

const issueLink=(id:string,text:string)=><a href={hrefFor({name:'issues',id})}>{text}</a>;

/** Missing prerequisites, each with the place to fix it: the issue panel. */
function Prerequisites({m}:{m:SprintMember}){
 const items=[...m.problems.map(p=>p.message.replace(`${m.identifier} `,'')),...(m.blocked?[`blocked by ${m.blockedBy.join(', ')}: it can be planned, but it will not be picked up until that is done`]:[])];
 if(items.length===0)return null;
 return <ul className="bullets small">{items.map((t,n)=><li key={n}>{t} · {issueLink(m.issueId,'open it')}</li>)}</ul>;
}

export function MemberRow({m,team,editable,busy,onRemove}:{m:SprintMember;team:Teammate[];editable:boolean;busy:boolean;onRemove:(reason:string)=>void}){
 const [removing,setRemoving]=useState(false),[reason,setReason]=useState('');
 const who=m.executorId?team.find(t=>t.id===m.executorId)?.name??'Someone':null;
 return <li className="member" aria-label={`${m.identifier} ${m.title}`}>
  <div className="top"><span>{issueLink(m.issueId,m.identifier)} {m.title}</span>
   <span className="actions-inline"><Badge>{STATUS_LABELS[m.status as Status]??m.status}</Badge>{m.addedAfterStart&&<Badge tone="note">Added after the start</Badge>}{m.blocked&&<Badge tone="rose">Blocked</Badge>}</span></div>
  <p className="muted">{m.executorKind==='human'?`Person: ${who}${m.points?` · ${m.points} points`:' · no points'}`:m.executorKind==='agent'?`Agent: ${who} · no points (an agent’s work is not measured in points)`:'No executor chosen yet'}</p>
  <Prerequisites m={m}/>
  {editable&&(removing
   ?<form onSubmit={e=>{e.preventDefault();setRemoving(false);onRemove(reason.trim());setReason('')}} aria-label={`Take ${m.identifier} out`}>
     <label>Why is it coming out? (optional)<input maxLength={1000} value={reason} onChange={e=>setReason(e.target.value)}/></label>
     <div className="actions"><Button type="submit" tone="danger" disabled={busy}>TAKE IT OUT</Button><Button onClick={()=>setRemoving(false)}>CANCEL</Button></div></form>
   :<div className="actions"><Button disabled={busy} onClick={()=>setRemoving(true)}>TAKE OUT…</Button></div>)}
 </li>;
}

/** Work that is in no open sprint. Choosing is not committing: the person presses Add. */
export function Candidates({client,tick,disabled,busy,onAdd}:{client:TiimiClient;tick:number;disabled:boolean;busy:boolean;onAdd:(ids:string[])=>void}){
 const [status,setStatus]=useState<Status>('ready'),[text,setText]=useState(''),[list,setList]=useState<Issue[]>([]),[picked,setPicked]=useState<string[]>([]),[error,setError]=useState('');
 useEffect(()=>{let alive=true;client.search({text:text.trim(),status,unscheduled:true,sort:'rank',limit:50,offset:0}).then(r=>{if(alive){setList(r.issues);setError('')}}).catch(e=>{if(alive)setError(errorProblems(e)[0])});return()=>{alive=false}},[client,status,text,tick]);
 useEffect(()=>setPicked(p=>p.filter(id=>list.some(i=>i.id===id))),[list]);
 return <section aria-label="Work to plan">
  <div className="filters"><label>Show<select value={status} onChange={e=>setStatus(e.target.value as Status)}>{(['ready','triage','draft'] as Status[]).map(s=><option key={s} value={s}>{STATUS_LABELS[s]}</option>)}</select></label>
   <label className="search">Search<input type="search" value={text} onChange={e=>setText(e.target.value)}/></label></div>
  {error&&<Notice kind="alert">{error}</Notice>}
  {list.length===0?<p className="muted">Nothing {STATUS_LABELS[status].toLowerCase()} is waiting to be planned.</p>
   :<ul className="plain-list">{list.map(i=><li key={i.id}><label className="check"><input type="checkbox" disabled={disabled} checked={picked.includes(i.id)} onChange={e=>setPicked(p=>e.target.checked?[...p,i.id]:p.filter(x=>x!==i.id))}/> {i.identifier} {i.title} <span className="muted">· {i.priority}{i.storyPoints?` · ${i.storyPoints} points`:''}</span></label></li>)}</ul>}
  <div className="actions"><Button tone="primary" disabled={disabled||busy||picked.length===0} onClick={()=>{onAdd(picked);setPicked([])}}>ADD {picked.length||''} TO THE SPRINT</Button></div>
 </section>;
}

/** Three separate measures, each against what a person declared. None is derived from another. */
export function CapacityPanels({client,sprint,team,tick}:{client:TiimiClient;sprint:SprintDetail;team:Teammate[];tick:number}){
 const [ready,setReady]=useState<Record<string,Readiness|null>>({}),[budgets,setBudgets]=useState<BudgetStatus[]>([]),[pending,setPending]=useState<number|null>(null);
 const agentIssues=sprint.members.filter(m=>m.executorKind==='agent'),key=agentIssues.map(m=>m.issueId).join(',');
 useEffect(()=>{let alive=true;
  Promise.all(agentIssues.map(m=>client.readiness(m.issueId).then(r=>[m.issueId,r] as const).catch(()=>[m.issueId,null] as const))).then(rs=>{if(alive)setReady(Object.fromEntries(rs))});
  return()=>{alive=false}},[client,key,tick]); // eslint-disable-line react-hooks/exhaustive-deps
 useEffect(()=>{let alive=true;client.budgets().then(b=>{if(alive)setBudgets(b)}).catch(()=>{});client.submissions({state:'pending',limit:100}).then(s=>{if(alive)setPending(s.length)}).catch(()=>{if(alive)setPending(null)});return()=>{alive=false}},[client,tick]);
 const human=against(sprint.totals.humanPoints,sprint.capacity.humanPoints,'points'),agents=against(sprint.totals.agentIssues,sprint.capacity.agentRuns,'agent-executed issues'),
  reviewsNeeded=sprint.members.filter(m=>m.executorKind!==''&&m.status!=='done').length,reviews=against(reviewsNeeded,sprint.capacity.reviews,'reviews expected');
 const byAgent=new Map<string,SprintMember[]>();for(const m of agentIssues)if(m.executorId)byAgent.set(m.executorId,[...(byAgent.get(m.executorId)??[]),m]);
 const budgetOf=(id:string):Budget[]=>budgets.filter(b=>b.budget.scope==='agent'&&b.budget.scopeId===id&&!b.budget.retiredAt).map(b=>b.budget);
 const levelOf=(id:string)=>budgets.find(b=>b.budget.scope==='agent'&&b.budget.scopeId===id&&!b.budget.retiredAt)?.level;
 return <div className="grid2 panels">
  <section className="sheet" aria-label="Human points">
   <h3>Human points</h3>
   <p>{human.text}{human.over&&<> <Badge tone="note">Over what was declared</Badge></>}</p>
   <p className="muted">Only person-executed leaf work counts. {sprint.totals.humanIssues} such {sprint.totals.humanIssues===1?'issue':'issues'}{sprint.totals.humanUnpointed>0?`, ${sprint.totals.humanUnpointed} without points (they must be estimated before the sprint can start)`:''}.</p>
  </section>
  <section className="sheet" aria-label="Agent readiness, concurrency and budget">
   <h3>Agents</h3>
   <p>{agents.text}{agents.over&&<> <Badge tone="note">Over what was declared</Badge></>}</p>
   {agentIssues.length===0?<p className="muted">No agent-executed work yet.</p>:<ul className="bullets">{[...byAgent.entries()].map(([id,ms])=>{
     const a=team.find(t=>t.id===id),max=a?.profile?.maxConcurrent,notReady=ms.filter(m=>ready[m.issueId]&&!ready[m.issueId]!.ready),bs=budgetOf(id);
     return <li key={id}><strong>{a?.name??'An agent'}</strong>: {ms.length} {ms.length===1?'issue':'issues'}{max?` · runs ${max} at a time, so the rest wait their turn`:' · no profile, concurrency unknown'}
      {' · '}{notReady.length===0?(ms.every(m=>ready[m.issueId]!==undefined)?'every issue meets Ready':'checking readiness…'):<>{notReady.length} not ready: {notReady.map((m,n)=><span key={m.issueId}>{n>0&&', '}{issueLink(m.issueId,m.identifier)}</span>)}</>}
      {' · '}{bs.length===0?'no budget set':`budget: ${bs.map(b=>`${b.window} ${b.metric.replace('_',' ')}`).join(', ')}${levelOf(id)&&levelOf(id)!=='ok'?` (${levelOf(id)})`:''}`}</li>})}</ul>}
   <p className="muted">Concurrency limits how many run at once, not how many can be planned. Budgets are warnings only: nothing here stops work.</p>
  </section>
  <section className="sheet" aria-label="Review queue">
   <h3>Review queue</h3>
   <p>{reviews.text}{reviews.over&&<> <Badge tone="note">Over what was declared</Badge></>}</p>
   <p className="muted">{pending===null?'The current queue could not be read.':`${pending} ${pending===1?'submission is':'submissions are'} waiting for a person right now`}. The expected count is a rough one: unfinished issues that have an executor, each of which may end in a review. It is not a prediction.</p>
  </section>
 </div>;
}
