import {useEffect,useState} from 'react';
import type {Issue,Teammate,TiimiClient} from '../../../../packages/client';
import {errorText,hrefFor} from '../../../../packages/ui/format';
import {Button,Notice} from '../ui';
import {STATUS_LABELS} from './labels';

const STATUSES=['draft','triage','ready','in_progress','in_review','done','canceled'] as const;

/**
 * Where a project's work stands, from the issues themselves: how many are in each status, who the open work is
 * assigned to, and what is being worked on now. Every figure is a count the service gives for this project.
 */
export function WorkBreakdown({client,projectId,team,tick}:{client:TiimiClient;projectId:string;team:Teammate[];tick:number}){
 const [counts,setCounts]=useState<Record<string,number>|null>(null),[who,setWho]=useState<Record<string,number>|null>(null),[now,setNow]=useState<Issue[]>([]),[failed,setFailed]=useState(false);
 useEffect(()=>{
  let alive=true;setFailed(false);
  const total=(q:Record<string,unknown>)=>client.search({text:'',projectId,limit:1,offset:0,...q}).then(r=>r.total??r.issues.length);
  Promise.all([
   Promise.all(STATUSES.map(s=>total({status:s}).then(n=>[s,n] as const))),
   Promise.all((['human','agent','none'] as const).map(k=>total({executorKind:k,open:true}).then(n=>[k,n] as const))),
   client.search({text:'',projectId,status:'in_progress',sort:'rank',limit:6,offset:0}),
  ]).then(([s,w,p])=>{if(!alive)return;setCounts(Object.fromEntries(s));setWho(Object.fromEntries(w));setNow(p.issues)}).catch(()=>{if(alive)setFailed(true)});
  return()=>{alive=false};
 },[client,projectId,tick]);
 if(failed)return <Notice kind="alert">The project’s figures could not be loaded.</Notice>;
 if(!counts||!who)return <p className="muted" role="status">Loading…</p>;
 const name=(id:string|null)=>id?team.find(t=>t.id===id)?.name??'Someone':'Nobody yet';
 return <>
  <ul className="status-counts" aria-label="Issues by status">{STATUSES.map(s=><li key={s}><span className="muted">{STATUS_LABELS[s]??s}</span> <strong>{counts[s]}</strong></li>)}</ul>
  <p className="muted">Open work is assigned to: <strong>{who.human}</strong> {who.human===1?'person':'people'} · <strong>{who.agent}</strong> {who.agent===1?'agent':'agents'} · <strong>{who.none}</strong> nobody yet.</p>
  {now.length>0&&<><div className="eyebrow">IN PROGRESS NOW</div>
   <ul className="bullets">{now.map(i=><li key={i.id}><a href={hrefFor({name:'issues',id:i.id})}>{i.identifier}</a> {i.title} <span className="muted">· {name(i.executorId)}</span></li>)}</ul></>}
 </>;
}

/** Finds open issues that are not in this project yet and links the ones a person ticks. */
export function AddExisting({client,projectId,projectNames,onAdded,onClose}:{client:TiimiClient;projectId:string;projectNames:Record<string,string>;onAdded:()=>void;onClose:()=>void}){
 const [text,setText]=useState(''),[found,setFound]=useState<Issue[]>([]),[picked,setPicked]=useState<Set<string>>(new Set()),[busy,setBusy]=useState(false),[error,setError]=useState(''),[done,setDone]=useState(''),[failures,setFailures]=useState<string[]>([]);
 useEffect(()=>{
  let alive=true;
  const t=setTimeout(()=>client.search({text,open:true,sort:'rank',limit:30,offset:0}).then(r=>{if(alive)setFound(r.issues.filter(i=>i.projectId!==projectId))}).catch(e=>{if(alive)setError(errorText(e))}),text?200:0);
  return()=>{alive=false;clearTimeout(t)};
 },[client,text,projectId,done]);
 const toggle=(id:string)=>setPicked(p=>{const n=new Set(p);if(n.has(id))n.delete(id);else n.add(id);return n});
 async function add(){
  setBusy(true);setError('');setDone('');setFailures([]);
  const bad:string[]=[];let ok=0;
  for(const i of found.filter(x=>picked.has(x.id))){
   try{await client.update({operationId:crypto.randomUUID(),id:i.id,expectedRevision:i.revision,projectId});ok++}catch(e){bad.push(`${i.identifier}: ${errorText(e)}`)}
  }
  setPicked(new Set());setFailures(bad);setDone(ok>0?`Added ${ok} ${ok===1?'issue':'issues'} to this project.`:'');setBusy(false);
  if(ok>0)onAdded();
 }
 return <section className="sheet work-form" aria-label="Add existing issues">
  <div className="top"><h3>Add existing issues</h3><Button onClick={onClose}>CLOSE</Button></div>
  <p className="muted">Open issues that are not in this project. An issue that is in another project moves here and loses its milestone there.</p>
  <label className="search">Find issues<input type="search" value={text} placeholder="Search by title or TI-123…" onChange={e=>setText(e.target.value)}/></label>
  {error&&<Notice kind="alert">{error}</Notice>}
  {done&&<Notice kind="status">{done}</Notice>}
  {failures.length>0&&<Notice kind="alert">Not added:<ul className="bullets small">{failures.map((f,i)=><li key={i}>{f}</li>)}</ul></Notice>}
  {found.length===0?<p className="muted">No other open issues match.</p>
   :<ul className="plain-list" aria-label="Issues that can be added">{found.map(i=><li key={i.id}><label className="check"><input type="checkbox" checked={picked.has(i.id)} onChange={()=>toggle(i.id)}/><span><span className="mono">{i.identifier}</span> {i.title}{i.projectId&&<span className="muted"> · now in {projectNames[i.projectId]??'another project'}</span>}</span></label></li>)}</ul>}
  <div className="actions"><Button tone="primary" busy={busy} disabled={busy||picked.size===0} onClick={()=>void add()}>{picked.size===0?'ADD TO THIS PROJECT':`ADD ${picked.size} TO THIS PROJECT`}</Button></div>
 </section>;
}
