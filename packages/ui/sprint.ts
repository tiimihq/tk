// Sprint planning helpers as pure functions: dates, capacity wording and the carryover request. No React, no client.
import type {Carryover,SprintCapacity,SprintState,Status} from '../client';

const pad=(n:number)=>String(n).padStart(2,'0');
/** A local calendar day as YYYY-MM-DD. */
export const dayOf=(d:Date)=>`${d.getFullYear()}-${pad(d.getMonth()+1)}-${pad(d.getDate())}`;
/** Today and the day thirteen days later: a two-week sprint, both days inclusive. */
export function defaultRange(now=new Date()):{start:string;end:string}{
 const end=new Date(now.getFullYear(),now.getMonth(),now.getDate()+13);
 return {start:dayOf(now),end:dayOf(end)};
}
export const windowText=(s:{startDay:string;endDay:string;timezone:string})=>`${s.startDay} to ${s.endDay} (both days included) · ${s.timezone}`;

export const STATE_NAMES:Record<SprintState,string>={planned:'Planned',active:'Active',closed:'Closed',canceled:'Canceled'};

/** What a number is measured against, without calling it good or bad: declared capacity is a person's statement. */
export function against(used:number,declared:number|null,noun:string):{text:string;over:boolean}{
 if(declared===null)return {text:`${used} ${noun} committed · no capacity declared`,over:false};
 if(used<=declared)return {text:`${used} of ${declared} ${noun} declared · ${declared-used} left`,over:false};
 return {text:`${used} ${noun} committed against ${declared} declared · ${used-declared} over`,over:true};
}
export const declaredText=(c:SprintCapacity)=>[c.humanPoints!==null&&`${c.humanPoints} human points`,c.agentRuns!==null&&`${c.agentRuns} agent runs`,c.reviews!==null&&`${c.reviews} reviews`].filter(Boolean).join(' · ')||'none declared';

export const unfinished=(s:Status)=>s!=='done'&&s!=='canceled';

/** The carryover request for the unfinished issues: one default, with any per-issue choices that differ from it. */
export function carryoverOf(ids:string[],dflt:'backlog'|'next',choices:Record<string,'backlog'|'next'>,next:string):Carryover|undefined{
 if(ids.length===0)return undefined;
 const overrides:Record<string,'backlog'|'next'>={};
 for(const id of ids)if(choices[id]&&choices[id]!==dflt)overrides[id]=choices[id];
 const usesNext=ids.some(id=>(choices[id]??dflt)==='next');
 return {default:dflt,...(Object.keys(overrides).length?{overrides}:{}),...(usesNext?{nextSprintId:next}:{})};
}
