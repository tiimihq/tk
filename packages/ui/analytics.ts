// Analytics, front-end half (B041). Pure helpers: the period a person picks, how figures are worded, and the CSV.
// Nothing here computes a metric: the service does (B040), and these only present what it returned.
import type {MetricDefinition,MetricRecord,MetricsQuery,MetricsReport,Ratio,Spread} from '../client';

export const PERIODS=[['7','Last 7 days'],['30','Last 30 days'],['90','Last 90 days'],['365','Last 365 days'],['custom','Custom dates']] as const;
export type Period=typeof PERIODS[number][0];

const DAY=86_400_000;

/** The window for a period. Preset periods end now; custom dates are whole local days, both included. */
export function windowFor(period:Period,now:Date,custom?:{from:string;to:string}):{from:string;to:string}|null{
 if(period!=='custom'){
  const to=new Date(now.getTime()),from=new Date(now.getTime()-Number(period)*DAY);
  return {from:from.toISOString(),to:to.toISOString()};
 }
 if(!custom||!/^\d{4}-\d{2}-\d{2}$/.test(custom.from)||!/^\d{4}-\d{2}-\d{2}$/.test(custom.to))return null;
 const [fy,fm,fd]=custom.from.split('-').map(Number),[ty,tm,td]=custom.to.split('-').map(Number);
 const from=new Date(fy,fm-1,fd),to=new Date(ty,tm-1,td+1); // the day after the last day, excluded
 if(Number.isNaN(from.getTime())||Number.isNaN(to.getTime())||to<=from)return null;
 return {from:from.toISOString(),to:to.toISOString()};
}

/** A duration in words a person reads at a glance. */
export function duration(ms:number|null|undefined):string{
 if(ms==null)return '—';
 if(ms<60_000)return 'under a minute';
 const min=Math.round(ms/60_000);
 if(min<60)return `${min} min`;
 const h=Math.floor(min/60),m=min%60;
 if(h<48)return m?`${h} h ${m} min`:`${h} h`;
 const d=ms/DAY;
 return `${d<10?d.toFixed(1):Math.round(d)} days`;
}

/** "1 of 5 (20%)". With nothing to divide by there is no rate, and it says so instead of 0%. */
export function ratioText(r:Ratio):string{
 if(r.den===0)return 'no rate: nothing to count it against';
 return `${r.num} of ${r.den} (${Math.round(100*r.num/r.den)}%)`;
}

/** Share of the largest value, for a bar's length. */
export function barShare(value:number,max:number):number{
 if(max<=0||value<=0)return 0;
 return Math.min(100,100*value/max);
}

/** 1,284 · 12.9K · 4.2M, for counts that can be large (tokens). Under 10,000 it is written in full. */
export function compact(n:number):string{
 if(Math.abs(n)<10_000)return n.toLocaleString('en-US');
 if(Math.abs(n)<1_000_000)return `${(n/1000).toFixed(n<100_000?1:0).replace(/\.0$/,'')}K`;
 return `${(n/1_000_000).toFixed(1).replace(/\.0$/,'')}M`;
}

export const dollars=(s:string|null):string=>s==null?'—':`$${s}`;

/** A spread in one sentence, never quoting a percentile that was not computed. */
export function spreadLine(s:Spread):string{
 if(s.n===0)return 'Nothing was measured.';
 if(!s.enough)return `${s.n} measured, from ${duration(s.min)} to ${duration(s.max)}. Percentiles need at least 5.`;
 return `Median ${duration(s.median)}; half fall between ${duration(s.p25)} and ${duration(s.p75)}; 9 in 10 within ${duration(s.p90)}. ${s.n} measured.`;
}

export const OUTCOME_LABEL:Record<string,string>={succeeded:'Finished (succeeded)',failed:'Failed',interrupted:'Interrupted',canceled:'Canceled'};
export const EXECUTOR_LABEL:Record<string,string>={human:'A person',agent:'An agent'};

/** Rows of a count map, largest first, ties by name, so the order never depends on the service's map order. */
export function ranked(m:Record<string,number>):[string,number][]{
 return Object.entries(m).sort(([a,x],[b,y])=>y-x||a.localeCompare(b));
}

/** A report for a window in which nothing happened. Used by the fixture, which records no reviewed work. */
export function emptyMetrics(q:MetricsQuery):MetricsReport{
 const sp:Spread={n:0,enough:false,min:null,max:null,p25:null,median:null,p75:null,p90:null};
 const acc={within:0,overLikely:0,overHigh:0,unknown:0,none:0,incompleteObserved:0};
 return {version:1,window:{from:q.from,to:q.to},filters:q,generatedAt:new Date().toISOString(),
  delivery:{accepted:0,byType:{},byExecutor:{},reopenedSince:0,stillAccepted:0,canceled:0,merged:0,closedWithoutReview:0},
  cycle:{spread:sp,unmeasured:0},review:{delay:sp,accepted:0,returned:0,withdrawn:0,returnRate:{num:0,den:0},reopenRate:{num:0,den:0},pending:0,pendingAge:sp,asOf:new Date().toISOString()},
  agents:{attempts:{succeeded:0,failed:0,interrupted:0,canceled:0},total:0,humanAttempts:0,reviewedAccepted:0,reviewedReturned:0},
  commitment:{sprints:[],notes:[]},
  usage:{cost:{currency:'USD',basis:'',amount:null,status:'none',events:0,priced:0,partial:0,unpriced:0,contained:0,models:[],card:{id:'',version:'',checkedAt:'',ageDays:0,basis:'',notModeled:[],sources:[]},notes:[]},unattributed:0,filtered:false},
  costPerAccepted:{issues:0,complete:0,partial:0,unpriced:0,noUsage:0,completeTotal:null,average:null,floorTotal:null,currency:'USD',basis:''},
  forecast:{accepted:0,baseline:acc,current:acc},empty:true,notes:[]};
}

// ---- CSV ----

function cell(v:unknown):string{
 const s=v==null?'':String(v);
 // A cell starting with = + - @ could be run as a formula by a spreadsheet; a leading apostrophe keeps it text.
 const safe=/^[=+\-@\t\r]/.test(s)?`'${s}`:s;
 return /[",\n\r]/.test(safe)?`"${safe.replace(/"/g,'""')}"`:safe;
}
export const csvRow=(cells:unknown[])=>cells.map(cell).join(',');

/**
 * The whole report as CSV: the window and filters first, then one row per figure with what it counts, out of what,
 * and how awkward cases are treated, from the service's own definitions. Durations are in milliseconds.
 */
export function reportCsv(r:MetricsReport,defs:MetricDefinition[]):string{
 const def=(id:string)=>defs.find(d=>d.id===id);
 const rows:unknown[][]=[['Tiimi metrics'],['from (included)',r.window.from],['to (excluded)',r.window.to],['generated',r.generatedAt],
  ['project',r.filters.projectId??'any'],['type',r.filters.type??'any'],['who did the work',r.filters.executor??'anyone'],[],
  ['figure','value','out of','unit','definition id','counts','denominator','treatment']];
 const fig=(name:string,value:unknown,outOf:unknown,unit:string,id:string)=>{const d=def(id);rows.push([name,value,outOf,unit,id,d?.counts??'',d?.denominator??'',d?.treatment??''])};
 const d=r.delivery,v=r.review,a=r.agents,c=r.costPerAccepted;
 fig('Accepted issues',d.accepted,'','issues','delivery.accepted');
 for(const [t,n] of ranked(d.byType))fig(`Accepted issues: ${t}`,n,d.accepted,'issues','delivery.accepted');
 for(const [k,n] of ranked(d.byExecutor))fig(`Accepted issues: done by ${k}`,n,d.accepted,'issues','delivery.accepted');
 fig('Reopened since',d.reopenedSince,d.accepted,'issues','delivery.reopened_since');
 fig('Canceled',d.canceled,'','issues','delivery.canceled');
 fig('Canceled: merged duplicates',d.merged,d.canceled,'issues','delivery.canceled');
 fig('Closed without review',d.closedWithoutReview,'','issues','delivery.closed_without_review');
 const spread=(name:string,s:Spread,id:string)=>{
  fig(`${name}: measured`,s.n,'','measurements',id);
  for(const [k,val] of [['min',s.min],['p25',s.p25],['median',s.median],['p75',s.p75],['p90',s.p90],['max',s.max]] as const)fig(`${name}: ${k}`,val??'','','milliseconds',id);
 };
 spread('Cycle time',r.cycle.spread,'cycle.time');
 fig('Cycle time: unmeasured',r.cycle.unmeasured,d.accepted,'issues','cycle.time');
 spread('Review delay',v.delay,'review.delay');
 fig('Review: accepted',v.accepted,'','responses','review.return_rate');
 fig('Review: returned',v.returned,v.returnRate.den,'responses','review.return_rate');
 fig('Review: withdrawn by the worker',v.withdrawn,'','submissions','review.delay');
 fig('Reopen rate',v.reopenRate.num,v.reopenRate.den,'issues','review.reopen_rate');
 fig(`Waiting for review as of ${v.asOf}`,v.pending,'','submissions','review.pending');
 for(const [k,n] of ranked(a.attempts))fig(`Agent attempts: ${k}`,n,a.total,'attempts','agents.attempts');
 fig('Attempts by people (not in the agent figures)',a.humanAttempts,'','attempts','agents.attempts');
 fig('Agent work accepted',a.reviewedAccepted,a.reviewedAccepted+a.reviewedReturned,'responses','agents.reviewed');
 fig('Agent work returned',a.reviewedReturned,a.reviewedAccepted+a.reviewedReturned,'responses','agents.reviewed');
 for(const s of r.commitment.sprints){
  fig(`Sprint ${s.name}: human points completed`,s.completedHumanPoints,s.committedHumanPoints,'human points','commitment.sprints');
  fig(`Sprint ${s.name}: agent issues completed`,s.completedAgentIssues,s.committedAgentIssues,'issues','commitment.sprints');
  fig(`Sprint ${s.name}: scope added / removed / re-estimated / reassigned`,`${s.added} / ${s.removed} / ${s.estimateChanges} / ${s.reassigned}`,'','changes','commitment.sprints');
 }
 fig('Usage incurred: estimated cost',r.usage.cost.amount??'','',`${r.usage.cost.currency}, ${r.usage.cost.status}`,'usage.incurred');
 fig('Usage incurred: events',r.usage.cost.events,'','events','usage.incurred');
 if(!r.usage.filtered)fig('Usage charged to no issue',r.usage.unattributed,r.usage.cost.events,'events','usage.incurred');
 fig('Cost of accepted work: average per fully priced issue',c.average??'',c.complete,c.currency,'cost.per_accepted');
 fig('Cost of accepted work: fully priced total',c.completeTotal??'',c.complete,c.currency,'cost.per_accepted');
 fig('Cost of accepted work: at least (with partly priced)',c.floorTotal??'',c.complete+c.partial,c.currency,'cost.per_accepted');
 fig('Cost of accepted work: partly priced issues',c.partial,c.issues,'issues','cost.per_accepted');
 fig('Cost of accepted work: unpriced issues',c.unpriced,c.issues,'issues','cost.per_accepted');
 fig('Cost of accepted work: issues with no usage',c.noUsage,c.issues,'issues','cost.per_accepted');
 for(const [which,f] of [['original',r.forecast.baseline],['current',r.forecast.current]] as const){
  for(const [k,n] of [['within',f.within],['over likely',f.overLikely],['over high',f.overHigh],['unknown',f.unknown],['no forecast',f.none],['usage incomplete',f.incompleteObserved]] as const)
   fig(`Forecast (${which}): ${k}`,n,r.forecast.accepted,'issues','forecast.accuracy');
 }
 return rows.map(csvRow).join('\r\n')+'\r\n';
}

/** The records behind one figure as CSV. */
export function recordsCsv(name:string,records:MetricRecord[]):string{
 const rows:unknown[][]=[[name],['issue','title','when','what','duration (ms)','amount (USD)','note']];
 for(const x of records)rows.push([x.identifier,x.title,x.at,x.label??'',x.durationMs??'',x.amount??'',x.note??'']);
 return rows.map(csvRow).join('\r\n')+'\r\n';
}

/** A data: link for a CSV, so saving it needs no file access from the app. */
export const csvHref=(csv:string)=>'data:text/csv;charset=utf-8,'+encodeURIComponent(csv);
