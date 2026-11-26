import type {Priority,Template,TemplateEvent,IssueType} from '../client';
import {customSame} from './draft';

/** What the template form edits. Lists are written one per line. */
export interface TemplateDraft {name:string;description:string;type:IssueType;titlePrefix:string;body:string;priority:Priority|'';acceptance:string;context:string;validationPlan:string;projectId:string;custom:Record<string,unknown>}

export const emptyDraft=():TemplateDraft=>({name:'',description:'',type:'task',titlePrefix:'',body:'',priority:'',acceptance:'',context:'',validationPlan:'',projectId:'',custom:{}});

export const draftOf=(t:Template):TemplateDraft=>({name:t.name,description:t.description,type:t.type,titlePrefix:t.titlePrefix,body:t.body,priority:t.priority,acceptance:t.acceptance.join('\n'),context:t.context,validationPlan:t.validationPlan,projectId:t.projectId??'',custom:{...t.customFields}});

export const lines=(s:string):string[]=>s.split('\n').map(x=>x.trim()).filter(Boolean);

/** A create request carries only what was filled in, so a blank form says nothing it does not mean. */
export function createInput(d:TemplateDraft,operationId:string){
 const c=Object.fromEntries(Object.entries(d.custom).filter(([,v])=>v!==undefined&&v!==null&&v!==''));
 return {operationId,name:d.name.trim(),type:d.type,
  ...(d.description.trim()?{description:d.description.trim()}:{}),...(d.titlePrefix.trim()?{titlePrefix:d.titlePrefix.trim()}:{}),...(d.body.trim()?{body:d.body}:{}),
  ...(d.priority?{priority:d.priority}:{}),...(lines(d.acceptance).length?{acceptance:lines(d.acceptance)}:{}),...(d.context.trim()?{context:d.context}:{}),
  ...(d.validationPlan.trim()?{validationPlan:d.validationPlan}:{}),...(Object.keys(c).length?{customFields:c}:{}),...(d.projectId?{projectId:d.projectId}:{})};
}

/** An update names only what changed. A custom value that was cleared is sent as null, which removes it. */
export function updateInput(t:Template,d:TemplateDraft,operationId:string):Record<string,unknown>|null{
 const p:Record<string,unknown>={};
 if(d.name.trim()!==t.name)p.name=d.name.trim();
 if(d.description.trim()!==t.description)p.description=d.description.trim();
 if(d.type!==t.type)p.type=d.type;
 if(d.titlePrefix.trim()!==t.titlePrefix)p.titlePrefix=d.titlePrefix.trim();
 if(d.body.trim()!==t.body.trim())p.body=d.body;
 if(d.priority!==t.priority)p.priority=d.priority;
 if(JSON.stringify(lines(d.acceptance))!==JSON.stringify(t.acceptance))p.acceptance=lines(d.acceptance);
 if(d.context.trim()!==t.context.trim())p.context=d.context;
 if(d.validationPlan.trim()!==t.validationPlan.trim())p.validationPlan=d.validationPlan;
 if(d.projectId!==(t.projectId??''))p.projectId=d.projectId;
 const c:Record<string,unknown>={};
 for(const id of new Set([...Object.keys(t.customFields),...Object.keys(d.custom)])){
  if(customSame(t.customFields[id],d.custom[id]))continue;
  c[id]=d.custom[id]===undefined||d.custom[id]===''?null:d.custom[id];
 }
 if(Object.keys(c).length)p.customFields=c;
 if(Object.keys(p).length===0)return null;
 return {operationId,id:t.id,expectedRevision:t.revision,...p};
}

/** One line saying what a template fills in, from what it holds. */
export function templateSummary(t:Template,projectName?:string):string{
 const parts:string[]=[`Makes a ${t.type}`];
 if(t.priority)parts.push(`${t.priority} priority`);
 if(t.titlePrefix)parts.push(`titles start “${t.titlePrefix}”`);
 if(t.acceptance.length)parts.push(`${t.acceptance.length} acceptance ${t.acceptance.length===1?'criterion':'criteria'}`);
 if(t.body.trim())parts.push('a description to start from');
 if(t.context.trim())parts.push('context');
 if(t.validationPlan.trim())parts.push('a validation plan');
 const n=Object.keys(t.customFields).length;
 if(n)parts.push(`${n} custom ${n===1?'field':'fields'}`);
 if(t.projectId)parts.push(`in ${projectName??'a project'}`);
 return parts.join(' · ');
}

const CHANGE_NAMES:Record<string,string>={name:'name',description:'description',type:'type',titlePrefix:'title prefix',body:'description skeleton',priority:'priority',acceptance:'acceptance criteria',context:'context',validationPlan:'validation plan',customFields:'custom field values',projectId:'project'};

export function eventText(e:TemplateEvent):string{
 if(e.kind==='created')return 'Created';
 if(e.kind==='archived')return 'Archived';
 if(e.kind==='restored')return 'Restored';
 const ch=Array.isArray(e.detail?.changed)?(e.detail.changed as string[]).map(c=>CHANGE_NAMES[c]??c):[];
 return ch.length?`Changed the ${ch.join(', ')}`:'Changed';
}
