import {useEffect,useState,type FormEvent} from 'react';
import {ISSUE_TYPES,type FieldDef,type FieldType,type Hello,type IssueType,type TiimiClient} from '../../../../packages/client';
import {errorText} from '../../../../packages/ui/format';
import {Badge,Button,Notice,Page,SectionPicker} from '../ui';
import {ReadinessRules} from './ReadinessRules';

export const TYPE_NAMES:Record<FieldType,string>={text:'Text',number:'Number',boolean:'Yes / no',date:'Date',select:'One choice',multi_select:'Several choices',url:'Web address'};
const isChoice=(t:FieldType)=>t==='select'||t==='multi_select';

export function ruleText(d:FieldDef):string{
 const parts:string[]=[];
 if(d.required)parts.push(`Required before Ready${d.required.executorKind==='human'?' when a person executes it':d.required.executorKind==='agent'?' when an agent executes it':''}`);
 parts.push(d.issueTypes.length?`Only on ${d.issueTypes.join(', ')}`:'On every type');
 if(!d.agentEditable)parts.push('Agents cannot change it');
 return parts.join(' · ');
}

function Rules({required,setRequired,executor,setExecutor,types,setTypes,agent,setAgent}:{required:boolean;setRequired:(v:boolean)=>void;executor:string;setExecutor:(v:string)=>void;types:IssueType[];setTypes:(v:IssueType[])=>void;agent:boolean;setAgent:(v:boolean)=>void}){
 return <>
  <label className="check"><input type="checkbox" checked={required} onChange={e=>setRequired(e.target.checked)}/> Required before an issue can be Ready</label>
  {required&&<label>…for work executed by<select value={executor} onChange={e=>setExecutor(e.target.value)}><option value="">anyone</option><option value="human">a person</option><option value="agent">an agent</option></select></label>}
  <fieldset className="plain type-scope"><legend>Applies to</legend><p className="muted">Leave all unchecked for every type.</p>
   <div className="type-chips">{ISSUE_TYPES.map(t=><label key={t} className={types.includes(t)?"check selected":"check"}><input type="checkbox" checked={types.includes(t)} onChange={e=>setTypes(e.target.checked?[...types,t]:types.filter(x=>x!==t))}/> {t}</label>)}</div></fieldset>
  <label className="check"><input type="checkbox" checked={agent} onChange={e=>setAgent(e.target.checked)}/> Agents may change this field</label>
 </>;
}

export function AddField({busy,onSave,onCancel}:{busy:boolean;onSave:(v:{label:string;description:string;type:FieldType;options:string[];required?:{onReady:true;executorKind?:'human'|'agent'};issueTypes:IssueType[];agentEditable:boolean})=>void;onCancel:()=>void}){
 const [label,setLabel]=useState(''),[description,setDescription]=useState(''),[type,setType]=useState<FieldType>('text'),[options,setOptions]=useState(''),[required,setRequired]=useState(false),[executor,setExecutor]=useState(''),[types,setTypes]=useState<IssueType[]>([]),[agent,setAgent]=useState(true);
 function submit(e:FormEvent){e.preventDefault();onSave({label:label.trim(),description:description.trim(),type,options:isChoice(type)?options.split('\n').map(x=>x.trim()).filter(Boolean):[],
  required:required?{onReady:true,...(executor?{executorKind:executor as 'human'|'agent'}:{})}:undefined,issueTypes:types,agentEditable:agent})}
 return <form className="sheet work-form field-composer" onSubmit={submit} aria-label="Add a field">
  <h3>Add a field</h3>
  <p className="muted">Choose the type carefully. It’s fixed once the field is saved.</p>
  <div className="grid2">
   <label>Label<input required maxLength={60} value={label} onChange={e=>setLabel(e.target.value)}/></label>
   <label>Type<select value={type} onChange={e=>setType(e.target.value as FieldType)}>{(Object.keys(TYPE_NAMES) as FieldType[]).map(t=><option key={t} value={t}>{TYPE_NAMES[t]}</option>)}</select></label>
   <label>Description (optional)<input maxLength={500} value={description} onChange={e=>setDescription(e.target.value)}/></label>
   {isChoice(type)&&<label>Choices, one per line<textarea required rows={4} value={options} onChange={e=>setOptions(e.target.value)}/></label>}
  </div>
  <Rules required={required} setRequired={setRequired} executor={executor} setExecutor={setExecutor} types={types} setTypes={setTypes} agent={agent} setAgent={setAgent}/>
  <div className="actions"><Button type="submit" tone="primary" disabled={busy}>ADD FIELD</Button><Button onClick={onCancel}>CANCEL</Button></div>
 </form>;
}

export function FieldCard({d,busy,canManage,onSave,onArchive,onRestore}:{d:FieldDef;busy:boolean;canManage:boolean;onSave:(patch:Record<string,unknown>)=>void;onArchive:()=>void;onRestore:()=>void}){
 const [editing,setEditing]=useState(false),[label,setLabel]=useState(d.label),[description,setDescription]=useState(d.description),[required,setRequired]=useState(!!d.required),[executor,setExecutor]=useState(d.required?.executorKind??''),
  [types,setTypes]=useState<IssueType[]>(d.issueTypes),[agent,setAgent]=useState(d.agentEditable),[renames,setRenames]=useState<Record<string,string>>({}),[added,setAdded]=useState(''),[confirming,setConfirming]=useState(false);
 function open(){setLabel(d.label);setDescription(d.description);setRequired(!!d.required);setExecutor(d.required?.executorKind??'');setTypes(d.issueTypes);setAgent(d.agentEditable);setRenames({});setAdded('');setEditing(true)}
 function submit(e:FormEvent){
  e.preventDefault();const p:Record<string,unknown>={};
  if(label.trim()!==d.label)p.label=label.trim();
  if(description.trim()!==d.description)p.description=description.trim();
  const wasRequired=!!d.required,wasExec=d.required?.executorKind??'';
  if(required&&(!wasRequired||executor!==wasExec))p.required={onReady:true,...(executor?{executorKind:executor}:{})};
  if(!required&&wasRequired)p.clearRequired=true;
  if(JSON.stringify([...types].sort())!==JSON.stringify([...d.issueTypes].sort()))p.issueTypes=types;
  if(agent!==d.agentEditable)p.agentEditable=agent;
  const rn=Object.fromEntries(Object.entries(renames).filter(([id,l])=>l.trim()!==''&&l.trim()!==d.options.find(o=>o.id===id)?.label).map(([id,l])=>[id,l.trim()]));
  if(Object.keys(rn).length)p.renameOptions=rn;
  const add=added.split('\n').map(x=>x.trim()).filter(Boolean);
  if(add.length)p.addOptions=add.map(l=>({label:l}));
  if(!Object.keys(p).length){setEditing(false);return}
  setEditing(false);onSave(p);
 }
 return <article className="sheet" aria-label={d.label}>
  <div className="top"><h3>{d.label}</h3><span><Badge>{TYPE_NAMES[d.type]}</Badge>{d.archived&&<> <Badge tone="note">archived</Badge></>}</span></div>
  {d.description&&<p>{d.description}</p>}
  <p className="muted">{ruleText(d)}</p>
  {isChoice(d.type)&&<p className="muted">Choices: {d.options.map(o=>o.archived?`${o.label} (retired)`:o.label).join(', ')}</p>}
  <p className="muted mono">{d.id}</p>
  {canManage&&(editing
   ?<form className="work-form" onSubmit={submit} aria-label={`Edit ${d.label}`}>
     <div className="grid2"><label>Label<input required maxLength={60} value={label} onChange={e=>setLabel(e.target.value)}/></label><label>Description<input maxLength={500} value={description} onChange={e=>setDescription(e.target.value)}/></label></div>
     {isChoice(d.type)&&<fieldset className="plain"><legend>Choices</legend>
      {d.options.map(o=><div key={o.id} className="choice-editor">
       <input aria-label={`Rename ${o.label}`} value={renames[o.id]??o.label} onChange={e=>setRenames({...renames,[o.id]:e.target.value})}/>
       <Button disabled={busy} onClick={()=>{setEditing(false);onSave(o.archived?{restoreOptions:[o.id]}:{archiveOptions:[o.id]})}}>{o.archived?`RESTORE ${o.label}`:`RETIRE ${o.label}`}</Button></div>)}
      <label>Add choices, one per line<textarea rows={2} value={added} onChange={e=>setAdded(e.target.value)}/></label>
      <p className="muted">A retired choice keeps the values already stored and cannot be picked again.</p></fieldset>}
     <Rules required={required} setRequired={setRequired} executor={executor} setExecutor={setExecutor} types={types} setTypes={setTypes} agent={agent} setAgent={setAgent}/>
     <div className="actions"><Button type="submit" tone="primary" disabled={busy}>SAVE</Button><Button onClick={()=>setEditing(false)}>CANCEL</Button></div>
    </form>
   :<div className="actions">
     {!d.archived&&<Button disabled={busy} onClick={open}>EDIT…</Button>}
     {d.archived?<Button tone="primary" disabled={busy} onClick={onRestore}>RESTORE</Button>
      :confirming?<><span className="muted">Hides the field. Values already entered are kept.</span><Button tone="danger" disabled={busy} onClick={()=>{setConfirming(false);onArchive()}}>CONFIRM ARCHIVE</Button><Button onClick={()=>setConfirming(false)}>CANCEL</Button></>
      :<Button disabled={busy} onClick={()=>setConfirming(true)}>ARCHIVE…</Button>}
    </div>)}
 </article>;
}

export function Fields({client,hello,tick,onChanged}:{client:TiimiClient;hello?:Hello;tick:number;onChanged:()=>void}){
 const [defs,setDefs]=useState<FieldDef[]>([]),[error,setError]=useState(''),[notice,setNotice]=useState(''),[busy,setBusy]=useState(false),[adding,setAdding]=useState(false),[loaded,setLoaded]=useState(false);
 const canManage=hello?.actor.kind==='human';
 useEffect(()=>{if(!hello)return;let alive=true;client.fields().then(l=>{if(alive){setDefs(l.fields);setError('');setLoaded(true)}}).catch(e=>{if(alive)setError(errorText(e))});return()=>{alive=false}},[client,hello,tick]);
 async function act(fn:()=>Promise<unknown>,done:string){setBusy(true);setError('');setNotice('');try{await fn();setNotice(done);onChanged();return true}catch(e){setError(errorText(e));onChanged();return false}finally{setBusy(false)}}
 const id=()=>crypto.randomUUID();
 const [section,setSection]=useState<'Custom fields'|'Readiness rules'>('Custom fields');
 const active=defs.filter(d=>!d.archived),archived=defs.filter(d=>d.archived);
 return <Page eyebrow="ENGINEERING / FIELDS" title="Fields & rules">
  <SectionPicker label="Field settings" sections={['Custom fields','Readiness rules']} current={section} onSelect={setSection}/>
  <div hidden={section!=='Custom fields'}>
  {error&&<Notice kind="alert">{error}</Notice>}
  {notice&&<Notice kind="status">{notice}</Notice>}
  {!canManage&&<Notice>Only a person can define fields. Agents can read them and set their values.</Notice>}
  {loaded&&active.length===0&&!adding&&<p className="muted">No custom fields yet.</p>}
  {canManage&&(adding
   ?<AddField busy={busy} onCancel={()=>setAdding(false)} onSave={v=>{void act(()=>client.createField({operationId:id(),label:v.label,description:v.description||undefined,type:v.type,options:v.options.length?v.options.map(label=>({label})):undefined,required:v.required,issueTypes:v.issueTypes.length?v.issueTypes:undefined,agentEditable:v.agentEditable}),'Field added.').then(saved=>{if(saved)setAdding(false)})}}/>
   :<div className="actions"><Button tone="primary" disabled={busy} onClick={()=>setAdding(true)}>ADD A FIELD…</Button></div>)}
  {active.map(d=><FieldCard key={d.id} d={d} busy={busy} canManage={!!canManage}
   onSave={patch=>act(()=>client.updateField({operationId:id(),id:d.id,expectedRevision:d.revision,...patch} as Parameters<TiimiClient['updateField']>[0]),'Saved.')}
   onArchive={()=>act(()=>client.archiveField({operationId:id(),id:d.id,expectedRevision:d.revision}),'Archived. Values already entered are kept.')}
   onRestore={()=>act(()=>client.restoreField({operationId:id(),id:d.id,expectedRevision:d.revision}),'Restored.')}/>)}
  {archived.length>0&&<><div className="section-title">Archived</div>
   {archived.map(d=><FieldCard key={d.id} d={d} busy={busy} canManage={!!canManage} onSave={()=>{}} onArchive={()=>{}}
    onRestore={()=>act(()=>client.restoreField({operationId:id(),id:d.id,expectedRevision:d.revision}),'Restored.')}/>)}</>}
  </div><div hidden={section!=='Readiness rules'}><ReadinessRules client={client} hello={hello} tick={tick} onChanged={onChanged}/></div>
 </Page>;
}
