import {useRef,useState} from 'react';
import type {Attachment,Teammate,TiimiClient} from '../../../../packages/client';
import {ago,errorText} from '../../../../packages/ui/format';
import {Badge,Button,Notice} from '../ui';
import {downloadAttachment,fileBase64} from './Markdown';

export const sizeText=(n:number)=>n<1024?`${n} B`:n<1024*1024?`${(n/1024).toFixed(n<10240?1:0)} KB`:`${(n/1024/1024).toFixed(1)} MB`;

/**
 * An issue's files. Each is checked by its content when attached and kept with its checksum. Detaching takes a file
 * off the issue but keeps it, because a brief already given to a run may refer to it.
 */
export function Attachments({client,issueId,list,team,canEdit,canAttach,onChanged,onInsert}:{client:TiimiClient;issueId:string;list:Attachment[];team:Teammate[];canEdit:boolean;canAttach:boolean;onChanged:()=>void;onInsert?:(a:Attachment)=>void}){
 const [busy,setBusy]=useState(''),[error,setError]=useState(''),[detaching,setDetaching]=useState<Attachment|null>(null),[reason,setReason]=useState('');
 const file=useRef<HTMLInputElement>(null);
 const name=(id:string)=>team.find(t=>t.id===id)?.name??id;
 async function add(files:File[]){
  setError('');
  for(const f of files){
   setBusy(f.name);
   try{await client.addAttachment({operationId:crypto.randomUUID(),issueId,name:f.name,data:await fileBase64(f)})}catch(e){setError(`${f.name}: ${errorText(e)}`)}
  }
  setBusy('');if(file.current)file.current.value='';onChanged();
 }
 async function detach(){
  if(!detaching)return;
  setBusy(detaching.id);setError('');
  try{await client.detachAttachment({operationId:crypto.randomUUID(),id:detaching.id,reason:reason.trim()||undefined});setDetaching(null);setReason('');onChanged()}
  catch(e){setError(errorText(e))}finally{setBusy('')}
 }
 return <section className="attachments" aria-label="Files">
  <div className="top"><h3>Files</h3>{canAttach&&<><Button busy={!!busy&&!detaching} onClick={()=>file.current?.click()}>{busy&&!detaching?`ATTACHING ${busy}…`:'ATTACH FILES'}</Button>
   <input ref={file} type="file" hidden multiple aria-label="Choose files to attach to this issue" onChange={e=>void add([...(e.target.files??[])])}/></>}</div>
  {error&&<Notice kind="alert">{error}</Notice>}
  {list.length===0?<p className="muted">No files. Images, PDFs, text, Markdown, CSV, JSON and ZIP files up to 10 MB can be attached; each is checked by what it contains.</p>
   :<ul className="plain-list">{list.map(a=><li key={a.id} className="attachment-row" role="group" aria-label={a.name}>
    <span className="grow"><strong>{a.name}</strong> <span className="muted">{a.mime} · {sizeText(a.size)} · added by {name(a.addedBy)} {ago(a.addedAt,Date.now())} ago</span></span>
    <Badge title={`SHA-256 ${a.sha256}`}>{a.sha256.slice(0,8)}</Badge>
    <Button onClick={()=>void downloadAttachment(client,a.id).catch(e=>setError(errorText(e)))}>DOWNLOAD</Button>
    {onInsert&&canEdit&&<Button onClick={()=>onInsert(a)}>INSERT</Button>}
    {canEdit&&<Button disabled={!!busy} onClick={()=>{setDetaching(a);setReason('')}}>DETACH…</Button>}
   </li>)}</ul>}
  {detaching&&<Notice kind="status">Detach {detaching.name}? It leaves this issue but is kept, because a brief already given to a run may refer to it.
   <label>Why (optional)<input value={reason} maxLength={500} onChange={e=>setReason(e.target.value)}/></label>
   <div className="actions"><Button tone="danger" busy={busy===detaching.id} onClick={()=>void detach()}>DETACH</Button><Button onClick={()=>setDetaching(null)}>KEEP IT</Button></div></Notice>}
 </section>;
}
