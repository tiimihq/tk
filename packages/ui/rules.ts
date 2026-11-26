// Readiness rules, front-end half (B028). Pure helpers: wording, drafts and the request a draft becomes.
// The rules themselves are decided by the service; nothing here evaluates readiness.
import type {CreateRule,FieldDef,Rule,RuleImpact,RuleWhen,UpdateRule} from '../client';

/** The built-in fields a rule may require, in the order they are offered. Pinned to the Go list by a test. */
export const RULE_TARGETS:readonly {id:string;label:string}[]=[
 {id:'description',label:'Description'},{id:'acceptance',label:'Acceptance criteria'},{id:'context',label:'Context'},{id:'validationPlan',label:'Validation plan'},
 {id:'repository',label:'Repository'},{id:'baseRef',label:'Base revision'},{id:'storyPoints',label:'Story points'},{id:'projectId',label:'Project'},
 {id:'milestoneId',label:'Milestone'},{id:'reviewerId',label:'Reviewer'},
];

export const EMPTY_WHEN:RuleWhen={issueTypes:[],executorKinds:[],workKinds:[],priorities:[],projectIds:[]};
export const RULE_EXECUTORS=[['human','A person'],['agent','An agent']] as const;
export const RULE_WORK=[['coding','Coding'],['other','Other']] as const;
export const RULE_PRIORITIES=['urgent','high','medium','low'] as const;

export function targetLabel(id:string,fields:FieldDef[]):string{
 const core=RULE_TARGETS.find(t=>t.id===id);
 if(core)return core.label;
 if(id.startsWith('customFields.')){const f=fields.find(d=>d.id===id.slice('customFields.'.length));return f?f.label:id.slice('customFields.'.length)}
 return id;
}

/** "agent-executed coding task", mirroring the service's own description of a predicate. */
export function whenText(w:RuleWhen,projectNames:Record<string,string>={}):string{
 const parts:string[]=[];
 if(w.priorities.length)parts.push(w.priorities.join(' or ')+'-priority');
 if(w.executorKinds.length===1)parts.push(w.executorKinds[0]==='agent'?'agent-executed':'person-executed');
 if(w.workKinds.length)parts.push(w.workKinds.join(' or '));
 let s=[...parts,w.issueTypes.length?w.issueTypes.join(' or '):'work'].join(' ');
 if(w.projectIds.length)s+=' in '+w.projectIds.map(id=>projectNames[id]??'a project').join(', ');
 return s;
}

/** One sentence for the whole rule, as a person would say it. */
export function ruleSentence(r:Pick<Rule,'when'|'requires'>,fields:FieldDef[],projectNames:Record<string,string>={}):string{
 const what=r.requires.map(t=>targetLabel(t,fields));
 const list=what.length>1?what.slice(0,-1).join(', ')+' and '+what[what.length-1]:what[0]??'nothing';
 return `For ${whenText(r.when,projectNames)}: ${list} must be filled in before the work can be Ready.`;
}

/** What saving a rule means for work that is already Ready. */
export function impactLine(i:RuleImpact):string{
 if(i.readyIssues===0)return 'No issue that is Ready now is affected.';
 const eg=i.examples.length?` (${i.examples.join(', ')}${i.readyIssues>i.examples.length?', …':''})`:'';
 return `${i.readyIssues} ${i.readyIssues===1?'issue that is':'issues that are'} Ready now would not pass${eg}. They stay Ready, but cannot be claimed until they do.`;
}

export interface RuleDraft {name:string;description:string;message:string;when:RuleWhen;requires:string[]}
export const emptyRuleDraft=():RuleDraft=>({name:'',description:'',message:'',when:{...EMPTY_WHEN,issueTypes:[],executorKinds:[],workKinds:[],priorities:[],projectIds:[]},requires:[]});
export const draftOfRule=(r:Rule):RuleDraft=>({name:r.name,description:r.description,message:r.message,when:{issueTypes:[...r.when.issueTypes],executorKinds:[...r.when.executorKinds],workKinds:[...r.when.workKinds],priorities:[...r.when.priorities],projectIds:[...r.when.projectIds]},requires:[...r.requires]});

const same=(a:string[],b:string[])=>a.length===b.length&&[...a].sort().every((x,i)=>x===[...b].sort()[i]);
const sameWhen=(a:RuleWhen,b:RuleWhen)=>same(a.issueTypes,b.issueTypes)&&same(a.executorKinds,b.executorKinds)&&same(a.workKinds,b.workKinds)&&same(a.priorities,b.priorities)&&same(a.projectIds,b.projectIds);

export function createRuleInput(d:RuleDraft,operationId:string):CreateRule{
 return {operationId,name:d.name.trim(),description:d.description.trim()||undefined,message:d.message.trim()||undefined,when:d.when,requires:d.requires};
}

/** Only what changed, or null when nothing did, so saving an untouched form sends nothing. */
export function updateRuleInput(r:Rule,d:RuleDraft,operationId:string):UpdateRule|null{
 const out:UpdateRule={operationId,id:r.id,expectedRevision:r.revision};
 let changed=false;
 if(d.name.trim()!==r.name){out.name=d.name.trim();changed=true}
 if(d.description.trim()!==r.description){out.description=d.description.trim();changed=true}
 if(d.message.trim()!==r.message){out.message=d.message.trim();changed=true}
 if(!sameWhen(d.when,r.when)){out.when=d.when;changed=true}
 if(!same(d.requires,r.requires)){out.requires=d.requires;changed=true}
 return changed?out:null;
}

export const toggle=(list:string[],v:string,on:boolean)=>on?(list.includes(v)?list:[...list,v]):list.filter(x=>x!==v);
