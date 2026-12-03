import {useEffect,useState,type FormEvent,type ReactNode} from 'react';
import type {CoverSticker,CoverTone,Hello,MilestoneView,Progress,Project,ProjectDetail,ProjectEvent,ProjectHealth,ProjectSummary,Teammate,TiimiClient} from '../../../../packages/client';
import {ago,errorText,hrefFor,type ProjectTab} from '../../../../packages/ui/format';
import {Badge,Button,Empty,Notice,Page,Tabs} from '../ui';
import {Issues} from './Issues';
import {Backlog} from './Backlog';
import {Analytics} from './Analytics';
import {AddExisting,WorkBreakdown} from './ProjectWork';

export const STICKERS:CoverSticker[]=['none','compass','flag','book','leaf','star'];
export const TONES:CoverTone[]=['sand','sage','sky','rose'];
const STICKER_NAMES:Record<CoverSticker,string>={none:'No sticker',compass:'Compass',flag:'Flag',book:'Book',leaf:'Leaf',star:'Star'};
const TONE_NAMES:Record<CoverTone,string>={sand:'Sand',sage:'Sage',sky:'Sky',rose:'Rose'};
export const HEALTH_NAMES:Record<ProjectHealth,string>={'':'No health set',on_track:'On track',at_risk:'At risk',off_track:'Off track'};
const HEALTH_TONE:Record<ProjectHealth,'neutral'|'sage'|'note'|'rose'>={'':'neutral',on_track:'sage',at_risk:'note',off_track:'rose'};

const PATHS:Record<Exclude<CoverSticker,'none'>,string>={
 compass:'M12 3a9 9 0 1 0 0 18 9 9 0 0 0 0-18zm3.5 5.5-2 5-5 2 2-5z',
 flag:'M6 3v18M6 4h11l-2 4 2 4H6',
 book:'M5 4h10a3 3 0 0 1 3 3v13H8a3 3 0 0 1-3-3zM5 17a3 3 0 0 1 3-3h10',
 leaf:'M5 19C5 9 11 4 20 4c0 9-5 15-15 15zM5 19l8-8',
 star:'M12 3l2.7 5.6 6.1.9-4.4 4.3 1 6.1L12 17l-5.4 2.9 1-6.1L3.2 9.5l6.1-.9z'};

/** A restrained cover: one sticker from a fixed list on a paper tone. Decorative, so hidden from assistive technology. */
export function Cover({sticker,tone}:{sticker:CoverSticker;tone:CoverTone}){
 return <span className={`cover tone-${tone}`} aria-hidden="true">{sticker!=='none'&&<svg viewBox="0 0 24 24" width="28" height="28" fill="none" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" strokeLinejoin="round"><path d={PATHS[sticker]}/></svg>}</span>;
}

/** Every number comes with its denominator, and task counts are never called effort. */
export function ProgressLine({p}:{p:Progress}){
 if(p.issues===0&&p.canceled===0&&p.containers===0)return <p className="muted">No issues linked yet.</p>;
 const extra:string[]=[];
 if(p.canceled>0)extra.push(`${p.canceled} canceled, not counted`);
 if(p.containers>0)extra.push(`${p.containers} with children, not counted (their children are)`);
 return <div className="progress">
  <p><strong>{p.done} of {p.issues}</strong> issues done{extra.length>0&&<span className="muted"> · {extra.join(' · ')}</span>}</p>
  {p.issues>0&&<progress max={p.issues} value={p.done} aria-label={`${p.done} of ${p.issues} issues done`}/>}
  {p.issues>0&&<p className="muted">{p.pointedIssues===0?'No counted issue has points yet.':`${p.pointsDone} of ${p.pointsTotal} points done, across the ${p.pointedIssues} of ${p.issues} issues that have points${p.unpointed>0?` (${p.unpointed} have none)`:''}.`} This counts issues, not effort.</p>}
 </div>;
}

function who(team:Teammate[],id:string|null){return id?team.find(t=>t.id===id)?.name??'Someone':null}
const day=(d:string|null)=>d??'no date';

export function ProjectForm({initial,team,busy,onSave,onCancel}:{initial?:Project;team:Teammate[];busy:boolean;onSave:(v:{name:string;objective:string;ownerId:string;targetDate:string;repositories:string[];cover:{sticker:CoverSticker;tone:CoverTone}})=>void;onCancel:()=>void}){
 const [name,setName]=useState(initial?.name??''),[objective,setObjective]=useState(initial?.objective??''),[ownerId,setOwner]=useState(initial?.ownerId??''),[target,setTarget]=useState(initial?.targetDate??''),
  [repos,setRepos]=useState((initial?.repositories??[]).join('\n')),[sticker,setSticker]=useState<CoverSticker>(initial?.cover.sticker??'none'),[tone,setTone]=useState<CoverTone>(initial?.cover.tone??'sand');
 function submit(e:FormEvent){e.preventDefault();onSave({name:name.trim(),objective:objective.trim(),ownerId,targetDate:target,repositories:repos.split('\n').map(x=>x.trim()).filter(Boolean),cover:{sticker,tone}})}
 return <form className="sheet work-form" onSubmit={submit} aria-label={initial?'Edit the project':'New project'}>
  <h3>{initial?'Edit the project':'New project'}</h3>
  <label>Name<input autoFocus required maxLength={80} value={name} onChange={e=>setName(e.target.value)}/></label>
  <label>Objective: what this project is for<textarea rows={2} maxLength={2000} value={objective} onChange={e=>setObjective(e.target.value)}/></label>
  <div className="grid2">
   <label>Owner (a person)<select value={ownerId} onChange={e=>setOwner(e.target.value)}><option value="">Nobody yet</option>{team.filter(t=>t.kind==='human'&&(t.active||t.id===initial?.ownerId)).map(t=><option key={t.id} value={t.id}>{t.name}</option>)}</select></label>
   <label>Target date<input type="date" value={target} onChange={e=>setTarget(e.target.value)}/></label>
  </div>
  <details className="form-options"><summary>Project cover &amp; repositories</summary>
   <div className="cover-row"><Cover sticker={sticker} tone={tone}/><div className="grid2"><label>Cover sticker<select value={sticker} onChange={e=>setSticker(e.target.value as CoverSticker)}>{STICKERS.map(s=><option key={s} value={s}>{STICKER_NAMES[s]}</option>)}</select></label><label>Cover tone<select value={tone} onChange={e=>setTone(e.target.value as CoverTone)}>{TONES.map(t=><option key={t} value={t}>{TONE_NAMES[t]}</option>)}</select></label></div></div>
   <label>Repositories, one per line (a URL or owner/name)<textarea rows={2} value={repos} onChange={e=>setRepos(e.target.value)}/></label>
  </details>
  <div className="actions"><Button type="submit" tone="primary" disabled={busy||!name.trim()}>{initial?'SAVE PROJECT':'CREATE PROJECT'}</Button><Button onClick={onCancel}>CANCEL</Button></div>
 </form>;
}

function ProjectCard({p,team,now}:{p:ProjectSummary;team:Teammate[];now:number}){
 return <a className="sheet project-card" href={hrefFor({name:'projects',id:p.id})} aria-label={`Project ${p.name}`}>
  <div className="top"><span className="cover-row"><Cover sticker={p.cover.sticker} tone={p.cover.tone}/><h3>{p.name}</h3></span>
   <span className="actions-inline">{p.archivedAt&&<Badge>Archived</Badge>}<Badge tone={HEALTH_TONE[p.health]}>{HEALTH_NAMES[p.health]}</Badge></span></div>
  {p.objective&&<p className="muted clamp">{p.objective}</p>}
  <p className="muted">Owner: {who(team,p.ownerId)??'nobody yet'} · Target: {day(p.targetDate)} · Milestones: {p.openMilestones} open of {p.milestones}</p>
  {p.health&&p.healthAt&&<p className="muted">Health set by {who(team,p.healthBy)??'someone'} {ago(p.healthAt,now)} ago{p.healthNote?`: ${p.healthNote}`:''}</p>}
  <ProgressLine p={p.progress}/>
 </a>;
}

export function ProjectList({client,team,tick,onChanged}:{client:TiimiClient;team:Teammate[];tick:number;onChanged:()=>void}){
 const [list,setList]=useState<ProjectSummary[]>([]),[text,setText]=useState(''),[archived,setArchived]=useState(false),[adding,setAdding]=useState(false),[error,setError]=useState(''),[busy,setBusy]=useState(false),[loaded,setLoaded]=useState(false),[now,setNow]=useState(Date.now());
 useEffect(()=>{const t=setInterval(()=>setNow(Date.now()),30000);return()=>clearInterval(t)},[]);
 useEffect(()=>{let alive=true;client.projects({includeArchived:archived,text:text.trim()||undefined}).then(l=>{if(alive){setList(l);setError('');setLoaded(true)}}).catch(e=>{if(alive){setError(errorText(e));setLoaded(true)}});return()=>{alive=false}},[client,archived,text,tick]);
 async function create(v:Parameters<Parameters<typeof ProjectForm>[0]['onSave']>[0]){
  setBusy(true);setError('');
  try{const p=await client.createProject({operationId:crypto.randomUUID(),name:v.name,objective:v.objective||undefined,ownerId:v.ownerId||undefined,targetDate:v.targetDate||undefined,repositories:v.repositories,cover:v.cover});setAdding(false);onChanged();location.hash=hrefFor({name:'projects',id:p.id})}
  catch(e){setError(errorText(e))}finally{setBusy(false)}
 }
 return <>
  {error&&<Notice kind="alert">{error}</Notice>}
  {!adding&&<div className="project-toolbar" role="group" aria-label="Project tools">
   <label className="search">Search projects<input type="search" value={text} onChange={e=>setText(e.target.value)} placeholder="Name or objective"/></label>
   <label className="check"><input type="checkbox" checked={archived} onChange={e=>setArchived(e.target.checked)}/> Show archived</label>
   <Button tone="primary" onClick={()=>setAdding(true)} disabled={adding}>NEW PROJECT…</Button>
  </div>}
  {adding&&<ProjectForm team={team} busy={busy} onSave={v=>void create(v)} onCancel={()=>setAdding(false)}/>}
  {loaded&&list.length===0&&!adding&&<Empty title={text||archived?'No project matches.':'No projects yet.'}>{text||archived?'Try a different search.':'A project is the goal linked work serves. Add one, then link issues to it from the issue panel.'}</Empty>}
  {!adding&&list.map(p=><ProjectCard key={p.id} p={p} team={team} now={now}/>)}
 </>;
}

function MilestoneRow({m,busy,onEdit,onState}:{m:MilestoneView;busy:boolean;onEdit:(v:{name:string;description:string;targetDate:string})=>void;onState:(state:'open'|'reached'|'dropped',note:string)=>void}){
 const [editing,setEditing]=useState(false),[name,setName]=useState(m.name),[description,setDescription]=useState(m.description),[target,setTarget]=useState(m.targetDate??''),[closing,setClosing]=useState<''|'reached'|'dropped'>(''),[note,setNote]=useState('');
 return <article className="sheet" aria-label={`Milestone ${m.name}`}>
  <div className="top"><h3>{m.name}</h3><span className="actions-inline"><Badge tone={m.state==='reached'?'sage':m.state==='dropped'?'neutral':'note'}>{m.state==='open'?'Open':m.state==='reached'?'Reached':'Dropped'}</Badge><span className="muted">Target {day(m.targetDate)}</span></span></div>
  {m.description&&<p className="muted">What reached means: {m.description}</p>}
  {m.stateNote&&<p className="muted">{m.state==='reached'?'Note':'Why'}: {m.stateNote}</p>}
  <ProgressLine p={m.progress}/>
  {editing
   ?<form className="work-form" onSubmit={e=>{e.preventDefault();setEditing(false);onEdit({name:name.trim(),description:description.trim(),targetDate:target})}} aria-label={`Edit milestone ${m.name}`}>
     <div className="grid2"><label>Name<input required maxLength={80} value={name} onChange={e=>setName(e.target.value)}/></label><label>Target date<input type="date" value={target} onChange={e=>setTarget(e.target.value)}/></label></div>
     <label>What reaching it means<textarea rows={2} maxLength={1000} value={description} onChange={e=>setDescription(e.target.value)}/></label>
     <div className="actions"><Button type="submit" tone="primary" disabled={busy||!name.trim()}>SAVE MILESTONE</Button><Button onClick={()=>setEditing(false)}>CANCEL</Button></div></form>
   :closing
    ?<form className="work-form" onSubmit={e=>{e.preventDefault();const c=closing;setClosing('');onState(c,note.trim());setNote('')}} aria-label={closing==='reached'?'Mark reached':'Drop the milestone'}>
      <label>{closing==='reached'?'Note (optional)':'Why is it being dropped?'}<input required={closing==='dropped'} maxLength={500} value={note} onChange={e=>setNote(e.target.value)}/></label>
      <div className="actions"><Button type="submit" tone="primary" disabled={busy}>{closing==='reached'?'MARK REACHED':'DROP IT'}</Button><Button onClick={()=>{setClosing('');setNote('')}}>CANCEL</Button></div></form>
    :<div className="actions">
      <Button disabled={busy} onClick={()=>{setName(m.name);setDescription(m.description);setTarget(m.targetDate??'');setEditing(true)}}>EDIT…</Button>
      {m.state==='open'?<><Button disabled={busy} onClick={()=>setClosing('reached')}>MARK REACHED…</Button><Button disabled={busy} onClick={()=>setClosing('dropped')}>DROP…</Button></>:<Button disabled={busy} onClick={()=>onState('open','')}>REOPEN</Button>}
     </div>}
 </article>;
}

const EVENT_TEXT=(e:ProjectEvent,name:(id:string)=>string):string=>{
 const d=e.detail,by=name(e.actorId);
 switch(e.kind){
  case 'created':return `${by} created the project`;
  case 'updated':return `${by} changed ${Object.keys((d.changes as Record<string,unknown>)??{}).join(', ')||'the project'}`;
  case 'health_set':return `${by} set health to ${HEALTH_NAMES[(d.to as ProjectHealth)??'']}${d.note?`: ${String(d.note)}`:''}`;
  case 'archived':return `${by} archived the project`;
  case 'restored':return `${by} restored the project`;
  case 'milestone_created':return `${by} added the milestone ${String(d.name??'')}`;
  case 'milestone_updated':return `${by} changed a milestone: ${Object.keys((d.changes as Record<string,unknown>)??{}).join(', ')}`;
  default:return `${by} moved a milestone from ${String(d.from)} to ${String(d.to)}${d.note?`: ${String(d.note)}`:''}`;
 }
};

const PROJECT_TAB_LABELS:[ProjectTab|'overview',string][]=[['overview','Overview'],['issues','Issues'],['backlog','Backlog'],['insights','Insights'],['history','History']];

/** One project as a place to work: its summary, its issues (list and board), its backlog, its figures and its history. */
export function ProjectPage({client,hello,id,tab,team,tick,canEdit,onChanged}:{client:TiimiClient;hello?:Hello;id:string;tab?:ProjectTab;team:Teammate[];tick:number;canEdit:boolean;onChanged:()=>void}){
 const [d,setD]=useState<ProjectDetail|null>(null),[names,setNames]=useState<Record<string,string>>({}),[events,setEvents]=useState<ProjectEvent[]>([]),[error,setError]=useState(''),[notice,setNotice]=useState(''),[busy,setBusy]=useState(false),
  [editing,setEditing]=useState(false),[adding,setAdding]=useState(false),[health,setHealth]=useState<ProjectHealth>(''),[healthNote,setHealthNote]=useState(''),[addingMs,setAddingMs]=useState(false),[msName,setMsName]=useState(''),[msTarget,setMsTarget]=useState(''),[confirming,setConfirming]=useState(false),[now,setNow]=useState(Date.now());
 useEffect(()=>{const t=setInterval(()=>setNow(Date.now()),30000);return()=>clearInterval(t)},[]);
 useEffect(()=>{let alive=true;
  client.project(id).then(p=>{if(!alive)return;setD(p);setHealth(p.health);setHealthNote(p.healthNote);setError('')}).catch(e=>{if(alive)setError(errorText(e))});
  client.projects().then(l=>{if(alive)setNames(Object.fromEntries(l.map(x=>[x.id,x.name])))}).catch(()=>{});
  client.projectEvents(id).then(e=>{if(alive)setEvents(e)}).catch(()=>{});
  return()=>{alive=false}},[client,id,tick]);
 async function act(fn:()=>Promise<unknown>,done?:string){setBusy(true);setError('');setNotice('');try{await fn();if(done)setNotice(done);onChanged()}catch(e){setError(errorText(e));onChanged()}finally{setBusy(false)}}
 const opId=()=>crypto.randomUUID();
 if(!d)return <Page eyebrow="ENGINEERING / PROJECTS" title="Project">{error?<Notice kind="alert">{error}</Notice>:<p className="muted">Loading…</p>}<p><a href={hrefFor({name:'projects'})}>← All projects</a></p></Page>;
 const name=(x:string)=>who(team,x)??'Someone',archived=!!d.archivedAt,rev=d.revision;
 const section=(t:string,children:ReactNode)=><><div className="section-title">{t}</div>{children}</>;
 const actions=<span className="actions-inline">{archived&&<Badge>Archived</Badge>}<Badge tone={HEALTH_TONE[d.health]}>{HEALTH_NAMES[d.health]}</Badge>{canEdit&&!archived&&!editing&&<Button onClick={()=>setEditing(true)}>EDIT PROJECT…</Button>}</span>;
 return <Page eyebrow="ENGINEERING / PROJECTS" title={d.name} actions={actions}>
  {error&&<Notice kind="alert">{error}</Notice>}
  {notice&&<Notice kind="status">{notice}</Notice>}
  {archived&&<Notice>This project is archived. Its work stays linked and counted, and it can be found and exported. Restore it to change it or link new work.</Notice>}
  <div className="project-head">
   {d.cover.sticker!=='none'&&<Cover sticker={d.cover.sticker} tone={d.cover.tone}/>}
   <div>
    {d.objective&&<p className="quote">{d.objective}</p>}
    <p className="muted"><a href={hrefFor({name:'projects'})}>← All projects</a> · Owner: {who(team,d.ownerId)??'nobody yet'} · Target: {day(d.targetDate)}{d.repositories.length>0&&` · Repositories: ${d.repositories.join(', ')}`}</p>
   </div>
  </div>
  {editing&&<ProjectForm initial={d} team={team} busy={busy} onCancel={()=>setEditing(false)} onSave={v=>{setEditing(false);void act(()=>client.updateProject({operationId:opId(),id:d.id,expectedRevision:rev,name:v.name,objective:v.objective,ownerId:v.ownerId,targetDate:v.targetDate,repositories:v.repositories,cover:v.cover}),'Saved.')}}/>}

  <div className="project-tabs"><Tabs label="Project sections" items={PROJECT_TAB_LABELS.map(([t,label])=>({id:t,label}))} current={tab??'overview'} onSelect={t=>{location.hash=hrefFor({name:'projects',id:d.id,...(t==='overview'?{}:{tab:t as ProjectTab})})}}/></div>

  {tab==='issues'?<>
   {adding&&canEdit&&!archived&&<AddExisting client={client} projectId={d.id} projectNames={names} onAdded={onChanged} onClose={()=>setAdding(false)}/>}
   <Issues client={client} hello={hello} tick={tick} onOpen={()=>{}} onChanged={onChanged} scope={{projectId:d.id,archived,milestones:d.milestones.map(m=>({id:m.id,name:m.name})),toolbar:canEdit&&!archived&&!adding?<Button onClick={()=>setAdding(true)}>ADD EXISTING ISSUES…</Button>:undefined}}/>
  </>
  :tab==='backlog'?<Backlog client={client} hello={hello} tick={tick} onSelect={()=>{}} onChanged={onChanged} projectId={d.id}/>
  :tab==='insights'?<Analytics client={client} hello={hello} tick={tick} projectId={d.id}/>
  :tab==='history'?section('History',events.length===0?<p className="muted">No history.</p>:<ul className="bullets">{events.map(e=><li key={e.id}>{EVENT_TEXT(e,name)} <span className="muted">· {ago(e.at,now)} ago</span></li>)}</ul>)
  :<>
  {section('Progress',<><ProgressLine p={d.progress}/>{d.progress.issues===0&&<p><a href={hrefFor({name:'projects',id:d.id,tab:'issues'})}>File the first issue, or add existing ones →</a></p>}{d.milestones.length>0&&d.unplanned.issues>0&&<p className="muted">{d.unplanned.issues} of these {d.progress.issues} issues belong to no milestone.</p>}</>)}

  {d.progress.issues>0&&section('Where the work stands',<><WorkBreakdown client={client} projectId={d.id} team={team} tick={tick}/><p><a href={hrefFor({name:'projects',id:d.id,tab:'issues'})}>See all the issues →</a></p></>)}

  {section('Health',<>
   <p className="muted">Set by a person, never worked out for you. {d.healthAt?`Last set by ${name(d.healthBy??'')} ${ago(d.healthAt,now)} ago${d.healthNote?`: ${d.healthNote}`:''}.`:'Nobody has set it.'}</p>
   {canEdit&&!archived&&<form className="work-form" onSubmit={e=>{e.preventDefault();void act(()=>client.updateProject({operationId:opId(),id:d.id,expectedRevision:rev,health:health||'none',healthNote:health===''?'':healthNote.trim()}),'Health saved.')}} aria-label="Set health">
    <div className="grid2"><label>Health<select value={health} onChange={e=>setHealth(e.target.value as ProjectHealth)}>{(Object.keys(HEALTH_NAMES) as ProjectHealth[]).map(h=><option key={h} value={h}>{h===''?'None':HEALTH_NAMES[h]}</option>)}</select></label>
     <label>Note (why)<input maxLength={500} value={healthNote} onChange={e=>setHealthNote(e.target.value)} disabled={health===''}/></label></div>
    <div className="actions"><Button type="submit" tone="primary" disabled={busy||(health===d.health&&healthNote.trim()===d.healthNote)}>SAVE HEALTH</Button></div></form>}
  </>)}

  {section('Milestones',<>
   {d.milestones.length===0&&<p className="muted">No milestones.</p>}
   {d.milestones.map(m=>canEdit&&!archived
    ?<MilestoneRow key={m.id} m={m} busy={busy}
      onEdit={v=>void act(()=>client.updateMilestone({operationId:opId(),id:m.id,expectedRevision:m.revision,name:v.name,description:v.description,targetDate:v.targetDate}),'Milestone saved.')}
      onState={(state,note)=>void act(()=>client.setMilestoneState({operationId:opId(),id:m.id,expectedRevision:m.revision,state,note:note||undefined}),state==='open'?'Reopened.':state==='reached'?'Marked reached.':'Dropped.')}/>
    :<article key={m.id} className="sheet" aria-label={`Milestone ${m.name}`}><div className="top"><h3>{m.name}</h3><Badge>{m.state}</Badge></div><ProgressLine p={m.progress}/></article>)}
   {canEdit&&!archived&&(addingMs
    ?<form className="sheet work-form" aria-label="New milestone" onSubmit={e=>{e.preventDefault();const n=msName.trim(),t=msTarget;setAddingMs(false);setMsName('');setMsTarget('');void act(()=>client.createMilestone({operationId:opId(),projectId:d.id,name:n,targetDate:t||undefined}),'Milestone added.')}}>
      <div className="grid2"><label>Name<input required maxLength={80} value={msName} onChange={e=>setMsName(e.target.value)}/></label><label>Target date<input type="date" value={msTarget} onChange={e=>setMsTarget(e.target.value)}/></label></div>
      <div className="actions"><Button type="submit" tone="primary" disabled={busy||!msName.trim()}>ADD MILESTONE</Button><Button onClick={()=>setAddingMs(false)}>CANCEL</Button></div></form>
    :<div className="actions"><Button disabled={busy} onClick={()=>setAddingMs(true)}>ADD A MILESTONE…</Button></div>)}
  </>)}


  {canEdit&&section(archived?'Restore':'Archive',archived
   ?<div className="actions"><Button disabled={busy} onClick={()=>void act(()=>client.restoreProject({operationId:opId(),id:d.id,expectedRevision:rev}),'Restored.')}>RESTORE THE PROJECT</Button></div>
   :confirming
    ?<div className="actions"><span className="muted">Archiving keeps the project, its milestones and its linked work, and stops new work being linked.</span><Button tone="danger" disabled={busy} onClick={()=>{setConfirming(false);void act(()=>client.archiveProject({operationId:opId(),id:d.id,expectedRevision:rev}),'Archived.')}}>CONFIRM ARCHIVE</Button><Button onClick={()=>setConfirming(false)}>CANCEL</Button></div>
    :<div className="actions"><Button disabled={busy} onClick={()=>setConfirming(true)}>ARCHIVE…</Button></div>)}

  </>}
 </Page>;
}

export function Projects({client,hello,tick,id,tab,onChanged}:{client:TiimiClient;hello?:Hello;tick:number;id?:string;tab?:ProjectTab;onChanged:()=>void}){
 const [team,setTeam]=useState<Teammate[]>([]);
 useEffect(()=>{if(!hello)return;let alive=true;client.teammates({includeInactive:true}).then(t=>{if(alive)setTeam(t)}).catch(()=>{});return()=>{alive=false}},[client,hello,tick]);
 const canEdit=hello?.actor.kind==='human';
 if(hello&&id)return <ProjectPage client={client} hello={hello} id={id} tab={tab} team={team} tick={tick} canEdit={!!canEdit} onChanged={onChanged}/>;
 return <Page eyebrow="ENGINEERING / PROJECTS" title="Projects">
  {!hello?<p className="muted">Connecting…</p>:id?<ProjectPage client={client} hello={hello} id={id} tab={tab} team={team} tick={tick} canEdit={!!canEdit} onChanged={onChanged}/>:<ProjectList client={client} team={team} tick={tick} onChanged={onChanged}/>}
 </Page>;
}
