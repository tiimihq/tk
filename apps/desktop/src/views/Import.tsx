import {useEffect,useRef,useState} from 'react';
import type {Hello,ImportMapping,ImportPreview,ImportRun,ImportSource,ProjectSummary,Teammate,TiimiClient} from '../../../../packages/client';
import {errorText} from '../../../../packages/ui/format';
import {ACTION_LABEL,hasWork,IMPORT_STATUS_CHOICES,previewLine,runLine,setEntry} from '../../../../packages/ui/import';
import {Badge,Button,Notice,Page,Props,Sheet} from '../ui';

const id=()=>crypto.randomUUID();

function readText(file:File):Promise<string>{
 if(typeof file.text==='function')return file.text();
 return new Promise((resolve,reject)=>{const r=new FileReader();r.onload=()=>resolve(String(r.result));r.onerror=()=>reject(r.error);r.readAsText(file)});
}

export function SourceCard({s,client}:{s:ImportSource;client:TiimiClient}){
 const [copied,setCopied]=useState(false);
 const copy=async()=>{try{await client.copyText(s.command??'');setCopied(true)}catch{setCopied(false)}};
 return <Sheet label={s.name}>
  <div className="top"><h3>{s.name}</h3><Badge tone={s.supported?'sage':'neutral'}>{s.supported?'Can import':'Cannot import yet'}</Badge></div>
  <p>{s.how}</p>
  {s.steps&&s.steps.length>0&&<><div className="eyebrow">HOW TO BRING IT IN</div><ol className="bullets steps">{s.steps.map((t,i)=><li key={i}>{t}</li>)}</ol></>}
  {s.command&&<><pre className="command" aria-label={`${s.name} export command`}>{s.command}</pre><div className="actions"><Button onClick={()=>void copy()}>{copied?'COPIED':'COPY COMMAND'}</Button></div></>}
  <ul className="bullets small">{s.limits.map((l,i)=><li key={i}>{l}</li>)}</ul>
 </Sheet>;
}

export function PreviewView({p,people,onStatus,onPerson}:{p:ImportPreview;people:Teammate[];onStatus:(state:string,to:string)=>void;onPerson:(name:string,to:string)=>void}){
 const humans=people.filter(t=>t.kind==='human'&&t.active);
 return <div>
  <p><strong>{previewLine(p)}</strong></p>
  {p.alreadyApplied&&<Notice kind="status">This exact import was already applied ({p.alreadyApplied.id}). Applying it again changes nothing.</Notice>}
  {p.warnings.map((w,i)=><Notice key={i}>{w}</Notice>)}
  {p.statuses.length>0&&<><h3>Where each state lands</h3>
   <table className="plain-table"><thead><tr><th>State in the source</th><th>Records</th><th>Lands as</th></tr></thead><tbody>
    {p.statuses.map(s=><tr key={s.state}><td>{s.state}</td><td>{s.count}</td><td><select aria-label={`Where ${s.state} lands`} value={s.rule==='your mapping'?s.mapsTo:''} onChange={e=>onStatus(s.state,e.target.value)}>
     {IMPORT_STATUS_CHOICES.map(([v,l])=><option key={v} value={v}>{v===''?`${l} (${s.rule==='your mapping'?'…':s.mapsTo})`:l}</option>)}</select></td></tr>)}
   </tbody></table></>}
  {p.people.length>0&&<><h3>People in the file</h3><p className="muted">Tiimi never creates a person from a name. Map an assignee to a person to make them the owner; otherwise the name is kept in the issue’s record.</p>
   <table className="plain-table"><thead><tr><th>In the source</th><th>Issues</th><th>Owner in Tiimi</th></tr></thead><tbody>
    {p.people.map(x=><tr key={x.name}><td>{x.name}</td><td>{x.count}</td><td>{x.mapped?<span>Mapped</span>:null}<select aria-label={`Owner for ${x.name}`} defaultValue="" onChange={e=>onPerson(x.name,e.target.value)}>
     <option value="">{x.mapped?'Keep my mapping':'No owner'}</option>{humans.map(h=><option key={h.id} value={h.id}>{h.name}</option>)}</select></td></tr>)}
   </tbody></table></>}
  {Object.keys(p.unmapped).length>0&&<><h3>No home in Tiimi</h3><p className="muted">These fields are not lost: every issue keeps the source’s whole record.</p>
   <ul className="bullets small">{Object.entries(p.unmapped).sort(([a],[b])=>a.localeCompare(b)).map(([k,n])=><li key={k}>{k} <span className="muted">({n})</span></li>)}</ul></>}
  {p.skips.length>0&&<><h3>Skipped ({p.skipped})</h3><p className="muted">These cannot be imported whole, so they are not imported at all. Nothing is shortened.</p>
   <ul className="bullets small">{p.skips.slice(0,20).map((s,i)=><li key={i}><span className="mono">{s.sourceId}</span>: {s.reason}</li>)}{p.skips.length>20&&<li className="muted">… and more</li>}</ul></>}
  {p.samples.length>0&&<><h3>The first records</h3>
   <table className="plain-table"><thead><tr><th>What</th><th>Record</th><th>Title</th><th>Lands as</th></tr></thead><tbody>
    {p.samples.slice(0,10).map(d=><tr key={d.sourceId}><td>{ACTION_LABEL[d.action]??d.action}</td><td className="mono">{d.ref}</td><td>{d.title}</td><td>{d.status}, {d.type}, {d.priority}</td></tr>)}
   </tbody></table></>}
 </div>;
}

/** Imports from a file saved from GitHub or Linear: preview first, then apply exactly what was shown. */
export function Import({client,hello,tick,onChanged}:{client:TiimiClient;hello?:Hello;tick:number;onChanged:()=>void}){
 const [sources,setSources]=useState<ImportSource[]>([]),[runs,setRuns]=useState<ImportRun[]>([]),[projects,setProjects]=useState<ProjectSummary[]>([]),[team,setTeam]=useState<Teammate[]>([]);
 const [source,setSource]=useState('github'),[ref,setRef]=useState(''),[mapping,setMapping]=useState<ImportMapping>({});
 const [file,setFile]=useState<{name:string;payload:unknown}|null>(null),[preview,setPreview]=useState<ImportPreview|null>(null),[confirming,setConfirming]=useState(false);
 const [result,setResult]=useState<ImportRun|null>(null),[error,setError]=useState(''),[busy,setBusy]=useState(false);
 const input=useRef<HTMLInputElement>(null);
 const canManage=hello?.actor.kind==='human';
 const load=()=>Promise.all([client.importSources(),client.importRuns(),client.projects(),client.teammates()]).then(([s,r,p,t])=>{setSources(s);setRuns(r);setProjects(p);setTeam(t)});
 useEffect(()=>{if(!hello||!canManage)return;let alive=true;load().then(()=>{if(alive)setError('')}).catch(e=>{if(alive)setError(errorText(e))});return()=>{alive=false}},[client,hello,canManage,tick]);// eslint-disable-line react-hooks/exhaustive-deps
 const supported=sources.filter(s=>s.supported);

 async function doPreview(f:{name:string;payload:unknown}|null,m:ImportMapping,src:string,r:string){
  if(!f)return;
  setBusy(true);setError('');setResult(null);setConfirming(false);
  try{setPreview(await client.previewImport({source:src,payload:f.payload,sourceRef:r.trim()||undefined,mapping:m}))}
  catch(e){setPreview(null);setError(errorText(e))}finally{setBusy(false)}
 }
 async function choose(f:File|undefined){
  if(!f)return;
  setError('');setResult(null);setPreview(null);setMapping({});
  try{
   const text=await readText(f);
   let payload:unknown;
   try{payload=JSON.parse(text)}catch{setFile(null);setError(`${f.name} is not valid JSON. Save the tracker’s answer as a JSON file and choose that.`);return}
   const next={name:f.name,payload};setFile(next);await doPreview(next,{},source,ref);
  }catch(e){setError(errorText(e))}
 }
 function remap(m:ImportMapping){setMapping(m);void doPreview(file,m,source,ref)}
 async function apply(){
  if(!file||!preview)return;
  setBusy(true);setError('');setConfirming(false);
  try{
   const run=await client.applyImport({operationId:id(),source,payload:file.payload,sourceRef:ref.trim()||undefined,mapping,expectedDigest:preview.digest});
   setResult(run);setPreview(null);setFile(null);if(input.current)input.current.value='';
   await load();onChanged();
  }catch(e){setError(errorText(e))}finally{setBusy(false)}
 }
 if(!canManage)return <Page eyebrow="DATA / IMPORT" title="Bring work in."><Notice>Only a person can import work.</Notice></Page>;
 return <Page eyebrow="DATA / IMPORT" title="Bring work in." lede="Import issues from GitHub or Linear from a file you saved. Tiimi reads the file; it never connects to the tracker and never changes it. You see exactly what would happen before anything is written, and repeating an import never duplicates.">
  {error&&<Notice kind="alert">{error}</Notice>}
  {result&&<Notice kind="status">Imported ({result.id}): {runLine(result)}{result.warnings.map((w,i)=><span key={i}><br/>Note: {w}</span>)}</Notice>}
  <div className="section-title">Where from</div>
  {sources.map(s=><SourceCard key={s.id} s={s} client={client}/>)}
  <div className="section-title">Import a file</div>
  <Sheet label="Import a file">
   <div className="grid2">
    <label>Tracker<select value={source} disabled={busy} onChange={e=>{setSource(e.target.value);setPreview(null);setFile(null);setMapping({});if(input.current)input.current.value=''}}>{supported.map(s=><option key={s.id} value={s.id}>{s.name}</option>)}</select></label>
    {source==='github'&&<label>Repository (only if the records do not name it)<input placeholder="owner/name" value={ref} disabled={busy} onChange={e=>setRef(e.target.value)}/></label>}
    <label>Put every imported issue in a project (optional)<select value={mapping.projectId??''} disabled={busy} onChange={e=>{const m={...mapping};if(e.target.value)m.projectId=e.target.value;else delete m.projectId;remap(m)}}>
     <option value="">No project</option>{projects.filter(p=>!p.archivedAt).map(p=><option key={p.id} value={p.id}>{p.name}</option>)}</select></label>
   </div>
   <label>File<input ref={input} type="file" accept=".json,application/json" disabled={busy} onChange={e=>void choose(e.target.files?.[0])}/></label>
   {preview&&<>
    <PreviewView p={preview} people={team}
     onStatus={(state,to)=>remap(setEntry(mapping,'statuses',state,to))}
     onPerson={(name,to)=>remap(setEntry(mapping,'identities',name,to))}/>
    <div className="actions">
     {confirming
      ?<><span className="muted">This writes {preview.create} new and {preview.update} changed {preview.create+preview.update===1?'issue':'issues'} in Tiimi. It does not touch {source==='github'?'GitHub':'Linear'}.</span><Button tone="primary" disabled={busy} onClick={()=>void apply()}>CONFIRM IMPORT</Button><Button onClick={()=>setConfirming(false)}>CANCEL</Button></>
      :<Button tone="primary" disabled={busy||!hasWork(preview)} title={hasWork(preview)?undefined:'There is nothing to import'} onClick={()=>setConfirming(true)}>IMPORT…</Button>}
     <Button disabled={busy} onClick={()=>{setPreview(null);setFile(null);setMapping({});if(input.current)input.current.value=''}}>DISCARD</Button>
    </div></>}
  </Sheet>
  {runs.length>0&&<><div className="section-title">Past imports</div>
   {runs.map(r=><Sheet key={r.id} label={`Import ${r.id}`}>
    <div className="top"><h3>{r.source==='github'?'GitHub':r.source==='linear'?'Linear':r.source}{r.sourceRef?` · ${r.sourceRef}`:''}</h3><Badge tone={r.state==='completed'?'sage':r.state==='failed'?'rose':'note'}>{r.state==='completed'?'Done':r.state==='failed'?'Stopped: repeat it to resume':'Running'}</Badge></div>
    <Props items={[['WHEN',r.startedAt.slice(0,16).replace('T',' ')],['RESULT',runLine(r)],['PROGRESS',`${r.done} of ${r.total-r.skipped>0?r.total-r.skipped:r.total} records`]]}/>
    {r.error&&<Notice kind="alert">{r.error}</Notice>}
    {r.warnings.length>0&&<ul className="bullets small">{r.warnings.slice(0,5).map((w,i)=><li key={i}>{w}</li>)}</ul>}
   </Sheet>)}</>}
 </Page>;
}
