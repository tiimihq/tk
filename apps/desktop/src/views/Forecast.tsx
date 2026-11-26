import {useEffect,useState,type FormEvent} from 'react';
import type {Forecast,ForecastView,Issue,SetForecast,Teammate,TiimiClient} from '../../../../packages/client';
import {ago,compactTokens,confidenceText,dollars,errorText,parseTokenCount,positionText,rangeText} from '../../../../packages/ui/format';
import {Badge,Button,Notice} from '../ui';

const KIND_LABEL={manual:'Estimate',agent_proposed:'Agent proposal',unknown:'Unknown'} as const;

function who(id:string,names:Map<string,string>){return names.get(id)??'someone'}

function dollarRange(r:{low:string|null;likely:string|null;high:string|null}):string{
 const d=(v:string|null)=>v===null?null:dollars(v);
 const span=r.low!==null&&r.high!==null?`${d(r.low)}–${d(r.high)}`:r.low!==null?`from ${d(r.low)}`:r.high!==null?`up to ${d(r.high)}`:'';
 const mid=r.likely!==null?(span?`, likely ${d(r.likely)}`:`likely ${d(r.likely)}`):'';
 return span+mid;
}

export function ForecastForm({revising,defaultModel,busy,onSave,onCancel}:{revising:boolean;defaultModel:string;busy:boolean;onSave:(v:Omit<SetForecast,'operationId'|'issueId'>)=>void;onCancel:()=>void}){
 const [kind,setKind]=useState<'manual'|'unknown'>('manual'),[basis,setBasis]=useState<'total'|'remaining'>('total'),[low,setLow]=useState(''),[likely,setLikely]=useState(''),[high,setHigh]=useState('');
 const [cl,setCl]=useState(''),[cm,setCm]=useState(''),[ch,setCh]=useState(''),[confidence,setConfidence]=useState<''|'low'|'medium'|'high'>(''),[method,setMethod]=useState(''),[assumptions,setAssumptions]=useState(''),[model,setModel]=useState(''),[reason,setReason]=useState(''),[problem,setProblem]=useState('');
 function submit(e:FormEvent){
  e.preventDefault();setProblem('');
  const common={reason:reason.trim()||undefined,assumptions:assumptions.split('\n').map(a=>a.trim()).filter(Boolean),method:method.trim()||undefined,model:model.trim()||undefined};
  if(kind==='unknown'){onSave({kind,...common});return}
  const t=[parseTokenCount(low),parseTokenCount(likely),parseTokenCount(high)];
  if(t.some(v=>v===undefined)){setProblem('Token figures are numbers such as 60000, 60k or 1.5M.');return}
  const money=(v:string)=>v.trim()||null;
  onSave({kind,basis,tokens:{low:t[0]??null,likely:t[1]??null,high:t[2]??null},cost:basis==='total'?{low:money(cl),likely:money(cm),high:money(ch)}:undefined,confidence,...common});
 }
 const field=(label:string,v:string,set:(s:string)=>void,hint?:string)=><label>{label}<input value={v} onChange={e=>set(e.target.value)} placeholder={hint}/></label>;
 return <form className="sheet" onSubmit={submit} aria-label="Set a forecast">
  <h3>{revising?'Revise the forecast':'Set a forecast'}</h3>
  <p className="muted">How much will this task consume in total, tokens in and out? It is a judgment, kept apart from what was recorded and from cost. It is optional, and it is never worked out from story points.</p>
  <label>What is it?<select value={kind} onChange={e=>setKind(e.target.value as 'manual'|'unknown')}><option value="manual">An estimate</option><option value="unknown">Unknown: I cannot say yet</option></select></label>
  {kind==='manual'&&<>
   <label>These figures are for<select value={basis} onChange={e=>setBasis(e.target.value as 'total'|'remaining')}><option value="total">The whole task</option><option value="remaining">What is still to come (on top of what has been used)</option></select></label>
   <div className="grid2">{field('Low',low,setLow,'e.g. 40k')}{field('Likely',likely,setLikely,'e.g. 60k')}{field('High',high,setHigh,'e.g. 90k')}</div>
   <p className="muted">Give a likely or a high figure; a low figure alone says nothing about what to expect.</p>
   {basis==='total'&&<><p className="muted">Optional: what you expect it to cost in dollars. This is your judgment, not the rate-card estimate.</p>
    <div className="grid2">{field('Cost low ($)',cl,setCl)}{field('Cost likely ($)',cm,setCm)}{field('Cost high ($)',ch,setCh)}</div></>}
   <label>Confidence<select value={confidence} onChange={e=>setConfidence(e.target.value as ''|'low'|'medium'|'high')}><option value="">Not stated</option><option value="low">Low</option><option value="medium">Medium</option><option value="high">High</option></select></label>
   {field('How did you arrive at it?',method,setMethod,'e.g. comparable tasks')}
   {field('Model it assumes',model,setModel,defaultModel||'the executor’s model')}
  </>}
  <label>Assumptions (one per line)<textarea className="compact" value={assumptions} onChange={e=>setAssumptions(e.target.value)}/></label>
  <label>{revising?'Why are you revising it? (required; the original plan is kept)':'Why? (optional)'}<input value={reason} maxLength={500} onChange={e=>setReason(e.target.value)}/></label>
  {problem&&<Notice kind="alert">{problem}</Notice>}
  <div className="actions"><Button tone="primary" type="submit" disabled={busy||(revising&&!reason.trim())}>SAVE FORECAST</Button><Button onClick={onCancel}>CANCEL</Button></div>
 </form>;
}

function Revision({f,names,baseline,now}:{f:Forecast;names:Map<string,string>;baseline:boolean;now:number}){
 const figure=f.kind==='unknown'?'unknown':`${rangeText(f.tokens)}${f.basis==='remaining'?' still to come':''}`;
 return <li><strong>#{f.revision}</strong> {KIND_LABEL[f.kind]} by {who(f.byId,names)}, {ago(f.at,now)} ago: {figure}
  {baseline&&<> <Badge tone="blue">original plan</Badge></>}
  {f.status==='proposed'&&<> <Badge tone="note">{f.decision?.kind==='dismissed'?'dismissed':f.decision?.kind==='adopted'?'adopted':'proposed'}</Badge></>}
  {f.reason&&<span className="muted"> · {f.reason}</span>}</li>;
}

/**
 * An issue's forecast beside what has been observed. The forecast, the recorded tokens and the recorded
 * cost estimate are three different things and are shown as three different lines, never merged.
 */
export function ForecastPanel({client,issue,team,tick,canEdit,onChanged}:{client:TiimiClient;issue:Issue;team:Teammate[];tick:number;canEdit:boolean;onChanged?:()=>void}){
 const [view,setView]=useState<ForecastView|null>(null),[failed,setFailed]=useState(false),[editing,setEditing]=useState(false),[busy,setBusy]=useState(false),[error,setError]=useState(''),[now]=useState(Date.now());
 const [reload,setReload]=useState(0);
 const names=new Map(team.map(t=>[t.id,t.name]));
 const executor=team.find(t=>t.id===issue.executorId);
 useEffect(()=>{let alive=true;setFailed(false);client.forecast(issue.id).then(v=>{if(alive)setView(v)}).catch(()=>{if(alive)setFailed(true)});return()=>{alive=false}},[client,issue.id,tick,reload]);
 async function act(fn:()=>Promise<unknown>){setBusy(true);setError('');try{await fn();setEditing(false);setReload(n=>n+1);onChanged?.()}catch(e){setError(errorText(e))}finally{setBusy(false)}}
 if(failed)return <div aria-label="Forecast"><div className="section-title">Forecast</div><p className="muted">The forecast is unavailable right now.</p></div>;
 if(!view)return <div aria-label="Forecast"><div className="section-title">Forecast</div><p className="muted">Loading…</p></div>;
 const cur=view.current,a=view.assessment,o=view.observed;
 return <div aria-label="Forecast">
  <div className="section-title">Forecast</div>
  {error&&<Notice kind="alert">{error}</Notice>}
  {!cur&&<p>No forecast. A forecast is optional and never needed for Ready.</p>}
  {cur&&<>
   <p><Badge tone={cur.kind==='unknown'?'neutral':'blue'}>{KIND_LABEL[cur.kind]}</Badge> {cur.kind==='unknown'?'Unknown':<strong>{rangeText(a.total)} tokens in total</strong>} <span className="muted">· {who(cur.byId,names)}, {ago(cur.at,now)} ago, revision {cur.revision}{view.baseline&&view.baseline.id!==cur.id?` (original plan: ${rangeText(view.baseline.tokens)})`:''}</span></p>
   {cur.kind!=='unknown'&&<p className="muted">{confidenceText(cur.confidence)}{cur.method?` Method: ${cur.method}.`:''}</p>}
   {cur.assumptions.length>0&&<ul className="bullets">{cur.assumptions.map((x,i)=><li key={i}>{x}</li>)}</ul>}
   <p className="muted">Written when {cur.observedTokens===null?'an unknown amount':compactTokens(cur.observedTokens)}{cur.observedComplete?'':' (at least)'} tokens had been used, against brief revision {cur.briefRevision}{cur.model?`, assuming ${cur.model}`:''}.</p></>}
  <p><strong>Observed so far:</strong> {compactTokens(o.tokens)} tokens{o.complete?'':' (at least: some categories were not reported)'} across {o.events} recorded {o.events===1?'event':'events'}. {cur&&positionText(a)}</p>
  {cur&&a.remaining.likely!==null&&<p><strong>Still expected:</strong> about {compactTokens(a.remaining.likely)} more{a.remaining.high!==null?`, up to ${compactTokens(a.remaining.high)}`:''}. <span className="muted">Estimate at completion: {compactTokens(Math.max(o.tokens,a.total.likely??o.tokens))} tokens.</span></p>}
  {view.cost&&<p><strong>Cost:</strong> you forecast {dollarRange(view.cost.forecast)}<span className="muted"> (rate card {view.cost.forecastCardVersion})</span>. <span className="muted">Separately, the recorded usage is estimated at {view.cost.recorded===null?'nothing priced yet':view.cost.recordedStatus==='complete'?`≈ ${dollars(view.cost.recorded)}`:`at least ${dollars(view.cost.recorded)}`} at list prices; that is a different measure and not billing.</span></p>}
  {view.proposals.length>0&&<div className="notice" role="status"><strong>{view.proposals.length===1?'An agent has proposed a forecast.':`${view.proposals.length} agent proposals.`}</strong> Nothing changes until you adopt one.
   {view.proposals.map(p=><div key={p.id} className="actions"><span>{who(p.byId,names)}: {rangeText(p.tokens)}{p.basis==='remaining'?' still to come':''}{p.confidence?`, ${p.confidence} confidence`:''}{p.assumptions.length?` · ${p.assumptions.join('; ')}`:''}</span>
    {canEdit&&<><Button tone="primary" disabled={busy} onClick={()=>act(()=>client.adoptForecast({operationId:crypto.randomUUID(),id:p.id}))}>ADOPT</Button><Button disabled={busy} onClick={()=>act(()=>client.dismissForecast({operationId:crypto.randomUUID(),id:p.id}))}>DISMISS</Button></>}</div>)}</div>}
  {view.revisions.length>0&&<details><summary>History ({view.revisions.length})</summary><ul className="bullets">{view.revisions.map(r=><Revision key={r.id} f={r} names={names} baseline={view.baseline?.id===r.id} now={now}/>)}</ul></details>}
  {canEdit&&!editing&&<div className="actions"><Button disabled={busy} onClick={()=>setEditing(true)}>{cur?'REVISE THE FORECAST':'SET A FORECAST'}</Button></div>}
  {editing&&<ForecastForm revising={!!cur} defaultModel={executor?.profile?.model??''} busy={busy} onCancel={()=>setEditing(false)} onSave={v=>act(()=>client.setForecast({operationId:crypto.randomUUID(),issueId:issue.id,...v}))}/>}
  <p className="muted">Story points are for people and are never converted into tokens or dollars.</p>
 </div>;
}
