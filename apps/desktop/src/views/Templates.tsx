import {useEffect,useState,type FormEvent} from 'react';
import {ISSUE_TYPES,PRIORITIES,type FieldDef,type Hello,type IssueType,type Priority,type ProjectSummary,type Template,type TemplateEvent,type TiimiClient} from '../../../../packages/client';
import {ago,errorProblems} from '../../../../packages/ui/format';
import {createInput,draftOf,emptyDraft,eventText,templateSummary,updateInput,type TemplateDraft} from '../../../../packages/ui/templates';
import {Badge,Button,Notice,Page} from '../ui';
import {CustomFieldInputs} from './CustomFields';

/** One form for defining and editing a template. It has no place to put an owner, executor, reviewer, points, policy or budget: a template cannot give those. */
export function TemplateForm({initial,defs,projects,busy,onSave,onCancel}:{initial?:Template;defs:FieldDef[];projects:ProjectSummary[];busy:boolean;onSave:(d:TemplateDraft)=>void;onCancel:()=>void}){
 const [d,setD]=useState<TemplateDraft>(()=>initial?draftOf(initial):emptyDraft());
 const set=<K extends keyof TemplateDraft>(k:K,v:TemplateDraft[K])=>setD(x=>({...x,[k]:v}));
 const submit=(e:FormEvent)=>{e.preventDefault();onSave(d)};
 const open=projects.filter(p=>!p.archivedAt||p.id===d.projectId);
 return <form className="sheet work-form" onSubmit={submit} aria-label={initial?`Edit ${initial.name}`:'Add a template'}>
  <h3>{initial?'Edit the template':'Add a template'}</h3>
  <div className="grid2">
   <label>Name<input autoFocus required maxLength={80} value={d.name} onChange={e=>set('name',e.target.value)}/></label>
   <label>Issue type<select value={d.type} onChange={e=>set('type',e.target.value as IssueType)}>{ISSUE_TYPES.map(t=><option key={t} value={t}>{t}</option>)}</select></label>
   <label>What it is for (optional)<input maxLength={500} value={d.description} onChange={e=>set('description',e.target.value)}/></label>
  </div>
  <details className="form-options"><summary>Issue defaults</summary><div className="grid2">
   <label>Title starts with (optional)<input maxLength={100} placeholder="Bug:" value={d.titlePrefix} onChange={e=>set('titlePrefix',e.target.value)}/></label>
   <label>Priority<select value={d.priority} onChange={e=>set('priority',e.target.value as Priority|'')}><option value="">Not set</option>{PRIORITIES.filter(p=>p!=='unprioritized').map(p=><option key={p} value={p}>{p}</option>)}</select></label>
   <label>Project<select value={d.projectId} onChange={e=>set('projectId',e.target.value)}><option value="">No project</option>{open.map(p=><option key={p.id} value={p.id}>{p.name}{p.archivedAt?' (archived)':''}</option>)}</select></label>
  </div>
  </details>
  <label>Description to start from<textarea rows={3} maxLength={20000} value={d.body} onChange={e=>set('body',e.target.value)}/></label>
  <details className="form-options"><summary>Acceptance, context &amp; validation</summary>
  <label>Acceptance criteria, one per line<textarea rows={3} value={d.acceptance} onChange={e=>set('acceptance',e.target.value)}/></label>
  <label>Context<textarea rows={3} value={d.context} onChange={e=>set('context',e.target.value)}/></label>
  <label>Validation plan<textarea rows={2} value={d.validationPlan} onChange={e=>set('validationPlan',e.target.value)}/></label>
  </details>
  <CustomFieldInputs defs={defs} issueType={d.type} values={d.custom} latest={null} conflict={false} needed={new Set()} onChange={(id,v)=>setD(x=>{const c={...x.custom};if(v===undefined)delete c[id];else c[id]=v;return {...x,custom:c}})}/>
  <div className="actions"><Button type="submit" tone="primary" disabled={busy}>{initial?'SAVE TEMPLATE':'ADD TEMPLATE'}</Button><Button onClick={onCancel}>CANCEL</Button></div>
 </form>;
}

function History({client,id,tick,names}:{client:TiimiClient;id:string;tick:number;names:Map<string,string>}){
 const [ev,setEv]=useState<TemplateEvent[]|null>(null);
 useEffect(()=>{let alive=true;client.templateEvents(id).then(e=>{if(alive)setEv(e)}).catch(()=>{if(alive)setEv([])});return()=>{alive=false}},[client,id,tick]);
 if(!ev)return <p className="muted">Loading…</p>;
 const now=Date.now();
 return <ul className="bullets">{ev.map(e=><li key={e.id}>{eventText(e)} · revision {e.revision} · {names.get(e.byId)??'Someone'}, {ago(e.at,now)} ago</li>)}</ul>;
}

export function TemplateCard({t,defs,projects,names,client,tick,canManage,busy,onSave,onArchive,onRestore}:{t:Template;defs:FieldDef[];projects:ProjectSummary[];names:Map<string,string>;client:TiimiClient;tick:number;canManage:boolean;busy:boolean;onSave:(t:Template,d:TemplateDraft)=>void;onArchive:()=>void;onRestore:()=>void}){
 const [editing,setEditing]=useState(false),[history,setHistory]=useState(false);
 const project=projects.find(p=>p.id===t.projectId);
 return <article className="sheet" aria-label={t.name}>
  <div className="top"><h3>{t.name}</h3><span><Badge>{t.type}</Badge>{t.archived&&<> <Badge tone="note">archived</Badge></>}</span></div>
  {t.description&&<p>{t.description}</p>}
  <p className="muted">{templateSummary(t,project?.name)}</p>
  {t.archived&&<p className="muted">An archived template cannot start new issues. Issues already made from it are unchanged.</p>}
  {editing
   ?<TemplateForm initial={t} defs={defs} projects={projects} busy={busy} onCancel={()=>setEditing(false)} onSave={d=>{setEditing(false);onSave(t,d)}}/>
   :<div className="actions">
     {canManage&&!t.archived&&<Button disabled={busy} onClick={()=>setEditing(true)}>EDIT…</Button>}
     {canManage&&(t.archived?<Button tone="primary" disabled={busy} onClick={onRestore}>RESTORE</Button>:<Button disabled={busy} onClick={onArchive}>ARCHIVE</Button>)}
     <Button onClick={()=>setHistory(h=>!h)}>{history?'HIDE HISTORY':'HISTORY'}</Button>
    </div>}
  {history&&<History client={client} id={t.id} tick={tick} names={names}/>}
 </article>;
}

export function Templates({client,hello,tick,onChanged}:{client:TiimiClient;hello?:Hello;tick:number;onChanged:()=>void}){
 const [list,setList]=useState<Template[]>([]),[defs,setDefs]=useState<FieldDef[]>([]),[projects,setProjects]=useState<ProjectSummary[]>([]),[names,setNames]=useState<Map<string,string>>(new Map()),
  [errors,setErrors]=useState<string[]>([]),[notice,setNotice]=useState(''),[busy,setBusy]=useState(false),[adding,setAdding]=useState(false),[loaded,setLoaded]=useState(false),[showArchived,setShowArchived]=useState(false),[refresh,setRefresh]=useState(0);
 const canManage=hello?.actor.kind==='human';
 useEffect(()=>{
  if(!hello)return;let alive=true;
  client.templates({includeArchived:true}).then(l=>{if(alive){setList(l);setErrors([]);setLoaded(true)}}).catch(e=>{if(alive){setErrors(errorProblems(e));setLoaded(true)}});
  client.fields().then(f=>{if(alive)setDefs(f.fields)}).catch(()=>{});
  client.projects({includeArchived:true}).then(p=>{if(alive)setProjects(p)}).catch(()=>{});
  client.teammates({includeInactive:true}).then(t=>{if(alive)setNames(new Map(t.map(x=>[x.id,x.name])))}).catch(()=>{});
  return()=>{alive=false};
 },[client,hello,tick,refresh]);
 async function act(fn:()=>Promise<unknown>,done:string){setBusy(true);setErrors([]);setNotice('');try{await fn();setNotice(done);setRefresh(n=>n+1);onChanged()}catch(e){setErrors(errorProblems(e))}finally{setBusy(false)}}
 const id=()=>crypto.randomUUID();
 const active=list.filter(t=>!t.archived),archived=list.filter(t=>t.archived);
 const card=(t:Template)=><TemplateCard key={t.id} t={t} defs={defs} projects={projects} names={names} client={client} tick={tick+refresh} canManage={!!canManage} busy={busy}
  onSave={(x,d)=>{const input=updateInput(x,d,id());if(!input){setNotice('Nothing changed.');return}void act(()=>client.updateTemplate(input as unknown as Parameters<TiimiClient['updateTemplate']>[0]),'Saved.')}}
  onArchive={()=>act(()=>client.archiveTemplate({operationId:id(),id:t.id,expectedRevision:t.revision}),'Archived. Issues already made from it are unchanged.')}
  onRestore={()=>act(()=>client.restoreTemplate({operationId:id(),id:t.id,expectedRevision:t.revision}),'Restored.')}/>;
 return <Page eyebrow="ENGINEERING / TEMPLATES" title="Issue templates" lede="Each new issue gets its own copy of the template.">
  {errors.length>0&&<Notice kind="alert">{errors.length===1?errors[0]:<ul className="bullets">{errors.map((m,n)=><li key={n}>{m}</li>)}</ul>}</Notice>}
  {notice&&<Notice kind="status">{notice}</Notice>}
  {!canManage&&<Notice>Only a person can define templates. Agents can read them and start issues from them.</Notice>}
  {loaded&&active.length===0&&!adding&&<p className="muted">No templates yet.</p>}
  {canManage&&(adding
   ?<TemplateForm defs={defs} projects={projects} busy={busy} onCancel={()=>setAdding(false)} onSave={d=>{void act(async()=>{await client.createTemplate(createInput(d,id()) as Parameters<TiimiClient['createTemplate']>[0]);setAdding(false)},'Template added.')}}/>
   :<div className="actions"><Button tone="primary" disabled={busy} onClick={()=>setAdding(true)}>ADD A TEMPLATE…</Button></div>)}
  {!adding&&active.map(card)}
  {archived.length>0&&<label className="check"><input type="checkbox" checked={showArchived} onChange={e=>setShowArchived(e.target.checked)}/> Show {archived.length} archived</label>}
  {showArchived&&archived.map(card)}
 </Page>;
}
