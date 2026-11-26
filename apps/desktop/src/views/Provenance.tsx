import {useEffect,useState} from 'react';
import type {Issue,IssueProvenance,Teammate,TiimiClient} from '../../../../packages/client';
import {ago} from '../../../../packages/ui/format';
import {ActorName} from '../ui';
import {zoneNote} from './Backlog';

/** Where an issue came from, and what became of it if it was merged. Shows nothing for an issue made the plain way. */
export function Provenance({client,issue,team,tick}:{client:TiimiClient;issue:Issue;team:Teammate[];tick:number}){
 const [p,setP]=useState<IssueProvenance|null>(null);
 useEffect(()=>{let alive=true;client.provenance(issue.id).then(v=>{if(alive)setP(v)}).catch(()=>{if(alive)setP(null)});return()=>{alive=false}},[client,issue.id,issue.revision,tick]);
 if(!p||(!p.filedVia&&!p.mergedInto&&!p.duplicates.length&&!p.template&&!p.external&&!p.decisions?.length))return null;
 const who=(id:string)=>team.find(t=>t.id===id);
 const filer=who(p.creatorId);
 return <section aria-label="Where this came from" data-testid="provenance">
  <div className="section-title">Where it came from</div>
  {p.filedVia&&<p>Filed by <ActorName name={filer?.name??'Someone'} kind={filer?.kind??p.creatorKind}/>{p.filedVia==='agent'?' on its own':''}
   {p.sourceIssue?<> while working on <span className="mono">{p.sourceIssue}</span></>:null}{p.sourceAttemptId?<> in run <span className="mono" title={p.sourceAttemptId}>{p.sourceAttemptId.slice(0,8)}</span></>:p.filedVia==='agent'?<span className="muted"> · no source run recorded</span>:null}.</p>}
  {p.template&&<p>Started from the template <strong>{p.template.templateName}</strong> (revision {p.template.templateRevision}), {ago(p.template.at,Date.now())} ago. <span className="muted">It has not stayed linked: this issue keeps its own values.</span></p>}
  {p.external&&<div data-testid="external-origin"><p>Imported from <strong>{p.external.source==='github'?'GitHub':p.external.source==='linear'?'Linear':p.external.source}</strong> as <span className="mono">{p.external.ref}</span>, {ago(p.external.importedAt,Date.now())} ago. <span className="muted">It was a one-way copy: nothing here changes the source, and the source is never read again unless you import again.</span></p>
   <p className="muted">At the source it was “{p.external.externalStatus}”{p.external.startedAtSource?' (started there; imported as Triage, not In progress)':''}.{p.external.assignees.length>0&&<> Assigned there to {p.external.assignees.join(', ')}.</>}{p.external.url&&<> <span className="mono">{p.external.url}</span></>}</p>
   {p.external.diverged&&<p role="alert">The source changed after this issue was edited here. Tiimi’s copy was kept; the source’s newer version is kept in the import record.</p>}
   {p.external.unmapped.length>0&&<p className="muted">Kept in the import record, not in Tiimi’s fields: {p.external.unmapped.join(', ')}.</p>}</div>}
  {p.mergedInto&&<p>Merged into <span className="mono">{p.mergedInto.intoIdentifier}</span> as a duplicate by <ActorName name={who(p.mergedInto.byId)?.name??'Someone'} kind={who(p.mergedInto.byId)?.kind??'human'}/> {ago(p.mergedInto.at,Date.now())} ago. <span className="muted">Reason: {p.mergedInto.reason}</span></p>}
  {(p.decisions??[]).map((d,n)=><p key={n} data-testid="decision">{d.kind==='declined'?<>Declined by </>:d.kind==='deferred'?<>Deferred until <strong>{d.until}</strong>{zoneNote(d.timezone)} by </>:<>Brought back to Triage by </>}<ActorName name={who(d.byId)?.name??'Someone'} kind={who(d.byId)?.kind??'human'}/> {ago(d.at,Date.now())} ago.{d.reason&&<span className="muted"> {d.kind==='declined'?'Reason':'Note'}: {d.reason}</span>}</p>)}
  {p.duplicates.length>0&&<p>{p.duplicates.length===1?'One duplicate was':`${p.duplicates.length} duplicates were`} merged into this issue: <span className="mono">{p.duplicates.join(', ')}</span>.</p>}
 </section>;
}
