import {useEffect,useState} from 'react';
import type {CostSummary,Issue,TiimiClient,UsageSummary} from '../../../../packages/client';
import {costLine,usageSentence} from '../../../../packages/ui/format';
import {CostBlock} from './Cost';

/** What the issue has consumed, from the usage ledger, with its estimated cost and what that estimate rests on. */
export function UsagePanel({client,issue,tick}:{client:TiimiClient;issue:Issue;tick:number}){
 const [usage,setUsage]=useState<UsageSummary|null>(null),[cost,setCost]=useState<CostSummary|null>(null),[failed,setFailed]=useState(false);
 useEffect(()=>{let alive=true;setFailed(false);
  client.usageSummary({issueId:issue.id}).then(u=>{if(alive)setUsage(u)}).catch(()=>{if(alive)setFailed(true)});
  client.usageCost({issueId:issue.id}).then(c=>{if(alive)setCost(c)}).catch(()=>{if(alive)setCost(null)});
  return()=>{alive=false}},[client,issue.id,tick]);
 return <div aria-label="Usage"><div className="section-title">Usage</div>{failed?<p className="muted">Usage is unavailable right now.</p>:!usage?<p className="muted">Loading usage…</p>:<>
  <p>{usageSentence(usage.totals)}</p>
  {usage.totals.conflicts>0&&<p className="muted">{usage.totals.conflicts} {usage.totals.conflicts===1?'event was':'events were'} reported differently by different sources; the most trusted source is shown.</p>}
  {usage.attempts.length>1&&<ul className="bullets">{usage.attempts.map(a=><li key={a.attemptId}>Attempt {a.number} ({a.state}): {usageSentence(a.totals)}</li>)}</ul>}
  {cost&&cost.status!=='none'&&<details className="cost"><summary>Cost: {costLine(cost).text}</summary><CostBlock cost={cost} canManage={false} onAddRate={()=>{}}/><p className="muted">To state a rate of your own, open <a href="#/usage">Usage</a>.</p></details>}
  {(!cost||cost.status==='none')&&<p className="muted">Tokens only; no cost to estimate yet.</p>}</>}</div>;
}
