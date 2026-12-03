import {useCallback,useEffect,useMemo,useRef,useState,type FormEvent,type ReactNode} from 'react';
import type {Hello,IndexStatus,Issue,Match,SavedView,Teammate,Template,TiimiClient,ViewQuery} from '../../../../packages/client';
import {activeCount,filtersOf,NO_FILTERS,sameQuery,PAGE_SIZE,queryOf,SEARCH_DELAY_MS,totalLine,type Filters} from '../../../../packages/ui/search';
import {IssueList} from './IssueList';
import {MarkdownEditor} from './Markdown';
import {keepLine,useKeptDraft} from '../autosave';
import type {Draft} from '../../../../packages/client';
import {errorText} from '../../../../packages/ui/format';
import {templateSummary} from '../../../../packages/ui/templates';
import {Button,Empty,Notice,Page,Sheet} from '../ui';
import {Inspector} from './Inspector';
import {Board} from './Board';
import {STATUS_LABELS} from './labels';
import {applyIssues} from '../../../../packages/ui/board';
import {eventKeys,mayFire} from '../../../../packages/ui/commands';

/** A project's own copy of the issue screen: everything shown belongs to the project, and new work is filed into it. */
export interface IssuesScope {projectId:string;archived:boolean;milestones:{id:string;name:string}[];/** Extra controls beside NEW ISSUE (the project's ADD EXISTING ISSUES). */toolbar?:ReactNode}

/** What the app shell asks the issue screen to do; n makes a repeated request a new one. */
export interface IssuesRequest {what:'new'|'search';n:number}

const STATUSES=['draft','triage','ready','in_progress','in_review','done','canceled'] as const;
const TYPES=['epic','story','task','bug','spike'] as const;
const PRIORITIES=['urgent','high','medium','low','unprioritized'] as const;

export function Issues({client,hello,tick,fixture,id,onOpen,onChanged,request,onRequestDone,scope}:{client:TiimiClient;hello?:Hello;tick:number;fixture?:boolean;id?:string;onOpen:(id?:string)=>void;onChanged:()=>void;request?:IssuesRequest|null;onRequestDone?:()=>void;scope?:IssuesScope}){
 const [issues,setIssues]=useState<Issue[]>([]),[team,setTeam]=useState<Teammate[]>([]),[error,setError]=useState(''),[loading,setLoading]=useState(true),[pending,setPending]=useState(false);
 const [text,setText]=useState(''),[filters,setFilters]=useState<Filters>(NO_FILTERS),[more,setMore]=useState(false),[counted,setCounted]=useState<{total?:number;totalCapped?:boolean}>({}),[matches,setMatches]=useState<Map<string,Match>>(new Map()),[view,setView]=useState<'list'|'board'>(()=>new URLSearchParams(location.search).get('view')==='board'?'board':'list');
 const [selected,setSelected]=useState<Issue|null>(null),[creating,setCreating]=useState(false),[title,setTitle]=useState(''),[description,setDescription]=useState(''),[templates,setTemplates]=useState<Template[]>([]),[templateId,setTemplateId]=useState('');
 const [views,setViews]=useState<SavedView[]>([]),[viewId,setViewId]=useState(''),[extra,setExtra]=useState<ViewQuery>({text:''}),[hidden,setHidden]=useState<string[]>([]),[naming,setNaming]=useState<string|null>(null),[deleting,setDeleting]=useState(false),[viewNote,setViewNote]=useState('');
 const [index,setIndex]=useState<IndexStatus|null>(null),[rebuilding,setRebuilding]=useState(false);
 const [listFailed,setListFailed]=useState(false),[milestone,setMilestone]=useState('');
 const generation=useRef(0),retry=useRef<{signature:string;id:string}|null>(null),searchBox=useRef<HTMLInputElement>(null);
 const canEdit=hello?.actor.kind==='human';
 const names=new Map(team.map(t=>[t.id,t.name]));
 const [newOffer,setNewOffer]=useState<Draft|null>(null),[keptNote,setKeptNote]=useState('');
 // A new issue being written is kept as a draft as it is typed, and offered back if the form is closed or the app stops.
 const newDirty=creating&&(title.trim()!==''||description.trim()!=='');
 const {keep:newKeep,discard:discardNew}=useKeptDraft(client,'new',{enabled:!!canEdit&&creating&&!newOffer,dirty:newDirty,baseRevision:'0',data:{title,description,templateId}});
 // What is asked: the filters shown, the text, and whatever a saved view adds that the list has no control for.
 // In a project the project is part of every question, whatever a saved view or a filter says.
 const query=useMemo<ViewQuery>(()=>({...extra,...queryOf(text,filters),...(view==='board'?{sort:'rank' as const}:{}),...(scope?{projectId:scope.projectId,...(milestone?{milestoneId:milestone}:{})}:{})}),[extra,text,filters,view,scope?.projectId,milestone]);
 const signature=JSON.stringify(query);
 const current=views.find(v=>v.id===viewId);
 const changed=!!current&&!sameQuery(current.query,query);

 const page=useCallback((offset:number,seq:number)=>client.search({...query,limit:PAGE_SIZE,offset}).then(r=>{
  if(seq!==generation.current)return;
  setIssues(l=>offset===0?r.issues:[...l,...r.issues.filter(i=>!l.some(x=>x.id===i.id))]);
  setMatches(m=>{const next=new Map(offset===0?[]:m);for(const x of r.matches??[])next.set(x.issueId,x);return next});
  setMore(r.hasMore);setCounted({total:r.total,totalCapped:r.totalCapped});setError('');setListFailed(false);
 }).catch(e=>{if(seq===generation.current){setError(errorText(e));setListFailed(true)}}).finally(()=>{if(seq===generation.current)setLoading(false)}),[client,signature]); // eslint-disable-line react-hooks/exhaustive-deps
 useEffect(()=>{
  if(!hello)return;
  const seq=++generation.current;
  setLoading(true);
  const timer=setTimeout(()=>void page(0,seq),SEARCH_DELAY_MS);
  return()=>{clearTimeout(timer);generation.current++};
 },[hello,page,tick]);
 const loadMore=useCallback(()=>{if(loading||!more)return;setLoading(true);void page(issues.length,generation.current)},[loading,more,page,issues.length]);
 useEffect(()=>{if(!hello)return;let alive=true;client.teammates({includeInactive:true}).then(t=>{if(alive)setTeam(t)}).catch(()=>{});return()=>{alive=false}},[client,hello,tick]);
 useEffect(()=>{if(!hello)return;let alive=true;client.views().then(v=>{if(alive)setViews(v)}).catch(()=>{});client.searchStatus().then(s=>{if(alive)setIndex(s)}).catch(()=>{});return()=>{alive=false}},[client,hello,tick]);
 // "/" goes to the search box from anywhere on the page, unless a person is typing somewhere else.
 useEffect(()=>{
  const on=(e:globalThis.KeyboardEvent)=>{if(e.defaultPrevented||eventKeys(e)!=='/'||!mayFire('/',e.target))return;e.preventDefault();searchBox.current?.focus()};
  addEventListener('keydown',on);return()=>removeEventListener('keydown',on);
 },[]);
 // A request from the app shell (B020): the "c" shortcut or the palette asks for a new issue, "/" from another screen for search.
 useEffect(()=>{
  if(!request||!hello)return;
  if(request.what==='new'){if(canEdit)startCreate()}
  else{closeCreate();requestAnimationFrame(()=>searchBox.current?.focus())}
  onRequestDone?.();
 },[request?.n,hello]); // eslint-disable-line react-hooks/exhaustive-deps
 function chooseView(id:string){
  setViewId(id);setViewNote('');setNaming(null);setDeleting(false);
  const v=views.find(x=>x.id===id);
  if(!v){setExtra({text:''});setHidden([]);setText('');setFilters(NO_FILTERS);return}
  const f=filtersOf(v.query);
  const rest:ViewQuery={...v.query,text:''};
  for(const k of ['status','open','type','priority','sort','limit','offset'] as const)delete rest[k];
  if(v.query.ownerId==='me')delete rest.ownerId;
  if(v.query.executorId==='me')delete rest.executorId;
  if(v.query.executorKind)delete rest.executorKind;
  setExtra(rest);setHidden(f.hidden);setText(f.text);setFilters(f.filters);
 }
 async function saveView(){
  if(naming==null)return;
  try{
   const saved={...query,sort:undefined};
   const v=current&&naming===current.name&&changed
    ?await client.updateView({operationId:crypto.randomUUID(),id:current.id,expectedRevision:current.revision,query:saved})
    :await client.createView({operationId:crypto.randomUUID(),name:naming,query:saved});
   const list=await client.views();setViews(list);setViewId(v.id);setNaming(null);setViewNote(`Saved “${v.name}”.`);
  }catch(e){setViewNote('');setError(errorText(e))}
 }
 async function deleteView(){
  if(!current)return;
  try{await client.deleteView({operationId:crypto.randomUUID(),id:current.id,expectedRevision:current.revision});setViews(await client.views());setViewNote(`Deleted the view “${current.name}”. No issue changed.`);setViewId('');setDeleting(false)}
  catch(e){setError(errorText(e))}
 }
 async function rebuild(){
  setRebuilding(true);
  try{setIndex(await client.rebuildSearch());onChanged()}catch(e){setError(errorText(e))}finally{setRebuilding(false)}
 }
 const [showFilters,setShowFilters]=useState(false);
 const setFilter=<K extends keyof Filters>(k:K,v:Filters[K])=>setFilters(f=>({...f,[k]:v}));

 // The open issue follows the route, so a link, the back button and a click all land in the same place.
 useEffect(()=>{if(!id||!hello){setSelected(null);return}if(selected&&(selected.id===id||selected.identifier===id.toUpperCase()))return;let alive=true;client.get(id).then(i=>{if(alive){setSelected(i);setCreating(false)}}).catch(e=>{if(alive){setSelected(null);setError(errorText(e))}});return()=>{alive=false}},[client,hello,id]); // eslint-disable-line react-hooks/exhaustive-deps
 function startCreate(){onOpen(undefined);setSelected(null);setTitle('');setDescription('');setTemplateId('');setCreating(true);setKeptNote('');retry.current=null;client.templates().then(setTemplates).catch(()=>setTemplates([]));
  client.draft('new').then(d=>{const v=d?.data as {title?:string;description?:string}|undefined;if(d&&((v?.title??'').trim()||(v?.description??'').trim()))setNewOffer(d)}).catch(()=>{})}
 function restoreNew(){const v=(newOffer?.data??{}) as {title?:string;description?:string;templateId?:string};setTitle(v.title??'');setDescription(v.description??'');setTemplateId(v.templateId??'');setNewOffer(null)}
 function closeCreate(){if(newDirty&&newKeep.state==='kept')setKeptNote('The unfinished issue is kept as a draft; NEW ISSUE offers it back.');setCreating(false);setNewOffer(null)}
 const chosen=templates.find(t=>t.id===templateId);
 async function create(e:FormEvent){
  e.preventDefault();setPending(true);setError('');
  // The same operation ID is reused for an unchanged retry, so a double click or a lost response cannot create twice.
  const signature=JSON.stringify({title,description,templateId,project:scope?.projectId??'',milestone:scope?milestone:''});
  if(retry.current?.signature!==signature)retry.current={signature,id:crypto.randomUUID()};
  try{if(scope)await client.fileIssue({operationId:retry.current.id,title,description:description||undefined,...(templateId?{templateId}:{}),projectId:scope.projectId,...(milestone?{milestoneId:milestone}:{})});else if(templateId)await client.fileIssue({operationId:retry.current.id,title,description:description||undefined,templateId});else await client.create({operationId:retry.current.id,title,description});void discardNew();setCreating(false);onChanged();retry.current=null}catch(err){setError(errorText(err))}finally{setPending(false)}
 }
 const who=(i:Issue)=>i.executorId?names.get(i.executorId)??'':'';
 const open=(i:Issue)=>{setCreating(false);setSelected(i);onOpen(i.id)};

 const newButton=!creating&&<Button tone="primary" disabled={!hello||pending||!canEdit||!!scope?.archived} onClick={startCreate}>{scope?'+ NEW ISSUE IN THIS PROJECT':'+ NEW ISSUE'}</Button>;
 const body=<>
  {fixture&&<Notice>Sample data · changes are in memory and discarded on reload.</Notice>}
  {error&&<Notice kind="alert">{error} <Button onClick={onChanged}>RECONNECT</Button></Notice>}
  {keptNote&&!creating&&<Notice kind="status">{keptNote}</Notice>}
  {selected?<Inspector client={client} issue={selected} team={team} tick={tick} canEdit={!!canEdit} onSaved={i=>{setSelected(i);onChanged()}} onClose={()=>{setSelected(null);onOpen(undefined)}}/>
  :creating?<Sheet label="New issue">
   <form className="issue-composer work-form" onSubmit={create}>
    <div className="top"><h2>A new draft</h2><Button disabled={pending} onClick={closeCreate}>CLOSE</Button></div>
    {newOffer&&<Notice kind="status">You have an unfinished new issue from {new Date(newOffer.updatedAt).toLocaleString()}. <Button tone="primary" onClick={restoreNew}>RESTORE IT</Button> <Button onClick={()=>{setNewOffer(null);void discardNew()}}>START FRESH</Button></Notice>}
    {templates.length>0&&<label>Start from<select value={templateId} onChange={e=>setTemplateId(e.target.value)}><option value="">A blank draft</option>{templates.map(t=><option key={t.id} value={t.id}>{t.name} ({t.type})</option>)}</select></label>}
    {chosen&&<p className="muted" role="note">{templateSummary(chosen)}. Anything you write here wins over the template; it sets no owner, executor, reviewer, points or policy.{chosen.titlePrefix&&!title.trim().toLowerCase().startsWith(chosen.titlePrefix.toLowerCase())?` The title will start with “${chosen.titlePrefix}”.`:''}</p>}
    <label>Title<input autoFocus required maxLength={500} value={title} onChange={e=>setTitle(e.target.value)}/></label>
    <div className="field"><div className="field-label">Context</div><MarkdownEditor label="Context" value={description} onChange={setDescription} client={client} attachments={[]} compactToolbar rows={5}/>{chosen?.body&&!description&&<p className="muted">Leave it empty to start from the template’s description.</p>}</div>
    <p className="muted">Drafts can be incomplete. Open the issue afterwards to assign people, set priority and see what Ready needs.</p>
    <div className="actions"><Button tone="primary" type="submit" busy={pending}>{pending?'SAVING…':'SAVE DRAFT'}</Button><span className="muted">Not saved yet{newDirty?'; files can be attached once it is saved':''}</span>{newKeep.state!=='idle'&&<span className={newKeep.state==='failed'?'keep-failed':'muted'} aria-live="polite" data-testid="keep-new">{keepLine(newKeep)}</span>}</div>
   </form>
  </Sheet>:<>
   <div className="filters issue-toolbar" role="search" aria-label="Search and filter issues">
    <label className="search">Search issues<input ref={searchBox} type="search" value={text} placeholder="Search by title or TI-123…" aria-keyshortcuts="/" onChange={e=>setText(e.target.value)} onKeyDown={e=>{if(e.key==='Escape'&&text){e.preventDefault();setText('')}}}/></label>
    <button className="tool-toggle" aria-expanded={showFilters} aria-controls="issue-filter-options" onClick={()=>setShowFilters(v=>!v)}>Filters{(activeCount(filters)+(milestone?1:0))>0?' · '+(activeCount(filters)+(milestone?1:0)):''}{current?' · '+current.name:''}</button>
    <div className="seg">{(['list','board'] as const).map(v=><button key={v} aria-pressed={view===v} onClick={()=>setView(v)}>{v==='list'?'List':'Board'}</button>)}</div>
   </div>
   <div id="issue-filter-options" className="filter-panel" hidden={!showFilters}><div className="filter-grid">
    <label>Status<select value={filters.status} onChange={e=>setFilter('status',e.target.value as Filters['status'])}><option value="">Any status</option><option value="open">Open (not done or canceled)</option>{STATUSES.map(s=><option key={s} value={s}>{STATUS_LABELS[s]??s}</option>)}</select></label>
    <label>Type<select value={filters.type} onChange={e=>setFilter('type',e.target.value as Filters['type'])}><option value="">Any type</option>{TYPES.map(t=><option key={t} value={t}>{t}</option>)}</select></label>
    <label>Priority<select value={filters.priority} onChange={e=>setFilter('priority',e.target.value as Filters['priority'])}><option value="">Any priority</option>{PRIORITIES.map(p=><option key={p} value={p}>{p}</option>)}</select></label>
    <label>Owner<select value={filters.owner} onChange={e=>setFilter('owner',e.target.value as Filters['owner'])}><option value="">Anyone</option><option value="me">Me</option></select></label>
    <label>Who does it<select value={filters.executor} onChange={e=>setFilter('executor',e.target.value as Filters['executor'])}><option value="">Anyone</option><option value="me">Me</option><option value="human">People</option><option value="agent">Agents</option><option value="none">Nobody yet</option></select></label>
    {scope&&scope.milestones.length>0&&<label>Milestone<select value={milestone} onChange={e=>setMilestone(e.target.value)}><option value="">Any milestone</option>{scope.milestones.map(m=><option key={m.id} value={m.id}>{m.name}</option>)}</select></label>}
   </div>{!scope&&<div className="filters views" role="group" aria-label="Saved views">
    <label>Saved view<select value={viewId} onChange={e=>chooseView(e.target.value)}><option value="">None</option>{views.map(v=><option key={v.id} value={v.id}>{v.name}</option>)}</select></label>
    {canEdit&&naming==null&&<Button onClick={()=>{setNaming(current?.name??'');setViewNote('')}} disabled={!current&&!text.trim()&&activeCount(filters)===0&&!Object.keys(extra).some(k=>k!=='text')}>{current&&changed?'SAVE CHANGES…':'SAVE AS VIEW…'}</Button>}
    {canEdit&&naming!=null&&<form className="actions-inline" onSubmit={e=>{e.preventDefault();void saveView()}}><label>View name<input value={naming} maxLength={80} required onChange={e=>setNaming(e.target.value)}/></label><Button tone="primary" type="submit">SAVE</Button><Button onClick={()=>setNaming(null)}>CANCEL</Button></form>}
    {canEdit&&current&&!deleting&&naming==null&&<Button onClick={()=>setDeleting(true)}>DELETE VIEW…</Button>}
    {deleting&&current&&<span className="actions-inline"><span>Delete the view “{current.name}”? Only the saved search goes; no issue changes.</span><Button tone="danger" onClick={()=>void deleteView()}>DELETE</Button><Button onClick={()=>setDeleting(false)}>KEEP</Button></span>}
   </div>}
   </div>
   {viewNote&&<Notice kind="status">{viewNote}</Notice>}
   {hidden.length>0&&<p className="muted">This view also narrows by {hidden.join(', ')}; that still applies here.</p>}
   {index&&!index.current&&<Notice kind="alert">Text search is not complete: {index.missing} {index.missing===1?'issue is':'issues are'} missing from it, {index.outdated} outdated{index.orphaned?`, ${index.orphaned} left over`:''}. Filters and issue numbers still work. {canEdit?<Button busy={rebuilding} onClick={()=>void rebuild()}>REBUILD SEARCH</Button>:'A person can rebuild it.'}</Notice>}
   <div aria-live="polite" className="summary">{!hello&&!issues.length?'Waiting for the local service…':loading&&!issues.length?'Loading issues…':listFailed&&!issues.length?'The issues could not be loaded (see above).':totalLine(counted,issues.length)}</div>
   {listFailed&&!issues.length?null:!loading&&!issues.length?<Empty title={text||activeCount(filters)||viewId||milestone?'No matching issues.':scope?'Nothing in this project yet.':'A fresh page.'}>{text||activeCount(filters)||viewId||milestone?'Try fewer words, fewer filters, or an exact issue number.':scope?'File a new issue here, or add existing ones.':'Create your first draft. It will stay on this Mac.'}</Empty>
    :view==='list'?<IssueList issues={issues} matches={matches} who={who} onOpen={open} hasMore={more} loading={loading} onMore={loadMore}/>
    :<><Board client={client} issues={issues} team={team} filtered={text.trim()!==''||activeCount(filters)>0||!!viewId||!!milestone} canEdit={!!canEdit} onUpdated={u=>setIssues(l=>applyIssues(l,u))} onRefresh={onChanged} onOpen={open}/>
     {more&&<div className="actions"><Button busy={loading} onClick={loadMore}>LOAD MORE</Button></div>}</>}
  </>}
 </>;
 return scope?<div className="project-issues">{!selected&&<div className="actions">{newButton}{scope.toolbar}{scope.archived&&<span className="muted">This project is archived: restore it to file new work in it.</span>}</div>}{body}</div>
  :<Page eyebrow={`ENGINEERING / ${fixture?'VISUAL FIXTURE':'ISSUES'}`} title="Issues" actions={newButton}>{body}</Page>;
}
