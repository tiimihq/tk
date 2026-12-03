import {useCallback,useEffect,useMemo,useRef,useState,type FormEvent} from 'react';
import type {Hello,Issue,IssueType,Priority,Query,Readiness,SprintSummary,Teammate,TiimiClient} from '../../../../packages/client';
import {errorText} from '../../../../packages/ui/format';
import {Badge,Button,Empty,Notice,Page} from '../ui';
import {IssueList,type ListReorder} from './IssueList';
import {runBulk} from '../../../../packages/ui/board';
import {MarkdownView} from './Markdown';
import {Provenance} from './Provenance';
import {STATUS_LABELS} from './labels';

/**
 * The backlog (F09): work that is not committed yet, in order, and the decisions that move it along. Triage is where new
 * reports land (an agent's discoveries, quick captures); each is accepted, deferred, declined with a reason, or folded
 * into the issue it repeats. Drafts are prepared until they pass readiness, and Ready work is added to a sprint.
 * Deciding is a person's call: an agent sees the same list and preview, without the decisions.
 */

export type BacklogView='triage'|'drafts'|'ready'|'deferred';
export const BACKLOG_VIEWS:{id:BacklogView;label:string;query:Partial<Query>;empty:[string,string]}[]=[
 {id:'triage',label:'Triage',query:{status:'triage',deferred:'hide'},empty:['Triage is clear.','New reports from agents and quick captures land here to be decided on.']},
 {id:'drafts',label:'Drafts',query:{status:'draft',unscheduled:true},empty:['No drafts waiting.','Accepted work is prepared here until it passes readiness.']},
 {id:'ready',label:'Ready, unscheduled',query:{status:'ready',unscheduled:true},empty:['Nothing Ready is waiting.','Work that passes readiness and is in no sprint shows here, ready to plan.']},
 {id:'deferred',label:'Deferred',query:{status:'triage',deferred:'only'},empty:['Nothing is deferred.','A deferred report comes back to Triage by itself on its date.']},
];
const PAGE=100;
const TYPES:IssueType[]=['epic','story','task','bug','spike'];
const PRIORITIES:Priority[]=['urgent','high','medium','low','unprioritized'];

/** A local calendar date, n days from today (YYYY-MM-DD). */
export function inDays(n:number,from=new Date()):string{const d=new Date(from);d.setDate(d.getDate()+n);return `${d.getFullYear()}-${String(d.getMonth()+1).padStart(2,'0')}-${String(d.getDate()).padStart(2,'0')}`}

/** The viewer's time zone, an IANA name. A deferral is a day in a zone, so it ends at the same moment for everyone. */
export const viewerZone=()=>Intl.DateTimeFormat().resolvedOptions().timeZone||'UTC';
/** " (Asia/Kolkata)" when a deferral's zone is not the viewer's, so a date is never read in the wrong zone. */
export const zoneNote=(zone?:string|null)=>zone&&zone!==viewerZone()?` (${zone})`:'';

/** One operation ID per distinct request, so a retried click is the same request to the service. */
function useOp(){const r=useRef<{sig:string;id:string}|null>(null);return (sig:string)=>{if(r.current?.sig!==sig)r.current={sig,id:crypto.randomUUID()};return r.current.id}}

/** In a project the backlog is that project's: every list and count is for its work only. */
export function Backlog({client,hello,tick,id,onSelect,onChanged,projectId}:{client:TiimiClient;hello?:Hello;tick:number;id?:string;onSelect:(id?:string)=>void;onChanged:()=>void;projectId?:string}){
 const [view,setView]=useState<BacklogView>('triage'),[text,setText]=useState('');
 const [issues,setIssues]=useState<Issue[]>([]),[more,setMore]=useState(false),[loading,setLoading]=useState(true),[error,setError]=useState('');
 const [counts,setCounts]=useState<Partial<Record<BacklogView,number>>>({}),[team,setTeam]=useState<Teammate[]>([]),[note,setNote]=useState('');
 // Bulk triage: the issues ticked in this view, and what happened to each when a bulk action ran.
 const [picked,setPicked]=useState<Set<string>>(new Set()),[bulkBusy,setBulkBusy]=useState(''),[bulkForm,setBulkForm]=useState<Form>(null),[failures,setFailures]=useState<string[]>([]);
 const canDecide=hello?.actor.kind==='human';
 const spec=BACKLOG_VIEWS.find(v=>v.id===view)!;
 const query=useMemo<Query>(()=>({text,sort:'rank',limit:PAGE,offset:0,...spec.query,...(projectId?{projectId}:{})}),[text,spec,projectId]);
 const gen=useRef(0);
 useEffect(()=>{if(!hello)return;let alive=true;client.teammates({includeInactive:true}).then(t=>{if(alive)setTeam(t)}).catch(()=>{});return()=>{alive=false}},[client,hello,tick]);
 // How many are waiting in each view, so a person sees at a glance where decisions are needed.
 useEffect(()=>{
  if(!hello)return;let alive=true;
  Promise.all(BACKLOG_VIEWS.map(v=>client.search({text:'',limit:1,offset:0,...v.query,...(projectId?{projectId}:{})}).then(r=>[v.id,r.total??r.issues.length] as const).catch(()=>[v.id,undefined] as const)))
   .then(all=>{if(alive)setCounts(Object.fromEntries(all.filter(([,n])=>n!==undefined)))});
  return()=>{alive=false};
 },[client,hello,tick,projectId]);
 useEffect(()=>{
  if(!hello)return;
  const seq=++gen.current;setLoading(true);
  const t=setTimeout(()=>client.search(query).then(r=>{if(seq!==gen.current)return;setIssues(r.issues);setMore(r.hasMore);setError('')})
   .catch(e=>{if(seq===gen.current){setIssues([]);setError(errorText(e))}}).finally(()=>{if(seq===gen.current)setLoading(false)}),text?200:0);
  return()=>clearTimeout(t);
 },[client,hello,tick,query,text]);
 const loadMore=useCallback(()=>{
  if(loading||!more)return;const seq=gen.current;setLoading(true);
  client.search({...query,offset:issues.length}).then(r=>{if(seq!==gen.current)return;setIssues(l=>[...l,...r.issues]);setMore(r.hasMore)}).catch(e=>setError(errorText(e))).finally(()=>setLoading(false));
 },[client,query,issues.length,loading,more]);
 const names=useMemo(()=>new Map(team.map(t=>[t.id,t])),[team]);
 const who=(i:Issue)=>{const f=names.get(i.creatorId);return f?.kind==='agent'?`Filed by ${f.name}`:i.ownerId?`Owner: ${names.get(i.ownerId)?.name??'someone'}`:'No owner yet'};
 const selected=issues.find(i=>i.id===id||i.identifier===id?.toUpperCase());
 // After a decision the issue usually leaves this view: the next one is selected, so triage flows down the list.
 const decided=(message:string,leaves:boolean)=>{
  setNote(message);onChanged();
  if(!leaves||!selected)return;
  const at=issues.indexOf(selected),next=issues[at+1]??issues[at-1];
  setIssues(l=>l.filter(i=>i.id!==selected.id));
  onSelect(next?.id);
 };
 const pick=(v:BacklogView)=>{setView(v);setNote('');setPicked(new Set());setFailures([]);setBulkForm(null);onSelect(undefined)};
 const toggle=(i:Issue)=>setPicked(p=>{const n=new Set(p);if(n.has(i.id))n.delete(i.id);else n.add(i.id);return n});
 const chosen=issues.filter(i=>picked.has(i.id));
 // Each issue is its own request; whatever fails stays ticked with its reason, ready to fix and run again.
 async function bulk(label:string,f:(i:Issue)=>Promise<unknown>,done:string){
  const list=chosen;setBulkBusy(label);setFailures([]);
  const r=await runBulk(list.map(i=>i.id),async id=>{await f(list.find(i=>i.id===id)!)},errorText);
  setBulkBusy('');setBulkForm(null);setPicked(new Set(r.failed.map(x=>x.issueId)));
  setFailures(r.failed.map(x=>`${list.find(i=>i.id===x.issueId)?.identifier}: ${x.error}`));
  setNote(`${done} ${r.moved.length} of ${list.length}.${r.failed.length?' The rest are still ticked:':''}`);
  if(selected&&r.moved.includes(selected.id))onSelect(undefined);
  onChanged();
 }
 const move=(to:'draft'|'ready',i:Issue)=>client.transition({operationId:crypto.randomUUID(),id:i.id,expectedRevision:i.revision,to});
 // Order is kept within a priority, as the service requires; the list moves at once and is reloaded if refused.
 const reorder:ListReorder|undefined=canDecide&&!text.trim()?{
  canMove:(a,b)=>a.id!==b.id&&a.priority===b.priority,
  onMove:(a,where)=>{
   setIssues(l=>{const rest=l.filter(x=>x.id!==a.id),at=rest.findIndex(x=>x.id===(where.beforeId??where.afterId));if(at<0)return l;rest.splice(where.afterId?at+1:at,0,a);return rest});
   client.reorder({operationId:crypto.randomUUID(),id:a.id,expectedRevision:a.revision,...where}).then(u=>{setIssues(l=>l.map(x=>x.id===u.id?u:x));setNote(`${a.identifier} moved.`)})
    .catch(e=>{setNote('');setError(errorText(e));onChanged()});
  }}:undefined;
 const body=<>
  <div className="backlog-toolbar">
   <div className="section-picker" role="group" aria-label="Backlog views">
    {BACKLOG_VIEWS.map(v=><button key={v.id} type="button" aria-pressed={v.id===view} aria-label={counts[v.id]!==undefined?`${v.label}, ${counts[v.id]} waiting`:v.label} onClick={()=>pick(v.id)}>{v.label}{counts[v.id]!==undefined&&<span className="count" aria-hidden="true">{counts[v.id]}</span>}</button>)}
   </div>
   <label className="backlog-search">Search the backlog<input type="search" value={text} placeholder="Words, or TI-123" onChange={e=>setText(e.target.value)}/></label>
  </div>
  {!canDecide&&hello&&<Notice kind="info">You are signed in as an agent: you can read the backlog. Accepting, deferring, declining and planning are a person’s decisions.</Notice>}
  {note&&<p className="backlog-note" role="status">{note}</p>}
  {error&&<Notice kind="alert">{error}</Notice>}
  {failures.length>0&&<ul className="bulk-failures" aria-label="Not done">{failures.map(f=><li key={f}>{f}</li>)}</ul>}
  {canDecide&&chosen.length>0&&<div className="bulkbar" role="toolbar" aria-label="Bulk actions">
   <strong>{chosen.length} selected</strong>
   {view==='triage'&&<Button tone="primary" busy={bulkBusy==='accept'} disabled={!!bulkBusy} onClick={()=>void bulk('accept',i=>move('draft',i),'Accepted')}>ACCEPT</Button>}
   {(view==='triage'||view==='drafts')&&<Button busy={bulkBusy==='ready'} disabled={!!bulkBusy} onClick={()=>void bulk('ready',i=>move('ready',i),'Moved to Ready')}>MOVE TO READY</Button>}
   {view==='ready'&&<Button tone="primary" aria-expanded={bulkForm==='sprint'} disabled={!!bulkBusy} onClick={()=>setBulkForm(bulkForm==='sprint'?null:'sprint')}>ADD TO SPRINT…</Button>}
   {view==='triage'&&<Button aria-expanded={bulkForm==='defer'} disabled={!!bulkBusy} onClick={()=>setBulkForm(bulkForm==='defer'?null:'defer')}>DEFER…</Button>}
   {view==='deferred'&&<Button tone="primary" busy={bulkBusy==='undefer'} disabled={!!bulkBusy} onClick={()=>void bulk('undefer',i=>client.deferIssue({operationId:crypto.randomUUID(),id:i.id,expectedRevision:i.revision,until:''}),'Brought back')}>BRING BACK NOW</Button>}
   {view!=='ready'&&<Button tone="danger" aria-expanded={bulkForm==='decline'} disabled={!!bulkBusy} onClick={()=>setBulkForm(bulkForm==='decline'?null:'decline')}>DECLINE…</Button>}
   <label className="bulk-set">Priority<select value="" disabled={!!bulkBusy} onChange={e=>{const v=e.target.value as Priority;if(v)void bulk('priority',i=>client.update({operationId:crypto.randomUUID(),id:i.id,expectedRevision:i.revision,priority:v}),`Set priority to ${v} on`)}}><option value="">Set…</option>{PRIORITIES.map(p=><option key={p} value={p}>{p}</option>)}</select></label>
   <label className="bulk-set">Owner<select value="" disabled={!!bulkBusy} onChange={e=>{const v=e.target.value;if(v)void bulk('owner',i=>client.update({operationId:crypto.randomUUID(),id:i.id,expectedRevision:i.revision,ownerId:v==='none'?'':v}),'Set the owner on')}}><option value="">Set…</option><option value="none">No owner</option>{team.filter(t=>t.kind==='human'&&t.active).map(h=><option key={h.id} value={h.id}>{h.name}</option>)}</select></label>
   <Button disabled={!!bulkBusy} onClick={()=>{setPicked(new Set());setBulkForm(null);setFailures([])}}>CLEAR</Button>
   {bulkForm==='decline'&&<DeclineForm busy={bulkBusy==='decline'} onCancel={()=>setBulkForm(null)} onSubmit={reason=>void bulk('decline',i=>client.decline({operationId:crypto.randomUUID(),id:i.id,expectedRevision:i.revision,reason}),'Declined')}/>}
   {bulkForm==='defer'&&<DeferForm busy={bulkBusy==='defer'} onCancel={()=>setBulkForm(null)} onSubmit={(until,reason)=>void bulk('defer',i=>client.deferIssue({operationId:crypto.randomUUID(),id:i.id,expectedRevision:i.revision,until,timezone:viewerZone(),reason}),`Deferred until ${until}:`)}/>}
   {bulkForm==='sprint'&&<SprintForm client={client} busy={bulkBusy==='sprint'} onCancel={()=>setBulkForm(null)} onSubmit={sp=>void bulk('sprint',i=>client.addToSprint({operationId:crypto.randomUUID(),sprintId:sp.id,issueIds:[i.id]}),`Added to ${sp.name}:`)}/>}
  </div>}
  <div className="backlog">
   <div className="backlog-list">
    <div className="summary" aria-live="polite">{loading&&!issues.length?'Loading…':`${issues.length}${more?'+':''} ${issues.length===1?'issue':'issues'} · highest priority first`}</div>
    {!loading&&!issues.length&&!error?<Empty title={text?'Nothing matches.':spec.empty[0]}>{text?'Try other words or an exact issue number.':spec.empty[1]}</Empty>
     :<IssueList label={`${spec.label} issues`} issues={issues} matches={new Map()} who={who} onOpen={i=>{setNote('');onSelect(i.id)}} hasMore={more} loading={loading} onMore={loadMore}
       current={selected?.id} selected={canDecide?picked:undefined} onToggle={canDecide?toggle:undefined} reorder={reorder}/>}
    {canDecide&&issues.length>1&&<p className="muted backlog-help">{reorder?'Drag a row, or press Alt+↑ ↓, to order work within its priority. ':''}Tick rows, or press x on a row, to decide on several at once.</p>}
   </div>
   <aside className="backlog-preview" aria-label="Preview">
    {selected?<TriagePanel key={selected.id} client={client} issue={selected} team={team} tick={tick} canDecide={canDecide} siblings={issues}
      onIssue={u=>setIssues(l=>l.map(i=>i.id===u.id?u:i))} onDecided={decided}/>
     :<div className="backlog-hint"><p className="muted">Choose an issue to preview it and decide on it here.</p><p className="muted">↑ ↓ move through the list; Enter opens the preview.</p></div>}
   </aside>
  </div>
 </>;
 return projectId?<div className="project-backlog">{body}</div>
  :<Page eyebrow="ENGINEERING / BACKLOG" title="Backlog" lede="Work that is not committed yet, in priority order. Decide what comes in, prepare it, then plan it into a sprint.">{body}</Page>;
}

type Form=null|'decline'|'defer'|'duplicate'|'sprint'|'split';

/** The preview of one backlog issue, with the decisions that fit its status. */
export function TriagePanel({client,issue,team,tick,canDecide,siblings,onIssue,onDecided}:{client:TiimiClient;issue:Issue;team:Teammate[];tick:number;canDecide:boolean;siblings:Issue[];onIssue:(i:Issue)=>void;onDecided:(message:string,leaves:boolean)=>void}){
 const [form,setForm]=useState<Form>(null),[busy,setBusy]=useState(''),[error,setError]=useState('');
 const [readiness,setReadiness]=useState<Readiness|null>(null);
 const op=useOp();
 useEffect(()=>{
  if(issue.status!=='draft'&&issue.status!=='triage'){setReadiness(null);return}
  let alive=true;client.readiness(issue.id).then(r=>{if(alive)setReadiness(r)}).catch(()=>{if(alive)setReadiness(null)});return()=>{alive=false};
 },[client,issue.id,issue.revision,issue.status,tick]);
 const humans=team.filter(t=>t.kind==='human'&&t.active);
 async function act(label:string,f:()=>Promise<unknown>,message:string,leaves:boolean){
  setBusy(label);setError('');
  try{await f();setForm(null);onDecided(message,leaves)}catch(e){setError(errorText(e))}finally{setBusy('')}
 }
 async function assess(field:'type'|'priority'|'ownerId',value:string){
  setBusy(field);setError('');
  try{onIssue(await client.update({operationId:op(`${issue.id}:${issue.revision}:${field}:${value}`),id:issue.id,expectedRevision:issue.revision,[field]:value}));onDecided(`${issue.identifier} updated.`,false)}
  catch(e){setError(errorText(e))}finally{setBusy('')}
 }
 const move=(to:'draft'|'ready'|'triage',message:string)=>act(to,()=>client.transition({operationId:op(`${issue.id}:${issue.revision}:${to}`),id:issue.id,expectedRevision:issue.revision,to}),message,true);
 // Ordering is within a priority: the service keeps urgent work above high, and so on.
 const at=siblings.findIndex(s=>s.id===issue.id),prev=siblings[at-1],next=siblings[at+1];
 const reorder=(where:{beforeId?:string;afterId?:string;top?:boolean},label:string)=>act(label,async()=>onIssue(await client.reorder({operationId:op(`${issue.id}:${issue.revision}:${JSON.stringify(where)}`),id:issue.id,expectedRevision:issue.revision,...where})),`${issue.identifier} moved.`,false);
 const sameUp=prev&&prev.priority===issue.priority,sameDown=next&&next.priority===issue.priority;
 const deferred=issue.status==='triage'&&!!issue.deferredUntil;
 return <div className="triage-panel">
  <div className="top"><div><span className="mono">{issue.identifier}</span> <Badge>{STATUS_LABELS[issue.status]}</Badge>{deferred&&<Badge tone="note">deferred until {issue.deferredUntil}{zoneNote(issue.deferredTimezone)}</Badge>}</div>
   <a href={`#/issues/${encodeURIComponent(issue.id)}`}>Open the full issue</a></div>
  <h2 className="triage-title">{issue.title}</h2>
  {error&&<Notice kind="alert">{error}</Notice>}
  <Provenance client={client} issue={issue} team={team} tick={tick}/>
  <div className="triage-body"><MarkdownView source={issue.description} client={client} empty="No description yet."/></div>
  <fieldset className="assess" disabled={!canDecide||!!busy}>
   <legend className="eyebrow">ASSESS</legend>
   <label>Type<select value={issue.type} onChange={e=>void assess('type',e.target.value)}>{TYPES.map(t=><option key={t} value={t}>{t}</option>)}</select></label>
   <label>Priority<select value={issue.priority} onChange={e=>void assess('priority',e.target.value)}>{PRIORITIES.map(p=><option key={p} value={p}>{p}</option>)}</select></label>
   <label>Owner<select value={issue.ownerId??''} onChange={e=>void assess('ownerId',e.target.value)}><option value="">No owner</option>{humans.map(h=><option key={h.id} value={h.id}>{h.name}</option>)}</select></label>
  </fieldset>
  {readiness&&!readiness.ready&&<div className="readiness-todo"><div className="section-title">Before it can be Ready</div><ul>{readiness.missing.map(m=><li key={m.field+m.code}>{m.message}</li>)}</ul></div>}
  {canDecide&&<div className="triage-actions" role="group" aria-label={`Decide on ${issue.identifier}`}>
   {issue.status==='triage'&&!deferred&&<Button tone="primary" busy={busy==='draft'} disabled={!!busy} onClick={()=>void move('draft',`${issue.identifier} accepted into the backlog as a draft.`)}>ACCEPT</Button>}
   {(issue.status==='triage'||issue.status==='draft')&&<Button busy={busy==='ready'} disabled={!!busy||(!!readiness&&!readiness.ready)} title={readiness&&!readiness.ready?'Not ready yet: see the list above':undefined} onClick={()=>void move('ready',`${issue.identifier} is Ready.`)}>MOVE TO READY</Button>}
   {issue.status==='ready'&&<Button tone="primary" aria-expanded={form==='sprint'} disabled={!!busy} onClick={()=>setForm(form==='sprint'?null:'sprint')}>ADD TO SPRINT…</Button>}
   {issue.status==='triage'&&!deferred&&<Button aria-expanded={form==='defer'} disabled={!!busy} onClick={()=>setForm(form==='defer'?null:'defer')}>DEFER…</Button>}
   {deferred&&<Button tone="primary" busy={busy==='undefer'} disabled={!!busy} onClick={()=>void act('undefer',()=>client.deferIssue({operationId:op(`${issue.id}:${issue.revision}:undefer`),id:issue.id,expectedRevision:issue.revision,until:''}),`${issue.identifier} is back in Triage.`,true)}>BRING BACK NOW</Button>}
   {(issue.status==='triage'||issue.status==='draft'||issue.status==='ready')&&<Button aria-expanded={form==='split'} disabled={!!busy} onClick={()=>setForm(form==='split'?null:'split')}>SPLIT…</Button>}
   {(issue.status==='triage'||issue.status==='draft')&&<Button aria-expanded={form==='duplicate'} disabled={!!busy} onClick={()=>setForm(form==='duplicate'?null:'duplicate')}>DUPLICATE OF…</Button>}
   {(issue.status==='triage'||issue.status==='draft')&&<Button tone="danger" aria-expanded={form==='decline'} disabled={!!busy} onClick={()=>setForm(form==='decline'?null:'decline')}>DECLINE…</Button>}
  </div>}
  {canDecide&&form==='decline'&&<DeclineForm busy={busy==='decline'} onCancel={()=>setForm(null)} onSubmit={reason=>void act('decline',()=>client.decline({operationId:op(`${issue.id}:${issue.revision}:decline:${reason}`),id:issue.id,expectedRevision:issue.revision,reason}),`${issue.identifier} declined. The reason is kept on the issue.`,true)}/>}
  {canDecide&&form==='defer'&&<DeferForm busy={busy==='defer'} onCancel={()=>setForm(null)} onSubmit={(until,reason)=>void act('defer',()=>client.deferIssue({operationId:op(`${issue.id}:${issue.revision}:defer:${until}`),id:issue.id,expectedRevision:issue.revision,until,timezone:viewerZone(),reason}),`${issue.identifier} deferred until ${until}. It comes back to Triage then.`,true)}/>}
  {canDecide&&form==='duplicate'&&<DuplicateForm client={client} issue={issue} busy={busy==='duplicate'} onCancel={()=>setForm(null)} onSubmit={(into,reason)=>void act('duplicate',()=>client.mergeDuplicate({operationId:op(`${issue.id}:${issue.revision}:merge:${into.id}`),id:issue.id,intoId:into.id,expectedRevision:issue.revision,reason}),`${issue.identifier} merged into ${into.identifier} as a duplicate.`,true)}/>}
  {canDecide&&form==='split'&&<SplitForm issue={issue} busy={busy==='split'} onCancel={()=>setForm(null)} onSubmit={titles=>void act('split',async()=>{const r=await client.split({operationId:op(`${issue.id}:${issue.revision}:split:${titles.join('\n')}`),id:issue.id,expectedRevision:issue.revision,children:titles.map(title=>({title}))});onIssue(r.parent);return r},`${issue.identifier} split into ${titles.length} ${titles.length===1?'child':'children'}, in Drafts.`,false)}/>}
  {canDecide&&form==='sprint'&&<SprintForm client={client} busy={busy==='sprint'} onCancel={()=>setForm(null)} onSubmit={s=>void act('sprint',()=>client.addToSprint({operationId:op(`${issue.id}:sprint:${s.id}`),sprintId:s.id,issueIds:[issue.id]}),`${issue.identifier} added to ${s.name}.`,true)}/>}
  {canDecide&&siblings.length>1&&<div className="triage-order" role="group" aria-label="Order within its priority">
   <span className="muted">Order:</span>
   <Button disabled={!!busy||!sameUp} onClick={()=>void reorder({top:true},'top')}>TOP</Button>
   <Button disabled={!!busy||!sameUp} onClick={()=>prev&&void reorder({beforeId:prev.id},'up')}>UP</Button>
   <Button disabled={!!busy||!sameDown} onClick={()=>next&&void reorder({afterId:next.id},'down')}>DOWN</Button>
   {!sameUp&&!sameDown&&<span className="muted">The only {issue.priority} issue here; change its priority to move it past others.</span>}
  </div>}
 </div>;
}

function DeclineForm({busy,onCancel,onSubmit}:{busy:boolean;onCancel:()=>void;onSubmit:(reason:string)=>void}){
 const [reason,setReason]=useState('');
 return <form className="triage-form" onSubmit={(e:FormEvent)=>{e.preventDefault();if(reason.trim())onSubmit(reason.trim())}}>
  <label>Why is it declined?<textarea autoFocus required rows={3} maxLength={2000} value={reason} onChange={e=>setReason(e.target.value)} placeholder="For example: works as intended; out of scope for this product"/></label>
  <p className="muted">The issue is canceled and the reason stays on it, for whoever filed it.</p>
  <div className="actions"><Button tone="danger" type="submit" busy={busy} disabled={!reason.trim()}>DECLINE</Button><Button onClick={onCancel}>CANCEL</Button></div>
 </form>;
}

function DeferForm({busy,onCancel,onSubmit}:{busy:boolean;onCancel:()=>void;onSubmit:(until:string,reason:string)=>void}){
 const [until,setUntil]=useState(inDays(7)),[reason,setReason]=useState('');
 return <form className="triage-form" onSubmit={(e:FormEvent)=>{e.preventDefault();onSubmit(until,reason.trim())}}>
  <div className="defer-quick" role="group" aria-label="Quick dates">
   <Button aria-pressed={until===inDays(7)} onClick={()=>setUntil(inDays(7))}>IN A WEEK</Button>
   <Button aria-pressed={until===inDays(30)} onClick={()=>setUntil(inDays(30))}>IN A MONTH</Button>
  </div>
  <label>Back in Triage on<input type="date" required min={inDays(1)} max={inDays(366)} value={until} onChange={e=>setUntil(e.target.value)}/></label>
  <p className="muted">At the start of that day in {viewerZone()}: the same moment for everyone, wherever they are.</p>
  <label>Why wait? (optional)<input value={reason} maxLength={2000} onChange={e=>setReason(e.target.value)} placeholder="For example: after the SDK release"/></label>
  <div className="actions"><Button tone="primary" type="submit" busy={busy} disabled={!until}>DEFER</Button><Button onClick={onCancel}>CANCEL</Button></div>
 </form>;
}

function DuplicateForm({client,issue,busy,onCancel,onSubmit}:{client:TiimiClient;issue:Issue;busy:boolean;onCancel:()=>void;onSubmit:(into:Issue,reason:string)=>void}){
 const [text,setText]=useState(''),[found,setFound]=useState<Issue[]>([]),[into,setInto]=useState<Issue|null>(null),[reason,setReason]=useState('');
 useEffect(()=>{
  const q=text.trim();if(q.length<2){setFound([]);return}
  let alive=true;const t=setTimeout(()=>client.search({text:q,open:true,limit:8,offset:0}).then(r=>{if(alive)setFound(r.issues.filter(i=>i.id!==issue.id))}).catch(()=>{if(alive)setFound([])}),150);
  return()=>{alive=false;clearTimeout(t)};
 },[client,issue.id,text]);
 return <form className="triage-form" onSubmit={(e:FormEvent)=>{e.preventDefault();if(into&&reason.trim())onSubmit(into,reason.trim())}}>
  <label>The issue it repeats<input type="search" autoFocus value={text} onChange={e=>{setText(e.target.value);setInto(null)}} placeholder="Words, or TI-123"/></label>
  {found.length>0&&<fieldset className="dup-choices"><legend className="sr-only">Matching open issues</legend>{found.map(f=><label key={f.id} className="check"><input type="radio" name="into" checked={into?.id===f.id} onChange={()=>setInto(f)}/> <span className="mono">{f.identifier}</span> {f.title}</label>)}</fieldset>}
  {text.trim().length>=2&&!found.length&&<p className="muted">No open issue matches.</p>}
  <label>Why is it the same?<input required maxLength={2000} value={reason} onChange={e=>setReason(e.target.value)} placeholder="For example: same failure, same cause"/></label>
  <p className="muted">{issue.identifier} is canceled and linked to the one it repeats; nothing on either is lost.</p>
  <div className="actions"><Button tone="primary" type="submit" busy={busy} disabled={!into||!reason.trim()}>{into?`MERGE INTO ${into.identifier}`:'MERGE'}</Button><Button onClick={onCancel}>CANCEL</Button></div>
 </form>;
}

function SprintForm({client,busy,onCancel,onSubmit}:{client:TiimiClient;busy:boolean;onCancel:()=>void;onSubmit:(s:SprintSummary)=>void}){
 const [sprints,setSprints]=useState<SprintSummary[]|null>(null),[chosen,setChosen]=useState('');
 useEffect(()=>{let alive=true;Promise.all([client.sprints({state:'active'}),client.sprints({state:'planned'})]).then(([a,p])=>{if(!alive)return;const all=[...a,...p];setSprints(all);setChosen(all[0]?.id??'')}).catch(()=>{if(alive)setSprints([])});return()=>{alive=false}},[client]);
 const s=sprints?.find(x=>x.id===chosen);
 if(sprints&&!sprints.length)return <div className="triage-form"><p>There is no active or planned sprint. <a href="#/sprints">Plan a sprint</a> first.</p><Button onClick={onCancel}>CANCEL</Button></div>;
 return <form className="triage-form" onSubmit={(e:FormEvent)=>{e.preventDefault();if(s)onSubmit(s)}}>
  <label>Sprint<select value={chosen} onChange={e=>setChosen(e.target.value)} disabled={!sprints}>{(sprints??[]).map(x=><option key={x.id} value={x.id}>{x.name} ({x.state}, {x.startDay} to {x.endDay})</option>)}</select></label>
  {s?.state==='active'&&<p className="muted">The sprint has started, so this is recorded as scope added after the start.</p>}
  <div className="actions"><Button tone="primary" type="submit" busy={busy} disabled={!s}>ADD TO SPRINT</Button><Button onClick={onCancel}>CANCEL</Button></div>
 </form>;
}

/** Breaks an issue into children, one per line: all are created as drafts under it, or none. */
function SplitForm({issue,busy,onCancel,onSubmit}:{issue:Issue;busy:boolean;onCancel:()=>void;onSubmit:(titles:string[])=>void}){
 const [text,setText]=useState('');
 const titles=text.split('\n').map(t=>t.trim()).filter(Boolean),tooMany=titles.length>20;
 return <form className="triage-form" onSubmit={(e:FormEvent)=>{e.preventDefault();if(titles.length&&!tooMany)onSubmit(titles)}}>
  <label>Children of {issue.identifier}, one per line<textarea autoFocus rows={5} value={text} onChange={e=>setText(e.target.value)} placeholder={'Map labels\nMap users\nHandle rate limits'}/></label>
  <p className="muted" aria-live="polite">{tooMany?'At most 20 at a time.':titles.length?`${titles.length} ${titles.length===1?'child':'children'}: drafts under ${issue.identifier}, at ${issue.priority} priority${issue.projectId?', in the same project':''}.`:'Each line becomes a draft under this issue.'}</p>
  <div className="actions"><Button tone="primary" type="submit" busy={busy} disabled={!titles.length||tooMany}>{titles.length?`SPLIT INTO ${titles.length}`:'SPLIT'}</Button><Button onClick={onCancel}>CANCEL</Button></div>
 </form>;
}
