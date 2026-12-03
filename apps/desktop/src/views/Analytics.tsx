import {useEffect,useMemo,useState,type ReactElement} from 'react';
import type {Hello,MetricDefinition,MetricName,MetricRecords,MetricsQuery,MetricsReport,ProjectSummary,Spread,TiimiClient} from '../../../../packages/client';
import {errorText,hrefFor} from '../../../../packages/ui/format';
import {barShare,compact,csvHref,dollars,duration,EXECUTOR_LABEL,OUTCOME_LABEL,PERIODS,ranked,ratioText,recordsCsv,reportCsv,spreadLine,windowFor,type Period} from '../../../../packages/ui/analytics';
import {Button,Empty,Notice,Page,Sheet,Stat} from '../ui';

const TYPES=['epic','story','task','bug','spike'];

/** A labelled bar per row, with its figure written beside it. It is a table, so the numbers never depend on the bars. */
export function MeterList({caption,rows,unit}:{caption:string;rows:{key:string;label:string;value:number;of?:number;text?:string}[];unit:string}){
 const max=Math.max(0,...rows.map(r=>r.of??r.value));
 if(rows.length===0)return <p className="muted">Nothing to show.</p>;
 return <table className="meter-table"><caption className="sr-only">{caption}</caption>
  <thead className="sr-only"><tr><th>{caption}</th><th>Bar</th><th>{unit}</th></tr></thead>
  <tbody>{rows.map(r=>{const whole=r.of??max,text=r.text??(r.of!=null?`${r.value} of ${r.of}`:String(r.value));
   return <tr key={r.key} title={`${r.label}: ${text}`}><th scope="row">{r.label}</th>
    <td className="meter-cell" aria-hidden="true"><div className="mbar"><span style={{width:`${barShare(r.value,whole)}%`}}/></div></td>
    <td className="num">{text}</td></tr>})}</tbody></table>;
}

/**
 * A spread of durations on one axis: the line runs from the shortest to the longest, the band covers the middle half,
 * the dot is the median and the tick the 90th percentile. With fewer than 5 measurements there are no percentiles,
 * so only the two ends are drawn, and the sentence says why.
 */
export function SpreadFigure({label,s}:{label:string;s:Spread}){
 if(s.n===0||s.max==null||s.min==null)return <p className="muted">{spreadLine(s)}</p>;
 const W=320,H=46,pad=8,max=Math.max(s.max,1),x=(v:number)=>pad+(W-2*pad)*v/max;
 const mark=(v:number|null,name:string,el:(cx:number)=>ReactElement)=>v==null?null:<g key={name} tabIndex={0} aria-label={`${name}: ${duration(v)}`}><title>{`${name}: ${duration(v)}`}</title>{el(x(v))}</g>;
 return <figure className="spread">
  <svg viewBox={`0 0 ${W} ${H}`} width="100%" role="img" aria-label={`${label}. ${spreadLine(s)}`}>
   <line className="spread-axis" x1={pad} x2={W-pad} y1={H-14} y2={H-14}/>
   <text className="spread-tick" x={pad} y={H-2} textAnchor="start">0</text>
   <text className="spread-tick" x={W-pad} y={H-2} textAnchor="end">{duration(max)}</text>
   <line className="spread-range" x1={x(s.min)} x2={x(s.max)} y1={(H-14)/2} y2={(H-14)/2}/>
   {s.enough&&s.p25!=null&&s.p75!=null&&<rect className="spread-mid" x={x(s.p25)} width={Math.max(2,x(s.p75)-x(s.p25))} y={(H-14)/2-6} height={12} rx={4}/>}
   {mark(s.min,'Shortest',cx=><circle className="spread-end" cx={cx} cy={(H-14)/2} r={4}/>)}
   {mark(s.max,'Longest',cx=><circle className="spread-end" cx={cx} cy={(H-14)/2} r={4}/>)}
   {s.enough&&mark(s.p90,'90th percentile',cx=><line className="spread-p90" x1={cx} x2={cx} y1={(H-14)/2-8} y2={(H-14)/2+8}/>)}
   {s.enough&&mark(s.median,'Median',cx=><circle className="spread-median" cx={cx} cy={(H-14)/2} r={5}/>)}
  </svg>
  <figcaption>{spreadLine(s)}</figcaption>
 </figure>;
}

function HowCounted({defs,ids}:{defs:MetricDefinition[];ids:string[]}){
 const list=ids.map(id=>defs.find(d=>d.id===id)).filter((d):d is MetricDefinition=>!!d);
 if(!list.length)return null;
 return <details className="how"><summary>How this is counted</summary>
  <dl>{list.map(d=><div key={d.id}><dt>{d.name}</dt><dd>{d.counts}{d.denominator&&d.denominator!=='None.'?` Out of: ${d.denominator}`:''} {d.treatment}</dd></div>)}</dl></details>;
}

function RecordsButton({metric,count,onOpen,label}:{metric:MetricName;count:number;onOpen:(m:MetricName,label:string)=>void;label:string}){
 if(count===0)return null;
 return <Button onClick={()=>onOpen(metric,label)} aria-label={`List the ${count} behind “${label}”`}>LIST {count}</Button>;
}

/** The issues behind one figure, linked, newest first, a page at a time. */
function RecordsView({client,query,metric,label,onClose}:{client:TiimiClient;query:MetricsQuery;metric:MetricName;label:string;onClose:()=>void}){
 const [page,setPage]=useState<MetricRecords|null>(null),[offset,setOffset]=useState(0),[error,setError]=useState('');
 const LIMIT=25;
 useEffect(()=>{let alive=true;setError('');client.metricRecords({...query,metric,limit:LIMIT,offset}).then(p=>{if(alive)setPage(p)}).catch(e=>{if(alive)setError(errorText(e))});return()=>{alive=false}},[client,query,metric,offset]);
 return <Sheet label={`Records: ${label}`}>
  <div className="top"><h3>{label}</h3><Button onClick={onClose}>CLOSE</Button></div>
  {error&&<Notice kind="alert">{error}</Notice>}
  {page&&<>
   <p className="muted">{page.total} {page.total===1?'record':'records'}, newest first.{page.total>LIMIT?` Showing ${page.offset+1}–${page.offset+page.records.length}.`:''}</p>
   <table className="plain-table"><thead><tr><th>Issue</th><th>When</th><th>What</th><th>Time or amount</th></tr></thead>
    <tbody>{page.records.map((r,i)=><tr key={`${r.issueId}-${r.submissionId??r.attemptId??i}`}>
     <td><a href={hrefFor({name:'issues',id:r.issueId})}>{r.identifier}</a> {r.title}</td>
     <td className="mono">{r.at.slice(0,16).replace('T',' ')}</td><td>{r.label}{r.note?` · ${r.note}`:''}</td>
     <td>{r.durationMs!=null?duration(r.durationMs):r.amount!=null?dollars(r.amount):''}</td></tr>)}</tbody></table>
   <div className="actions">
    <Button disabled={offset===0} onClick={()=>setOffset(Math.max(0,offset-LIMIT))}>PREVIOUS</Button>
    <Button disabled={offset+LIMIT>=page.total} onClick={()=>setOffset(offset+LIMIT)}>NEXT</Button>
    <a className="raised" href={csvHref(recordsCsv(label,page.records))} download={`tiimi-${metric}.csv`}>DOWNLOAD THIS PAGE (CSV)</a>
   </div></>}
 </Sheet>;
}

/** Delivery, review, agent, commitment, usage, cost and forecast figures for a period, from the service's metrics. */
/** projectId fixes the figures to one project (its Insights tab); without it the screen covers the workspace. */
export function Analytics({client,hello,tick,projectId:fixedProject}:{client:TiimiClient;hello?:Hello;tick:number;projectId?:string}){
 const [period,setPeriod]=useState<Period>('30'),[custom,setCustom]=useState({from:'',to:''});
 const [chosenProject,setProjectId]=useState(''),[type,setType]=useState(''),[executor,setExecutor]=useState<''|'human'|'agent'>('');
 const projectId=fixedProject??chosenProject;
 const [report,setReport]=useState<MetricsReport|null>(null),[defs,setDefs]=useState<MetricDefinition[]>([]),[projects,setProjects]=useState<ProjectSummary[]>([]);
 const [loading,setLoading]=useState(false),[error,setError]=useState(''),[open,setOpen]=useState<{metric:MetricName;label:string}|null>(null);
 // The window is fixed when the period or the custom dates change, not on every render, so a refresh asks the same question.
 const [now,setNow]=useState(()=>new Date());
 const win=useMemo(()=>windowFor(period,now,custom),[period,now,custom]);
 const query=useMemo<MetricsQuery|null>(()=>win?{...win,...(projectId?{projectId}:{}),...(type?{type}:{}),...(executor?{executor}:{})}:null,[win,projectId,type,executor]);
 useEffect(()=>{if(!hello)return;let alive=true;Promise.all([client.metricDefinitions(),client.projects()]).then(([d,p])=>{if(alive){setDefs(d);setProjects(p)}}).catch(()=>{});return()=>{alive=false}},[client,hello]);
 useEffect(()=>{if(!hello||!query)return;let alive=true;setLoading(true);setError('');
  client.metrics(query).then(r=>{if(alive)setReport(r)}).catch(e=>{if(alive)setError(errorText(e))}).finally(()=>{if(alive)setLoading(false)});
  return()=>{alive=false}},[client,hello,query,tick]);
 useEffect(()=>setOpen(null),[query]);
 const list=(metric:MetricName,label:string)=>setOpen({metric,label});

 const filters=<div className="filter-row" role="group" aria-label="What the figures cover">
  <label>Period<select value={period} onChange={e=>{setPeriod(e.target.value as Period);setNow(new Date())}}>{PERIODS.map(([v,l])=><option key={v} value={v}>{l}</option>)}</select></label>
  {period==='custom'&&<><label>First day<input type="date" value={custom.from} onChange={e=>setCustom({...custom,from:e.target.value})}/></label>
   <label>Last day<input type="date" value={custom.to} onChange={e=>setCustom({...custom,to:e.target.value})}/></label></>}
  {!fixedProject&&<label>Project<select value={projectId} onChange={e=>setProjectId(e.target.value)}><option value="">Any project</option>{projects.filter(p=>!p.archivedAt).map(p=><option key={p.id} value={p.id}>{p.name}</option>)}</select></label>}
  <label>Type<select value={type} onChange={e=>setType(e.target.value)}><option value="">Any type</option>{TYPES.map(t=><option key={t} value={t}>{t}</option>)}</select></label>
  <label>Who did the work<select value={executor} onChange={e=>setExecutor(e.target.value as ''|'human'|'agent')}><option value="">Anyone</option><option value="human">People</option><option value="agent">Agents</option></select></label>
  <Button onClick={()=>setNow(new Date())} disabled={loading}>REFRESH</Button>
 </div>;

 const r=query&&!error?report:null;
 const csv=r&&!loading?<a className="raised" href={csvHref(reportCsv(r,defs))} download={`tiimi-metrics-${r.window.from.slice(0,10)}-${r.window.to.slice(0,10)}.csv`}>DOWNLOAD CSV</a>:undefined;
 const body=<div className="analytics">
  {filters}
  {loading&&<p className="muted" role="status">Updating report…</p>}
  {period==='custom'&&!win&&<Notice>Choose a first and a last day, with the last on or after the first.</Notice>}
  {error&&<Notice kind="alert">{error}</Notice>}
  {r&&<div className={loading?'refetching':undefined} aria-busy={loading||undefined}>
   <div className="report-period"><span>Reporting period</span> <strong>{r.window.from.slice(0,10)} — {r.window.to.slice(0,10)}</strong> <small>UTC</small></div>
   {open&&query&&<RecordsView client={client} query={query} metric={open.metric} label={open.label} onClose={()=>setOpen(null)}/>}
   {r.empty
    ?<Empty title="Nothing was recorded in this period.">Try a longer period or broaden your filters.
      {r.review.pending>0&&<> {r.review.pending} {r.review.pending===1?'submission is':'submissions are'} waiting for review right now.</>}</Empty>
    :<Panels r={r} defs={defs} onList={list}/>}
   <details className="report-notes"><summary>Report details</summary>   <p className="muted">From {r.window.from.slice(0,16).replace('T',' ')} up to {r.window.to.slice(0,16).replace('T',' ')} (UTC){r.filters.projectId||r.filters.type||r.filters.executor?', filtered':''}. Counted {r.generatedAt.slice(0,16).replace('T',' ')}.
</p>
   {r.notes.length>0&&<ul className="bullets small">{r.notes.map((n,i)=><li key={i}>{n}</li>)}</ul>}
   </details>
  </div>}
  </div>;
 return fixedProject?<div className="project-insights">{csv&&<div className="actions">{csv}</div>}{body}</div>
  :<Page eyebrow="WORKSPACE / ANALYTICS" title="Analytics" actions={csv}>{body}</Page>;
}

function Panels({r,defs,onList}:{r:MetricsReport;defs:MetricDefinition[];onList:(m:MetricName,label:string)=>void}){
 const d=r.delivery,v=r.review,a=r.agents,c=r.costPerAccepted,u=r.usage;
 return <>
  <div className="section-title">Delivery</div>
  <Sheet label="Delivery">
   <div className="grid2 stats">
    <div><Stat label="ACCEPTED" value={d.accepted} note="issues a person accepted"/><RecordsButton metric="accepted" count={d.accepted} onOpen={onList} label="Accepted issues"/></div>
    <div><Stat label="REOPENED SINCE" value={d.reopenedSince} note={`of ${d.accepted} accepted; ${d.stillAccepted} still accepted`}/><RecordsButton metric="reopened_since" count={d.reopenedSince} onOpen={onList} label="Reopened since"/></div>
    <div><Stat label="CANCELED" value={d.canceled} note={d.merged?`${d.merged} of them merged duplicates; not throughput`:'not throughput'}/><RecordsButton metric="canceled" count={d.canceled} onOpen={onList} label="Canceled"/></div>
    <div><Stat label="CLOSED WITHOUT REVIEW" value={d.closedWithoutReview} note="done with no acceptance on record"/><RecordsButton metric="closed_without_review" count={d.closedWithoutReview} onOpen={onList} label="Closed without review"/></div>
   </div>
   {d.accepted>0&&<div className="grid2">
    <div><h4>Accepted, by type</h4><MeterList caption="Accepted issues by type" unit="Issues" rows={ranked(d.byType).map(([k,n])=>({key:k,label:k,value:n,of:d.accepted}))}/></div>
    <div><h4>Accepted, by who did the work</h4><MeterList caption="Accepted issues by who did the work" unit="Issues" rows={ranked(d.byExecutor).map(([k,n])=>({key:k,label:EXECUTOR_LABEL[k]??k,value:n,of:d.accepted}))}/></div>
   </div>}
   <HowCounted defs={defs} ids={['delivery.accepted','delivery.reopened_since','delivery.canceled','delivery.closed_without_review']}/>
  </Sheet>

  <div className="section-title">Cycle time</div>
  <Sheet label="Cycle time">
   <SpreadFigure label="Cycle time, first work start to acceptance" s={r.cycle.spread}/>
   {r.cycle.unmeasured>0&&<p className="muted">{r.cycle.unmeasured} accepted {r.cycle.unmeasured===1?'issue has':'issues have'} no usable start, so {r.cycle.unmeasured===1?'it is':'they are'} not in this figure.</p>}
   <RecordsButton metric="cycle_time" count={r.cycle.spread.n} onOpen={onList} label="Cycle times"/>
   <HowCounted defs={defs} ids={['cycle.time']}/>
  </Sheet>

  <div className="section-title">Review</div>
  <Sheet label="Review">
   <div className="grid2 stats">
    <div><Stat label="ACCEPTED" value={v.accepted} note="responses in the period"/></div>
    <div><Stat label="RETURNED FOR CHANGES" value={v.returned} note={ratioText(v.returnRate)}/><RecordsButton metric="returned" count={v.returned} onOpen={onList} label="Returned for changes"/></div>
    <div><Stat label="WITHDRAWN" value={v.withdrawn} note="by the worker; not a review"/></div>
    <div><Stat label="WAITING NOW" value={v.pending} note={`as of ${v.asOf.slice(11,16)} UTC, whatever the period`}/><RecordsButton metric="review_pending" count={v.pending} onOpen={onList} label="Waiting for review"/></div>
   </div>
   <h4>Rates</h4>
   <MeterList caption="Review rates" unit="Share" rows={[
    {key:'return',label:'Returned for changes',value:v.returnRate.num,of:v.returnRate.den,text:ratioText(v.returnRate)},
    {key:'reopen',label:'Reopened after acceptance',value:v.reopenRate.num,of:v.reopenRate.den,text:ratioText(v.reopenRate)}]}/>
   <h4>Time to a review response</h4>
   <SpreadFigure label="Review delay, submission to response" s={v.delay}/>
   <RecordsButton metric="review_response" count={v.accepted+v.returned+v.withdrawn} onOpen={onList} label="Review responses"/>
   {v.pending>0&&<><h4>How long the waiting ones have waited</h4><SpreadFigure label="Waiting time of submissions waiting now" s={v.pendingAge}/></>}
   <HowCounted defs={defs} ids={['review.delay','review.return_rate','review.reopen_rate','review.pending']}/>
  </Sheet>

  <div className="section-title">Agents</div>
  <Sheet label="Agents">
   {a.total===0?<p className="muted">No agent run ended in this period.{a.humanAttempts>0?` ${a.humanAttempts} ${a.humanAttempts===1?'run':'runs'} by people ended; they are not part of this panel.`:''}</p>:<>
    <h4>How agent runs ended</h4>
    <MeterList caption="Agent runs by how they ended" unit="Runs" rows={ranked(a.attempts).filter(([,n])=>n>0).map(([k,n])=>({key:k,label:OUTCOME_LABEL[k]??k,value:n,of:a.total}))}/>
    <p className="muted">A finished run is not good work: what people decided is below, and is the quality signal.{a.humanAttempts>0?` ${a.humanAttempts} runs by people are not counted here.`:''}</p>
    <RecordsButton metric="agent_attempts" count={a.total} onOpen={onList} label="Agent runs"/>
   </>}
   <h4>What people decided about agent work</h4>
   <p><strong>{a.reviewedAccepted}</strong> accepted · <strong>{a.reviewedReturned}</strong> returned for changes</p>
   <HowCounted defs={defs} ids={['agents.attempts','agents.reviewed']}/>
  </Sheet>

  <div className="section-title">Human commitment</div>
  <Sheet label="Human commitment">
   {r.commitment.sprints.length===0?<p className="muted">No sprint closed in this period.</p>:<>
    <MeterList caption="Human points completed of committed, per sprint" unit="Human points" rows={r.commitment.sprints.map(s=>({key:s.sprintId,label:s.name,value:s.completedHumanPoints,of:s.committedHumanPoints,text:`${s.completedHumanPoints} of ${s.committedHumanPoints} human points`}))}/>
    <table className="plain-table"><caption className="sr-only">Sprints closed in this period</caption>
     <thead><tr><th>Sprint</th><th>Closed</th><th>Person-executed issues done</th><th>Unpointed</th><th>Agent issues done</th><th>Added · removed · re-estimated · reassigned</th></tr></thead>
     <tbody>{r.commitment.sprints.map(s=><tr key={s.sprintId}><td><a href={hrefFor({name:'sprints',id:s.sprintId})}>{s.name}</a></td><td className="mono">{s.closedAt.slice(0,10)}</td>
      <td>{s.completedHumanIssues} of {s.committedHumanIssues}</td><td>{s.humanUnpointed}</td><td>{s.completedAgentIssues} of {s.committedAgentIssues}</td>
      <td>{s.added} · {s.removed} · {s.estimateChanges} · {s.reassigned}</td></tr>)}</tbody></table>
   </>}
   {r.commitment.notes.map((n,i)=><p key={i} className="muted">{n}</p>)}
   <HowCounted defs={defs} ids={['commitment.sprints']}/>
  </Sheet>

  <div className="section-title">Usage and cost</div>
  <Sheet label="Usage and cost">
   <div className="grid2 stats">
    <div><Stat label="INCURRED IN THE PERIOD" value={dollars(u.cost.amount)} note={`${u.cost.events} usage events${u.cost.status==='partial'?'; at least this much, some could not be priced':u.cost.status==='unpriced'?'; none could be priced':''}`}/></div>
    {!u.filtered&&<div><Stat label="CHARGED TO NO ISSUE" value={u.unattributed} note="usage events in the period"/></div>}
    <div><Stat label="AVERAGE PER ACCEPTED ISSUE" value={dollars(c.average)} note={`over the ${c.complete} of ${c.issues} accepted issues that are fully priced`}/><RecordsButton metric="cost_per_accepted" count={c.issues} onOpen={onList} label="Cost of accepted work"/></div>
    <div><Stat label="ACCEPTED WORK, WHOLE COST" value={dollars(c.completeTotal)} note={c.floorTotal&&c.floorTotal!==c.completeTotal?`at least ${dollars(c.floorTotal)} with the partly priced`:'fully priced issues'}/></div>
   </div>
   {(c.partial+c.unpriced+c.noUsage)>0&&<p className="muted">Not in the average: {c.partial} partly priced, {c.unpriced} unpriced, {c.noUsage} with no usage recorded.</p>}
   <p className="muted">“Incurred in the period” is usage that happened in it, whichever issue it belongs to. “Accepted work” is the whole cost of the issues accepted in it, at any time, failed and reworked runs included. Both are estimates at API list prices, not an invoice.</p>
   {u.cost.models.length>0&&<table className="plain-table"><caption className="sr-only">Usage incurred by model</caption><thead><tr><th>Model</th><th>Events</th><th>Estimated</th></tr></thead>
    <tbody>{u.cost.models.map(m=><tr key={m.provider+m.model}><td>{m.provider||'unknown provider'} · {m.model||'unknown model'}</td><td>{compact(m.events)}</td><td>{dollars(m.amount)}{m.status!=='complete'?` (${m.status})`:''}</td></tr>)}</tbody></table>}
   {u.cost.notes.length>0&&<ul className="bullets small">{u.cost.notes.map((n,i)=><li key={i}>{n}</li>)}</ul>}
   <HowCounted defs={defs} ids={['usage.incurred','cost.per_accepted']}/>
  </Sheet>

  <div className="section-title">Forecasts</div>
  <Sheet label="Forecasts">
   {r.forecast.accepted===0?<p className="muted">No accepted work to compare.</p>:<>
    <table className="plain-table"><caption className="sr-only">Recorded tokens against forecasts, accepted issues</caption>
     <thead><tr><th>Recorded tokens were…</th><th>Against the original forecast</th><th>Against the current forecast</th></tr></thead>
     <tbody>{([['Within the range','within'],['Over the likely figure','overLikely'],['Over the high figure','overHigh'],['Unknown (no token figure)','unknown'],['No forecast','none']] as const).map(([l,k])=>
      <tr key={k}><th scope="row">{l}</th><td>{r.forecast.baseline[k]}</td><td>{r.forecast.current[k]}</td></tr>)}</tbody></table>
    {(r.forecast.baseline.incompleteObserved+r.forecast.current.incompleteObserved)>0&&<p className="muted">Some usage did not report every token category, so for {r.forecast.baseline.incompleteObserved} {r.forecast.baseline.incompleteObserved===1?'issue':'issues'} the recorded figure is a floor and “within” cannot be promised.</p>}
    <p className="muted">In tokens only. Story points are never turned into tokens.</p>
    <RecordsButton metric="forecast" count={r.forecast.accepted} onOpen={onList} label="Forecasts against recorded use"/>
   </>}
   <HowCounted defs={defs} ids={['forecast.accuracy']}/>
  </Sheet>
 </>;
}
