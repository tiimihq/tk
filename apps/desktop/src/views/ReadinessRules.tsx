import {useEffect,useState,type FormEvent} from 'react';
import type {FieldDef,Hello,ProjectSummary,Rule,RuleImpact,RulePreset,TiimiClient} from '../../../../packages/client';
import {ISSUE_TYPES} from '../../../../packages/client';
import {errorText} from '../../../../packages/ui/format';
import {draftOfRule,emptyRuleDraft,createRuleInput,impactLine,RULE_EXECUTORS,RULE_PRIORITIES,RULE_TARGETS,RULE_WORK,ruleSentence,targetLabel,toggle,updateRuleInput,whenText,type RuleDraft} from '../../../../packages/ui/rules';
import {Badge,Button,Notice,Sheet} from '../ui';

const id=()=>crypto.randomUUID();

function Group({legend,children}:{legend:string;children:React.ReactNode}){
 return <fieldset className="plain"><legend>{legend}</legend><div className="type-chips">{children}</div></fieldset>;
}

export function RuleForm({initial,fields,projects,busy,saveLabel,onSave,onCancel}:{initial:RuleDraft;fields:FieldDef[];projects:ProjectSummary[];busy:boolean;saveLabel:string;onSave:(d:RuleDraft)=>void;onCancel:()=>void}){
 const [d,setD]=useState(initial);
 const set=<K extends keyof RuleDraft>(k:K,v:RuleDraft[K])=>setD(x=>({...x,[k]:v}));
 const when=(k:keyof RuleDraft['when'],v:string,on:boolean)=>setD(x=>({...x,when:{...x.when,[k]:toggle(x.when[k],v,on)}}));
 const active=fields.filter(f=>!f.archived);
 const names:Record<string,string>=Object.fromEntries(projects.map(p=>[p.id,p.name]));
 function submit(e:FormEvent){e.preventDefault();onSave(d)}
 return <form className="sheet work-form" onSubmit={submit} aria-label="Rule">
  <h3>{saveLabel==='ADD RULE'?'New readiness rule':'Edit readiness rule'}</h3>
  <div className="grid2"><label>Name<input autoFocus required maxLength={80} value={d.name} onChange={e=>set('name',e.target.value)}/></label>
  <label>What it is for (optional)<input maxLength={500} value={d.description} onChange={e=>set('description',e.target.value)}/></label>
  </div>
  <details className="form-options" open={Object.values(initial.when).some(v=>v.length>0)||undefined}><summary>When it applies</summary>
  <p className="muted">Select any matching value within each group. Empty groups include all executable work.</p>
  <div className="grid2">
   <Group legend="Issue type">{ISSUE_TYPES.map(t=><label key={t} className={d.when.issueTypes.includes(t)?"check selected":"check"}><input type="checkbox" checked={d.when.issueTypes.includes(t)} onChange={e=>when('issueTypes',t,e.target.checked)}/> {t}</label>)}</Group>
   <Group legend="Executed by">{RULE_EXECUTORS.map(([v,l])=><label key={v} className={d.when.executorKinds.includes(v)?"check selected":"check"}><input type="checkbox" checked={d.when.executorKinds.includes(v)} onChange={e=>when('executorKinds',v,e.target.checked)}/> {l}</label>)}</Group>
   <Group legend="Kind of work">{RULE_WORK.map(([v,l])=><label key={v} className={d.when.workKinds.includes(v)?"check selected":"check"}><input type="checkbox" checked={d.when.workKinds.includes(v)} onChange={e=>when('workKinds',v,e.target.checked)}/> {l}</label>)}</Group>
   <Group legend="Priority">{RULE_PRIORITIES.map(p=><label key={p} className={d.when.priorities.includes(p)?"check selected":"check"}><input type="checkbox" checked={d.when.priorities.includes(p)} onChange={e=>when('priorities',p,e.target.checked)}/> {p}</label>)}</Group>
  </div>
  {projects.length>0&&<Group legend="Project">{projects.filter(p=>!p.archivedAt).map(p=><label key={p.id} className={d.when.projectIds.includes(p.id)?"check selected":"check"}><input type="checkbox" checked={d.when.projectIds.includes(p.id)} onChange={e=>when('projectIds',p.id,e.target.checked)}/> {p.name}</label>)}</Group>}
  </details>
  <h3>What must be filled in</h3>
  <Group legend="Built-in fields">{RULE_TARGETS.map(t=><label key={t.id} className={d.requires.includes(t.id)?"check selected":"check"}><input type="checkbox" checked={d.requires.includes(t.id)} onChange={e=>set('requires',toggle(d.requires,t.id,e.target.checked))}/> {t.label}</label>)}</Group>
  {active.length>0&&<Group legend="Custom fields">{active.map(f=>{const t='customFields.'+f.id;return <label key={f.id} className={d.requires.includes(t)?"check selected":"check"}><input type="checkbox" checked={d.requires.includes(t)} onChange={e=>set('requires',toggle(d.requires,t,e.target.checked))}/> {f.label}</label>})}</Group>}
  <label>A note shown with the requirement (optional)<input maxLength={200} value={d.message} onChange={e=>set('message',e.target.value)}/></label>
  <p className="muted" aria-live="polite">{d.requires.length?ruleSentence(d,fields,names):'Choose at least one field.'}</p>
  <div className="actions"><Button type="submit" tone="primary" disabled={busy||!d.name.trim()||d.requires.length===0}>{saveLabel}</Button><Button onClick={onCancel}>CANCEL</Button></div>
 </form>;
}

export function RuleCard({r,fields,names,busy,canManage,onEdit,onArchive,onRestore}:{r:Rule;fields:FieldDef[];names:Record<string,string>;busy:boolean;canManage:boolean;onEdit:()=>void;onArchive:()=>void;onRestore:()=>void}){
 const [confirming,setConfirming]=useState(false);
 return <Sheet label={r.name}>
  <div className="top"><h3>{r.name}</h3><div className="actions-inline">{r.adoptedFrom&&<Badge>From a template</Badge>}{r.stale.length>0&&<Badge tone="note">Needs attention</Badge>}{r.archived&&<Badge>Archived</Badge>}</div></div>
  {r.description&&<p className="muted">{r.description}</p>}
  <p>{ruleSentence(r,fields,names)}</p>
  {r.message&&<p className="muted">Shown with it: “{r.message}”</p>}
  {r.stale.length>0&&<Notice kind="alert">This rule asks for {r.stale.map(t=>targetLabel(t,fields)).join(', ')}, which no longer exists or is archived, so that part is ignored. Edit the rule to remove it.</Notice>}
  {canManage&&<div className="actions">
   {r.archived?<Button disabled={busy} onClick={onRestore}>RESTORE</Button>:<>
    <Button disabled={busy} onClick={onEdit}>EDIT</Button>
    {confirming?<><span className="muted">Work stops being held to it; its history is kept.</span><Button tone="danger" disabled={busy} onClick={()=>{setConfirming(false);onArchive()}}>CONFIRM ARCHIVE</Button><Button onClick={()=>setConfirming(false)}>CANCEL</Button></>
     :<Button disabled={busy} onClick={()=>setConfirming(true)}>ARCHIVE…</Button>}</>}
  </div>}
 </Sheet>;
}

export function PresetRow({p,busy,taken,onAdopt}:{p:RulePreset;busy:boolean;taken:boolean;onAdopt:()=>void}){
 return <div className="theme-row" role="group" aria-label={p.name}>
  <div className="grow"><h3>{p.name}</h3><p className="muted">{p.description}</p><p className="muted">Why: {p.why}</p><p className="muted">Applies to {whenText(p.when)}.</p></div>
  <div className="actions-inline">{taken?<Badge>In use</Badge>:<Button disabled={busy} onClick={onAdopt}>ADD THIS RULE</Button>}</div>
 </div>;
}

/** Readiness rules and their templates, on the Fields page. A person edits; anyone can read. */
export function ReadinessRules({client,hello,tick,onChanged}:{client:TiimiClient;hello?:Hello;tick:number;onChanged:()=>void}){
 const [rules,setRules]=useState<Rule[]>([]),[presets,setPresets]=useState<RulePreset[]>([]),[fields,setFields]=useState<FieldDef[]>([]),[projects,setProjects]=useState<ProjectSummary[]>([]);
 const [error,setError]=useState(''),[notice,setNotice]=useState(''),[impact,setImpact]=useState<RuleImpact|null>(null),[busy,setBusy]=useState(false),[loaded,setLoaded]=useState(false);
 const [mode,setMode]=useState<'none'|'new'|string>('none'),[showArchived,setShowArchived]=useState(false);
 const canManage=hello?.actor.kind==='human';
 const load=()=>Promise.all([client.rules({includeArchived:true}),client.fields(),canManage?client.projects():Promise.resolve([] as ProjectSummary[]),canManage?client.rulePresets():Promise.resolve([] as RulePreset[])]).then(([r,f,p,pr])=>{setRules(r);setFields(f.fields);setProjects(p);setPresets(pr);setLoaded(true)});
 useEffect(()=>{if(!hello)return;let alive=true;load().then(()=>{if(alive)setError('')}).catch(e=>{if(alive)setError(errorText(e))});return()=>{alive=false}},[client,hello,tick,canManage]);// eslint-disable-line react-hooks/exhaustive-deps
 async function act(fn:()=>Promise<{impact:RuleImpact}|unknown>,done:string){
  setBusy(true);setError('');setNotice('');setImpact(null);
  try{const r=await fn();setNotice(done);const im=(r as {impact?:RuleImpact})?.impact;if(im)setImpact(im);await load();setMode('none');onChanged()}
  catch(e){setError(errorText(e))}finally{setBusy(false)}
 }
 const names:Record<string,string>=Object.fromEntries(projects.map(p=>[p.id,p.name]));
 const active=rules.filter(r=>!r.archived),archived=rules.filter(r=>r.archived);
 const takenPresets=new Set(active.filter(r=>r.adoptedFrom).map(r=>r.adoptedFrom!.id));
 const editing=mode!=='none'&&mode!=='new'?rules.find(r=>r.id===mode):undefined;
 return <>
  <div className="section-title">Readiness rules</div>
  <p className="muted">Choose which additional fields a task needs before it can move to Ready.</p>
  {error&&<Notice kind="alert">{error}</Notice>}
  {notice&&<Notice kind="status">{notice}{impact&&<> {impactLine(impact)}</>}</Notice>}
  {!canManage&&<Notice>Only a person can define rules. Agents can read them.</Notice>}
  {loaded&&active.length===0&&mode==='none'&&<p className="muted">No readiness rules yet.</p>}
  {active.map(r=>mode===r.id&&editing
   ?<RuleForm key={r.id} initial={draftOfRule(r)} fields={fields} projects={projects} busy={busy} saveLabel="SAVE" onCancel={()=>setMode('none')}
     onSave={d=>{const u=updateRuleInput(r,d,id());if(!u){setMode('none');setNotice('Nothing changed.');return}void act(()=>client.updateRule(u),'Saved.')}}/>
   :<RuleCard key={r.id} r={r} fields={fields} names={names} busy={busy} canManage={!!canManage} onEdit={()=>setMode(r.id)}
     onArchive={()=>act(()=>client.archiveRule({operationId:id(),id:r.id,expectedRevision:r.revision}),'Archived.')} onRestore={()=>{}}/>)}
  {canManage&&(mode==='new'
   ?<RuleForm initial={emptyRuleDraft()} fields={fields} projects={projects} busy={busy} saveLabel="ADD RULE" onCancel={()=>setMode('none')} onSave={d=>void act(()=>client.createRule(createRuleInput(d,id())),'Rule added.')}/>
   :<div className="actions"><Button tone="primary" disabled={busy} onClick={()=>setMode('new')}>ADD A RULE…</Button></div>)}
  {canManage&&presets.length>0&&<><div className="section-title">Start from a template</div>
   <p className="muted">A template adds an ordinary rule that you can then edit. Changing a template later never changes a rule you already added.</p>
   {presets.map(p=><PresetRow key={p.id} p={p} busy={busy} taken={takenPresets.has(p.id)} onAdopt={()=>act(()=>client.adoptRule({operationId:id(),presetId:p.id}),`Added “${p.name}”.`)}/>)}</>}
  {archived.length>0&&<><div className="actions"><Button onClick={()=>setShowArchived(v=>!v)}>{showArchived?'HIDE':'SHOW'} ARCHIVED RULES ({archived.length})</Button></div>
   {showArchived&&archived.map(r=><RuleCard key={r.id} r={r} fields={fields} names={names} busy={busy} canManage={!!canManage} onEdit={()=>{}} onArchive={()=>{}}
    onRestore={()=>act(()=>client.restoreRule({operationId:id(),id:r.id,expectedRevision:r.revision}),'Restored.')}/>)}</>}
 </>;
}
