import {describe,expect,it,vi} from 'vitest';
import {render,screen,waitFor,within} from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import {Fields,ruleText} from './views/Fields';
import {agentHello,fakeClient,human} from './testkit';
import type {FieldDef} from '../../../packages/client';

const def=(o:Partial<FieldDef>={}):FieldDef=>({id:'cf_risk',label:'Risk',description:'How risky',type:'select',options:[{id:'o_0',label:'Low',archived:false},{id:'o_1',label:'High',archived:false}],default:null,issueTypes:[],required:null,agentEditable:true,archived:false,revision:'2',createdAt:'',updatedAt:'',...o});
function mount(list:FieldDef[],o:Record<string,unknown>={},hello=human){
 const client=fakeClient({fields:async()=>({fields:list,schemaRevision:'1'}),...o});
 render(<Fields client={client} hello={hello} tick={0} onChanged={()=>{}}/>);
 return client;
}
const card=(name:string)=>screen.findByRole('article',{name});

describe('fields screen',()=>{
 it('describes each field, its rules, and that its ID is the stable name',async()=>{
  mount([def({required:{onReady:true,executorKind:'agent'},issueTypes:['bug'],agentEditable:false})]);
  const c=await card('Risk');
  expect(within(c).getByText('Choices: Low, High')).toBeInTheDocument();
  expect(c.textContent).toContain('Required before Ready when an agent executes it');
  expect(c.textContent).toContain('Only on bug');
  expect(c.textContent).toContain('Agents cannot change it');
  expect(within(c).getByText('cf_risk')).toBeInTheDocument();
 });
 it('says plainly when nothing is defined',async()=>{
  mount([]);
  expect(await screen.findByText('No custom fields yet.')).toBeInTheDocument();
 });
 it('adds a choice field with its rule, sending options as labels and the rule as data',async()=>{
  const u=userEvent.setup();
  const createField=vi.fn(async()=>def());
  mount([],{createField});
  await u.click(await screen.findByRole('button',{name:'ADD A FIELD…'}));
  const f=screen.getByRole('form',{name:'Add a field'});
  expect(within(f).getByText(/fixed once the field is saved/)).toBeInTheDocument();
  await u.type(within(f).getByLabelText('Label'),'Risk');
  await u.selectOptions(within(f).getByLabelText('Type'),'One choice');
  await u.type(within(f).getByLabelText(/Choices, one per line/),'Low{enter}High{enter}{enter}');
  await u.click(within(f).getByLabelText(/Required before an issue can be Ready/));
  await u.selectOptions(within(f).getByLabelText(/executed by/),'an agent');
  await u.click(within(f).getByLabelText('bug'));
  await u.click(within(f).getByLabelText(/Agents may change/));
  await u.click(within(f).getByRole('button',{name:'ADD FIELD'}));
  await waitFor(()=>expect(createField).toHaveBeenCalledTimes(1));
  expect(createField).toHaveBeenCalledWith(expect.objectContaining({label:'Risk',type:'select',options:[{label:'Low'},{label:'High'}],required:{onReady:true,executorKind:'agent'},issueTypes:['bug'],agentEditable:false}));
  expect(await screen.findByText('Field added.')).toBeInTheDocument();
 });
 it('does not send options for a text field',async()=>{
  const u=userEvent.setup();
  const createField=vi.fn(async()=>def());
  mount([],{createField});
  await u.click(await screen.findByRole('button',{name:'ADD A FIELD…'}));
  const f=screen.getByRole('form',{name:'Add a field'});
  await u.type(within(f).getByLabelText('Label'),'Customer');
  await u.click(within(f).getByRole('button',{name:'ADD FIELD'}));
  await waitFor(()=>expect(createField).toHaveBeenCalled());
  const sent=(createField.mock.calls[0] as unknown[])[0] as Record<string,unknown>;
  expect(sent.options).toBeUndefined();expect(sent.required).toBeUndefined();expect(sent.issueTypes).toBeUndefined();
 });
 it('drops choices typed before switching to a type that has none',async()=>{
  const u=userEvent.setup();
  const createField=vi.fn(async()=>def());
  mount([],{createField});
  await u.click(await screen.findByRole('button',{name:'ADD A FIELD…'}));
  const f=screen.getByRole('form',{name:'Add a field'});
  await u.type(within(f).getByLabelText('Label'),'Mixed up');
  await u.selectOptions(within(f).getByLabelText('Type'),'One choice');
  await u.type(within(f).getByLabelText(/Choices, one per line/),'A{enter}B');
  await u.selectOptions(within(f).getByLabelText('Type'),'Text');
  await u.click(within(f).getByRole('button',{name:'ADD FIELD'}));
  await waitFor(()=>expect(createField).toHaveBeenCalled());
  expect(((createField.mock.calls[0] as unknown[])[0] as Record<string,unknown>).options).toBeUndefined();
 });
 it('sends only what changed when editing: a rename, a retired choice, an added choice',async()=>{
  const u=userEvent.setup();
  const updateField=vi.fn(async()=>def());
  mount([def()],{updateField});
  const c=await card('Risk');
  await u.click(within(c).getByRole('button',{name:'EDIT…'}));
  const f=within(c).getByRole('form',{name:'Edit Risk'});
  await u.clear(within(f).getByLabelText('Label'));await u.type(within(f).getByLabelText('Label'),'Delivery risk');
  const high=within(f).getByLabelText('Rename High');
  await u.clear(high);await u.type(high,'Severe');
  await u.type(within(f).getByLabelText(/Add choices/),'Critical');
  await u.click(within(f).getByRole('button',{name:'SAVE'}));
  await waitFor(()=>expect(updateField).toHaveBeenCalledTimes(1));
  expect(updateField).toHaveBeenCalledWith({operationId:expect.any(String),id:'cf_risk',expectedRevision:'2',label:'Delivery risk',renameOptions:{o_1:'Severe'},addOptions:[{label:'Critical'}]});
 });
 it('sends nothing when nothing changed',async()=>{
  const u=userEvent.setup();
  const updateField=vi.fn(async()=>def());
  mount([def()],{updateField});
  const c=await card('Risk');
  await u.click(within(c).getByRole('button',{name:'EDIT…'}));
  await u.click(within(c).getByRole('button',{name:'SAVE'}));
  expect(updateField).not.toHaveBeenCalled();
 });
 it('retires a choice with its own action, and says what that means',async()=>{
  const u=userEvent.setup();
  const updateField=vi.fn(async()=>def());
  mount([def()],{updateField});
  const c=await card('Risk');
  await u.click(within(c).getByRole('button',{name:'EDIT…'}));
  expect(within(c).getByText(/A retired choice keeps the values already stored/)).toBeInTheDocument();
  await u.click(within(c).getByRole('button',{name:'RETIRE Low'}));
  await waitFor(()=>expect(updateField).toHaveBeenCalledWith(expect.objectContaining({archiveOptions:['o_0']})));
 });
 it('clears a requirement it no longer has',async()=>{
  const u=userEvent.setup();
  const updateField=vi.fn(async()=>def());
  mount([def({required:{onReady:true}})],{updateField});
  const c=await card('Risk');
  await u.click(within(c).getByRole('button',{name:'EDIT…'}));
  await u.click(within(c).getByLabelText(/Required before an issue can be Ready/));
  await u.click(within(c).getByRole('button',{name:'SAVE'}));
  await waitFor(()=>expect(updateField).toHaveBeenCalledWith(expect.objectContaining({clearRequired:true})));
 });
 it('asks before archiving and says values are kept; archived fields can be restored',async()=>{
  const u=userEvent.setup();
  const archiveField=vi.fn(async()=>def({archived:true}));
  const restoreField=vi.fn(async()=>def());
  mount([def(),def({id:'cf_old',label:'Old',archived:true,revision:'5'})],{archiveField,restoreField});
  const c=await card('Risk');
  await u.click(within(c).getByRole('button',{name:'ARCHIVE…'}));
  expect(archiveField).not.toHaveBeenCalled();
  expect(within(c).getByText('Hides the field. Values already entered are kept.')).toBeInTheDocument();
  await u.click(within(c).getByRole('button',{name:'CONFIRM ARCHIVE'}));
  await waitFor(()=>expect(archiveField).toHaveBeenCalledWith(expect.objectContaining({id:'cf_risk',expectedRevision:'2'})));
  const old=await card('Old');
  expect(within(old).getByText('archived')).toBeInTheDocument();
  expect(within(old).queryByRole('button',{name:'EDIT…'})).toBeNull();
  await u.click(within(old).getByRole('button',{name:'RESTORE'}));
  await waitFor(()=>expect(restoreField).toHaveBeenCalledWith(expect.objectContaining({id:'cf_old',expectedRevision:'5'})));
 });
 it('shows a refusal in the person\'s terms',async()=>{
  const u=userEvent.setup();
  const updateField=vi.fn(async()=>{throw Object.assign(new Error('already_exists: A field with that label already exists; choose another label or archive the other'),{code:'already_exists'})});
  mount([def()],{updateField});
  const c=await card('Risk');
  await u.click(within(c).getByRole('button',{name:'EDIT…'}));
  const label=within(c).getByLabelText('Label');await u.clear(label);await u.type(label,'Other');
  await u.click(within(c).getByRole('button',{name:'SAVE'}));
  expect(await screen.findByText(/already exists/)).toBeInTheDocument();
 });
 it('gives an agent a read-only view',async()=>{
  mount([def()],{},agentHello);
  const c=await card('Risk');
  expect(screen.getByText(/Only a person can define fields/)).toBeInTheDocument();
  expect(within(c).queryByRole('button')).toBeNull();
  expect(screen.queryByRole('button',{name:'ADD A FIELD…'})).toBeNull();
 });
 it('ruleText is exact',()=>{
  expect(ruleText(def())).toBe('On every type');
  expect(ruleText(def({required:{onReady:true},issueTypes:['bug','task']}))).toBe('Required before Ready · Only on bug, task');
  expect(ruleText(def({required:{onReady:true,executorKind:'human'}}))).toBe('Required before Ready when a person executes it · On every type');
 });
});
