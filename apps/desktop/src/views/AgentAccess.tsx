import {useEffect,useRef,useState,type FormEvent} from 'react';
import type {AgentCredential,IssuedCredential,Scope,Teammate,TiimiClient} from '../../../../packages/client';
import {ago,errorText} from '../../../../packages/ui/format';
import {Badge,Button,Notice} from '../ui';

/**
 * An agent's access (B023/B024): the credentials it acts with, issued and revoked by a person. A credential's secret is
 * shown once, when it is issued, with what an AI tool needs to connect; Tiimi keeps only its hash, so it can never be
 * shown again. The page does not store it anywhere and forgets it when the person leaves.
 */

export const SCOPES:{id:Scope;label:string;why:string}[]=[
 {id:'issues:read',label:'Read issues',why:'Search and read issues, projects and the schema.'},
 {id:'issues:create',label:'File issues',why:'File what it finds; its reports arrive in Triage.'},
 {id:'issues:update',label:'Edit issues',why:'Change fields, link work and fold in its own duplicates.'},
 {id:'issues:transition',label:'Move status',why:'Move work between Draft, Triage and Ready (Ready still has to pass readiness).'},
 {id:'work:claim',label:'Claim and run work',why:'Claim Ready work, record its runs and submit them for review.'},
 {id:'teammates:read',label:'See teammates',why:'Read the roster, to pick reviewers and owners.'},
];
// The service's defaults when none are named (domain.DefaultAgentScopes).
const DEFAULT_SCOPES:Scope[]=['issues:read','issues:create','issues:update','work:claim'];
const EXPIRY=[30,90,180,365] as const;

/** The MCP configuration an AI tool needs, in the common mcpServers form (Claude Code, Codex and others read it). */
export function mcpConfig(secret:string,dir:string):string{
 return JSON.stringify({mcpServers:{tiimi:{command:'tk',args:['tiimi','mcp',dir],env:{TIIMI_CREDENTIAL:secret}}}},null,2);
}

export function AgentAccess({client,agent,tick}:{client:TiimiClient;agent:Teammate;tick:number}){
 const [list,setList]=useState<AgentCredential[]|null>(null),[error,setError]=useState(''),[busy,setBusy]=useState(''),[dir,setDir]=useState('');
 // The secret lives only in this state: gone when the person dismisses it or leaves (the parent keys this by agent).
 const [issuing,setIssuing]=useState(false),[issued,setIssued]=useState<IssuedCredential|null>(null),[revoking,setRevoking]=useState<AgentCredential|null>(null);
 const [refresh,setRefresh]=useState(0);
 useEffect(()=>{let alive=true;client.credentials(agent.id).then(c=>{if(alive)setList(c)}).catch(e=>{if(alive)setError(errorText(e))});return()=>{alive=false}},[client,agent.id,tick,refresh]);
 useEffect(()=>{let alive=true;client.workspaces().then(s=>{if(alive)setDir(s.current?.dir??'')}).catch(()=>{});return()=>{alive=false}},[client]);
 const live=(list??[]).filter(c=>c.status==='active');
 async function issue(label:string,scopes:Scope[],days:number){
  setBusy('issue');setError('');
  try{setIssued(await client.issueCredential({id:agent.id,label,scopes,expiresInDays:days}));setIssuing(false);setRefresh(n=>n+1)}
  catch(e){setError(errorText(e))}finally{setBusy('')}
 }
 async function revoke(c:AgentCredential,reason:string){
  setBusy('revoke');setError('');
  try{await client.revokeCredential({operationId:crypto.randomUUID(),credentialId:c.id,reason:reason||undefined});setRevoking(null);setRefresh(n=>n+1)}
  catch(e){setError(errorText(e))}finally{setBusy('')}
 }
 return <section className="agent-access" aria-labelledby="access-title">
  <div className="top"><div className="section-title" id="access-title">Access</div>
   {agent.active&&!issuing&&!issued&&<Button tone="primary" disabled={!!busy||live.length>=5} title={live.length>=5?'Five live credentials at most; revoke one first':undefined} onClick={()=>setIssuing(true)}>ISSUE A CREDENTIAL…</Button>}</div>
  <p className="muted">An agent acts in this workspace only with a credential a person issued, and only within its scopes. The secret is shown once.</p>
  {!agent.active&&<p className="muted">This agent is deactivated, so it cannot be given a credential; its old ones no longer work.</p>}
  {error&&<Notice kind="alert">{error}</Notice>}
  {issued&&<IssuedSecret issued={issued} dir={dir} client={client} onDone={()=>setIssued(null)}/>}
  {issuing&&<IssueForm busy={busy==='issue'} onCancel={()=>setIssuing(false)} onSubmit={(l,s,d)=>void issue(l,s,d)}/>}
  {list===null?<p className="muted">Loading credentials…</p>:!list.length?<p className="muted">No credentials yet: this agent cannot act until one is issued.</p>:
   <table className="plain-table credentials-table"><thead><tr><th>Label</th><th>Scopes</th><th>State</th><th><span className="sr-only">Actions</span></th></tr></thead><tbody>
    {list.map(c=><tr key={c.id}>
     <td><strong>{c.label}</strong><div className="mono muted">{c.prefix}…</div></td>
     <td>{c.scopes.map(s=>SCOPES.find(x=>x.id===s)?.label??s).join(', ')}</td>
     <td>{c.status==='active'?<><Badge tone="sage">active</Badge><div className="muted">{c.lastUsedAt?`used ${ago(c.lastUsedAt,Date.now())} ago`:'not used yet'} · <span className="when">expires {c.expiresAt.slice(0,10)}</span></div></>
      :c.status==='revoked'?<><Badge tone="rose">revoked</Badge><div className="muted">{c.revokedAt?`${ago(c.revokedAt,Date.now())} ago`:''}{c.revokeReason?`: ${c.revokeReason}`:''}</div></>
      :<><Badge>expired</Badge><div className="muted">{c.expiresAt.slice(0,10)}</div></>}</td>
     <td>{c.status==='active'&&(revoking?.id===c.id
      ?<RevokeForm busy={busy==='revoke'} onCancel={()=>setRevoking(null)} onSubmit={r=>void revoke(c,r)}/>
      :<Button tone="danger" disabled={!!busy} onClick={()=>setRevoking(c)}>REVOKE…</Button>)}</td>
    </tr>)}
   </tbody></table>}
 </section>;
}

function IssueForm({busy,onCancel,onSubmit}:{busy:boolean;onCancel:()=>void;onSubmit:(label:string,scopes:Scope[],days:number)=>void}){
 const [label,setLabel]=useState(''),[scopes,setScopes]=useState<Scope[]>(DEFAULT_SCOPES),[days,setDays]=useState(90);
 const sent=useRef(false);
 const toggle=(s:Scope)=>setScopes(l=>l.includes(s)?l.filter(x=>x!==s):[...l,s]);
 // Issuing is not a repeatable request, so a double click must not issue twice.
 const submit=(e:FormEvent)=>{e.preventDefault();if(sent.current||!label.trim()||!scopes.length)return;sent.current=true;onSubmit(label.trim(),scopes,days)};
 useEffect(()=>{if(!busy)sent.current=false},[busy]);
 return <form className="sheet issue-credential" onSubmit={submit}>
  <label>Label<input autoFocus required maxLength={80} value={label} onChange={e=>setLabel(e.target.value)} placeholder="For example: Claude Code on this Mac"/></label>
  <fieldset className="scopes"><legend>What it may do</legend>
   {SCOPES.map(s=><label key={s.id} className="check"><input type="checkbox" checked={scopes.includes(s.id)} onChange={()=>toggle(s.id)}/> <span><strong>{s.label}</strong> <span className="muted">{s.why}</span></span></label>)}
  </fieldset>
  {!scopes.length&&<p className="field-problem" role="alert">Choose at least one.</p>}
  <label>Expires after<select value={days} onChange={e=>setDays(Number(e.target.value))}>{EXPIRY.map(d=><option key={d} value={d}>{d} days</option>)}</select></label>
  <p className="muted">Accepting or returning work, credentials, secrets, exports and backups stay with people whatever is chosen.</p>
  <div className="actions"><Button tone="primary" type="submit" busy={busy} disabled={!label.trim()||!scopes.length}>ISSUE</Button><Button onClick={onCancel}>CANCEL</Button></div>
 </form>;
}

function IssuedSecret({issued,dir,client,onDone}:{issued:IssuedCredential;dir:string;client:TiimiClient;onDone:()=>void}){
 const [copied,setCopied]=useState(''),config=mcpConfig(issued.secret,dir||'<workspace folder>');
 const copy=async(what:string,text:string)=>{try{await client.copyText(text);setCopied(what)}catch{setCopied('')}};
 return <div className="issued-secret" role="region" aria-label="New credential">
  <Notice kind="status"><strong>Copy it now: this is the only time the secret is shown.</strong> Tiimi keeps only a fingerprint of it.</Notice>
  <label>Secret for “{issued.credential.label}”<input readOnly className="mono" value={issued.secret} onFocus={e=>e.currentTarget.select()}/></label>
  <div className="actions"><Button tone="primary" onClick={()=>void copy('secret',issued.secret)}>{copied==='secret'?'COPIED':'COPY THE SECRET'}</Button></div>
  <div className="section-title">Connect an AI tool</div>
  <p className="muted">Add this to the tool’s MCP configuration (Claude Code, Codex and others read this form). It runs <span className="mono">tk tiimi mcp</span> for this workspace as this agent.</p>
  <pre className="md-code config-snippet" aria-label="MCP configuration">{config}</pre>
  <div className="actions"><Button onClick={()=>void copy('config',config)}>{copied==='config'?'COPIED':'COPY THE CONFIGURATION'}</Button><Button onClick={onDone}>DONE, HIDE IT</Button></div>
 </div>;
}

function RevokeForm({busy,onCancel,onSubmit}:{busy:boolean;onCancel:()=>void;onSubmit:(reason:string)=>void}){
 const [reason,setReason]=useState('');
 return <form className="revoke-form" onSubmit={e=>{e.preventDefault();onSubmit(reason.trim())}}>
  <label>Why? (optional, kept)<input autoFocus maxLength={500} value={reason} onChange={e=>setReason(e.target.value)}/></label>
  <div className="actions"><Button tone="danger" type="submit" busy={busy}>REVOKE NOW</Button><Button onClick={onCancel}>CANCEL</Button></div>
  <p className="muted">Anything using it stops working at once.</p>
 </form>;
}
