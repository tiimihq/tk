// Editing rules for an issue, as pure functions: what a draft is, what changed, how to merge when
// someone else saved first, and which status moves are offered. No React, no client.
import type {Issue,IssueType,Priority,Status,Update} from '../client';

export interface Fields {
 title:string;description:string;type:IssueType;priority:Priority;parentId:string;
 ownerId:string;executorId:string;reviewerId:string;storyPoints:number|null;
 acceptance:string[];context:string;validationPlan:string;executionPolicy:string;
 workKind:'coding'|'other';repository:string;baseRef:string;
 projectId:string;milestoneId:string;
 /** Custom field values by stable field ID; a field with no value is absent. */
 custom:Record<string,unknown>;
}
export type FieldKey=keyof Fields;
export const FIELD_KEYS:FieldKey[]=['title','description','type','priority','parentId','ownerId','executorId','reviewerId','storyPoints','acceptance','context','validationPlan','executionPolicy','workKind','repository','baseRef','projectId','milestoneId','custom'];
export const FIELD_LABELS:Record<FieldKey,string>={title:'Title',description:'Description',type:'Type',priority:'Priority',parentId:'Parent',ownerId:'Owner',executorId:'Executor',reviewerId:'Reviewer',storyPoints:'Story points',acceptance:'Acceptance criteria',context:'Context for the executor',validationPlan:'Validation plan',executionPolicy:'Execution policy',workKind:'Kind of work',repository:'Repository',baseRef:'Base revision',projectId:'Project',milestoneId:'Milestone',custom:'Custom fields'};

export function fieldsOf(i:Issue):Fields{
 return {title:i.title,description:i.description,type:i.type,priority:i.priority,parentId:i.parentId??'',ownerId:i.ownerId??'',executorId:i.executorId??'',reviewerId:i.reviewerId??'',
  storyPoints:i.storyPoints,acceptance:[...i.acceptance],context:i.context,validationPlan:i.validationPlan,executionPolicy:i.executionPolicy,workKind:i.workKind,repository:i.repository,baseRef:i.baseRef,projectId:i.projectId??'',milestoneId:i.milestoneId??'',custom:{...(i.customFields??{})}};
}
const same=(a:unknown,b:unknown)=>JSON.stringify(a)===JSON.stringify(b);
/** Blank lines and stray spaces in the criteria list are not a change. */
const norm=(f:Fields,k:FieldKey)=>k==='acceptance'?f.acceptance.map(a=>a.trim()).filter(Boolean):k==='custom'?Object.keys(f.custom).sort().map(id=>[id,f.custom[id]]):f[k];
/** One custom field's value, compared by content. */
export const customSame=(a:unknown,b:unknown)=>same(a??null,b??null);
/** IDs of custom fields whose value differs between two field sets. */
export const customDirtyIds=(a:Fields,b:Fields):string[]=>[...new Set([...Object.keys(a.custom),...Object.keys(b.custom)])].filter(id=>!customSame(a.custom[id],b.custom[id])).sort();
export const changed=(a:Fields,b:Fields,k:FieldKey)=>!same(norm(a,k),norm(b,k));
export const dirtyKeys=(base:Fields,draft:Fields):FieldKey[]=>FIELD_KEYS.filter(k=>changed(base,draft,k));

/** Only what changed, in the shape issues.update takes. A cleared role or parent is '' and a cleared estimate is 0, as the service defines. */
export function patchOf(base:Fields,draft:Fields):Omit<Update,'operationId'|'id'|'expectedRevision'>{
 const p:Record<string,unknown>={};
 for(const k of dirtyKeys(base,draft)){
  if(k==='custom'){const c:Record<string,unknown>={};for(const id of customDirtyIds(base,draft))c[id]=draft.custom[id]??null;p.customFields=c}
  else if(k==='storyPoints')p[k]=draft.storyPoints??0;
  else if(k==='acceptance')p[k]=draft.acceptance.map(a=>a.trim()).filter(Boolean);
  else p[k]=draft[k];
 }
 return p;
}

export interface Merged {base:Fields;draft:Fields;/** Fields both sides changed to different values: the draft keeps the person's value, the latest value is shown beside it. */conflicts:FieldKey[];/** Fields only the other side changed and the person had not touched: adopted. */adopted:FieldKey[]}

/**
 * Someone saved while a draft was open. The latest becomes the new base. A field the person did not
 * touch takes the latest value; a field only the person changed keeps their value; a field both changed
 * differently keeps theirs and is reported as a conflict, so nothing they typed is ever lost silently.
 */
export function mergeLatest(base:Fields,latest:Fields,draft:Fields):Merged{
 const out={...draft} as Record<FieldKey,unknown>,conflicts:FieldKey[]=[],adopted:FieldKey[]=[];
 for(const k of FIELD_KEYS){
  if(k==='custom'){
   // Custom fields merge one field at a time, so editing one never overwrites someone else's change to another.
   const merged={...draft.custom};let conflict=false,took=false;
   for(const id of new Set([...Object.keys(base.custom),...Object.keys(draft.custom),...Object.keys(latest.custom)])){
    const m=!customSame(base.custom[id],draft.custom[id]),t=!customSame(base.custom[id],latest.custom[id]);
    if(!t)continue;
    if(!m){if(latest.custom[id]===undefined)delete merged[id];else merged[id]=latest.custom[id];took=true}
    else if(!customSame(draft.custom[id],latest.custom[id]))conflict=true;
   }
   out.custom=merged;if(conflict)conflicts.push(k);else if(took)adopted.push(k);
   continue;
  }
  const mine=changed(base,draft,k),theirs=changed(base,latest,k);
  if(!theirs)continue;
  if(!mine){out[k]=latest[k];adopted.push(k)}
  else if(changed(draft,latest,k))conflicts.push(k);
 }
 return {base:latest,draft:out as unknown as Fields,conflicts,adopted};
}

const TARGETS:Status[]=['draft','triage','ready','canceled'];
/** Status moves a person is offered. In progress, in review and done are reached through claims and review, never by a plain move. */
export function offeredMoves(status:Status):Status[]{
 if(status==='done')return [];
 if(status==='in_progress'||status==='in_review')return ['canceled'];
 return TARGETS.filter(s=>s!==status);
}
