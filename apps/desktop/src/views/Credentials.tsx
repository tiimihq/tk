import {useEffect,useState,type FormEvent} from 'react';
import type {Hello,SecretService,ServiceSecret,TiimiClient} from '../../../../packages/client';
import {ago,errorText} from '../../../../packages/ui/format';
import {Badge,Button,Notice,Sheet} from '../ui';

export const SERVICES:{id:SecretService;name:string}[]=[{id:'github',name:'GitHub'},{id:'linear',name:'Linear'},{id:'t3-code',name:'T3 Code'},{id:'other',name:'Other'}];
const serviceName=(id:string)=>SERVICES.find(s=>s.id===id)?.name??id;

export function secretLook(s:ServiceSecret):{label:string;tone:'sage'|'rose'|'note'}{
 switch(s.status){
  case 'stored':return {label:'Stored',tone:'sage'};
  case 'missing':return {label:'Missing: reconnect',tone:'rose'};
  default:return {label:'Cannot reach the store',tone:'note'};
 }
}

/** A secret field. It is cleared the moment the form is submitted, whether or not the save works. */
function SecretInput({value,onChange,label}:{value:string;onChange:(v:string)=>void;label:string}){
 return <label>{label}<input type="password" autoComplete="off" autoCorrect="off" spellCheck={false} required value={value} onChange={e=>onChange(e.target.value)}/></label>;
}

export function AddCredential({busy,onSave,onCancel}:{busy:boolean;onSave:(v:{service:SecretService;label:string;declaredScopes:string[];secret:string})=>void;onCancel:()=>void}){
 const [service,setService]=useState<SecretService>('github'),[label,setLabel]=useState(''),[scopes,setScopes]=useState(''),[secret,setSecret]=useState('');
 function submit(e:FormEvent){e.preventDefault();const v={service,label:label.trim(),declaredScopes:scopes.split(',').map(x=>x.trim()).filter(Boolean),secret};setSecret('');onSave(v)}
 return <form className="sheet work-form" onSubmit={submit} aria-label="Add a credential">
  <h3>Add a credential</h3>
  <p className="muted">The secret goes straight into your Mac’s Keychain. Tiimi’s database, backups and exports never hold it, and no agent can read it.</p>
  <div className="grid2">
   <label>Service<select value={service} onChange={e=>setService(e.target.value as SecretService)}>{SERVICES.map(s=><option key={s.id} value={s.id}>{s.name}</option>)}</select></label>
   <label>Label (so you can tell them apart)<input required maxLength={80} value={label} onChange={e=>setLabel(e.target.value)}/></label>
   <label>What it allows, in your words (optional, comma separated)<input value={scopes} onChange={e=>setScopes(e.target.value)}/></label>
   <SecretInput label="Secret" value={secret} onChange={setSecret}/>
  </div>
  <div className="actions"><Button type="submit" tone="primary" disabled={busy}>STORE IN KEYCHAIN</Button><Button onClick={onCancel}>CANCEL</Button></div>
 </form>;
}

export function CredentialRow({s,now,canManage,busy,onReplace,onRemove}:{s:ServiceSecret;now:number;canManage:boolean;busy:boolean;onReplace:(secret:string)=>void;onRemove:()=>void}){
 const look=secretLook(s),[replacing,setReplacing]=useState(false),[value,setValue]=useState(''),[confirming,setConfirming]=useState(false);
 function submit(e:FormEvent){e.preventDefault();const v=value;setValue('');setReplacing(false);onReplace(v)}
 return <article className="sheet" aria-label={`${serviceName(s.service)} ${s.label}`}>
  <div className="top"><h3>{serviceName(s.service)} · {s.label}</h3><Badge tone={look.tone}>{look.label}</Badge></div>
  <p className="muted">{s.detail}</p>
  <p className="muted">Allows (as you described it, not checked): {s.declaredScopes.length?s.declaredScopes.join(', '):'nothing stated'} · added {ago(s.createdAt,now)} ago{s.replacedAt?` · replaced ${ago(s.replacedAt,now)} ago`:''}</p>
  {canManage&&(replacing
   ?<form className="work-form" onSubmit={submit} aria-label="Replace the secret"><SecretInput label="New secret" value={value} onChange={setValue}/><div className="actions"><Button type="submit" tone="primary" disabled={busy}>STORE NEW SECRET</Button><Button onClick={()=>{setValue('');setReplacing(false)}}>CANCEL</Button></div></form>
   :<div className="actions">
    <Button tone={s.status==='missing'?'primary':'plain'} disabled={busy} onClick={()=>setReplacing(true)}>{s.status==='missing'?'RECONNECT…':'REPLACE SECRET…'}</Button>
    {confirming?<><span className="muted">This deletes the secret from your Keychain.</span><Button tone="danger" disabled={busy} onClick={()=>{setConfirming(false);onRemove()}}>CONFIRM REMOVE</Button><Button onClick={()=>setConfirming(false)}>CANCEL</Button></>
     :<Button disabled={busy} onClick={()=>setConfirming(true)}>REMOVE…</Button>}
   </div>)}
 </article>;
}

export function Credentials({client,hello,tick,onChanged}:{client:TiimiClient;hello?:Hello;tick:number;onChanged:()=>void}){
 const [list,setList]=useState<ServiceSecret[]>([]),[error,setError]=useState(''),[notice,setNotice]=useState(''),[busy,setBusy]=useState(false),[adding,setAdding]=useState(false),[now,setNow]=useState(Date.now());
 const canManage=hello?.actor.kind==='human';
 useEffect(()=>{const t=setInterval(()=>setNow(Date.now()),30000);return()=>clearInterval(t)},[]);
 useEffect(()=>{if(!hello||!canManage)return;let alive=true;client.secrets().then(l=>{if(alive){setList(l);setError('')}}).catch(e=>{if(alive)setError(errorText(e))});return()=>{alive=false}},[client,hello,canManage,tick]);
 async function act(fn:()=>Promise<unknown>,done:string){setBusy(true);setError('');setNotice('');try{await fn();setNotice(done);onChanged()}catch(e){setError(errorText(e));onChanged()}finally{setBusy(false)}}
 const id=()=>crypto.randomUUID();
 if(!canManage)return null;
 return <>
  <div className="section-title">Credentials</div>
  <p className="muted">Secrets for outside services, kept in your Mac’s Keychain. “Stored” means the Keychain has it; Tiimi has not checked that the service still accepts it, and no connector uses these yet, so nothing here is a working integration.</p>
  {error&&<Notice kind="alert">{error}</Notice>}
  {notice&&<Notice kind="status">{notice}</Notice>}
  {list.length===0&&!adding&&<p className="muted">No credentials stored.</p>}
  {adding
   ?<AddCredential busy={busy} onCancel={()=>setAdding(false)} onSave={v=>{void act(async()=>{await client.addSecret({operationId:id(),...v});setAdding(false)},'Stored in the Keychain.')}}/>
   :<div className="actions"><Button tone="primary" disabled={busy} onClick={()=>setAdding(true)}>ADD A CREDENTIAL…</Button></div>}
  {!adding&&list.map(s=><CredentialRow key={s.id} s={s} now={now} canManage busy={busy}
   onReplace={secret=>act(()=>client.replaceSecret({operationId:id(),id:s.id,secret}),'Stored the new secret in the Keychain.')}
   onRemove={()=>act(()=>client.removeSecret({operationId:id(),id:s.id}),'Removed. The secret was deleted from the Keychain.')}/>)}
 </>;
}
