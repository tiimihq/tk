// The issue list's search, front-end half (B016). Pure helpers: the filters a person picks and the query they make,
// the window of rows a long list draws, keyboard movement, and wording. The service does the searching.
import type {IssueType,Priority,Query,Results,Status,ViewQuery} from '../client';

export interface Filters {
 /** '' any, 'open' anything not done or canceled, or one status. */
 status:''|'open'|Status;
 type:''|IssueType;
 priority:''|Priority;
 owner:''|'me';
 /** Who does the work: '' anyone, 'me', 'human' people, 'agent' agents, 'none' nobody yet. */
 executor:''|'me'|'human'|'agent'|'none';
}

export const NO_FILTERS:Filters={status:'',type:'',priority:'',owner:'',executor:''};

/** The query a set of filters and some text make. Every filter applies together. */
export function queryOf(text:string,f:Filters):ViewQuery{
 const q:ViewQuery={text};
 if(f.status==='open')q.open=true;else if(f.status)q.status=f.status;
 if(f.type)q.type=f.type;
 if(f.priority)q.priority=f.priority;
 if(f.owner)q.ownerId='me';
 if(f.executor==='me')q.executorId='me';
 else if(f.executor)q.executorKind=f.executor;
 return q;
}

/** The filters a saved view shows, and whether the view uses anything this list cannot show as a filter. */
export function filtersOf(q:ViewQuery):{text:string;filters:Filters;hidden:string[]}{
 const filters:Filters={...NO_FILTERS};
 const hidden:string[]=[];
 if(q.open)filters.status='open';else if(q.status)filters.status=q.status;
 if(q.type)filters.type=q.type;
 if(q.priority)filters.priority=q.priority;
 if(q.ownerId==='me')filters.owner='me';else if(q.ownerId)hidden.push('a particular owner');
 if(q.executorId==='me')filters.executor='me';else if(q.executorId)hidden.push('a particular executor');
 else if(q.executorKind)filters.executor=q.executorKind;
 for(const [k,label] of [['reviewerId','a reviewer'],['creatorId','who filed it'],['projectId','a project'],['milestoneId','a milestone'],['sprintId','a sprint'],['parentId','a parent issue'],['fieldId','a custom field']] as const)if(q[k])hidden.push(label);
 if(q.unscheduled)hidden.push('not in a sprint');
 return {text:q.text??'',filters,hidden};
}

/** Whether two queries ask the same thing: page position, sort order, empty values and surrounding spaces do not count. */
export function sameQuery(a:ViewQuery,b:ViewQuery):boolean{
 const norm=(q:ViewQuery)=>{const out:Record<string,unknown>={};for(const [k,v] of Object.entries(q)){if(k==='limit'||k==='offset'||k==='sort')continue;const val=typeof v==='string'?v.trim():v;if(val===''||val===undefined||val===false||val===null)continue;out[k]=val}return JSON.stringify(Object.keys(out).sort().map(k=>[k,out[k]]))};
 return norm(a)===norm(b);
}

export const activeCount=(f:Filters)=>Object.values(f).filter(Boolean).length;

/** Which rows a list of fixed-height rows draws for a scroll position, with some rows beyond each edge. */
export function windowRange(scrollTop:number,viewport:number,rowHeight:number,count:number,overscan=8):{start:number;end:number}{
 if(count<=0)return {start:0,end:0};
 const first=Math.floor(Math.max(0,scrollTop)/rowHeight);
 const visible=Math.ceil(Math.max(viewport,rowHeight)/rowHeight);
 return {start:Math.max(0,first-overscan),end:Math.min(count,first+visible+overscan)};
}

/** Where focus goes for a key, or null when the key is not a list key. */
export function nextIndex(current:number,key:string,count:number,page=10):number|null{
 if(count===0)return null;
 const at=current<0?-1:current;
 switch(key){
  case 'ArrowDown':return Math.min(count-1,at+1);
  case 'ArrowUp':return Math.max(0,at<0?0:at-1);
  case 'Home':return 0;
  case 'End':return count-1;
  case 'PageDown':return Math.min(count-1,Math.max(0,at)+page);
  case 'PageUp':return Math.max(0,at-page);
  default:return null;
 }
}

/** "Showing 50 of 1,284 issues", saying "at least" when the count stopped at its bound. */
export function totalLine(r:Pick<Results,'total'|'totalCapped'>,shown:number):string{
 const total=r.total??shown;
 const n=total.toLocaleString('en-US');
 if(r.totalCapped)return `Showing ${shown.toLocaleString('en-US')} of at least ${n} issues`;
 if(total===shown)return `${n} ${total===1?'issue':'issues'}`;
 return `Showing ${shown.toLocaleString('en-US')} of ${n} issues`;
}

/** Whether the typed text should wait before searching: a person is still typing a word. */
export const SEARCH_DELAY_MS=150;
export const PAGE_SIZE=100;
export const ROW_HEIGHT=56;
