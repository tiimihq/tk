import {useEffect,useState,type FormEvent} from 'react';
import type {Hello,Sprint,SprintCapacity,SprintDetail,SprintReport,SprintSummary,Teammate,TiimiClient} from '../../../../packages/client';
import {declaredText,defaultRange,STATE_NAMES,windowText} from '../../../../packages/ui/sprint';
import {ago,errorProblems,hrefFor} from '../../../../packages/ui/format';
import {Badge,Button,Empty,Notice,Page} from '../ui';
import {Candidates,CapacityPanels,MemberRow} from './SprintPlanner';
import {ChangeList,CloseDialog,SprintReportView} from './SprintReport';

const TONE:Record<Sprint['state'],'neutral'|'note'|'sage'|'rose'>={planned:'neutral',active:'note',closed:'sage',canceled:'neutral'};
const zones=():string[]=>{try{return (Intl as unknown as {supportedValuesOf?:(k:string)=>string[]}).supportedValuesOf?.('timeZone')??[]}catch{return []}};
const localZone=()=>{try{return Intl.DateTimeFormat().resolvedOptions().timeZone||'UTC'}catch{return 'UTC'}};
const num=(s:string)=>s.trim()===''?null:Number(s);

export interface SprintFormValue {name:string;goal:string;startDay:string;endDay:string;timezone:string;capacity:SprintCapacity}

export function SprintForm({initial,datesFixed,busy,onSave,onCancel}:{initial?:Sprint;datesFixed?:boolean;busy:boolean;onSave:(v:SprintFormValue)=>void;onCancel:()=>void}){
 const range=defaultRange();
 const [name,setName]=useState(initial?.name??''),[goal,setGoal]=useState(initial?.goal??''),[start,setStart]=useState(initial?.startDay??range.start),[end,setEnd]=useState(initial?.endDay??range.end),[zone,setZone]=useState(initial?.timezone??localZone()),
  [pts,setPts]=useState(initial?.capacity.humanPoints?.toString()??''),[runs,setRuns]=useState(initial?.capacity.agentRuns?.toString()??''),[revs,setRevs]=useState(initial?.capacity.reviews?.toString()??'');
 function submit(e:FormEvent){e.preventDefault();onSave({name:name.trim(),goal:goal.trim(),startDay:start,endDay:end,timezone:zone.trim(),capacity:{humanPoints:num(pts),agentRuns:num(runs),reviews:num(revs)}})}
 return <form className="sheet work-form" onSubmit={submit} aria-label={initial?'Edit the sprint':'New sprint'}>
  <h3>{initial?'Edit the sprint':'New sprint'}</h3>
  <div className="grid2">
   <label>Name<input autoFocus required maxLength={80} value={name} onChange={e=>setName(e.target.value)}/></label>
   <label>Time zone<input list="zones" required disabled={datesFixed} value={zone} onChange={e=>setZone(e.target.value)}/><datalist id="zones">{zones().map(z=><option key={z} value={z}/>)}</datalist></label>
   <label>First day<input type="date" required disabled={datesFixed} value={start} onChange={e=>setStart(e.target.value)}/></label>
   <label>Last day (included)<input type="date" required disabled={datesFixed} value={end} onChange={e=>setEnd(e.target.value)}/></label>
  </div>
  {datesFixed&&<p className="muted">An active sprint’s dates and zone are fixed. Close it and plan another to change them.</p>}
  <label>Goal<textarea rows={2} maxLength={1000} value={goal} onChange={e=>setGoal(e.target.value)}/></label>
  <details className="form-options" open={initial && Object.values(initial.capacity).some(v=>v!=null) || undefined}><summary>Optional capacity</summary>
   <div className="grid2">
    <label>Human points<input type="number" min={0} max={10000} value={pts} onChange={e=>setPts(e.target.value)}/></label>
    <label>Agent runs<input type="number" min={0} max={1000} value={runs} onChange={e=>setRuns(e.target.value)}/></label>
    <label>Reviews you can do<input type="number" min={0} max={1000} value={revs} onChange={e=>setRevs(e.target.value)}/></label>
   </div></details>
  <div className="actions"><Button type="submit" tone="primary" disabled={busy||!name.trim()}>{initial?'SAVE SPRINT':'CREATE SPRINT'}</Button><Button onClick={onCancel}>CANCEL</Button></div>
 </form>;
}

const capacityOf=(c:SprintCapacity,before?:SprintCapacity)=>{
 const set:Record<string,number>={},clear:('humanPoints'|'agentRuns'|'reviews')[]=[];
 for(const k of ['humanPoints','agentRuns','reviews'] as const){if(c[k]!==null)set[k]=c[k] as number;else if(before&&before[k]!==null)clear.push(k)}
 return {capacity:set as Partial<SprintCapacity>,clear};
};

function SprintList({client,tick,onChanged}:{client:TiimiClient;tick:number;onChanged:()=>void}){
 const [list,setList]=useState<SprintSummary[]>([]),[adding,setAdding]=useState(false),[busy,setBusy]=useState(false),[problems,setProblems]=useState<string[]>([]),[loaded,setLoaded]=useState(false);
 useEffect(()=>{let alive=true;client.sprints().then(l=>{if(alive){setList(l);setProblems([]);setLoaded(true)}}).catch(e=>{if(alive){setProblems(errorProblems(e));setLoaded(true)}});return()=>{alive=false}},[client,tick]);
 async function create(v:SprintFormValue){
  setBusy(true);setProblems([]);
  try{const c=capacityOf(v.capacity);const sp=await client.createSprint({operationId:crypto.randomUUID(),name:v.name,goal:v.goal||undefined,startDay:v.startDay,endDay:v.endDay,timezone:v.timezone,capacity:c.capacity});setAdding(false);onChanged();location.hash=hrefFor({name:'sprints',id:sp.id})}
  catch(e){setProblems(errorProblems(e))}finally{setBusy(false)}
 }
 return <>
  {problems.length>0&&<Notice kind="alert">{problems.join(' ')}</Notice>}
  {!adding&&<div className="actions"><Button tone="primary" onClick={()=>setAdding(true)}>PLAN A SPRINT…</Button></div>}
  {adding&&<SprintForm busy={busy} onSave={v=>void create(v)} onCancel={()=>setAdding(false)}/>}
  {loaded&&list.length===0&&!adding&&<Empty title="No sprints.">Sprints are optional. Plan one to commit a set of work to a time box; the same issues keep working on the board without one.</Empty>}
  {!adding&&list.map(s=><a key={s.id} className="sheet project-card" href={hrefFor({name:'sprints',id:s.id})} aria-label={`Sprint ${s.name}`}>
   <div className="top"><h3>{s.name}</h3><span className="actions-inline"><Badge tone={TONE[s.state]}>{STATE_NAMES[s.state]}</Badge>{s.overdue&&<Badge tone="rose">Past its end</Badge>}</span></div>
   {s.goal&&<p className="muted clamp">{s.goal}</p>}
   <p className="muted">{windowText(s)}</p>
   <p className="muted">{s.totals.issues} {s.totals.issues===1?'issue':'issues'} · {s.totals.humanPoints} human points{s.totals.humanUnpointed>0?` (${s.totals.humanUnpointed} person-executed without points)`:''} · {s.totals.agentIssues} agent-executed · capacity declared: {declaredText(s.capacity)}</p>
  </a>)}
 </>;
}

function SprintPage({client,id,team,tick,canEdit,onChanged}:{client:TiimiClient;id:string;team:Teammate[];tick:number;canEdit:boolean;onChanged:()=>void}){
 const [d,setD]=useState<SprintDetail|null>(null),[report,setReport]=useState<SprintReport|null>(null),[planned,setPlanned]=useState<SprintSummary[]>([]),[problems,setProblems]=useState<string[]>([]),[notice,setNotice]=useState(''),[busy,setBusy]=useState(false),
  [editing,setEditing]=useState(false),[closing,setClosing]=useState(false),[starting,setStarting]=useState(false),[canceling,setCanceling]=useState(false),[reason,setReason]=useState(''),[now,setNow]=useState(Date.now()),[refresh,setRefresh]=useState(0);
 useEffect(()=>{const t=setInterval(()=>setNow(Date.now()),30000);return()=>clearInterval(t)},[]);
 useEffect(()=>{let alive=true;
  client.sprint(id).then(x=>{if(!alive)return;setD(x);setProblems([]);if(x.state==='closed')client.sprintReport(id).then(r=>{if(alive)setReport(r)}).catch(()=>{});else setReport(null)}).catch(e=>{if(alive)setProblems(errorProblems(e))});
  client.sprints({state:'planned'}).then(l=>{if(alive)setPlanned(l.filter(s=>s.id!==id))}).catch(()=>{});
  return()=>{alive=false}},[client,id,tick,refresh]);
 async function act(fn:()=>Promise<unknown>,done?:string){setBusy(true);setProblems([]);setNotice('');try{await fn();if(done)setNotice(done);setRefresh(n=>n+1);onChanged()}catch(e){setProblems(errorProblems(e))}finally{setBusy(false)}}
 const opId=()=>crypto.randomUUID();
 if(!d)return <>{problems.length>0?<Notice kind="alert">{problems.join(' ')}</Notice>:<p className="muted">Loading…</p>}<a href={hrefFor({name:'sprints'})}>All sprints</a></>;
 const rev=d.revision,planning=d.state==='planned',active=d.state==='active',open=planning||active,stuck=d.members.filter(m=>m.problems.length>0);
 return <>
  <p><a href={hrefFor({name:'sprints'})}>← All sprints</a></p>
  {problems.length>0&&<Notice kind="alert"><ul className="bullets">{problems.map((p,n)=><li key={n}>{p}</li>)}</ul></Notice>}
  {notice&&<Notice kind="status">{notice}</Notice>}
  <div className="top"><h2>{d.name}</h2><span className="actions-inline"><Badge tone={TONE[d.state]}>{STATE_NAMES[d.state]}</Badge>{d.overdue&&<Badge tone="rose">Past its end</Badge>}</span></div>
  {d.goal&&<p className="quote">{d.goal}</p>}
  <p className="muted">{windowText(d)}{d.startedAt?` · started ${ago(d.startedAt,now)} ago`:''}{d.closedAt?` · closed ${ago(d.closedAt,now)} ago`:''}{d.canceledAt?` · canceled: ${d.cancelReason}`:''} · capacity declared: {declaredText(d.capacity)}</p>
  {d.overdue&&<Notice>This sprint’s last day has passed and it is still active. Close it to write its summary.</Notice>}

  {canEdit&&open&&!editing&&!closing&&<div className="actions"><Button onClick={()=>setEditing(true)}>EDIT SPRINT…</Button>
   {planning&&!starting&&!canceling&&<><Button tone="primary" disabled={busy} onClick={()=>setStarting(true)}>START THE SPRINT…</Button><Button disabled={busy} onClick={()=>setCanceling(true)}>CANCEL THE SPRINT…</Button></>}
   {active&&<Button tone="primary" disabled={busy} onClick={()=>setClosing(true)}>CLOSE THE SPRINT…</Button>}</div>}
  {editing&&<SprintForm initial={d} datesFixed={active} busy={busy} onCancel={()=>setEditing(false)} onSave={v=>{setEditing(false);const c=capacityOf(v.capacity,d.capacity);void act(()=>client.updateSprint({operationId:opId(),id:d.id,expectedRevision:rev,name:v.name,goal:v.goal,...(active?{}:{startDay:v.startDay,endDay:v.endDay,timezone:v.timezone}),capacity:c.capacity,...(c.clear.length?{clearCapacity:c.clear}:{})}),'Saved.')}}/>}

  {starting&&<div className="sheet" role="group" aria-label="Start the sprint">
   <h3>Start {d.name}?</h3>
   <p>This freezes the commitment: {d.totals.issues} {d.totals.issues===1?'issue':'issues'}, {d.totals.humanPoints} human points, {d.totals.agentIssues} agent-executed. Anything changed after this is recorded as a change to it, never as an edit to it.</p>
   {stuck.length>0&&<p role="alert">It cannot start yet: {stuck.length} {stuck.length===1?'issue has':'issues have'} a missing prerequisite, listed below.</p>}
   {d.members.length===0&&<p role="alert">It cannot start with nothing in it.</p>}
   <div className="actions"><Button tone="primary" disabled={busy||stuck.length>0||d.members.length===0} onClick={()=>{setStarting(false);void act(()=>client.startSprint({operationId:opId(),id:d.id,expectedRevision:rev}),'The sprint has started. Its commitment is frozen.')}}>START NOW</Button><Button onClick={()=>setStarting(false)}>NOT YET</Button></div></div>}
  {canceling&&<form className="sheet work-form" aria-label="Cancel the sprint" onSubmit={e=>{e.preventDefault();setCanceling(false);const r=reason.trim();setReason('');void act(()=>client.cancelSprint({operationId:opId(),id:d.id,expectedRevision:rev,reason:r}),'Canceled. Its work is free to plan again.')}}>
   <label>Why is it being canceled?<input required maxLength={1000} value={reason} onChange={e=>setReason(e.target.value)}/></label>
   <div className="actions"><Button type="submit" tone="danger" disabled={busy||!reason.trim()}>CANCEL THE SPRINT</Button><Button onClick={()=>setCanceling(false)}>KEEP IT</Button></div></form>}
  {closing&&<CloseDialog sprint={d} planned={planned} busy={busy} onCancel={()=>setClosing(false)} onClose={v=>{setClosing(false);void act(()=>client.closeSprint({operationId:opId(),id:d.id,expectedRevision:rev,note:v.note||undefined,carryover:v.carryover}),'Closed. The summary below is final.')}}/>}

  {open&&<>
   <div className="section-title">Capacity</div>
   <CapacityPanels client={client} sprint={d} team={team} tick={tick}/>
   <div className="section-title">{active?'In the sprint':'Planned scope'} <span className="muted">· {d.totals.issues} {d.totals.issues===1?'issue':'issues'}</span></div>
   {d.members.length===0?<p className="muted">Nothing is planned yet. Choose work below.</p>
    :<ul className="plain-list">{d.members.map(m=><MemberRow key={m.issueId} m={m} team={team} editable={canEdit} busy={busy} onRemove={r=>void act(()=>client.removeFromSprint({operationId:opId(),sprintId:d.id,issueIds:[m.issueId],reason:r||undefined}),`${m.identifier} is out of the sprint.`)}/>)}</ul>}
   {active&&d.committed&&<>
    <div className="section-title">Commitment and what moved</div>
    <p>Committed at the start: <strong>{d.committed.totals.issues}</strong> issues, <strong>{d.committed.totals.humanPoints}</strong> human points, {d.committed.totals.agentIssues} agent-executed. Now: {d.totals.issues} issues, {d.totals.humanPoints} human points, {d.totals.agentIssues} agent-executed.</p>
    <ChangeList changes={d.changes} team={team} empty="Nothing has changed since the start."/></>}
   {canEdit&&<><div className="section-title">Work to plan</div><Candidates client={client} tick={tick+refresh} disabled={busy} busy={busy} onAdd={ids=>void act(()=>client.addToSprint({operationId:opId(),sprintId:d.id,issueIds:ids}),`${ids.length} added.`)}/></>}
  </>}

  {d.state==='closed'&&(report?<><div className="section-title">Report</div><SprintReportView report={report} team={team}/></>:<p className="muted">Loading the report…</p>)}
  {d.state==='canceled'&&<p className="muted">This sprint was canceled before it started, so it has no commitment and no report. Its work is free to plan again.</p>}
 </>;
}

export function Sprints({client,hello,tick,id,onChanged}:{client:TiimiClient;hello?:Hello;tick:number;id?:string;onChanged:()=>void}){
 const [team,setTeam]=useState<Teammate[]>([]);
 useEffect(()=>{if(!hello)return;let alive=true;client.teammates({includeInactive:true}).then(t=>{if(alive)setTeam(t)}).catch(()=>{});return()=>{alive=false}},[client,hello,tick]);
 const canEdit=hello?.actor.kind==='human';
 return <Page eyebrow="ENGINEERING / SPRINTS" title="Sprints">
  {!hello?<p className="muted">Connecting…</p>:id?<SprintPage client={client} id={id} team={team} tick={tick} canEdit={!!canEdit} onChanged={onChanged}/>:<SprintList client={client} tick={tick} onChanged={onChanged}/>}
 </Page>;
}
