import {useEffect,useRef,useState} from 'react';
import type {EvidenceItem,Hello,Submission,SubmissionDetail,TiimiClient,Teammate} from '../../../../packages/client';
import {ago,errorCode,errorText} from '../../../../packages/ui/format';
import {ActorName,Badge,Button,Empty,Notice,Page,Props,Sheet} from '../ui';
import {UsagePanel} from './UsagePanel';
import {STATUS_LABELS} from './labels';

export function EvidenceRow({item}:{item:EvidenceItem}){
 const e=item.evidence,failed=e.kind==='check'&&e.result==='fail';
 return <div className={`evidence${failed?' fail':''}`}>
  <strong>{e.label}</strong> <Badge tone={failed?'rose':e.result==='pass'?'sage':'neutral'}>{e.kind}{e.result?` · ${e.result}`:''}</Badge>
  {e.command&&<div className="mono">$ {e.command}</div>}
  {e.output&&<pre>{e.output}</pre>}
  {e.kind==='commit'&&<div className="mono">{[e.repository,e.branch,e.sha?.slice(0,12)].filter(Boolean).join(' · ')}</div>}
  {(e.kind==='link'||e.kind==='artifact')&&<div className="mono">{e.url||e.path}{e.sha256?` · sha256 ${e.sha256.slice(0,12)}…`:''}</div>}
  {e.text&&<p>{e.text}</p>}
 </div>;
}

export function Inbox({items,names,selectedId,onOpen,now}:{items:Submission[];names:Map<string,string>;selectedId?:string;onOpen:(id:string)=>void;now:number}){
 return <div className="list">{items.map(s=><button key={s.id} className="row" aria-current={s.id===selectedId?'true':undefined} onClick={()=>onOpen(s.id)}>
  <span className="mono">{s.issueIdentifier}</span>
  <span className="grow"><strong>{s.issueTitle}</strong><br/><span className="muted">{names.get(s.submittedBy)??'Someone'} · attempt {s.number} · {s.state==='pending'?`waiting ${ago(s.submittedAt,now)}`:`${s.state} ${s.decidedAt?ago(s.decidedAt,now)+' ago':''}`}</span></span>
  {s.priority!=='unprioritized'&&<Badge>{s.priority}</Badge>}
  {s.failedChecks>0&&<Badge tone="rose">{s.failedChecks} failed {s.failedChecks===1?'check':'checks'}</Badge>}
  {s.briefStale&&<Badge tone="note">brief changed</Badge>}
  <Badge>{s.evidenceCount} evidence</Badge>
 </button>)}</div>;
}

export function SubmissionView({detail,names,canDecide,busy,error,onAccept,onReturn,onReopen,onReload,onClose,client,tick,now}:{detail:SubmissionDetail;names:Map<string,string>;canDecide:boolean;busy:boolean;error:string;onAccept:(note:string)=>void;onReturn:(reason:string)=>void;/** Reopen accepted work with a reason (its reviewer, or its owner when there is no reviewer). */onReopen?:(reason:string)=>void;onReload:()=>void;onClose:()=>void;client:TiimiClient;tick:number;now:number}){
 const s=detail.submission,i=detail.issue,pending=s.state==='pending';
 const [note,setNote]=useState(''),[reason,setReason]=useState(''),[returning,setReturning]=useState(false),[reopening,setReopening]=useState(false),[why,setWhy]=useState('');
 return <Sheet label={`Review ${s.issueIdentifier}`}>
  <div className="top"><h2>{s.issueIdentifier} · {s.issueTitle}</h2><Button onClick={onClose}>CLOSE</Button></div>
  <Props items={[['STATE',<Badge tone={pending?'blue':s.state==='accepted'?'sage':'neutral'}>{s.state}</Badge>],['SUBMITTED BY',<ActorName name={names.get(s.submittedBy)??'Someone'} kind="agent"/>],['ATTEMPT',s.number],['WAITING',pending?ago(s.submittedAt,now):'—'],['OWNER',i.ownerId?names.get(i.ownerId)??'Someone':'Unassigned'],['REVIEWER',i.reviewerId?names.get(i.reviewerId)??'Someone':'Owner reviews']]}/>
  {s.briefStale&&<Notice kind="alert"><strong>The brief changed after this was submitted.</strong> {detail.briefChanged.length?`Changed: ${detail.briefChanged.join(', ')}. `:''}An approval would judge the work against something that no longer holds, so accepting is disabled. Return it, or have it resubmitted.</Notice>}
  {s.summary&&<><div className="section-title">What the worker says it did</div><p style={{whiteSpace:'pre-wrap'}}>{s.summary}</p></>}
  <div className="section-title">Judged against</div>
  {i.description&&<p style={{whiteSpace:'pre-wrap'}}>{i.description}</p>}
  {i.acceptance.length>0&&<><strong>Acceptance</strong><ul className="bullets">{i.acceptance.map((a,n)=><li key={n}>{a}</li>)}</ul></>}
  {i.validationPlan&&<p><strong>How it should be validated:</strong> {i.validationPlan}</p>}
  <div className="section-title">Evidence</div>
  <p className="muted">This is what the worker reported. Tiimi has not run the checks, fetched the commit or opened the links.</p>
  {detail.evidence.length?detail.evidence.map(e=><EvidenceRow key={e.id} item={e}/>):<p className="muted">None submitted.</p>}
  {detail.handoff&&<><div className="section-title">Handoff</div><Props items={[['DONE',detail.handoff.done||'—'],['NEXT',detail.handoff.next||'—']]}/>
   {detail.handoff.failedApproaches.length>0&&<><strong>Tried and failed</strong><ul className="bullets">{detail.handoff.failedApproaches.map((a,n)=><li key={n}>{a}</li>)}</ul></>}
   {detail.handoff.questions.length>0&&<><strong>Open questions</strong><ul className="bullets">{detail.handoff.questions.map((a,n)=><li key={n}>{a}</li>)}</ul></>}</>}
  <UsagePanel client={client} issue={i} tick={tick}/>
  {error&&<Notice kind="alert">{error} {error.includes('different version')&&<Button onClick={onReload}>READ IT AGAIN</Button>}</Notice>}
  {!pending&&s.decisionReason&&<Notice kind="status">{s.state==='accepted'?'Accepted':'Decision'}: {s.decisionReason}</Notice>}
  {pending&&canDecide&&<div className="actions">
   {returning?<><label className="grow">What needs to change?<textarea className="compact" value={reason} maxLength={2000} onChange={e=>setReason(e.target.value)}/></label>
     <Button tone="danger" disabled={busy||!reason.trim()} onClick={()=>onReturn(reason)}>RETURN WORK</Button><Button onClick={()=>setReturning(false)}>CANCEL</Button></>
    :<><label className="grow">Note (optional)<input value={note} maxLength={2000} onChange={e=>setNote(e.target.value)}/></label>
     <Button tone="primary" disabled={busy||s.briefStale} onClick={()=>onAccept(note)}>ACCEPT</Button><Button disabled={busy} onClick={()=>setReturning(true)}>RETURN…</Button></>}
  </div>}
  {pending&&!canDecide&&<p className="muted">Only a person can accept or return work.</p>}
  {s.state==='accepted'&&i.status==='done'&&canDecide&&onReopen&&<div className="actions reopen">
   {reopening?<><label className="grow">What is wrong with the accepted work?<textarea className="compact" autoFocus value={why} maxLength={2000} onChange={e=>setWhy(e.target.value)}/></label>
     <Button tone="danger" disabled={busy||!why.trim()} onClick={()=>onReopen(why.trim())}>REOPEN WORK</Button><Button onClick={()=>{setReopening(false);setWhy('')}}>CANCEL</Button>
     <p className="muted">It goes back to Ready (or In progress, if it is still claimed). The acceptance and your reason both stay on record.</p></>
    :<><span className="muted">Found a problem after accepting? Only its reviewer, or its owner when it has none, can reopen it.</span><Button onClick={()=>setReopening(true)}>REOPEN…</Button></>}
  </div>}
 </Sheet>;
}

export function Reviews({client,hello,tick,id,onOpen,onChanged}:{client:TiimiClient;hello?:Hello;tick:number;id?:string;onOpen:(id?:string)=>void;onChanged:()=>void}){
 const [items,setItems]=useState<Submission[]>([]),[names,setNames]=useState(new Map<string,string>()),[loading,setLoading]=useState(true),[error,setError]=useState(''),[decided,setDecided]=useState(false);
 const [detail,setDetail]=useState<SubmissionDetail|null>(null),[busy,setBusy]=useState(false),[actionError,setActionError]=useState(''),[now,setNow]=useState(Date.now()),[reread,setReread]=useState(0);
 useEffect(()=>{const t=setInterval(()=>setNow(Date.now()),30000);return()=>clearInterval(t)},[]);
 useEffect(()=>{if(!hello)return;let alive=true;
  (async()=>{
   try{
    const [pending,more,team]=await Promise.all([client.submissions({state:'pending',limit:100}),decided?Promise.all([client.submissions({state:'accepted',limit:50}),client.submissions({state:'returned',limit:50})]).then(r=>r.flat()):Promise.resolve([] as Submission[]),client.teammates({includeInactive:true}).catch(()=>[] as Teammate[])]);
    if(!alive)return;
    setItems([...pending,...more.sort((a,b)=>(b.decidedAt??'').localeCompare(a.decidedAt??''))]);setNames(new Map(team.map(t=>[t.id,t.name])));setError('');
   }catch(e){if(alive)setError(errorText(e))}finally{if(alive)setLoading(false)}
  })();return()=>{alive=false}},[client,hello,tick,decided]);
 useEffect(()=>{setActionError('')},[id]); // a message about one submission must not follow you to another, but must survive its own re-read
 useEffect(()=>{if(!id){setDetail(null);return}let alive=true;client.submission(id).then(d=>{if(alive){setDetail(d);setError('')}}).catch(e=>{if(alive){setDetail(null);setError(errorText(e))}});return()=>{alive=false}},[client,id,tick,reread]);
 // A retried reopen with the same reason is the same request.
 const reopenRef=useRef<{sig:string;id:string}|null>(null);
 const reopenOp=(sig:string)=>{if(reopenRef.current?.sig!==sig)reopenRef.current={sig,id:crypto.randomUUID()};return reopenRef.current.id};
 const [outcome,setOutcome]=useState('');
 useEffect(()=>{setOutcome('')},[id]);
 async function decide(fn:()=>Promise<unknown>){setBusy(true);setActionError('');try{await fn();onChanged();setReread(n=>n+1)}catch(e){setActionError(errorText(e));if(errorCode(e)==='stale_submission')setReread(n=>n+1)}finally{setBusy(false)}}
 const pending=items.filter(i=>i.state==='pending').length;
 return <Page eyebrow="ENGINEERING / REVIEWS" title="Work waiting for a person." lede="A finished run is not an accepted result. You decide what is done.">
  {error&&<Notice kind="alert">{error}</Notice>}
  {outcome&&<Notice kind="status">{outcome}</Notice>}
  <div className="filters"><span className="muted" aria-live="polite">{loading?'Loading…':`${pending} waiting`}</span><div className="seg"><button aria-pressed={!decided} onClick={()=>setDecided(false)}>Waiting</button><button aria-pressed={decided} onClick={()=>setDecided(true)}>Waiting + decided</button></div></div>
  {!loading&&!items.length?<Empty title="Nothing to review.">When an agent submits work with evidence, it appears here, highest priority first.</Empty>
  :<div className="split"><Inbox items={items} names={names} selectedId={id} onOpen={onOpen} now={now}/>
   {detail?<SubmissionView detail={detail} names={names} canDecide={hello?.actor.kind==='human'} busy={busy} error={actionError} client={client} tick={tick} now={now} onClose={()=>onOpen(undefined)} onReload={()=>setReread(n=>n+1)}
     onAccept={note=>decide(()=>client.acceptWork({operationId:crypto.randomUUID(),submissionId:detail.submission.id,reviewToken:detail.submission.reviewToken,note:note.trim()||undefined}))}
     onReturn={reason=>decide(()=>client.returnWork({operationId:crypto.randomUUID(),submissionId:detail.submission.id,reason:reason.trim()}))}
     onReopen={reason=>decide(async()=>{const d=await client.reopenWork({operationId:reopenOp(`${detail.issue.id}:${reason}`),issueId:detail.issue.id,reason});setOutcome(`${detail.submission.issueIdentifier} reopened: it is ${STATUS_LABELS[d.issue.status]??d.issue.status} again. The acceptance and your reason stay on record.`)})}/>
   :<p className="muted">Choose a submission to read what was done and what evidence came with it.</p>}</div>}
 </Page>;
}
