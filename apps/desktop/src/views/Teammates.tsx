import {useEffect,useState,type FormEvent,type ReactNode} from 'react';
import type {AgentProfile,DeactivationResult,Harness,Hello,TiimiClient,Teammate,TeammateEvent} from '../../../../packages/client';
import {ago} from '../../../../packages/ui/format';
import {ActorName,Badge,Button,Empty,Notice,Page,Props,Sheet} from '../ui';
import {AgentAccess} from './AgentAccess';

const HARNESSES:Harness[]=['claude-code','codex','gemini','cursor','t3','other'];

/** One line per audit event, in words. Unknown detail shapes degrade to the event kind, never to raw JSON. */
export function describeEvent(e:TeammateEvent):string{
 const d=(e.detail&&typeof e.detail==='object'?e.detail:{}) as Record<string,unknown>;
 const s=(k:string)=>typeof d[k]==='string'?d[k] as string:'';
 switch(e.kind){
  case 'created':return s('name')?`Created as ${s('name')}`:'Created';
  case 'renamed':return `Renamed from “${s('from')}” to “${s('to')}”`;
  case 'role_changed':return `Role changed from “${s('from')||'none'}” to “${s('to')||'none'}”`;
  case 'steward_changed':return 'Steward changed';
  case 'profile_revised':return 'Execution profile revised';
  case 'deactivated':{const n=d['releasedClaims'];return `Deactivated${s('reason')?`: ${s('reason')}`:''}${typeof n==='number'&&n>0?` · released ${n} ${n===1?'claim':'claims'}`:''}`}
  case 'reactivated':return 'Reactivated';
 }
 return e.kind;
}

export function ProfileSummary({profile}:{profile:AgentProfile|null}){
 if(!profile)return <span className="muted">No execution profile</span>;
 return <span>{profile.harness}{profile.model?` · ${profile.model}`:''} <Badge tone="note" title="Declared by a person. Tiimi has not checked that this harness is installed, signed in or launchable.">declared, not verified</Badge></span>;
}

export function TeammateCard({t,steward,selected,onOpen}:{t:Teammate;steward?:string;selected:boolean;onOpen:()=>void}){
 const w=t.openWork;
 return <button className="card" aria-current={selected?'true':undefined} onClick={onOpen}>
  <span className="mono">{t.kind==='agent'?'AGENT':'PERSON'}{t.role?` · ${t.role}`:''}</span>
  <strong><ActorName name={t.name} kind={t.kind} inactive={!t.active}/></strong>
  {t.kind==='agent'&&<span className="muted"><ProfileSummary profile={t.profile}/></span>}
  <div className="meta">
   <span className="muted">{steward?`Steward: ${steward}`:t.kind==='agent'?'No steward':''}</span>
   <span className="muted">{w.executor} executing · {w.reviewer} to review{w.activeClaims?` · ${w.activeClaims} active`:''}</span>
  </div>
  {t.origin==='import'&&<Badge title="This actor came from a legacy tk import, not from a verified teammate action.">imported</Badge>}
 </button>;
}

export function Roster({teammates,selectedId,onOpen}:{teammates:Teammate[];selectedId?:string;onOpen:(id:string)=>void}){
 const names=new Map(teammates.map(t=>[t.id,t.name]));
 const group=(title:string,list:Teammate[])=>list.length?<section key={title}><div className="section-title">{title}</div><div className="cards">{list.map(t=><TeammateCard key={t.id} t={t} steward={t.stewardId?names.get(t.stewardId):undefined} selected={t.id===selectedId} onOpen={()=>onOpen(t.id)}/>)}</div></section>:null;
 const active=teammates.filter(t=>t.active),gone=teammates.filter(t=>!t.active);
 return <>{group('People',active.filter(t=>t.kind==='human'))}{group('Agents',active.filter(t=>t.kind==='agent'))}{group('Deactivated',gone)}</>;
}

export function TeammateDetail({t,steward,profiles,events,canManage,onDeactivate,onReactivate,onClose,busy,access}:{t:Teammate;steward?:string;profiles:AgentProfile[];events:TeammateEvent[];canManage:boolean;busy:boolean;/** The agent's credentials (AgentAccess), for a person. */access?:ReactNode;onDeactivate:(reason:string)=>void;onReactivate:()=>void;onClose:()=>void}){
 const [confirming,setConfirming]=useState(false),[reason,setReason]=useState('');
 return <Sheet label={t.name}>
  <div className="top"><h2><ActorName name={t.name} kind={t.kind} inactive={!t.active}/></h2><Button onClick={onClose}>CLOSE</Button></div>
  <Props items={[['KIND',t.kind==='agent'?'Agent':'Person'],['ROLE',t.role||'—'],['STEWARD',steward??(t.kind==='agent'?'None':'—')],['EXECUTING',t.openWork.executor],['OWNED',t.openWork.owner],['TO REVIEW',t.openWork.reviewer],['ACTIVE CLAIMS',t.openWork.activeClaims]]}/>
  {t.kind==='agent'&&<><div className="section-title">Execution profile</div>
   {t.profile?<Props items={[['HARNESS',t.profile.harness],['PROVIDER',t.profile.provider||'—'],['MODEL',t.profile.model||'—'],['ENVIRONMENT',t.profile.environment||'—'],['AT ONCE',t.profile.maxConcurrent||'no limit'],['POLICIES',t.profile.policies.join(', ')||'—']]}/>:<p className="muted">None declared.</p>}
   <p className="muted">A profile is what a person declared this agent runs as. Tiimi does not check that the harness is installed or signed in, and does not launch it.{profiles.length>1?` ${profiles.length} revisions are kept.`:''}</p></>}
  {access}
  {!t.active&&<Notice kind="status">Deactivated {ago(t.deactivatedAt??'',Date.now())} ago{t.deactivationReason?`: ${t.deactivationReason}`:''}. History is kept; it can act again only if reactivated.</Notice>}
  <div className="section-title">History</div>
  {events.length?<ul className="bullets">{events.map(e=><li key={e.id}>{describeEvent(e)} <span className="muted">· {ago(e.at,Date.now())} ago</span></li>)}</ul>:<p className="muted">No history yet.</p>}
  {canManage&&<div className="actions">
   {t.active?(confirming?<>
     <label className="grow">Why? (kept in the history)<input value={reason} maxLength={500} onChange={e=>setReason(e.target.value)}/></label>
     <Button tone="danger" disabled={busy} onClick={()=>{onDeactivate(reason);setConfirming(false);setReason('')}}>CONFIRM DEACTIVATE</Button><Button onClick={()=>setConfirming(false)}>CANCEL</Button>
    </>:<Button onClick={()=>setConfirming(true)}>DEACTIVATE…</Button>)
    :<Button disabled={busy} onClick={onReactivate}>REACTIVATE</Button>}
  </div>}
  {!canManage&&<p className="muted">Only a person can change teammates.</p>}
 </Sheet>;
}

export function NewAgentForm({humans,onCreate,onCancel,busy}:{humans:Teammate[];busy:boolean;onCreate:(v:{name:string;role:string;stewardId:string;harness:Harness;provider:string;model:string;maxConcurrent:number})=>void;onCancel:()=>void}){
 const [name,setName]=useState(''),[role,setRole]=useState(''),[steward,setSteward]=useState(humans[0]?.id??''),[harness,setHarness]=useState<Harness>('claude-code'),[provider,setProvider]=useState(''),[model,setModel]=useState(''),[max,setMax]=useState(1);
 function submit(e:FormEvent){e.preventDefault();onCreate({name,role,stewardId:steward,harness,provider,model,maxConcurrent:max})}
 return <form className="sheet work-form" aria-label="New agent" onSubmit={submit}>
  <h2>A new agent teammate</h2>
  <div className="grid2">
  <label>Name<input autoFocus required maxLength={80} value={name} onChange={e=>setName(e.target.value)}/></label>
  <label>Role (optional)<input maxLength={80} value={role} onChange={e=>setRole(e.target.value)}/></label>
  <label>Accountable steward<select required value={steward} onChange={e=>setSteward(e.target.value)}>{humans.map(h=><option key={h.id} value={h.id}>{h.name}</option>)}</select></label>
  <label>Harness<select value={harness} onChange={e=>setHarness(e.target.value as Harness)}>{HARNESSES.map(h=><option key={h}>{h}</option>)}</select></label>
  </div>
  <details className="form-options"><summary>Execution defaults</summary><div className="grid2">
  <label>Provider (optional)<input maxLength={40} value={provider} onChange={e=>setProvider(e.target.value)}/></label>
  <label>Model (optional)<input maxLength={100} value={model} onChange={e=>setModel(e.target.value)}/></label>
  <label>Tasks at once (0 = no limit)<input type="number" min={0} max={50} value={max} onChange={e=>setMax(Number(e.target.value))}/></label>
  </div></details>
  <p className="muted">Issue a credential separately to grant this teammate access.</p>
  <div className="actions"><Button tone="primary" type="submit" disabled={busy||!name.trim()||!steward}>CREATE AGENT</Button><Button onClick={onCancel}>CANCEL</Button></div>
 </form>;
}


export function Teammates({client,hello,tick,id,onOpen,onChanged}:{client:TiimiClient;hello?:Hello;tick:number;id?:string;onOpen:(id?:string)=>void;onChanged:()=>void}){
 const [list,setList]=useState<Teammate[]>([]),[error,setError]=useState(''),[loading,setLoading]=useState(true),[busy,setBusy]=useState(false),[adding,setAdding]=useState(false);
 const [profiles,setProfiles]=useState<AgentProfile[]>([]),[events,setEvents]=useState<TeammateEvent[]>([]),[result,setResult]=useState<DeactivationResult|null>(null);
 const canManage=hello?.actor.kind==='human';
 useEffect(()=>{if(!hello)return;let alive=true;client.teammates({includeInactive:true}).then(r=>{if(alive){setList(r);setError('')}}).catch(e=>{if(alive)setError(String(e))}).finally(()=>{if(alive)setLoading(false)});return()=>{alive=false}},[client,hello,tick]);
 useEffect(()=>{if(!id){setProfiles([]);setEvents([]);return}let alive=true;Promise.all([client.profiles(id).catch(()=>[]),client.teammateEvents(id).catch(()=>[])]).then(([p,e])=>{if(alive){setProfiles(p);setEvents(e)}});return()=>{alive=false}},[client,id,tick]);
 const selected=list.find(t=>t.id===id),names=new Map(list.map(t=>[t.id,t.name]));
 async function act<T>(fn:()=>Promise<T>):Promise<T|undefined>{setBusy(true);setError('');try{const r=await fn();onChanged();return r}catch(e){setError(String((e as Error)?.message??e));return undefined}finally{setBusy(false)}}
 return <Page eyebrow="ENGINEERING / TEAMMATES" title="Teammates"
  actions={canManage&&!adding&&<Button tone="primary" disabled={!hello||busy} onClick={()=>{setAdding(true);onOpen(undefined)}}>+ NEW AGENT</Button>}>
  {error&&<Notice kind="alert">{error}</Notice>}
  {result&&<Notice kind="status"><strong>{result.teammate.name} was deactivated.</strong> {result.releasedClaims?`${result.releasedClaims} active ${result.releasedClaims===1?'claim was':'claims were'} released. `:''}{result.needsTotal?<>Work that now needs a new owner, executor or reviewer ({result.needsTotal}):<ul className="bullets">{result.needsAttention.map(a=><li key={a.id}><span className="mono">{a.identifier}</span> {a.title} <span className="muted">({a.roles.join(', ')})</span></li>)}</ul></>:'Nothing was left without an owner.'}</Notice>}
  {adding&&canManage?<NewAgentForm humans={list.filter(t=>t.kind==='human'&&t.active)} busy={busy} onCancel={()=>setAdding(false)} onCreate={async v=>{const t=await act(()=>client.createAgent({operationId:crypto.randomUUID(),name:v.name.trim(),role:v.role.trim()||undefined,stewardId:v.stewardId,profile:{harness:v.harness,provider:v.provider.trim()||undefined,model:v.model.trim()||undefined,maxConcurrent:v.maxConcurrent}}));if(t){setAdding(false);onOpen(t.id)}}}/>
  :selected?<TeammateDetail t={selected} steward={selected.stewardId?names.get(selected.stewardId):undefined} profiles={profiles} events={events} canManage={!!canManage} busy={busy} onClose={()=>onOpen(undefined)}
     access={selected.kind==='agent'&&canManage?<AgentAccess key={selected.id} client={client} agent={selected} tick={tick}/>:undefined}
     onDeactivate={async reason=>{const r=await act(()=>client.deactivate({operationId:crypto.randomUUID(),id:selected.id,reason:reason.trim()||undefined}));if(r)setResult(r)}}
     onReactivate={async()=>{setResult(null);await act(()=>client.reactivate({operationId:crypto.randomUUID(),id:selected.id}))}}/>
  :loading?<p className="muted" aria-live="polite">Loading teammates…</p>:!list.length?<Empty title="Just you so far.">Add an agent teammate to give it work.</Empty>
  :<Roster teammates={list} selectedId={id} onOpen={onOpen}/>}
 </Page>;
}
