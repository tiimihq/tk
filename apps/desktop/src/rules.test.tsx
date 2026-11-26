import {afterEach,describe,expect,it,vi} from 'vitest';
import {cleanup,render,screen,waitFor,within} from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import {ReadinessRules} from './views/ReadinessRules';
import {Fields} from './views/Fields';
import {Inspector} from './views/Inspector';
import {agent,agentHello,fakeClient,human,issue,person} from './testkit';
import {createRuleInput,draftOfRule,emptyRuleDraft,impactLine,RULE_TARGETS,ruleSentence,targetLabel,toggle,updateRuleInput,whenText} from '../../../packages/ui/rules';
import type {FieldDef,Rule,RulePreset,RuleResult} from '../../../packages/client';

afterEach(()=>cleanup());

const rule=(o:Partial<Rule>={}):Rule=>({id:'rule_1',name:'Agent work names a reviewer',description:'',when:{issueTypes:[],executorKinds:['agent'],workKinds:[],priorities:[],projectIds:[]},requires:['reviewerId'],message:'',stale:[],adoptedFrom:null,archived:false,revision:'1',createdAt:'2027-01-01T00:00:00.000000000Z',createdBy:'p1',updatedAt:'2027-01-01T00:00:00.000000000Z',...o});
const result=(r:Rule,impact={readyIssues:0,examples:[] as string[]}):RuleResult=>({rule:r,impact});
const preset=(o:Partial<RulePreset>={}):RulePreset=>({id:'estimate-agent-work',version:1,name:'Estimate agent work too',description:'Agent-executed work needs story points.',why:'Capacity planning needs an estimate.',when:{issueTypes:[],executorKinds:['agent'],workKinds:[],priorities:[],projectIds:[]},requires:['storyPoints'],message:'',...o});
const field=(o:Partial<FieldDef>={}):FieldDef=>({id:'fld_risk',label:'Risk level',description:'',type:'text',options:[],default:null,issueTypes:[],required:null,agentEditable:true,archived:false,revision:'1',...o} as FieldDef);

function mount(c:Record<string,unknown>={},hello=human){
 const client=fakeClient({rules:async()=>[],rulePresets:async()=>[],fields:async()=>({fields:[],schemaRevision:'1'}),projects:async()=>[],...c});
 render(<ReadinessRules client={client} hello={hello} tick={0} onChanged={()=>{}}/>);
 return client;
}

describe('rule wording',()=>{
 it('says a rule as a sentence, with field labels and project names',()=>{
  const f=[field()];
  expect(ruleSentence(rule({requires:['reviewerId','customFields.fld_risk']}),f)).toBe('For agent-executed work: Reviewer and Risk level must be filled in before the work can be Ready.');
  expect(ruleSentence(rule({when:{issueTypes:['bug'],executorKinds:[],workKinds:[],priorities:[],projectIds:[]},requires:['context']}),f)).toBe('For bug: Context must be filled in before the work can be Ready.');
  expect(ruleSentence(rule({when:{issueTypes:[],executorKinds:['human'],workKinds:['coding'],priorities:['urgent'],projectIds:['p']},requires:['repository','baseRef','validationPlan']}),f,{p:'Platform'})).toBe('For urgent-priority person-executed coding work in Platform: Repository, Base revision and Validation plan must be filled in before the work can be Ready.');
  expect(whenText({issueTypes:[],executorKinds:['human','agent'],workKinds:[],priorities:[],projectIds:[]})).toBe('work');
  expect(targetLabel('customFields.fld_gone',[])).toBe('fld_gone');
  expect(RULE_TARGETS.map(t=>t.id)).toContain('reviewerId');
 });
 it('says what a rule means for work that is Ready, honestly and with its limits',()=>{
  expect(impactLine({readyIssues:0,examples:[]})).toBe('No issue that is Ready now is affected.');
  expect(impactLine({readyIssues:1,examples:['TI-1']})).toMatch(/^1 issue that is Ready now would not pass \(TI-1\)\. They stay Ready, but cannot be claimed until they do\.$/);
  expect(impactLine({readyIssues:8,examples:['TI-1','TI-2','TI-3','TI-4','TI-5']})).toMatch(/8 issues that are Ready now would not pass \(TI-1, TI-2, TI-3, TI-4, TI-5, …\)/);
 });
 it('sends only what changed, and nothing when nothing did',()=>{
  const r=rule();
  expect(updateRuleInput(r,draftOfRule(r),'op')).toBeNull();
  const d=draftOfRule(r);d.message=' Name one. ';
  expect(updateRuleInput(r,d,'op')).toEqual({operationId:'op',id:'rule_1',expectedRevision:'1',message:'Name one.'});
  const d2=draftOfRule(r);d2.requires=['reviewerId','context'];d2.when.executorKinds=[];
  const u=updateRuleInput(r,d2,'op')!;
  expect(u.requires).toEqual(['reviewerId','context']);expect(u.when?.executorKinds).toEqual([]);expect(u).not.toHaveProperty('name');
  const d3=draftOfRule(r);d3.requires=['reviewerId'];
  expect(updateRuleInput(r,d3,'op')).toBeNull();
  const d4=draftOfRule(rule({requires:['context','reviewerId']}));d4.requires=['reviewerId','context'];
  expect(updateRuleInput(rule({requires:['context','reviewerId']}),d4,'op')).toBeNull(); // the same set in another order is not a change
 });
 it('builds a create request without empty optional text',()=>{
  const d=emptyRuleDraft();d.name='  Bugs ';d.requires=['context'];
  expect(createRuleInput(d,'op')).toEqual({operationId:'op',name:'Bugs',description:undefined,message:undefined,when:d.when,requires:['context']});
  expect(toggle(['a'],'b',true)).toEqual(['a','b']);expect(toggle(['a','b'],'a',false)).toEqual(['b']);expect(toggle(['a'],'a',true)).toEqual(['a']);
 });
});

describe('the rules screen',()=>{
 it('shows each rule as a sentence and says what a rule is and is not',async()=>{
  mount({rules:async()=>[rule()]});
  const c=await screen.findByRole('region',{name:'Agent work names a reviewer'});
  expect(within(c).getByText('For agent-executed work: Reviewer must be filled in before the work can be Ready.')).toBeInTheDocument();
  expect(screen.getByText(/additional fields a task needs/)).toBeInTheDocument();
 });
 it('says plainly when there are none',async()=>{
  mount();
  expect(await screen.findByText('No readiness rules yet.')).toBeInTheDocument();
 });
 it('creates a rule from the form and says what it means for Ready work',async()=>{
  const u=userEvent.setup();
  const createRule=vi.fn(async()=>result(rule(),{readyIssues:3,examples:['TI-1','TI-2','TI-3']}));
  mount({createRule});
  await u.click(await screen.findByRole('button',{name:'ADD A RULE…'}));
  const form=screen.getByRole('form',{name:'Rule'});
  expect(within(form).getByRole('button',{name:'ADD RULE'})).toBeDisabled();
  await u.type(within(form).getByLabelText('Name'),'Agent work names a reviewer');
  expect(within(form).getByRole('button',{name:'ADD RULE'})).toBeDisabled(); // a rule must require something
  await u.click(within(form).getByText('When it applies'));
  await u.click(within(form).getByLabelText('An agent'));
  await u.click(within(form).getByLabelText('Reviewer'));
  expect(within(form).getByText('For agent-executed work: Reviewer must be filled in before the work can be Ready.')).toBeInTheDocument();
  await u.click(within(form).getByRole('button',{name:'ADD RULE'}));
  await waitFor(()=>expect(createRule).toHaveBeenCalledTimes(1));
  const sent=(createRule.mock.calls[0] as unknown[])[0] as {name:string;when:{executorKinds:string[]};requires:string[];operationId:string};
  expect(sent.name).toBe('Agent work names a reviewer');expect(sent.when.executorKinds).toEqual(['agent']);expect(sent.requires).toEqual(['reviewerId']);expect(sent.operationId.length).toBeGreaterThan(8);
  const n=await screen.findByRole('status');
  expect(n).toHaveTextContent('Rule added.');
  expect(n).toHaveTextContent('3 issues that are Ready now would not pass (TI-1, TI-2, TI-3). They stay Ready, but cannot be claimed until they do.');
 });
 it('offers custom fields as things a rule can require, but not archived ones',async()=>{
  const u=userEvent.setup();
  mount({fields:async()=>({fields:[field(),field({id:'fld_old',label:'Old field',archived:true})],schemaRevision:'1'})});
  await u.click(await screen.findByRole('button',{name:'ADD A RULE…'}));
  expect(screen.getByLabelText('Risk level')).toBeInTheDocument();
  expect(screen.queryByLabelText('Old field')).toBeNull();
 });
 it('relays a refusal as it is and keeps the form',async()=>{
  const u=userEvent.setup();
  mount({createRule:vi.fn(async()=>{throw Object.assign(new Error('validation_failed: 2 problems; first: An active rule already has that name'),{code:'validation_failed'})})});
  await u.click(await screen.findByRole('button',{name:'ADD A RULE…'}));
  await u.type(screen.getByLabelText('Name'),'Dup');await u.click(screen.getByLabelText('Context'));
  await u.click(screen.getByRole('button',{name:'ADD RULE'}));
  expect(await screen.findByRole('alert')).toHaveTextContent('An active rule already has that name');
  expect(screen.getByRole('form',{name:'Rule'})).toBeInTheDocument();
 });
 it('edits a rule, sending only what changed, and says nothing changed when nothing did',async()=>{
  const u=userEvent.setup();
  const updateRule=vi.fn(async()=>result(rule({message:'Name one.',revision:'2'})));
  mount({rules:async()=>[rule()],updateRule});
  await u.click(await screen.findByRole('button',{name:'EDIT'}));
  await u.click(screen.getByRole('button',{name:'SAVE'}));
  expect(updateRule).not.toHaveBeenCalled();
  expect(await screen.findByText('Nothing changed.')).toBeInTheDocument();
  await u.click(screen.getByRole('button',{name:'EDIT'}));
  await u.type(screen.getByLabelText('A note shown with the requirement (optional)'),'Name one.');
  await u.click(screen.getByRole('button',{name:'SAVE'}));
  await waitFor(()=>expect(updateRule).toHaveBeenCalledTimes(1));
  expect(updateRule).toHaveBeenCalledWith({operationId:expect.any(String),id:'rule_1',expectedRevision:'1',message:'Name one.'});
 });
 it('archives only after confirmation, and a restore brings it back',async()=>{
  const u=userEvent.setup();
  const archiveRule=vi.fn(async()=>result(rule({archived:true})));
  const restoreRule=vi.fn(async()=>result(rule()));
  mount({rules:async()=>[rule(),rule({id:'rule_2',name:'Old one',archived:true,revision:'3'})],archiveRule,restoreRule});
  await u.click(await screen.findByRole('button',{name:'ARCHIVE…'}));
  expect(archiveRule).not.toHaveBeenCalled();
  expect(screen.getByText(/its history is kept/)).toBeInTheDocument();
  await u.click(screen.getByRole('button',{name:'CANCEL'}));
  expect(archiveRule).not.toHaveBeenCalled();
  await u.click(screen.getByRole('button',{name:'ARCHIVE…'}));
  await u.click(screen.getByRole('button',{name:'CONFIRM ARCHIVE'}));
  await waitFor(()=>expect(archiveRule).toHaveBeenCalledWith(expect.objectContaining({id:'rule_1',expectedRevision:'1'})));
  await u.click(screen.getByRole('button',{name:/SHOW ARCHIVED RULES \(1\)/}));
  await u.click(within(screen.getByRole('region',{name:'Old one'})).getByRole('button',{name:'RESTORE'}));
  await waitFor(()=>expect(restoreRule).toHaveBeenCalledWith(expect.objectContaining({id:'rule_2',expectedRevision:'3'})));
 });
 it('lists rule templates with why, and adds one as an ordinary rule',async()=>{
  const u=userEvent.setup();
  const adoptRule=vi.fn(async()=>result(rule({adoptedFrom:{id:'estimate-agent-work',version:1}}),{readyIssues:2,examples:['TI-4','TI-5']}));
  mount({rulePresets:async()=>[preset()],adoptRule});
  const row=await screen.findByRole('group',{name:'Estimate agent work too'});
  expect(within(row).getByText(/Why: Capacity planning needs an estimate\./)).toBeInTheDocument();
  expect(within(row).getByText('Applies to agent-executed work.')).toBeInTheDocument();
  expect(screen.getByText(/Changing a template later never changes a rule you already added/)).toBeInTheDocument();
  await u.click(within(row).getByRole('button',{name:'ADD THIS RULE'}));
  await waitFor(()=>expect(adoptRule).toHaveBeenCalledWith({operationId:expect.any(String),presetId:'estimate-agent-work'}));
  expect(await screen.findByText(/Added “Estimate agent work too”\./)).toBeInTheDocument();
  expect(screen.getByRole('status')).toHaveTextContent('2 issues that are Ready now would not pass (TI-4, TI-5)');
 });
 it('marks a template already in use instead of offering it again',async()=>{
  mount({rulePresets:async()=>[preset()],rules:async()=>[rule({adoptedFrom:{id:'estimate-agent-work',version:1}})]});
  const row=await screen.findByRole('group',{name:'Estimate agent work too'});
  expect(within(row).getByText('In use')).toBeInTheDocument();
  expect(within(row).queryByRole('button')).toBeNull();
  expect(screen.getByText('From a template')).toBeInTheDocument();
 });
 it('flags a rule that asks for a field that is gone, and says what happens to it',async()=>{
  mount({rules:async()=>[rule({requires:['customFields.fld_gone','reviewerId'],stale:['customFields.fld_gone'],when:{issueTypes:[],executorKinds:[],workKinds:[],priorities:[],projectIds:[]}})]});
  expect(await screen.findByText('Needs attention')).toBeInTheDocument();
  expect(screen.getByRole('alert')).toHaveTextContent(/no longer exists or is archived, so that part is ignored/);
 });
 it('shows an agent the rules and no way to change them, and asks for nothing only a person may see',async()=>{
  const rulePresets=vi.fn(async()=>[preset()]),projects=vi.fn(async()=>[]);
  mount({rules:async()=>[rule()],rulePresets,projects},agentHello);
  expect(await screen.findByRole('region',{name:'Agent work names a reviewer'})).toBeInTheDocument();
  expect(screen.getByText('Only a person can define rules. Agents can read them.')).toBeInTheDocument();
  expect(screen.queryByRole('button')).toBeNull();
  expect(rulePresets).not.toHaveBeenCalled();expect(projects).not.toHaveBeenCalled();
 });
 it('sits on the Fields page, below the fields',async()=>{
  const client=fakeClient({rules:async()=>[rule()],rulePresets:async()=>[],fields:async()=>({fields:[],schemaRevision:'1'}),projects:async()=>[]});
  render(<Fields client={client} hello={human} tick={0} onChanged={()=>{}}/>);
  await userEvent.click(screen.getByRole('button',{name:'Readiness rules'}));
  expect(await screen.findByRole('region',{name:'Agent work names a reviewer'})).toBeInTheDocument();
 });
});

describe('a rule in the issue panel',()=>{
 it('is shown as the requirement it is, naming the rule behind it',async()=>{
  const base=issue({status:'draft',executorId:'a1',ownerId:'p1',acceptance:['x'],revision:'3',type:'task',customFields:{}});
  const client=fakeClient({get:async()=>base,claims:async()=>[],attempts:async()=>[],fields:async()=>({fields:[],schemaRevision:'1'}),
   readiness:async()=>({ready:false,blocked:false,blockedBy:[],executable:true,missing:[{field:'reviewerId',code:'required',rule:'rule_1',message:'Rule "Agent work names a reviewer" requires Reviewer',suggestion:'Set reviewerId'}]})});
  render(<Inspector client={client} issue={base} team={[person(),agent()]} tick={0} canEdit onSaved={()=>{}} onClose={()=>{}}/>);
  expect(await screen.findByText(/Rule "Agent work names a reviewer" requires Reviewer/)).toBeInTheDocument();
 });
});
