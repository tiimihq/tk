import {useState,type FormEvent} from 'react';
import type {ClosedItem,ScopeChange,SprintDetail,SprintOutcome,SprintReport as Report,SprintSummary,Teammate} from '../../../../packages/client';
import {carryoverOf,unfinished} from '../../../../packages/ui/sprint';
import {hrefFor} from '../../../../packages/ui/format';
import {Badge,Button} from '../ui';

const who=(team:Teammate[],id:string|null|undefined)=>id?team.find(t=>t.id===id)?.name??'Someone':'nobody';
export const OUTCOME:Record<SprintOutcome,string>={done:'Done',canceled:'Canceled',carried_over:'Carried to the next sprint',returned_to_backlog:'Returned to the backlog',removed:'Taken out',sprint_canceled:'Sprint canceled'};

/** One recorded change to a sprint's scope, in words. The commitment itself is never edited; this is what moved. */
export function changeText(c:ScopeChange,team:Teammate[]):string{
 const by=who(team,c.actorId);
 switch(c.kind){
  case 'scope_added':return `${c.identifier} added after the start by ${by}${c.points!=null?` (${c.points} points)`:''}${c.reason?`: ${c.reason}`:''}`;
  case 'scope_removed':return `${c.identifier} taken out by ${by}${c.reason?`: ${c.reason}`:''}`;
  case 'estimate_changed':return `${c.identifier} re-estimated from ${c.fromPoints??'no points'} to ${c.toPoints??'no points'} by ${by}`;
  default:return `${c.identifier} reassigned from ${c.fromKind||'nobody'} (${who(team,c.from)}) to ${c.toKind||'nobody'} (${who(team,c.to)}) by ${by}`;
 }
}

export function ChangeList({changes,team,empty}:{changes:ScopeChange[];team:Teammate[];empty:string}){
 if(changes.length===0)return <p className="muted">{empty}</p>;
 return <ul className="bullets">{changes.map((c,n)=><li key={n}>{changeText(c,team)}</li>)}</ul>;
}

/** Closing needs a decision for every unfinished issue: the backlog, or a named planned sprint. */
export function CloseDialog({sprint,planned,busy,onClose,onCancel}:{sprint:SprintDetail;planned:SprintSummary[];busy:boolean;onClose:(v:{note:string;carryover?:ReturnType<typeof carryoverOf>})=>void;onCancel:()=>void}){
 const open=sprint.members.filter(m=>unfinished(m.status)),ids=open.map(m=>m.issueId);
 const [dflt,setDflt]=useState<'backlog'|'next'>('backlog'),[next,setNext]=useState(planned[0]?.id??''),[choices,setChoices]=useState<Record<string,'backlog'|'next'>>({}),[note,setNote]=useState('');
 const usesNext=ids.some(id=>(choices[id]??dflt)==='next'),canNext=planned.length>0;
 function submit(e:FormEvent){e.preventDefault();onClose({note:note.trim(),carryover:carryoverOf(ids,dflt,choices,next)})}
 return <form className="sheet" onSubmit={submit} aria-label="Close the sprint">
  <h3>Close {sprint.name}</h3>
  <p className="muted">Closing writes a summary that is never rewritten. Work that is done stays with this sprint; everything else needs a decision.</p>
  {open.length===0?<p>Nothing is unfinished.</p>:<>
   <div className="grid2">
    <label>Unfinished work goes to<select value={dflt} onChange={e=>setDflt(e.target.value as 'backlog'|'next')}><option value="backlog">The backlog</option><option value="next" disabled={!canNext}>The next sprint{canNext?'':' (none planned)'}</option></select></label>
    {(usesNext||dflt==='next')&&<label>Next sprint<select value={next} onChange={e=>setNext(e.target.value)}>{planned.map(p=><option key={p.id} value={p.id}>{p.name} ({p.startDay})</option>)}</select></label>}
   </div>
   <table className="plain-table"><caption className="muted">{open.length} unfinished {open.length===1?'issue':'issues'}</caption>
    <thead><tr><th>Issue</th><th>Status</th><th>Goes to</th></tr></thead>
    <tbody>{open.map(m=><tr key={m.issueId}><td>{m.identifier} {m.title}</td><td>{m.status}</td>
     <td><select aria-label={`Where ${m.identifier} goes`} value={choices[m.issueId]??dflt} onChange={e=>setChoices(c=>({...c,[m.issueId]:e.target.value as 'backlog'|'next'}))}><option value="backlog">Backlog</option><option value="next" disabled={!canNext}>Next sprint</option></select></td></tr>)}</tbody></table></>}
  <label>Note (optional)<textarea rows={2} maxLength={1000} value={note} onChange={e=>setNote(e.target.value)}/></label>
  <div className="actions"><Button type="submit" tone="primary" disabled={busy||(usesNext&&!next)}>CLOSE THE SPRINT</Button><Button onClick={onCancel}>CANCEL</Button></div>
 </form>;
}

const ItemRow=({i,team}:{i:ClosedItem;team:Teammate[]})=><tr>
 <td><a href={hrefFor({name:'issues',id:i.issueId})}>{i.identifier}</a></td><td>{OUTCOME[i.outcome]}</td>
 <td>{i.executorKind?`${i.executorKind}${i.executorId?` · ${who(team,i.executorId)}`:''}`:'unassigned'}{i.executorKind==='human'&&i.points!=null?` · ${i.points} points`:''}</td>
 <td>{i.addedAfterStart&&<Badge tone="note">Added after the start</Badge>}{i.reassigned&&<Badge tone="note">Reassigned</Badge>}</td></tr>;

/** The frozen closing summary, with each number beside what it is out of and every change annotated. */
export function SprintReportView({report,team}:{report:Report;team:Teammate[]}){
 const c=report.closing,items=c.items,planned=items.filter(i=>!i.addedAfterStart),doneOfPlan=planned.filter(i=>i.outcome==='done').length,doneLate=items.filter(i=>i.addedAfterStart&&i.outcome==='done').length;
 return <div aria-label="Sprint report">
  <p className="muted">Closed {c.early?'before':c.late?'after':'on'} the end of its window{c.note?` · ${c.note}`:''}. This summary was written when the sprint closed and is never rewritten.</p>
  <div className="grid2 stats">
   <div className="sheet"><strong>{doneOfPlan} of {c.committed.issues}</strong> committed issues done{doneLate>0&&<span className="muted"> (plus {doneLate} added after the start)</span>}</div>
   <div className="sheet"><strong>{c.completed.humanPoints} of {c.committed.humanPoints}</strong> committed human points completed<span className="muted"> · human-executed leaf work only; an agent’s work has no points; issue counts are not effort</span></div>
   <div className="sheet"><strong>{c.carried}</strong> carried over · <strong>{c.returned}</strong> returned to the backlog · <strong>{c.canceled}</strong> canceled</div>
   <div className="sheet"><strong>{c.completed.agentIssues}</strong> agent-executed issues done · <strong>{c.completed.humanIssues}</strong> person-executed</div>
  </div>
  <div className="section-title">What changed after the start</div>
  <h4>Scope added</h4><ChangeList changes={c.added} team={team} empty="Nothing was added."/>
  <h4>Scope taken out</h4><ChangeList changes={c.removed} team={team} empty="Nothing was taken out."/>
  <h4>Estimates changed</h4><ChangeList changes={c.estimateChanges} team={team} empty="No estimate changed."/>
  <h4>Reassigned</h4><ChangeList changes={c.reassigned} team={team} empty="Nobody was reassigned. A reassigned issue is counted once, under who held it at the close."/>
  <div className="section-title">Where each issue ended</div>
  <table className="plain-table"><thead><tr><th>Issue</th><th>Outcome</th><th>Executor at the close</th><th></th></tr></thead><tbody>{items.map(i=><ItemRow key={i.issueId} i={i} team={team}/>)}</tbody></table>
  <div className="section-title">Accepted after the close</div>
  {report.acceptedAfterClose.length===0&&report.acceptedUnknown===0&&<p className="muted">Nothing that was unfinished at the close has been accepted since.</p>}
  {report.acceptedAfterClose.length>0&&<ul className="bullets">{report.acceptedAfterClose.map(a=><li key={a.issueId}><a href={hrefFor({name:'issues',id:a.issueId})}>{a.identifier}</a> was accepted after the sprint closed. This is not part of the summary above.</li>)}</ul>}
  {report.acceptedUnknown>0&&<p className="muted">{report.acceptedUnknown} unfinished {report.acceptedUnknown===1?'issue is':'issues are'} done now with no recorded review time, so when they finished is unknown.</p>}
 </div>;
}
