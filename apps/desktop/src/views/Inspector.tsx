import {useCallback,useEffect,useRef,useState,type ReactNode} from 'react';
import {ISSUE_TYPES,PRIORITIES,type Attachment,type Draft,type Attempt,type Claim,type FieldDef,type Issue,type MilestoneView,type ProjectSummary,type Readiness,type Status,type Teammate,type TiimiClient} from '../../../../packages/client';
import {FIELD_LABELS,dirtyKeys,fieldsOf,mergeLatest,offeredMoves,patchOf,type FieldKey,type Fields} from '../../../../packages/ui/draft';
import {ago,until,errorCode,errorField,errorText} from '../../../../packages/ui/format';
import {ActorName,Badge,Button,Notice,Props,Sheet} from '../ui';
import {Provenance} from './Provenance';
import {Comments} from './Comments';
import {AttemptTimeline} from './AttemptTimeline';
import {CustomFieldInputs} from './CustomFields';
import {UsagePanel} from './UsagePanel';
import {ForecastPanel} from './Forecast';
import {STATUS_LABELS} from './labels';
import {MarkdownEditor} from './Markdown';
import {Attachments} from './Attachments';
import {keepLine,useKeptDraft} from '../autosave';
import {attachmentMarkdown} from '../../../../packages/ui/markdown';

const STATUS_NAMES=STATUS_LABELS;
const POLICIES=['review-gated'];

/** A labelled field that says when Ready needs it and, after a conflict, what the other side saved. */
function Field({k,needed,conflict,latest,onUseLatest,children}:{k:FieldKey;needed:boolean;conflict:boolean;latest?:string;onUseLatest:()=>void;children:ReactNode}){
 return <div className={`field${conflict?' conflict':''}`}>
  <label>{FIELD_LABELS[k]}{needed&&<Badge tone="note" title="Ready needs this">needed for Ready</Badge>}{children}</label>
  {conflict&&<p className="muted" role="note">Changed elsewhere to “{latest||'empty'}”. Your value is kept. <button type="button" className="link-button" onClick={onUseLatest}>Use the latest instead</button></p>}
 </div>;
}
const clip=(s:string)=>s.length>120?s.slice(0,117)+'…':s;

export function Inspector({client,issue,team,tick,canEdit,onSaved,onClose}:{client:TiimiClient;issue:Issue;team:Teammate[];tick:number;canEdit:boolean;onSaved:(i:Issue)=>void;onClose:()=>void}){
 const [base,setBase]=useState<Fields>(()=>fieldsOf(issue)),[baseRev,setBaseRev]=useState(issue.revision),[draft,setDraft]=useState<Fields>(()=>fieldsOf(issue));
 const [status,setStatus]=useState<Status>(issue.status),[latest,setLatest]=useState<Fields|null>(null),[conflicts,setConflicts]=useState<FieldKey[]>([]),[remote,setRemote]=useState<Issue|null>(null);
 const [busy,setBusy]=useState(false),[error,setError]=useState(''),[notice,setNotice]=useState(''),[confirmClose,setConfirmClose]=useState(false);
 // Bumped when a person answers or cancels a run, so the attempts are read again.
 const [runs,setRuns]=useState(0);
 const [defs,setDefs]=useState<FieldDef[]>([]),[ready,setReady]=useState<Readiness|null>(null),[claims,setClaims]=useState<Claim[]>([]),[attempts,setAttempts]=useState<Attempt[]>([]);
 const [projects,setProjects]=useState<ProjectSummary[]>([]),[milestones,setMilestones]=useState<MilestoneView[]>([]);
 const [files,setFiles]=useState<Attachment[]>([]),[offer,setOffer]=useState<Draft|null>(null);
 const retry=useRef<{signature:string;id:string}|null>(null);
 const names=new Map(team.map(t=>[t.id,t.name]));
 const dirty=dirtyKeys(base,draft),isDirty=dirty.length>0;
 // Unsaved edits are kept as a draft as they are typed, so a crash or a closed window loses nothing (B019).
 const {keep,discard}=useKeptDraft(client,issue.id,{enabled:canEdit&&!offer,dirty:isDirty,baseRevision:baseRev,data:{base,draft}});
 const loadFiles=useCallback(()=>{client.attachments(issue.id).then(setFiles).catch(()=>{})},[client,issue.id]);
 useEffect(()=>{loadFiles()},[loadFiles,tick]);
 // A draft kept from an earlier session is offered back, never applied without asking.
 useEffect(()=>{if(!canEdit){setOffer(null);return}let alive=true;client.draft(issue.id).then(d=>{if(!alive||!d)return;const kept=(d.data as {draft?:Partial<Fields>}).draft;if(!kept||dirtyKeys(fieldsOf(issue),{...fieldsOf(issue),...kept}).length===0){client.discardDraft(issue.id).catch(()=>{});return}setOffer(d)}).catch(()=>{});return()=>{alive=false}},[client,issue.id,canEdit]); // eslint-disable-line react-hooks/exhaustive-deps
 function restore(){
  if(!offer)return;
  const stored=offer.data as {base?:Partial<Fields>;draft?:Partial<Fields>};
  const keptBase={...base,...stored.base},keptDraft={...keptBase,...stored.draft};
  if(offer.baseRevision===baseRev){setDraft(keptDraft);setNotice('Your kept changes are back. Review them, then save.')}
  else{
   // The issue changed since the draft was kept: merge as if someone else had saved first.
   const m=mergeLatest(keptBase,base,keptDraft);
   setDraft(m.draft);setConflicts(m.conflicts);setLatest(base);
   setNotice(m.conflicts.length?`Your kept changes are back. The issue changed since (now revision ${baseRev}); ${m.conflicts.map(k=>FIELD_LABELS[k]).join(', ')} ${m.conflicts.length===1?'was':'were'} also changed. Review, then save.`:`Your kept changes are back, on top of the latest revision (${baseRev}). Review them, then save.`);
  }
  setOffer(null);
 }
 function dropOffer(){setOffer(null);void discard()}
 const set=<K extends FieldKey>(k:K,v:Fields[K])=>{setDraft(d=>({...d,[k]:v}));setConflicts(c=>c.filter(x=>x!==k))};
 const missing=new Set((ready?.missing??[]).map(m=>m.field));

 const adopt=useCallback((i:Issue)=>{const f=fieldsOf(i);setBase(f);setDraft(f);setBaseRev(i.revision);setStatus(i.status);setConflicts([]);setLatest(null);setRemote(null);retry.current=null},[]);
 const merge=useCallback((l:Issue)=>{
  const lf=fieldsOf(l),m=mergeLatest(base,lf,draft);
  setBase(m.base);setDraft(m.draft);setBaseRev(l.revision);setStatus(l.status);setConflicts(m.conflicts);setLatest(lf);setRemote(null);retry.current=null;
  setNotice(m.conflicts.length?`Someone else saved first. Your changes are kept; ${m.conflicts.map(k=>FIELD_LABELS[k]).join(', ')} ${m.conflicts.length===1?'was':'were'} also changed there. Review, then save.`:m.adopted.length?`Someone else saved first. Their changes to ${m.adopted.map(k=>FIELD_LABELS[k]).join(', ')} were brought in; your edits are untouched.`:'Someone else saved first; nothing you changed overlaps.');
 },[base,draft]);

 // A different issue opened in the same panel starts clean.
 useEffect(()=>{adopt(issue);setError('');setNotice('');setConfirmClose(false)},[issue.id]); // eslint-disable-line react-hooks/exhaustive-deps
 // Someone else saved while this is open: adopt silently if nothing is being edited, otherwise offer to merge.
 useEffect(()=>{let alive=true;client.get(issue.id).then(l=>{if(!alive||l.revision===baseRev)return;if(!isDirty)adopt(l);else setRemote(l)}).catch(()=>{});return()=>{alive=false}},[client,issue.id,tick]); // eslint-disable-line react-hooks/exhaustive-deps
 useEffect(()=>{let alive=true;client.readiness(issue.id).then(r=>{if(alive)setReady(r)}).catch(()=>{});client.fields().then(l=>{if(alive)setDefs(l.fields)}).catch(()=>{});client.claims(issue.id).then(c=>{if(alive)setClaims(c)}).catch(()=>{});client.attempts(issue.id).then(a=>{if(alive)setAttempts(a)}).catch(()=>{});return()=>{alive=false}},[client,issue.id,baseRev,tick,runs]);

 // The projects work can be linked to, and the milestones of the chosen one.
 useEffect(()=>{let alive=true;client.projects({includeArchived:true}).then(l=>{if(alive)setProjects(l)}).catch(()=>{});return()=>{alive=false}},[client,tick]);
 useEffect(()=>{let alive=true;if(!draft.projectId){setMilestones([]);return}client.project(draft.projectId).then(d=>{if(alive)setMilestones(d.milestones)}).catch(()=>{if(alive)setMilestones([])});return()=>{alive=false}},[client,draft.projectId,tick]);
 async function save(){
  if(!isDirty||busy)return;
  setBusy(true);setError('');setNotice('');
  const patch=patchOf(base,draft),signature=JSON.stringify({baseRev,patch});
  // The same operation ID is reused for an unchanged retry, so a lost response or a second click cannot save twice.
  if(retry.current?.signature!==signature)retry.current={signature,id:crypto.randomUUID()};
  try{const saved=await client.update({operationId:retry.current.id,id:issue.id,expectedRevision:baseRev,...patch});adopt(saved);onSaved(saved);setNotice('Saved.');void discard()}
  catch(e){
   if(errorCode(e)==='revision_conflict'){try{merge(await client.get(issue.id))}catch(g){setError(errorText(g))}}
   else setError(`Not saved: ${errorText(e)} Your changes are still here${keep.state==='kept'?' and kept as a draft':''}.`);
  }finally{setBusy(false)}
 }
 async function move(to:Status){
  setBusy(true);setError('');setNotice('');
  try{const moved=await client.transition({operationId:crypto.randomUUID(),id:issue.id,expectedRevision:baseRev,to});adopt(moved);onSaved(moved);setNotice(`Moved to ${STATUS_NAMES[to]}.`)}
  catch(e){if(errorCode(e)==='revision_conflict'){try{merge(await client.get(issue.id))}catch(g){setError(errorText(g))}}else setError(errorText(e))}
  finally{setBusy(false)}
 }
 const humans=team.filter(t=>t.kind==='human'&&(t.active||t.id===draft.ownerId||t.id===draft.reviewerId)),everyone=team.filter(t=>t.active||t.id===draft.executorId);
 const person=(id:string)=>{const t=team.find(x=>x.id===id);return t?`${t.name}${t.active?'':' (deactivated)'}`:id};
 const fld=(k:FieldKey,children:ReactNode)=><Field k={k} needed={missing.has(k)} conflict={conflicts.includes(k)} latest={latest?clip(Array.isArray(latest[k])?(latest[k] as string[]).join('; '):k==='ownerId'||k==='executorId'||k==='reviewerId'?(latest[k] as string?person(latest[k] as string):'unassigned'):String(latest[k]??'')):''} onUseLatest={()=>latest&&set(k,latest[k] as never)}>{children}</Field>;
 const active=claims.find(c=>c.state==='active');
 const moves=canEdit?offeredMoves(status):[];

 return <Sheet label={`Issue ${issue.identifier}`}>
  <div className="top"><h2>{issue.identifier} <Badge tone={status==='done'?'sage':status==='in_review'?'blue':'neutral'}>{STATUS_NAMES[status]}</Badge></h2>
   {confirmClose?<span className="actions"><span className="muted">Discard {dirty.length} unsaved {dirty.length===1?'change':'changes'}?</span><Button tone="danger" onClick={()=>{void discard();onClose()}}>DISCARD</Button><Button onClick={()=>setConfirmClose(false)}>KEEP EDITING</Button></span>
    :<Button onClick={()=>isDirty?setConfirmClose(true):onClose()}>CLOSE</Button>}</div>
  {error&&<Notice kind="alert">{error}</Notice>}
  {notice&&<Notice kind="status">{notice}</Notice>}
  {remote&&<Notice kind="status">This issue was changed elsewhere (now revision {remote.revision}). <Button onClick={()=>merge(remote)}>BRING IN THEIR CHANGES</Button> Your edits are kept.</Notice>}
  {offer&&<Notice kind="status">You have unsaved changes to this issue from {new Date(offer.updatedAt).toLocaleString()}, kept when they were typed{offer.baseRevision!==baseRev?` (the issue has changed since: revision ${offer.baseRevision} then, ${baseRev} now)`:''}. <Button tone="primary" onClick={restore}>RESTORE THEM</Button> <Button onClick={dropOffer}>DISCARD THEM</Button></Notice>}
  {!canEdit&&<Notice>Only a person can edit issues from this window.</Notice>}

  <fieldset disabled={!canEdit||busy} className="plain">
   {fld('title',<input required maxLength={500} value={draft.title} onChange={e=>set('title',e.target.value)}/>)}
   <div className={`field${conflicts.includes('description')?' conflict':''}`}>
    <div className="field-label">{FIELD_LABELS.description}{missing.has('description')&&<Badge tone="note" title="Ready needs this">needed for Ready</Badge>}</div>
    <MarkdownEditor value={draft.description} onChange={v=>set('description',v)} client={client} issueId={canEdit?issue.id:undefined} attachments={files} onAttached={()=>loadFiles()} disabled={!canEdit||busy}/>
    {conflicts.includes('description')&&latest&&<p className="muted" role="note">Changed elsewhere to “{clip(latest.description)||'empty'}”. Your value is kept. <button type="button" className="link-button" onClick={()=>{set('description',latest.description)}}>Use the latest instead</button></p>}
   </div>
   <div className="grid2">
    {fld('type',<select value={draft.type} onChange={e=>set('type',e.target.value as Fields['type'])}>{ISSUE_TYPES.map(t=><option key={t}>{t}</option>)}</select>)}
    {fld('priority',<select value={draft.priority} onChange={e=>set('priority',e.target.value as Fields['priority'])}>{PRIORITIES.map(t=><option key={t}>{t}</option>)}</select>)}
   </div>
   <CustomFieldInputs defs={defs} issueType={draft.type} values={draft.custom} latest={latest?latest.custom:null} conflict={conflicts.includes('custom')} needed={new Set((ready?.missing??[]).map(m=>m.field))}
    onChange={(id,v)=>{const c={...draft.custom};if(v===undefined)delete c[id];else c[id]=v;set('custom',c)}}/>
   <Attachments client={client} issueId={issue.id} list={files} team={team} canEdit={canEdit} canAttach={canEdit} onChanged={loadFiles} onInsert={a=>set('description',draft.description+(draft.description&&!draft.description.endsWith('\n')?'\n':'')+attachmentMarkdown(a)+'\n')}/>
   <div className="section-title">Project</div>
   <p className="muted">The goal this work serves. Progress on the project counts this issue once, and only if it has no children of its own.</p>
   <div className="grid2">
    {fld('projectId',<select value={draft.projectId} onChange={e=>{set('projectId',e.target.value);set('milestoneId','')}}><option value="">No project</option>{projects.filter(p=>!p.archivedAt||p.id===draft.projectId).map(p=><option key={p.id} value={p.id}>{p.name}{p.archivedAt?' (archived)':''}</option>)}</select>)}
    {draft.projectId&&fld('milestoneId',<select value={draft.milestoneId} onChange={e=>set('milestoneId',e.target.value)}><option value="">No milestone</option>{milestones.filter(m=>m.state==='open'||m.id===draft.milestoneId).map(m=><option key={m.id} value={m.id}>{m.name}{m.state!=='open'?` (${m.state})`:''}</option>)}</select>)}
   </div>
   <Provenance client={client} issue={issue} team={team} tick={tick}/>
   <div className="section-title">Who</div>
   <p className="muted">Four different roles. The creator is who captured it; the owner is the person accountable; the executor does the work, a person or an agent; the reviewer decides on it (the owner, when none is set).</p>
   <div className="grid2">
    <div className="field"><label>Creator</label><p><ActorName name={names.get(issue.creatorId)??'Someone'} kind={team.find(t=>t.id===issue.creatorId)?.kind??'human'}/> <span className="muted">· fixed</span></p></div>
    {fld('ownerId',<select value={draft.ownerId} onChange={e=>set('ownerId',e.target.value)}><option value="">Unassigned</option>{humans.map(t=><option key={t.id} value={t.id}>{person(t.id)}</option>)}</select>)}
    {fld('executorId',<select value={draft.executorId} onChange={e=>set('executorId',e.target.value)}><option value="">Unassigned</option><optgroup label="People">{everyone.filter(t=>t.kind==='human').map(t=><option key={t.id} value={t.id}>{person(t.id)}</option>)}</optgroup><optgroup label="Agents">{everyone.filter(t=>t.kind==='agent').map(t=><option key={t.id} value={t.id}>✳ {person(t.id)}</option>)}</optgroup></select>)}
    {fld('reviewerId',<select value={draft.reviewerId} onChange={e=>set('reviewerId',e.target.value)}><option value="">Owner reviews</option>{humans.map(t=><option key={t.id} value={t.id}>{person(t.id)}</option>)}</select>)}
   </div>
   <div className="section-title">What done means</div>
   {fld('acceptance',<textarea rows={4} placeholder="One checkable statement per line" value={draft.acceptance.join('\n')} onChange={e=>set('acceptance',e.target.value.split('\n'))}/>)}
   {(()=>{const kind=team.find(t=>t.id===draft.executorId)?.kind;return <>
    <p className="muted">{kind==='human'?'A person will do this, so it needs a story point estimate.':kind==='agent'?'An agent will do this, so it needs context, a validation plan and a supported execution policy instead of points.':'Choose an executor: what Ready needs depends on whether it is a person or an agent.'}</p>
    {kind!=='agent'&&fld('storyPoints',<input type="number" min={1} max={100} value={draft.storyPoints??''} onChange={e=>set('storyPoints',e.target.value===''?null:Number(e.target.value))}/>)}
    {kind==='agent'&&<>
     {fld('context',<textarea rows={4} maxLength={100000} value={draft.context} onChange={e=>set('context',e.target.value)}/>)}
     {fld('validationPlan',<textarea rows={3} maxLength={100000} value={draft.validationPlan} onChange={e=>set('validationPlan',e.target.value)}/>)}
     <div className="grid2">
      {fld('executionPolicy',<select value={draft.executionPolicy} onChange={e=>set('executionPolicy',e.target.value)}><option value="">None chosen</option>{POLICIES.map(p=><option key={p}>{p}</option>)}</select>)}
      {fld('workKind',<select value={draft.workKind} onChange={e=>set('workKind',e.target.value as Fields['workKind'])}><option value="coding">coding</option><option value="other">other</option></select>)}
     </div>
     {draft.workKind==='coding'&&<div className="grid2">{fld('repository',<input maxLength={500} value={draft.repository} onChange={e=>set('repository',e.target.value)}/>)}{fld('baseRef',<input maxLength={200} value={draft.baseRef} onChange={e=>set('baseRef',e.target.value)}/>)}</div>}</>}</>})()}
  </fieldset>

  {canEdit&&<div className="actions"><Button tone="primary" disabled={!isDirty||busy||!draft.title.trim()} onClick={save}>{busy?'WORKING…':'SAVE CHANGES'}</Button>{isDirty&&<Button disabled={busy} onClick={()=>{setDraft(base);setConflicts([]);void discard()}}>DISCARD CHANGES</Button>}<span className="muted">{isDirty?`${dirty.length} unsaved ${dirty.length===1?'change':'changes'}`:`Revision ${baseRev}`}</span>{keep.state!=='idle'&&<span className={keep.state==='failed'?'keep-failed':'muted'} aria-live="polite" data-testid="keep">{keepLine(keep)}</span>}</div>}

  <div className="section-title">Ready?</div>
  {!ready?<p className="muted">Checking…</p>:ready.ready&&status!=='ready'?<p>Everything Ready needs is in place.</p>:status==='ready'?<p>This is Ready{ready.ready?'.':', though it no longer meets the requirements:'}</p>:<p>Not yet. Ready needs:</p>}
  {ready&&ready.missing.length>0&&<ul className="bullets">{ready.missing.map(m=><li key={m.field+m.code}><strong>{FIELD_LABELS[m.field as FieldKey]??m.field}</strong>: {m.message}</li>)}</ul>}
  {ready?.blocked&&<p className="muted">Blocked by another issue; it can still be Ready, but it will not be picked up until the blocker is done.</p>}
  {moves.length>0&&<div className="actions">{moves.map(m=><Button key={m} tone={m==='canceled'?'danger':m==='ready'?'primary':'plain'} disabled={busy||isDirty||(m==='ready'&&ready!==null&&!ready.ready)} title={isDirty?'Save your changes first':m==='ready'&&ready&&!ready.ready?'Not ready yet':undefined} onClick={()=>move(m)}>{m==='canceled'?'CANCEL ISSUE':`MOVE TO ${STATUS_NAMES[m].toUpperCase()}`}</Button>)}</div>}
  {status==='done'&&canEdit&&<ReopenDone client={client} issue={issue} busy={busy} onReopened={(i,message)=>{onSaved(i);setNotice(message)}}/>}
  {(status==='in_progress'||status==='in_review')&&<p className="muted">Work moves forward by being claimed and then reviewed, not by dragging it.</p>}

  <div className="section-title">Work</div>
  <Props items={[['CLAIM',active?<span><ActorName name={names.get(active.holderId)??'Someone'} kind={team.find(t=>t.id===active.holderId)?.kind??'agent'}/> · lease {until(active.expiresAt,Date.now())}</span>:'Nobody holds it']]}/>
  <AttemptTimeline client={client} issueId={issue.id} attempts={attempts} team={team} tick={tick+runs} canAct={canEdit} onChanged={()=>setRuns(n=>n+1)}/>
  <ForecastPanel client={client} issue={issue} team={team} tick={tick} canEdit={canEdit}/>
  <UsagePanel client={client} issue={issue} tick={tick}/>
  <Comments client={client} issue={issue} team={team} tick={tick} canComment={canEdit}/>
 </Sheet>;
}

/**
 * Reopens accepted work in place (B030): with a reason, by its reviewer, or by its owner when it has none. The service
 * refuses anything else in plain words, for example work that was imported as done rather than accepted through review.
 */
function ReopenDone({client,issue,busy,onReopened}:{client:TiimiClient;issue:Issue;busy:boolean;onReopened:(i:Issue,message:string)=>void}){
 const [open,setOpen]=useState(false),[why,setWhy]=useState(''),[working,setWorking]=useState(false),[error,setError]=useState('');
 const op=useRef<{sig:string;id:string}|null>(null);
 async function reopen(){
  const sig=`${issue.id}:${why.trim()}`;if(op.current?.sig!==sig)op.current={sig,id:crypto.randomUUID()};
  setWorking(true);setError('');
  try{const d=await client.reopenWork({operationId:op.current.id,issueId:issue.id,reason:why.trim()});setOpen(false);setWhy('');onReopened(d.issue,`Reopened: ${issue.identifier} is ${STATUS_NAMES[d.issue.status]??d.issue.status} again. The acceptance and your reason stay on record.`)}
  catch(e){setError(errorText(e))}finally{setWorking(false)}
 }
 if(!open)return <div className="actions"><span className="muted">Found a problem after it was accepted?</span><Button disabled={busy} onClick={()=>setOpen(true)}>REOPEN…</Button></div>;
 return <div className="reopen-form">
  {error&&<Notice kind="alert">{error}</Notice>}
  <label>What is wrong with the accepted work?<textarea className="compact" autoFocus value={why} maxLength={2000} onChange={e=>setWhy(e.target.value)}/></label>
  <div className="actions"><Button tone="danger" busy={working} disabled={busy||!why.trim()} onClick={()=>void reopen()}>REOPEN WORK</Button><Button onClick={()=>{setOpen(false);setWhy('');setError('')}}>CANCEL</Button></div>
  <p className="muted">It goes back to Ready (or In progress, if it is still claimed). Only its reviewer, or its owner when it has none, can reopen it.</p>
 </div>;
}
