import {useEffect,useState,type FormEvent} from 'react';
import type {BudgetAlert,BudgetMetric,BudgetScope,BudgetStatus,BudgetWindow,Hello,Teammate,TiimiClient} from '../../../../packages/client';
import {ago,budgetLevelLook,budgetMeasureText,budgetWhat,dollars,compactTokens,errorText} from '../../../../packages/ui/format';
import {Badge,Button,Notice} from '../ui';

export function BudgetCard({s,now,canManage,busy,onRetire}:{s:BudgetStatus;now:number;canManage:boolean;busy:boolean;onRetire:()=>void}){
 const look=budgetLevelLook(s.level),b=s.budget,pct=Math.min(100,Math.round(s.fraction*100));
 return <article className="sheet" aria-label={budgetWhat(b)}>
  <div className="top"><h3>{budgetWhat(b)}</h3><Badge tone={look.tone}>{look.label}</Badge></div>
  <p><strong>{budgetMeasureText(s)}</strong>{s.windowStart&&s.windowEnd?<span className="muted"> · {s.windowStart.slice(0,10)} to {s.windowEnd.slice(0,10)} ({b.timezone})</span>:null}</p>
  <div role="progressbar" aria-label={`${budgetWhat(b)} used`} aria-valuemin={0} aria-valuemax={100} aria-valuenow={pct} className={`bar ${s.level}`}><span style={{width:`${pct}%`}}/></div>
  <p className="muted">Warns at {b.warnPercent}% of {b.metric==='tokens'?`${compactTokens(Number(b.limit))} tokens`:dollars(b.limit)}.{b.note?` ${b.note}`:''}{s.observedThrough?` Newest usage counted: ${ago(s.observedThrough,now)} ago.`:' No usage in this window yet.'}</p>
  {s.notes.map((n,i)=><p key={i} className="muted">{n}</p>)}
  <p className="muted" data-testid="enforcement">{s.enforcement.statement}</p>
  {canManage&&<div className="actions"><Button disabled={busy} onClick={onRetire}>RETIRE THIS BUDGET</Button></div>}
 </article>;
}

export function BudgetForm({team,busy,onSave,onCancel}:{team:Teammate[];busy:boolean;onSave:(v:{scope:BudgetScope;scopeId?:string;metric:BudgetMetric;window:BudgetWindow;limit:string;warnPercent?:number;note?:string})=>void;onCancel:()=>void}){
 const agents=team.filter(t=>t.kind==='agent'&&t.active);
 const [scope,setScope]=useState<BudgetScope>('workspace'),[target,setTarget]=useState(''),[metric,setMetric]=useState<BudgetMetric>('tokens'),[win,setWin]=useState<BudgetWindow>('month'),[limit,setLimit]=useState(''),[warn,setWarn]=useState('80'),[note,setNote]=useState('');
 function submit(e:FormEvent){e.preventDefault();onSave({scope,scopeId:scope==='workspace'?undefined:(scope==='agent'?(target||agents[0]?.id):target.trim()),metric,window:win,limit:limit.trim(),warnPercent:Number(warn)||undefined,note:note.trim()||undefined})}
 return <form className="sheet work-form" onSubmit={submit} aria-label="Add a budget">
  <h3>Add a budget</h3>
  <p className="muted">A budget warns when measured use reaches a line. It cannot stop anything: Tiimi sees usage after it has happened.</p>
  <div className="grid2">
   <label>What does it govern?<select value={scope} onChange={e=>{setScope(e.target.value as BudgetScope);setTarget('')}}><option value="workspace">The whole workspace</option><option value="agent">One agent</option><option value="issue">One issue</option></select></label>
   {scope==='agent'&&<label>Agent<select value={target||agents[0]?.id||''} onChange={e=>setTarget(e.target.value)}>{agents.map(a=><option key={a.id} value={a.id}>{a.name}</option>)}</select></label>}
   {scope==='issue'&&<label>Issue (an identifier such as TI-12)<input required value={target} onChange={e=>setTarget(e.target.value)}/></label>}
   <label>Measured in<select value={metric} onChange={e=>setMetric(e.target.value as BudgetMetric)}><option value="tokens">Tokens</option><option value="estimated_cost">Estimated cost (list prices)</option></select></label>
   <label>Over<select value={win} onChange={e=>setWin(e.target.value as BudgetWindow)}><option value="lifetime">All time</option><option value="day">Each day</option><option value="week">Each week (from Monday)</option><option value="month">Each month</option></select></label>
   <label>{metric==='tokens'?'Limit (tokens, a whole number)':'Limit (dollars)'}<input required inputMode="decimal" value={limit} onChange={e=>setLimit(e.target.value)}/></label>
   <label>Warn at (% of the limit)<input inputMode="numeric" value={warn} onChange={e=>setWarn(e.target.value)}/></label>
  </div>
  <label>Note (optional)<input maxLength={300} value={note} onChange={e=>setNote(e.target.value)}/></label>
  <div className="actions"><Button tone="primary" type="submit" disabled={busy||!limit.trim()||(scope==='issue'&&!target.trim())||(scope==='agent'&&!(target||agents[0]?.id))}>SAVE BUDGET</Button><Button onClick={onCancel}>CANCEL</Button></div>
 </form>;
}

export function AlertRow({a,now,canManage,busy,onAck}:{a:BudgetAlert;now:number;canManage:boolean;busy:boolean;onAck:()=>void}){
 const over=a.level==='exceeded';
 return <li className={`alert-row${a.ack?' acked':''}`}>
  <Badge tone={over?'rose':'note'}>{over?'Over the limit':'Approaching the limit'}</Badge> {budgetWhat(a.budget)}: {a.complete?'':'at least '}{a.budget.metric==='tokens'?compactTokens(Number(a.value)):dollars(a.value)} of {a.budget.metric==='tokens'?compactTokens(Number(a.budget.limit)):dollars(a.budget.limit)}
  <span className="muted"> · {ago(a.at,now)} ago{a.budget.retiredAt?' · budget since retired':''}</span>
  {a.ack?<span className="muted"> · acknowledged</span>:canManage&&<> <Button disabled={busy} onClick={onAck}>ACKNOWLEDGE</Button></>}
 </li>;
}

export function Budgets({client,hello,team,tick,onChanged}:{client:TiimiClient;hello?:Hello;team:Teammate[];tick:number;onChanged:()=>void}){
 const [list,setList]=useState<BudgetStatus[]|null>(null),[alerts,setAlerts]=useState<BudgetAlert[]>([]),[error,setError]=useState(''),[busy,setBusy]=useState(false),[adding,setAdding]=useState(false),[notice,setNotice]=useState(''),[now,setNow]=useState(Date.now());
 const canManage=hello?.actor.kind==='human';
 useEffect(()=>{const t=setInterval(()=>setNow(Date.now()),30000);return()=>clearInterval(t)},[]);
 useEffect(()=>{if(!hello)return;let alive=true;client.budgets().then(l=>{if(alive){setList(l);setError('')}}).catch(e=>{if(alive)setError(errorText(e))});client.budgetAlerts().then(a=>{if(alive)setAlerts(a)}).catch(()=>{});return()=>{alive=false}},[client,hello,tick]);
 async function act(fn:()=>Promise<unknown>,done:string){setBusy(true);setError('');setNotice('');try{await fn();setNotice(done);onChanged()}catch(e){setError(errorText(e))}finally{setBusy(false)}}
 const open=alerts.filter(a=>!a.ack);
 return <div aria-label="Budgets">
  <div className="section-title">Budgets</div>
  <p className="muted">A budget warns when measured use reaches a line. It never stops anything: Tiimi observes usage after it happens.</p>
  {error&&<Notice kind="alert">{error}</Notice>}
  {notice&&<Notice kind="status">{notice}</Notice>}
  {open.length>0&&<Notice kind="status"><strong>{open.length} {open.length===1?'warning needs':'warnings need'} a look.</strong><ul className="bullets">{open.map(a=><AlertRow key={a.id} a={a} now={now} canManage={!!canManage} busy={busy} onAck={()=>act(()=>client.ackBudgetAlert({operationId:crypto.randomUUID(),id:a.id}),'Acknowledged.')}/>)}</ul></Notice>}
  {canManage&&!adding&&<div className="actions"><Button tone="primary" onClick={()=>setAdding(true)}>ADD A BUDGET…</Button></div>}
  {adding&&canManage&&<BudgetForm team={team} busy={busy} onCancel={()=>setAdding(false)} onSave={v=>act(async()=>{await client.setBudget({operationId:crypto.randomUUID(),...v});setAdding(false)},'Budget saved.')}/>}
  {list===null?<p className="muted" aria-live="polite">Loading…</p>:list.length===0?<p className="muted">No budgets yet.</p>:list.map(s=><BudgetCard key={s.budget.id} s={s} now={now} canManage={!!canManage} busy={busy} onRetire={()=>act(()=>client.retireBudget({operationId:crypto.randomUUID(),id:s.budget.id}),'Budget retired. Its past warnings are kept.')}/>)}
  {alerts.some(a=>a.ack)&&<details><summary>Earlier warnings ({alerts.filter(a=>a.ack).length})</summary><ul className="bullets">{alerts.filter(a=>a.ack).map(a=><AlertRow key={a.id} a={a} now={now} canManage={false} busy={false} onAck={()=>{}}/>)}</ul></details>}
 </div>;
}
