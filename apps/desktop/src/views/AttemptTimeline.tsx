import {useEffect,useRef,useState} from 'react';
import type {Attempt,AttemptDetail,AttemptEvent,AttemptSession,Handoff,Teammate,TiimiClient} from '../../../../packages/client';
import {ago,errorText} from '../../../../packages/ui/format';
import {ActorName,Badge,Button,Notice} from '../ui';

/**
 * The runs on an issue (B025), newest first: each attempt's sessions and everything it recorded, in order, and the
 * handoff it left. A person answers a waiting question or cancels a run from here. Everything an agent wrote is shown
 * as plain text: it is data from the run, never instructions and never rendered.
 */

export const STATE_LABEL:Record<Attempt['state'],string>={running:'running',waiting:'waiting for an answer',interrupted:'interrupted',succeeded:'succeeded',failed:'failed',canceled:'canceled'};
const live=(a:Attempt)=>a.state==='running'||a.state==='waiting';
const text=(p:unknown,k:string)=>{const v=(p as Record<string,unknown>|null)?.[k];return typeof v==='string'?v:Array.isArray(v)?v.join(', '):''};

/** One line for an event, in words. */
export function describeEvent(e:AttemptEvent,questions:Map<string,AttemptEvent>):{label:string;body:string}{
 const p=e.payload;
 switch(e.kind){
  case 'started':return {label:'Started',body:text(p,'resumes')?'Resuming an earlier attempt.':''};
  case 'progress':return {label:'Progress',body:text(p,'text')};
  case 'note':return {label:'Note',body:text(p,'text')};
  case 'question':return {label:'Question',body:text(p,'text')};
  case 'answer':{const q=questions.get(text(p,'questionId'));return {label:'Answer',body:(q?`To “${text(q.payload,'text')}”: `:'')+text(p,'text')}}
  case 'session_attached':return {label:'Session linked',body:[text(p,'harness'),text(p,'label')||text(p,'externalId')].filter(Boolean).join(' · ')};
  case 'child_attached':return {label:'Sub-agent started',body:[text(p,'harness'),text(p,'label')||text(p,'externalId')].filter(Boolean).join(' · ')};
  case 'child_ended':return {label:'Sub-agent ended',body:text(p,'externalId')};
  case 'brief_changed':return {label:'The brief changed',body:text(p,'fields')?`Changed: ${text(p,'fields')}.`:''};
  case 'interrupted':return {label:'Interrupted',body:text(p,'reason')};
  case 'finished':return {label:`Finished: ${text(p,'outcome')}`,body:text(p,'summary')};
  case 'canceled':return {label:'Canceled',body:text(p,'reason')};
 }
 return {label:e.kind,body:''};
}

export function AttemptTimeline({client,issueId,attempts,team,tick,canAct,onChanged}:{client:TiimiClient;issueId:string;attempts:Attempt[];team:Teammate[];tick:number;canAct:boolean;onChanged:()=>void}){
 const [handoff,setHandoff]=useState<Handoff|null>(null);
 useEffect(()=>{if(!attempts.length){setHandoff(null);return}let alive=true;client.attemptContext(issueId).then(c=>{if(alive)setHandoff(c.lastHandoff)}).catch(()=>{if(alive)setHandoff(null)});return()=>{alive=false}},[client,issueId,attempts.length,tick]);
 const who=(id:string)=>team.find(t=>t.id===id);
 if(!attempts.length)return <p className="muted">No attempts yet.</p>;
 const sorted=[...attempts].sort((a,b)=>b.number-a.number);
 return <div className="attempts">
  {handoff&&<div className="handoff" role="note" aria-label="Latest handoff">
   <div className="eyebrow">LATEST HANDOFF{handoff.kind==='pause'?' · PAUSED':''} · {ago(handoff.createdAt,Date.now())} ago</div>
   {handoff.done&&<p><strong>Done:</strong> <span className="agent-text">{handoff.done}</span></p>}
   {handoff.next&&<p><strong>Next:</strong> <span className="agent-text">{handoff.next}</span></p>}
   {handoff.failedApproaches.length>0&&<><strong>Tried and failed</strong><ul className="bullets agent-text">{handoff.failedApproaches.map((a,n)=><li key={n}>{a}</li>)}</ul></>}
   {handoff.questions.length>0&&<><strong>Open questions</strong><ul className="bullets agent-text">{handoff.questions.map((a,n)=><li key={n}>{a}</li>)}</ul></>}
  </div>}
  {sorted.map(a=><AttemptRow key={a.id} client={client} attempt={a} who={who} tick={tick} canAct={canAct} onChanged={onChanged}/>)}
 </div>;
}

function AttemptRow({client,attempt:a,who,tick,canAct,onChanged}:{client:TiimiClient;attempt:Attempt;who:(id:string)=>Teammate|undefined;tick:number;canAct:boolean;onChanged:()=>void}){
 const [open,setOpen]=useState(live(a)),[detail,setDetail]=useState<AttemptDetail|null>(null),[more,setMore]=useState<AttemptEvent[]>([]),[error,setError]=useState('');
 const [canceling,setCanceling]=useState(false),[why,setWhy]=useState(''),[busy,setBusy]=useState(false);
 useEffect(()=>{if(!open)return;let alive=true;client.attempt({id:a.id}).then(d=>{if(alive){setDetail(d);setMore([])}}).catch(e=>{if(alive)setError(errorText(e))});return()=>{alive=false}},[client,a.id,open,tick,a.events]);
 const events=[...(detail?.events??[]),...more],questions=new Map(events.filter(e=>e.kind==='question').map(e=>[e.id,e]));
 const answered=new Set(events.filter(e=>e.kind==='answer').map(e=>text(e.payload,'questionId')));
 const actor=who(a.actorId);
 async function loadMore(){const last=events.at(-1);if(!last)return;try{const d=await client.attempt({id:a.id,afterEventId:last.id});setMore(m=>[...m,...d.events]);setDetail(x=>x?{...x,hasMoreEvents:d.hasMoreEvents}:x)}catch(e){setError(errorText(e))}}
 async function cancel(){
  setBusy(true);setError('');
  try{await client.cancelAttempt({operationId:crypto.randomUUID(),attemptId:a.id,reason:why.trim()||undefined});setCanceling(false);onChanged()}catch(e){setError(errorText(e))}finally{setBusy(false)}
 }
 return <details className="attempt" open={open} onToggle={e=>setOpen(e.currentTarget.open)}>
  <summary>
   <span>Attempt {a.number} by <ActorName name={actor?.name??'Someone'} kind={actor?.kind??'agent'}/></span>
   <Badge tone={a.state==='succeeded'?'sage':a.state==='waiting'?'note':a.state==='failed'||a.state==='canceled'||a.state==='interrupted'?'rose':'blue'}>{STATE_LABEL[a.state]}</Badge>
   <span className="muted">started {ago(a.startedAt,Date.now())} ago{a.endedAt?` · ended ${ago(a.endedAt,Date.now())} ago`:''}{a.resumesAttemptId?' · resumes an earlier attempt':''}</span>
  </summary>
  {a.briefStale&&<Notice kind="alert">The brief changed after this attempt started; it is working from its frozen copy.</Notice>}
  {a.summary&&<p><strong>Summary:</strong> <span className="agent-text">{a.summary}</span></p>}
  {error&&<Notice kind="alert">{error}</Notice>}
  {!detail?(open&&!error?<p className="muted">Loading the attempt…</p>:null):<>
   {detail.sessions.length>0&&<><div className="eyebrow">SESSIONS</div><ul className="sessions">{detail.sessions.map(s=><SessionRow key={s.id} s={s} client={client}/>)}</ul></>}
   <ol className="attempt-events" aria-label={`What attempt ${a.number} recorded`}>
    {events.map(e=>{const d=describeEvent(e,questions),waiting=e.kind==='question'&&!answered.has(e.id)&&a.state==='waiting';
     return <li key={e.id} className={`event event-${e.kind}${e.late?' late':''}`}>
      <span className="event-label">{d.label}</span> <span className="muted">{ago(e.at,Date.now())} ago</span>
      {d.body&&<div className="agent-text">{d.body}</div>}
      {e.late&&<div className="muted">Arrived after the attempt ended; kept, and it changed nothing.</div>}
      {waiting&&canAct&&<AnswerForm client={client} attemptId={a.id} questionId={e.id} onAnswered={()=>{onChanged()}}/>}
     </li>})}
   </ol>
   {detail.hasMoreEvents&&<Button onClick={()=>void loadMore()}>SHOW MORE</Button>}
  </>}
  {canAct&&live(a)&&<div className="actions">
   {canceling?<><label className="grow">Why? (optional, kept)<input autoFocus maxLength={500} value={why} onChange={e=>setWhy(e.target.value)}/></label>
     <Button tone="danger" busy={busy} onClick={()=>void cancel()}>CANCEL THE ATTEMPT</Button><Button onClick={()=>setCanceling(false)}>KEEP IT</Button></>
    :<Button onClick={()=>setCanceling(true)}>CANCEL THE ATTEMPT…</Button>}
  </div>}
 </details>;
}

function SessionRow({s,client}:{s:AttemptSession;client:TiimiClient}){
 const safe=/^https:\/\//.test(s.externalUrl);
 return <li><strong>{s.kind==='child'?'Sub-agent':'Session'}</strong> · {s.harness}{s.label?` · ${s.label}`:''} <span className="mono">{s.externalId}</span>
  {safe&&<> · <a href={s.externalUrl} onClick={e=>{e.preventDefault();void client.openExternal(s.externalUrl)}}>open</a></>}
  <span className="muted"> · {s.endedAt?'ended':'open'}</span></li>;
}

function AnswerForm({client,attemptId,questionId,onAnswered}:{client:TiimiClient;attemptId:string;questionId:string;onAnswered:()=>void}){
 const [answer,setAnswer]=useState(''),[busy,setBusy]=useState(false),[error,setError]=useState('');
 const op=useRef<{sig:string;id:string}|null>(null);
 async function send(){
  const t=answer.trim();if(!t)return;
  if(op.current?.sig!==t)op.current={sig:t,id:crypto.randomUUID()};
  setBusy(true);setError('');
  try{await client.answerQuestion({operationId:op.current.id,attemptId,questionId,text:t});setAnswer('');onAnswered()}catch(e){setError(errorText(e))}finally{setBusy(false)}
 }
 return <form className="answer-form" onSubmit={e=>{e.preventDefault();void send()}}>
  {error&&<Notice kind="alert">{error}</Notice>}
  <label>Your answer<textarea className="compact" rows={2} maxLength={4000} value={answer} onChange={e=>setAnswer(e.target.value)}/></label>
  <Button tone="primary" type="submit" busy={busy} disabled={!answer.trim()}>ANSWER</Button>
 </form>;
}
