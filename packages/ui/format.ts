// Pure display helpers shared by every screen. No React, no DOM: they are tested on their own.
import type {BudgetLevel,BudgetStatus,ForecastAssessment,TokenRange,UsageTotals} from '../client';

/** The service writes fixed-width stamps with nanoseconds; parse them without relying on engine-specific handling of nine fractional digits. */
export function parseStamp(stamp:string):number|null{
 const m=/^(\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2})(?:\.(\d+))?(Z|[+-]\d{2}:\d{2})$/.exec(stamp);
 if(!m)return null;
 const ms=(m[2]??'').slice(0,3).padEnd(3,'0');
 const t=Date.parse(`${m[1]}.${ms}${m[3]}`);
 return Number.isNaN(t)?null:t;
}

/** "just now", "5m", "3h", "2d" — how long ago, coarse on purpose. */
export function ago(stamp:string,now:number):string{
 const t=parseStamp(stamp);
 if(t===null)return 'unknown';
 const s=Math.max(0,Math.round((now-t)/1000));
 if(s<45)return 'just now';
 if(s<3600)return `${Math.max(1,Math.round(s/60))}m`;
 if(s<86400)return `${Math.round(s/3600)}h`;
 return `${Math.round(s/86400)}d`;
}

/** "in 5m", "in 2h", "expired" — how long until a time. */
export function until(stamp:string,now:number):string{
 const t=parseStamp(stamp);
 if(t===null)return 'unknown';
 const s=Math.round((t-now)/1000);
 if(s<=0)return 'expired';
 if(s<60)return 'in under a minute';
 if(s<3600)return `in ${Math.round(s/60)}m`;
 if(s<86400)return `in ${Math.round(s/3600)}h`;
 return `in ${Math.round(s/86400)}d`;
}

/** 950 → "950", 12 400 → "12.4k", 3 100 000 → "3.1M". null is unknown and is never shown as zero. */
export function compactTokens(n:number|null|undefined):string{
 if(n===null||n===undefined)return '—';
 if(n<1000)return String(n);
 if(n<1_000_000)return `${trim(n/1000)}k`;
 return `${trim(n/1_000_000)}M`;
}
const trim=(v:number)=>(v>=100?Math.round(v):Math.round(v*10)/10).toString();

export interface UsageDigest {
 events:number;
 /** Everything sent as input: fresh, cache reads and cache writes. */
 input:number;output:number;
 /** False when any event did not report some category, so the numbers are a floor, not the whole story. */
 complete:boolean;
 /** Categories that were missing from at least one event, in plain words. */
 missing:string[];
 conflicts:number;contained:number;
}
const CATEGORY_NAMES:Record<string,string>={freshInput:'fresh input',cacheRead:'cache reads',cacheWrite5m:'5-minute cache writes',cacheWrite1h:'1-hour cache writes',output:'output'};

export function digestUsage(t:UsageTotals):UsageDigest{
 return {events:t.events,input:t.freshInput+t.cacheRead+t.cacheWrite5m+t.cacheWrite1h,output:t.output,complete:t.complete,
  missing:Object.entries(t.unknown).filter(([,n])=>n>0).map(([k])=>CATEGORY_NAMES[k]??k),conflicts:t.conflicts,contained:t.contained};
}

/** One honest sentence about usage; never implies completeness it does not have. */
export function usageSentence(t:UsageTotals):string{
 const d=digestUsage(t);
 if(!d.events)return 'No usage recorded.';
 const base=`${compactTokens(d.input)} in · ${compactTokens(d.output)} out · ${d.events} ${d.events===1?'event':'events'}`;
 return d.complete?base:`${base} · partial (not reported: ${d.missing.join(', ')})`;
}

export type Route={name:'backlog';id?:string}|{name:'notifications'}|{name:'updates'}|{name:'settings'}|{name:'usage'}|{name:'issues';id?:string}|{name:'reviews';id?:string}|{name:'teammates';id?:string}|{name:'connections'}|{name:'fields'}|{name:'templates'}|{name:'inbox'}|{name:'projects';id?:string;tab?:ProjectTab}|{name:'sprints';id?:string}|{name:'appearance'}|{name:'import'}|{name:'analytics'}|{name:'workspaces'}|{name:'notfound';path:string};
/** The tabs of one project; Overview is the project's own address. */
export const PROJECT_TABS=['issues','backlog','insights','history'] as const;
export type ProjectTab=typeof PROJECT_TABS[number];
export const ROUTE_NAMES=['issues','backlog','reviews','teammates','connections','fields','templates','usage','inbox','projects','sprints','appearance','import','analytics','workspaces','settings','notifications','updates'] as const;

/** Hash routes: #/issues, #/reviews, #/reviews/<id>, #/teammates/<id>. Anything else is the issue list. */
export function parseRoute(hash:string):Route{
 const parts=hash.replace(/^#\/?/,'').split('/').filter(Boolean).map(p=>{try{return decodeURIComponent(p)}catch{return p}});
 const [name,id]=parts;
 if(name==='settings'&&id==='notifications'&&parts.length===2)return {name:'notifications'};
 if(name==='settings'&&id==='updates'&&parts.length===2)return {name:'updates'};
 if(name==='settings'&&parts.length===1)return {name};
 if(name==='connections'||name==='usage'||name==='fields'||name==='templates'||name==='inbox'||name==='appearance'||name==='import'||name==='analytics'||name==='workspaces')return {name};
 if(name==='projects'&&id&&parts.length>=3){const tab=parts.length===3?PROJECT_TABS.find(t=>t===parts[2]):undefined;return tab?{name,id,tab}:{name:'notfound',path:parts.join('/').slice(0,200)}}
 if(name==='reviews'||name==='teammates'||name==='issues'||name==='projects'||name==='sprints'||name==='backlog')return id?{name,id}:{name};
 // An address Tiimi does not have is said, not silently replaced by the issue list.
 return name?{name:'notfound',path:parts.join('/').slice(0,200)}:{name:'issues'};
}
export function hrefFor(r:Route):string{
 if(r.name==='notfound')return '#/'+r.path;
 if(r.name==='notifications')return '#/settings/notifications';
 if(r.name==='updates')return '#/settings/updates';
 return '#/'+r.name+('id' in r&&r.id?'/'+encodeURIComponent(r.id):'')+(r.name==='projects'&&r.id&&r.tab?'/'+r.tab:'');
}

/** "stale_submission: You reviewed a different version…" → the sentence, for people. The code stays available on the error. */
export function errorText(e:unknown):string{
 const raw=e instanceof Error?e.message:String(e);
 return raw.replace(/^[a-z][a-z_]*: /,'');
}
export const errorCode=(e:unknown):string=>(e as {code?:string})?.code??'';
export const errorField=(e:unknown):string=>(e as {field?:string})?.field??'';

export type Tone='neutral'|'note'|'blue'|'rose'|'sage';
export interface ConnectionLook {label:string;tone:Tone;/** What a person should understand from it, in a sentence. */summary:string}
/**
 * How a connection is shown. "Collecting" is said only when it is enabled and the last check read a real
 * usage record; anything else says what is actually true, so the screen never claims a working integration.
 */
export function connectionLook(c:{enabled:boolean;status:string;detail:string}|null):ConnectionLook{
 if(!c)return {label:'Not connected',tone:'neutral',summary:'Tiimi is not reading this tool’s logs.'};
 if(c.enabled&&c.status==='available')return {label:'Collecting',tone:'sage',summary:'Usage from sessions linked to work is read every few seconds.'};
 switch(c.status){
  case 'available':return {label:'Ready to enable',tone:'blue',summary:'Usage records were read from a real log. Nothing is collected until you enable it.'};
  case 'not_found':return {label:'Not found',tone:'rose',summary:c.detail||'The folder does not exist.'};
  case 'unreadable':return {label:'Cannot read',tone:'rose',summary:c.detail||'Tiimi cannot read the folder.'};
  case 'unrecognized':return {label:'Format not understood',tone:'rose',summary:c.detail||'The logs could not be read.'};
  case 'unverified':return {label:'Not confirmed',tone:'note',summary:c.detail||'No session log has confirmed the format yet.'};
 }
 return {label:'Not checked',tone:'neutral',summary:'It has not been checked yet.'};
}

export interface T3Look {label:string;tone:'sage'|'rose'|'note'|'neutral';summary:string}
/**
 * How the link to a T3 Code server reads. "Connected" is shown only when the service recorded a successful
 * check; every other state says what is wrong and what to do. Nothing here says Tiimi can launch work.
 */
export function t3Look(l:{status:string;detail:string}|null):T3Look{
 if(!l)return {label:'Not connected',tone:'neutral',summary:'Tiimi is not linked to a T3 Code server.'};
 switch(l.status){
  case 'connected':return {label:'Connected',tone:'sage',summary:'The server accepted the sign-in and reported its capabilities.'};
  case 'sign_in_ended':return {label:'Sign-in ended',tone:'rose',summary:l.detail||'The sign-in no longer works. Sign in again.'};
  case 'credential_missing':return {label:'Sign-in missing',tone:'rose',summary:l.detail||'The sign-in is no longer in your Keychain. Sign in again.'};
  case 'unreachable':return {label:'Not reachable',tone:'note',summary:l.detail||'T3 could not be reached. Is it running?'};
  case 'not_t3':return {label:'Not a T3 server',tone:'rose',summary:l.detail||'The address did not answer as T3 Code.'};
 }
 return {label:'Unknown state',tone:'note',summary:l.detail||'The link is in a state this version does not recognise.'};
}
export interface RunLook {label:string;tone:'sage'|'rose'|'note'|'blue'|'neutral';summary:string}
/**
 * How a run started in T3 reads. T3's own status is shown for what it is; nothing here says the work is good
 * or accepted, because a finished run is neither. Unknown statuses say so rather than guess.
 */
export function runLook(r:{phase:string;t3Status:string;outcome:string;cancelRequestedAt:string|null;cancelAcknowledgedAt:string|null;launchTries:number}):RunLook{
 if(r.phase==='launching')return r.cancelRequestedAt?{label:'Stop requested',tone:'note',summary:'Waiting for T3 to confirm the launch so it can be stopped.'}:{label:'Starting',tone:'note',summary:r.launchTries?`T3 has not confirmed the launch yet (${r.launchTries} ${r.launchTries===1?'try':'tries'}). Tiimi keeps trying with the same key, so it cannot start twice.`:'Waiting for T3 to confirm the launch.'};
 if(r.phase==='ended'){
  switch(r.outcome){
   case 'completed':return {label:'Completed in T3',tone:'blue',summary:'T3 says the run finished. That is not acceptance, and nothing was submitted for review: read the thread in T3 and decide.'};
   case 'failed':return {label:'Failed',tone:'rose',summary:'T3 says the run failed.'};
   case 'rolled_back':return {label:'Rolled back',tone:'rose',summary:'T3 rolled the run back.'};
   case 'cancelled':case 'interrupted':return {label:'Stopped',tone:'neutral',summary:r.cancelRequestedAt?'The run was stopped from Tiimi.':'The run was stopped in T3.'};
   case 'launch_abandoned':return {label:'Launch never confirmed',tone:'rose',summary:'T3 never confirmed the launch. A thread may exist in T3: look for the marker in its title and stop it if it does.'};
   case 'lease_lapsed':return {label:'Ended',tone:'neutral',summary:'The claim under the run ended.'};
  }
  return {label:'Ended',tone:'neutral',summary:'The run ended.'};
 }
 if(r.cancelRequestedAt)return r.cancelAcknowledgedAt?{label:'Stopping',tone:'note',summary:'T3 acknowledged the stop request. The run is not stopped until T3 says it ended.'}:{label:'Stop requested',tone:'note',summary:'The stop request has not reached T3 yet; Tiimi keeps trying.'};
 switch(r.t3Status){
  case 'preparing':case 'queued':case 'starting':return {label:'Starting in T3',tone:'sage',summary:'T3 is getting the run ready.'};
  case 'running':return {label:'Running in T3',tone:'sage',summary:'T3 says the run is working.'};
  case 'waiting':return {label:'Waiting in T3',tone:'note',summary:'T3 says the run is waiting for input in T3.'};
  case 'unknown':return {label:'Unknown status',tone:'note',summary:'T3 reported a status Tiimi does not recognise, so it is left as it is.'};
 }
 return {label:'Running',tone:'sage',summary:'Tiimi has not heard a status yet.'};
}

/** When a sign-in ends, in words a person acts on; the end time is the server's own statement. */
export function t3Expiry(l:{expiresAt:string|null;expiresSoon:boolean;status:string},now:number):string{
 if(!l.expiresAt)return 'The server did not say when it ends.';
 const t=parseStamp(l.expiresAt);
 if(t===null)return 'The server did not say when it ends.';
 const days=Math.ceil((t-now)/86400000);
 if(l.status==='sign_in_ended'||t<=now)return 'Ended. T3 does not renew a sign-in: sign in again.';
 if(days<=1)return 'Ends within a day. T3 does not renew it: sign in again before then.';
 return l.expiresSoon?`Ends in ${days} days. T3 does not renew it: sign in again before then.`:`Ends in ${days} days.`;
}

/** "$0.0172", "$12.34": exact dollars from the service, shown with as many places as the size needs and never fewer than two. */
export function dollars(amount:string):string{
 const n=Number(amount);
 if(!Number.isFinite(n))return '$'+amount;
 if(n>=100)return '$'+n.toFixed(2);
 if(n>=1)return '$'+n.toFixed(2);
 const fixed=n.toFixed(4).replace(/0+$/,'');
 return '$'+(fixed.split('.')[1]?.length>=2?fixed:n.toFixed(2));
}
export interface CostLine {text:string;/** Whether the figure is the whole cost. Only "complete" is. */qualifier:'complete'|'floor'|'unpriced'|'none'}
/**
 * The one way a cost is worded. A partial figure is always "at least", an unpriced one is never a number,
 * and a complete one still says it is an estimate, so no screen can show a bare amount.
 */
export function costLine(c:{status:string;amount:string|null}):CostLine{
 switch(c.status){
  case 'none':return {text:'No usage recorded',qualifier:'none'};
  case 'complete':return {text:`≈ ${dollars(c.amount??'0')} estimated`,qualifier:'complete'};
  case 'partial':return {text:`at least ${dollars(c.amount??'0')} estimated`,qualifier:'floor'};
 }
 return {text:'Not priced',qualifier:'unpriced'};
}

/** "60k", "1.5M", "60,000" or "60000" → a count; "" → null (not stated); anything else → undefined (not understood). */
export function parseTokenCount(raw:string):number|null|undefined{
 const t=raw.trim().toLowerCase().replace(/[,_ ]/g,'');
 if(t==='')return null;
 const m=/^(\d+(?:\.\d+)?)([km]?)$/.exec(t);
 if(!m)return undefined;
 const n=Number(m[1])*(m[2]==='k'?1_000:m[2]==='m'?1_000_000:1);
 return Number.isFinite(n)&&n>=0&&n<=1_000_000_000_000?Math.round(n):undefined;
}

/** "40k–90k, likely 60k": only what was actually stated. */
export function rangeText(r:TokenRange):string{
 const {low,likely,high}=r,c=compactTokens;
 const span=low!==null&&high!==null?`${c(low)}–${c(high)}`:low!==null?`from ${c(low)}`:high!==null?`up to ${c(high)}`:'';
 const mid=likely!==null?(span?`, likely ${c(likely)}`:`likely ${c(likely)}`):'';
 return (span+mid)||'no token figure';
}

/** Where observed use stands against the forecast, never stronger than the evidence: a lower bound cannot be "within". */
export function positionText(a:ForecastAssessment):string{
 switch(a.position){
  case 'none':return 'No forecast.';
  case 'unknown':return 'The forecast is unknown, so there is nothing to compare with.';
  case 'over_high':return 'Past the high figure.';
  case 'over_likely':return 'Past the likely figure.';
 }
 return a.observedIsFloor?'Within the forecast so far, but observed use is only a lower bound.':'Within the forecast so far.';
}

export function confidenceText(c:string):string{
 return c?`Stated confidence: ${c}. A judgment, not a measured probability.`:'No confidence stated.';
}

export interface LevelLook {label:string;tone:Tone}
/** A budget level in words. "Within budget" is said only when everything was measured; otherwise it is "unverified". */
export function budgetLevelLook(l:BudgetLevel):LevelLook{
 switch(l){
  case 'ok':return {label:'Within budget',tone:'sage'};
  case 'unverified':return {label:'Unverified: some use is not measured',tone:'note'};
  case 'approaching':return {label:'Approaching the limit',tone:'note'};
  case 'exceeded':return {label:'Over the limit',tone:'rose'};
 }
}
const WINDOW_WORDS={lifetime:'in total',day:'per day',week:'per week',month:'per month'} as const;
export const budgetWhat=(b:{metric:string;window:keyof typeof WINDOW_WORDS;scopeLabel:string})=>`${b.metric==='tokens'?'Tokens':'Estimated cost'} ${WINDOW_WORDS[b.window]} · ${b.scopeLabel}`;
/** "850k of 1M tokens (85%)", "at least $8.00 of $10.00 (80%)": a floor is always said to be one. */
export function budgetMeasureText(s:BudgetStatus):string{
 const money=s.budget.metric==='estimated_cost',v=money?dollars(s.measured.value):compactTokens(Number(s.measured.value)),l=money?dollars(s.budget.limit):compactTokens(Number(s.budget.limit));
 const pct=Math.round(s.fraction*100);
 return `${s.measured.complete?'':'at least '}${v} of ${l}${money?'':' tokens'} (${pct}%)`;
}

/** Where a notice leads: the submission for review notices, the budget screen for budgets, the project, milestone's project or sprint for those, otherwise the issue. */
export function inboxTarget(n:{kind:string;issueId?:string;subjectKind:string;subjectId:string;detail?:Record<string,unknown>}):Route|null{
 if(n.kind==='budget_alert')return {name:'usage'};
 if(n.subjectKind==='project')return {name:'projects',id:n.subjectId};
 if(n.subjectKind==='milestone')return typeof n.detail?.projectId==='string'&&n.detail.projectId?{name:'projects',id:n.detail.projectId}:{name:'projects'};
 if(n.subjectKind==='sprint')return {name:'sprints',id:n.subjectId};
 if(n.kind==='review_requested'&&n.subjectKind==='submission')return {name:'reviews',id:n.subjectId};
 return n.issueId?{name:'issues',id:n.issueId}:null;
}

/** Every problem a refusal lists (a request with several things wrong names them all), or the one message. */
export function errorProblems(e:unknown):string[]{
 const d=(e as {details?:{problems?:{message?:string}[]}})?.details;
 const list=(d?.problems??[]).map(p=>p.message??'').filter(Boolean);
 return list.length?list:[errorText(e)];
}
