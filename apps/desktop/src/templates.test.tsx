import {beforeEach,describe,expect,it,vi} from 'vitest';
import {render,screen,waitFor,within} from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import {Templates} from './views/Templates';
import {Issues} from './views/Issues';
import {Provenance} from './views/Provenance';
import {agent,agentHello,fakeClient,human,issue,person} from './testkit';
import {createInput,draftOf,emptyDraft,eventText,templateSummary,updateInput} from '../../../packages/ui/templates';
import {hrefFor,parseRoute} from '../../../packages/ui/format';
import type {FieldDef,ProjectSummary,Template,TemplateEvent} from '../../../packages/client';

const at=new Date(Date.now()-2*3600*1000).toISOString().replace('Z','000Z');
const tpl=(o:Partial<Template>={}):Template=>({id:'tpl1',name:'Bug report',description:'For defects',type:'bug',titlePrefix:'Bug:',body:'Steps to reproduce:\n1.',priority:'high',acceptance:['It no longer fails'],context:'Check the logs',validationPlan:'Re-run the test',customFields:{},projectId:null,archived:false,revision:'1',createdAt:at,createdBy:'p1',updatedAt:at,...o});
const risk:FieldDef={id:'cf_risk',label:'Risk',description:'',type:'select',options:[{id:'o_low',label:'Low',archived:false},{id:'o_high',label:'High',archived:false}],default:null,issueTypes:[],required:null,agentEditable:true,archived:false,revision:'1',createdAt:at,updatedAt:at};
const proj=(o:Partial<ProjectSummary>={}):ProjectSummary=>({id:'pr1',name:'Launch',archivedAt:null,...o} as ProjectSummary);
const team=[person(),agent()];
beforeEach(()=>{location.hash=''});

function mount(list:Template[],o:Record<string,unknown>={},hello=human){
 const onChanged=vi.fn();
 const client=fakeClient({templates:vi.fn(async()=>list),fields:async()=>({fields:[risk],schemaRevision:'1'}),projects:async()=>[proj()],teammates:async()=>team,templateEvents:async()=>[],
  createTemplate:vi.fn(async()=>tpl()),updateTemplate:vi.fn(async()=>tpl()),archiveTemplate:vi.fn(async()=>tpl({archived:true})),restoreTemplate:vi.fn(async()=>tpl()),...o});
 render(<Templates client={client} hello={hello} tick={0} onChanged={onChanged}/>);
 return {client,onChanged};
}

describe('template helpers',()=>{
 it('a create request carries only what was filled in',()=>{
  expect(createInput({...emptyDraft(),name:' Spike ',type:'spike'},'op')).toEqual({operationId:'op',name:'Spike',type:'spike'});
  const full=createInput({name:'Bug',description:' d ',type:'bug',titlePrefix:'Bug:',body:'b',priority:'high',acceptance:' a \n\n b ',context:'c',validationPlan:'v',projectId:'pr1',custom:{cf_risk:'o_high',cf_empty:'',cf_none:undefined}},'op');
  expect(full).toEqual({operationId:'op',name:'Bug',type:'bug',description:'d',titlePrefix:'Bug:',body:'b',priority:'high',acceptance:['a','b'],context:'c',validationPlan:'v',customFields:{cf_risk:'o_high'},projectId:'pr1'});
 });
 it('an update names only what changed, and a cleared custom value is sent as null',()=>{
  const t=tpl({customFields:{cf_risk:'o_high',cf_other:'x'},projectId:'pr1'});
  expect(updateInput(t,draftOf(t),'op')).toBeNull();
  const d={...draftOf(t),name:' Defect ',priority:'low' as const,acceptance:'one\ntwo',projectId:'',custom:{cf_risk:'o_low'}};
  expect(updateInput(t,d,'op')).toEqual({operationId:'op',id:'tpl1',expectedRevision:'1',name:'Defect',priority:'low',acceptance:['one','two'],projectId:'',customFields:{cf_risk:'o_low',cf_other:null}});
  expect(updateInput(t,{...draftOf(t),priority:''},'op')).toMatchObject({priority:''});
  expect(updateInput(t,{...draftOf(t),type:'story'},'op')).toMatchObject({type:'story'});
  expect(updateInput(t,{...draftOf(t),titlePrefix:''},'op')).toMatchObject({titlePrefix:''});
  expect(updateInput(t,{...draftOf(t),body:'new'},'op')).toMatchObject({body:'new'});
  expect(updateInput(t,{...draftOf(t),context:'new'},'op')).toMatchObject({context:'new'});
  expect(updateInput(t,{...draftOf(t),validationPlan:'new'},'op')).toMatchObject({validationPlan:'new'});
  expect(updateInput(t,{...draftOf(t),description:'new'},'op')).toMatchObject({description:'new'});
  expect(updateInput(t,{...draftOf(t),body:t.body+'  \n'},'op')).toBeNull();
 });
 it('summarises what a template fills in, in words',()=>{
  expect(templateSummary(tpl(),'Launch')).toBe('Makes a bug · high priority · titles start “Bug:” · 1 acceptance criterion · a description to start from · context · a validation plan');
  expect(templateSummary(tpl({priority:'',titlePrefix:'',body:'',context:'',validationPlan:'',acceptance:['a','b'],customFields:{a:1,b:2},projectId:'pr1'}),'Launch')).toBe('Makes a bug · 2 acceptance criteria · 2 custom fields · in Launch');
  expect(templateSummary(tpl({priority:'',titlePrefix:'',body:'',context:'',validationPlan:'',acceptance:[],customFields:{a:1},projectId:'gone'}))).toBe('Makes a bug · 1 custom field · in a project');
 });
 it('describes history without inventing detail',()=>{
  const ev=(kind:TemplateEvent['kind'],detail:Record<string,unknown>={}):TemplateEvent=>({id:'1',templateId:'tpl1',at,byId:'p1',kind,revision:'2',detail});
  expect(eventText(ev('created'))).toBe('Created');
  expect(eventText(ev('archived'))).toBe('Archived');
  expect(eventText(ev('restored'))).toBe('Restored');
  expect(eventText(ev('updated',{changed:['priority','validationPlan']}))).toBe('Changed the priority, validation plan');
  expect(eventText(ev('updated',{changed:['mystery']}))).toBe('Changed the mystery');
  expect(eventText(ev('updated'))).toBe('Changed');
 });
 it('routes',()=>{
  expect(parseRoute('#/templates')).toEqual({name:'templates'});
  expect(parseRoute('#/templates/x')).toEqual({name:'templates'});
  expect(hrefFor({name:'templates'})).toBe('#/templates');
 });
});

describe('templates screen',()=>{
 it('lists templates with what each fills in, and says an issue made from one stays independent',async()=>{
  mount([tpl()]);
  const card=await screen.findByRole('article',{name:'Bug report'});
  expect(within(card).getByText('For defects')).toBeInTheDocument();
  expect(within(card).getByText(/Makes a bug · high priority/)).toBeInTheDocument();
  expect(screen.getByText(/own copy of the template/)).toBeInTheDocument();
 });
 it('adds a template with only what was filled in, and says so',async()=>{
  const u=userEvent.setup();
  const {client,onChanged}=mount([]);
  expect(await screen.findByText('No templates yet.')).toBeInTheDocument();
  await u.click(screen.getByRole('button',{name:'ADD A TEMPLATE…'}));
  const form=screen.getByRole('form',{name:'Add a template'});
  expect(within(form).getByText('Issue defaults').closest('details')).not.toHaveAttribute('open');
  for(const forbidden of [/owner/i,/executor/i,/reviewer/i,/points/i,/policy/i,/budget/i,/status/i])expect(within(form).queryByLabelText(forbidden)).toBeNull();
  await u.type(within(form).getByLabelText('Name'),'Spike');
  await u.selectOptions(within(form).getByLabelText('Issue type'),'spike');
  await u.click(within(form).getByRole('button',{name:'ADD TEMPLATE'}));
  await waitFor(()=>expect(client.createTemplate).toHaveBeenCalledWith({operationId:expect.any(String),name:'Spike',type:'spike'}));
  expect(await screen.findByText('Template added.')).toBeInTheDocument();
  expect(onChanged).toHaveBeenCalled();
 });
 it('edits one thing and sends only that, including a custom value',async()=>{
  const u=userEvent.setup();
  const {client}=mount([tpl({customFields:{cf_risk:'o_low'}})]);
  await u.click(await screen.findByRole('button',{name:'EDIT…'}));
  const form=screen.getByRole('form',{name:'Edit Bug report'});
  await u.click(within(form).getByText('Issue defaults'));
  await u.selectOptions(within(form).getByLabelText('Priority'),'low');
  await u.selectOptions(within(form).getByLabelText('Risk'),'o_high');
  await u.click(within(form).getByRole('button',{name:'SAVE TEMPLATE'}));
  await waitFor(()=>expect(client.updateTemplate).toHaveBeenCalledWith({operationId:expect.any(String),id:'tpl1',expectedRevision:'1',priority:'low',customFields:{cf_risk:'o_high'}}));
 });
 it('says nothing changed rather than saving an empty edit',async()=>{
  const u=userEvent.setup();
  const {client}=mount([tpl()]);
  await u.click(await screen.findByRole('button',{name:'EDIT…'}));
  await u.click(screen.getByRole('button',{name:'SAVE TEMPLATE'}));
  expect(await screen.findByText('Nothing changed.')).toBeInTheDocument();
  expect(client.updateTemplate).not.toHaveBeenCalled();
 });
 it('archives and restores, hiding archived ones until asked',async()=>{
  const u=userEvent.setup();
  const {client}=mount([tpl(),tpl({id:'tpl2',name:'Old',archived:true,revision:'3'})]);
  await screen.findByRole('article',{name:'Bug report'});
  expect(screen.queryByRole('article',{name:'Old'})).toBeNull();
  await u.click(screen.getByRole('button',{name:'ARCHIVE'}));
  await waitFor(()=>expect(client.archiveTemplate).toHaveBeenCalledWith({operationId:expect.any(String),id:'tpl1',expectedRevision:'1'}));
  expect(await screen.findByText(/Archived\. Issues already made from it are unchanged\./)).toBeInTheDocument();
  await u.click(screen.getByLabelText(/Show 1 archived/));
  const old=await screen.findByRole('article',{name:'Old'});
  expect(within(old).getByText(/cannot start new issues/)).toBeInTheDocument();
  expect(within(old).queryByRole('button',{name:'EDIT…'})).toBeNull();
  await u.click(within(old).getByRole('button',{name:'RESTORE'}));
  await waitFor(()=>expect(client.restoreTemplate).toHaveBeenCalledWith({operationId:expect.any(String),id:'tpl2',expectedRevision:'3'}));
 });
 it('shows every problem a refusal lists, and keeps what is shown',async()=>{
  const u=userEvent.setup();
  const err=Object.assign(new Error('2 problems'),{details:{problems:[{message:'Unknown priority'},{message:'Each acceptance criterion must contain 1–500 bytes'}]}});
  mount([tpl()],{updateTemplate:vi.fn(async()=>{throw err})});
  await u.click(await screen.findByRole('button',{name:'EDIT…'}));
  await u.selectOptions(screen.getByLabelText('Priority'),'low');
  await u.click(screen.getByRole('button',{name:'SAVE TEMPLATE'}));
  const alert=await screen.findByRole('alert');
  expect(alert).toHaveTextContent('Unknown priority');
  expect(alert).toHaveTextContent('Each acceptance criterion');
  expect(screen.getByRole('article',{name:'Bug report'})).toBeInTheDocument();
 });
 it('shows history with who and what changed',async()=>{
  const u=userEvent.setup();
  mount([tpl({revision:'2'})],{templateEvents:async()=>[{id:'2',templateId:'tpl1',at,byId:'p1',kind:'updated',revision:'2',detail:{changed:['priority']}},{id:'1',templateId:'tpl1',at,byId:'p1',kind:'created',revision:'1',detail:{}}]});
  await u.click(await screen.findByRole('button',{name:'HISTORY'}));
  expect(await screen.findByText(/Changed the priority · revision 2 · Maya, 2h ago/)).toBeInTheDocument();
  expect(screen.getByText(/Created · revision 1/)).toBeInTheDocument();
  await u.click(screen.getByRole('button',{name:'HIDE HISTORY'}));
  expect(screen.queryByText(/Created · revision 1/)).toBeNull();
 });
 it('is read-only for an agent session, which can still read the history',async()=>{
  mount([tpl()],{},agentHello);
  await screen.findByRole('article',{name:'Bug report'});
  expect(screen.getByText(/Only a person can define templates/)).toBeInTheDocument();
  for(const name of ['ADD A TEMPLATE…','EDIT…','ARCHIVE'])expect(screen.queryByRole('button',{name})).toBeNull();
  expect(screen.getByRole('button',{name:'HISTORY'})).toBeInTheDocument();
 });
});

describe('starting a new issue from a template',()=>{
 function newIssue(templates:Template[],o:Record<string,unknown>={}){
  const onChanged=vi.fn();
  const client=fakeClient({templates:vi.fn(async()=>templates),fileIssue:vi.fn(async()=>({issue:issue(),outcome:'created',similar:[]})),create:vi.fn(async()=>issue()),teammates:async()=>team,...o});
  render(<Issues client={client} hello={human} tick={0} onOpen={()=>{}} onChanged={onChanged}/>);
  return {client,onChanged};
 }
 it('offers no template choice when there are none, and creates a plain draft',async()=>{
  const u=userEvent.setup();
  const {client}=newIssue([]);
  await u.click(await screen.findByRole('button',{name:'+ NEW ISSUE'}));
  expect(screen.queryByLabelText('Start from')).toBeNull();
  await u.type(screen.getByLabelText('Title'),'Plain');
  await u.click(screen.getByRole('button',{name:'SAVE DRAFT'}));
  await waitFor(()=>expect(client.create).toHaveBeenCalledWith({operationId:expect.any(String),title:'Plain',description:''}));
  expect(client.fileIssue).not.toHaveBeenCalled();
 });
 it('files from the chosen template, saying what it will do and what it will not',async()=>{
  const u=userEvent.setup();
  const {client}=newIssue([tpl(),tpl({id:'tpl2',name:'Spike',type:'spike',titlePrefix:'',body:''})]);
  await u.click(await screen.findByRole('button',{name:'+ NEW ISSUE'}));
  await u.selectOptions(await screen.findByLabelText('Start from'),'tpl1');
  const note=screen.getByRole('note');
  expect(note).toHaveTextContent('Makes a bug · high priority');
  expect(note).toHaveTextContent('sets no owner, executor, reviewer, points or policy');
  expect(note).toHaveTextContent('The title will start with “Bug:”');
  expect(screen.getByText('Leave it empty to start from the template’s description.')).toBeInTheDocument();
  await u.type(screen.getByLabelText('Title'),'Login fails');
  await u.click(screen.getByRole('button',{name:'SAVE DRAFT'}));
  await waitFor(()=>expect(client.fileIssue).toHaveBeenCalledWith({operationId:expect.any(String),title:'Login fails',description:undefined,templateId:'tpl1'}));
  expect(client.create).not.toHaveBeenCalled();
 });
 it('does not promise a prefix the title already has, and sends what was written',async()=>{
  const u=userEvent.setup();
  const {client}=newIssue([tpl()]);
  await u.click(await screen.findByRole('button',{name:'+ NEW ISSUE'}));
  await u.selectOptions(await screen.findByLabelText('Start from'),'tpl1');
  await u.type(screen.getByLabelText('Title'),'bug: Crash');
  expect(screen.getByRole('note')).not.toHaveTextContent('The title will start with');
  await u.type(screen.getByLabelText('Context'),'It crashes');
  await u.click(screen.getByRole('button',{name:'SAVE DRAFT'}));
  await waitFor(()=>expect(client.fileIssue).toHaveBeenCalledWith({operationId:expect.any(String),title:'bug: Crash',description:'It crashes',templateId:'tpl1'}));
 });
 it('goes back to a blank draft when the choice is cleared, and forgets it for the next issue',async()=>{
  const u=userEvent.setup();
  const {client}=newIssue([tpl()]);
  await u.click(await screen.findByRole('button',{name:'+ NEW ISSUE'}));
  await u.selectOptions(await screen.findByLabelText('Start from'),'tpl1');
  await u.selectOptions(screen.getByLabelText('Start from'),'');
  expect(screen.queryByRole('note')).toBeNull();
  await u.type(screen.getByLabelText('Title'),'Blank');
  await u.click(screen.getByRole('button',{name:'SAVE DRAFT'}));
  await waitFor(()=>expect(client.create).toHaveBeenCalled());
  expect(client.fileIssue).not.toHaveBeenCalled();
 });
 it('shows the refusal and keeps the form when a template cannot be used',async()=>{
  const u=userEvent.setup();
  newIssue([tpl()],{fileIssue:vi.fn(async()=>{throw new Error('template_archived: The template Bug report is archived')})});
  await u.click(await screen.findByRole('button',{name:'+ NEW ISSUE'}));
  await u.selectOptions(await screen.findByLabelText('Start from'),'tpl1');
  await u.type(screen.getByLabelText('Title'),'x');
  await u.click(screen.getByRole('button',{name:'SAVE DRAFT'}));
  expect(await screen.findByText(/The template Bug report is archived/)).toBeInTheDocument();
  expect(screen.getByLabelText('Title')).toHaveValue('x');
 });
});

describe('retrying and reopening the new-issue sheet',()=>{
 function sheet(o:Record<string,unknown>={}){
  const client=fakeClient({templates:async()=>[tpl(),tpl({id:'tpl2',name:'Spike',type:'spike'})],fileIssue:vi.fn(async()=>({issue:issue(),outcome:'created',similar:[]})),create:vi.fn(async()=>issue()),teammates:async()=>team,...o});
  render(<Issues client={client} hello={human} tick={0} onOpen={()=>{}} onChanged={()=>{}}/>);
  return client;
 }
 it('reuses the operation for an unchanged retry, and uses a new one when only the template changed',async()=>{
  const u=userEvent.setup();
  const fileIssue=vi.fn().mockRejectedValueOnce(new Error('Network down')).mockRejectedValueOnce(new Error('Network down')).mockResolvedValue({issue:issue(),outcome:'created',similar:[]});
  sheet({fileIssue});
  await u.click(await screen.findByRole('button',{name:'+ NEW ISSUE'}));
  await u.selectOptions(await screen.findByLabelText('Start from'),'tpl1');
  await u.type(screen.getByLabelText('Title'),'Same words');
  await u.click(screen.getByRole('button',{name:'SAVE DRAFT'}));
  await screen.findByText(/Network down/);
  await u.click(screen.getByRole('button',{name:'SAVE DRAFT'}));
  await waitFor(()=>expect(fileIssue).toHaveBeenCalledTimes(2));
  expect(fileIssue.mock.calls[1][0].operationId).toBe(fileIssue.mock.calls[0][0].operationId);
  await u.selectOptions(screen.getByLabelText('Start from'),'tpl2');
  await u.click(screen.getByRole('button',{name:'SAVE DRAFT'}));
  await waitFor(()=>expect(fileIssue).toHaveBeenCalledTimes(3));
  expect(fileIssue.mock.calls[2][0].templateId).toBe('tpl2');
  expect(fileIssue.mock.calls[2][0].operationId).not.toBe(fileIssue.mock.calls[0][0].operationId);
 });
 it('starts the next new issue blank, not with the last template',async()=>{
  const u=userEvent.setup();
  sheet();
  await u.click(await screen.findByRole('button',{name:'+ NEW ISSUE'}));
  await u.selectOptions(await screen.findByLabelText('Start from'),'tpl1');
  await u.click(screen.getByRole('button',{name:'CLOSE'}));
  await u.click(screen.getByRole('button',{name:'+ NEW ISSUE'}));
  expect(await screen.findByLabelText('Start from')).toHaveValue('');
  expect(screen.queryByRole('note')).toBeNull();
 });
});

describe('where an issue came from',()=>{
 const base={issueId:'i1',creatorId:'p1',creatorKind:'human' as const,filedVia:'person' as const,sourceAttemptId:null,sourceIssueId:null,sourceIssue:null,dedupeKey:null,mergedInto:null,duplicates:[]};
 it('names the template and revision it started from, and says it stayed independent',async()=>{
  const client=fakeClient({provenance:async()=>({...base,template:{templateId:'tpl1',templateName:'Bug report',templateRevision:'3',at}})});
  render(<Provenance client={client} issue={issue({id:'i1'})} team={[person()]} tick={0}/>);
  const r=await screen.findByRole('region',{name:'Where this came from'});
  expect(r).toHaveTextContent('Started from the template Bug report (revision 3), 2h ago.');
  expect(r).toHaveTextContent('It has not stayed linked: this issue keeps its own values.');
 });
 it('shows the note even when nothing else is recorded, and nothing when no template was used',async()=>{
  const client=fakeClient({provenance:async()=>({...base,filedVia:null,template:{templateId:'t',templateName:'N',templateRevision:'1',at}})});
  const view=render(<Provenance client={client} issue={issue({id:'i1'})} team={[person()]} tick={0}/>);
  expect(await screen.findByRole('region',{name:'Where this came from'})).toBeInTheDocument();
  view.unmount();
  render(<Provenance client={fakeClient({provenance:async()=>({...base,filedVia:null,template:null})})} issue={issue({id:'i1'})} team={[person()]} tick={0}/>);
  await new Promise(r=>setTimeout(r,20));
  expect(screen.queryByRole('region',{name:'Where this came from'})).toBeNull();
 });
});
