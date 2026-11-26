import {describe,expect,it,vi} from 'vitest';
import {render,screen,waitFor,within} from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import {Inspector} from './views/Inspector';
import {agent,fakeClient,issue,person} from './testkit';
import {dirtyKeys,fieldsOf,mergeLatest,patchOf} from '../../../packages/ui/draft';
import type {FieldDef,Issue,Readiness} from '../../../packages/client';

const def=(o:Partial<FieldDef>):FieldDef=>({id:'cf_x',label:'Field',description:'',type:'text',options:[],default:null,issueTypes:[],required:null,agentEditable:true,archived:false,revision:'1',createdAt:'',updatedAt:'',...o});
const opts=(...labels:string[])=>labels.map((l,n)=>({id:`o_${n}`,label:l,archived:false}));
const risk=def({id:'cf_risk',label:'Risk',type:'select',options:opts('Low','High'),required:{onReady:true}});
const hours=def({id:'cf_hrs',label:'Hours',type:'number'});
const visible=def({id:'cf_vis',label:'Customer visible',type:'boolean'});
const areas=def({id:'cf_areas',label:'Areas',type:'multi_select',options:opts('UI','API','Docs')});
const note=def({id:'cf_note',label:'Customer',type:'text',description:'Who asked'});
const bugOnly=def({id:'cf_sev',label:'Severity',type:'text',issueTypes:['bug']});
const team=[person(),agent()];
const notReady:Readiness={ready:false,blocked:false,blockedBy:[],executable:true,missing:[{field:'customFields.cf_risk',code:'required',message:'Risk is required before this can be Ready'}]};

function open(defs:FieldDef[],o:{issue?:Issue;client?:Record<string,unknown>}={}){
 const base=o.issue??issue({status:'draft',executorId:null,ownerId:'p1',acceptance:[],revision:'3',type:'task',customFields:{}});
 const update=vi.fn(async(i:Record<string,unknown>)=>({...base,customFields:{...base.customFields,...(i.customFields as object)},revision:'4'}) as Issue);
 const client=fakeClient({get:async()=>base,readiness:async()=>notReady,claims:async()=>[],attempts:async()=>[],fields:async()=>({fields:defs,schemaRevision:'1'}),update,...o.client});
 render(<Inspector client={client} issue={base} team={team} tick={0} canEdit onSaved={()=>{}} onClose={()=>{}}/>);
 return {update,client,base};
}
const section=()=>screen.findByRole('region',{name:'Custom fields'});

describe('custom fields in the inspector',()=>{
 it('shows each type as the right control, with its description and what Ready needs',async()=>{
  open([risk,hours,visible,areas,note]);
  const s=await section();
  expect(within(s).getByLabelText(/Risk/)).toBeInstanceOf(HTMLSelectElement);
  expect(within(s).getByText('needed for Ready')).toBeInTheDocument();
  expect((within(s).getByLabelText('Hours') as HTMLInputElement).type).toBe('number');
  expect(within(s).getByLabelText('Customer visible')).toBeInstanceOf(HTMLSelectElement);
  expect(within(s).getByRole('group',{name:'Areas'})).toBeInTheDocument();
  expect(within(s).getByText('Who asked')).toBeInTheDocument();
  expect(within(s).getAllByText('needed for Ready')).toHaveLength(1);
 });
 it('hides fields that do not apply to this type, and shows nothing when there are none',async()=>{
  open([bugOnly,note]);
  const s=await section();
  expect(within(s).queryByLabelText('Severity')).toBeNull();
  expect(within(s).getByLabelText('Customer')).toBeInTheDocument();
 });
 it('shows no section at all when the workspace defines no fields',async()=>{
  open([]);
  await screen.findByText('Creator',{selector:'label'});
  expect(screen.queryByRole('region',{name:'Custom fields'})).toBeNull();
 });
 it('saves only what changed, by field ID, and sends nothing for untouched fields',async()=>{
  const u=userEvent.setup();
  const {update}=open([risk,hours,note],{issue:issue({status:'draft',executorId:null,ownerId:'p1',acceptance:[],revision:'3',type:'task',customFields:{cf_note:'Acme'}})});
  const s=await section();
  await u.selectOptions(within(s).getByLabelText(/Risk/),'High');
  await u.type(within(s).getByLabelText('Hours'),'8.5');
  await u.click(screen.getByRole('button',{name:/^SAVE/}));
  await waitFor(()=>expect(update).toHaveBeenCalledTimes(1));
  const sent=(update.mock.calls[0] as unknown[])[0] as Record<string,unknown>;
  expect(sent.customFields).toEqual({cf_risk:'o_1',cf_hrs:8.5});
  expect(sent).not.toHaveProperty('title');
 });
 it('clears a value by sending null, and keeps false as an answer',async()=>{
  const u=userEvent.setup();
  const {update}=open([visible,note],{issue:issue({status:'draft',executorId:null,ownerId:'p1',acceptance:[],revision:'3',type:'task',customFields:{cf_note:'Acme'}})});
  const s=await section();
  await u.clear(within(s).getByLabelText('Customer'));
  await u.selectOptions(within(s).getByLabelText('Customer visible'),'No');
  await u.click(screen.getByRole('button',{name:/^SAVE/}));
  await waitFor(()=>expect(update).toHaveBeenCalled());
  expect(((update.mock.calls[0] as unknown[])[0] as Record<string,unknown>).customFields).toEqual({cf_note:null,cf_vis:false});
 });
 it('clearing a number removes it rather than saving zero',async()=>{
  const u=userEvent.setup();
  const {update}=open([hours],{issue:issue({status:'draft',executorId:null,ownerId:'p1',acceptance:[],revision:'3',type:'task',customFields:{cf_hrs:8}})});
  const s=await section();
  await u.clear(within(s).getByLabelText('Hours'));
  await u.click(screen.getByRole('button',{name:/^SAVE/}));
  await waitFor(()=>expect(update).toHaveBeenCalled());
  expect(((update.mock.calls[0] as unknown[])[0] as Record<string,unknown>).customFields).toEqual({cf_hrs:null});
 });
 it('toggles multi-select options and shows retired ones only while chosen',async()=>{
  const u=userEvent.setup();
  const withRetired=def({...areas,options:[...opts('UI','API'),{id:'o_9',label:'Legacy',archived:true}]});
  const {update}=open([withRetired],{issue:issue({status:'draft',executorId:null,ownerId:'p1',acceptance:[],revision:'3',type:'task',customFields:{cf_areas:['o_9']}})});
  const g=await screen.findByRole('group',{name:'Areas'});
  expect(within(g).getByLabelText(/Legacy \(retired\)/)).toBeChecked();
  expect(within(g).getAllByRole('checkbox')).toHaveLength(3);
  await u.click(within(g).getByLabelText('UI'));
  await u.click(screen.getByRole('button',{name:/^SAVE/}));
  await waitFor(()=>expect(update).toHaveBeenCalled());
  expect(((update.mock.calls[0] as unknown[])[0] as Record<string,unknown>).customFields).toEqual({cf_areas:['o_9','o_0']});
 });
 it('does not offer a retired option that is not chosen',async()=>{
  const withRetired=def({...risk,options:[...opts('Low'),{id:'o_9',label:'Legacy',archived:true}]});
  open([withRetired]);
  const s=await section();
  expect([...(within(s).getByLabelText(/Risk/) as HTMLSelectElement).options].map(o=>o.text)).toEqual(['Not set','Low']);
 });
 it('keeps the value of an archived field visible and read-only',async()=>{
  open([def({id:'cf_old',label:'Old code',type:'text',archived:true})],{issue:issue({status:'draft',executorId:null,ownerId:'p1',acceptance:[],revision:'3',type:'task',customFields:{cf_old:'ABC-1'}})});
  const s=await section();
  expect(within(s).getByText('ABC-1')).toBeInTheDocument();
  expect(within(s).getByText('archived')).toBeInTheDocument();
  expect(within(s).queryByRole('textbox')).toBeNull();
 });
 it('says a value was changed elsewhere and keeps the person\'s own',async()=>{
  const u=userEvent.setup();
  const base=issue({status:'draft',executorId:null,ownerId:'p1',acceptance:[],revision:'3',type:'task',customFields:{cf_note:'Acme'}});
  const latest={...base,revision:'4',customFields:{cf_note:'Globex'}} as Issue;
  const err=Object.assign(new Error('revision_conflict: Issue changed'),{code:'revision_conflict'});
  const update=vi.fn(async()=>{throw err});
  open([note],{issue:base,client:{update,get:vi.fn().mockResolvedValueOnce(base).mockResolvedValue(latest)}});
  const s=await section();
  await u.clear(within(s).getByLabelText('Customer'));
  await u.type(within(s).getByLabelText('Customer'),'Initech');
  await u.click(screen.getByRole('button',{name:/^SAVE/}));
  expect(await within(await section()).findByText(/Now elsewhere: Globex/)).toBeInTheDocument();
  expect((within(await section()).getByLabelText('Customer') as HTMLInputElement).value).toBe('Initech');
 });
});

describe('custom field draft rules',()=>{
 const a=(c:Record<string,unknown>)=>fieldsOf(issue({customFields:c}));
 it('counts a custom change as a change, and sends only the fields that differ',()=>{
  const base=a({x:'1',y:'2'}),draft=a({x:'1',y:'3',z:'4'});
  expect(dirtyKeys(base,draft)).toEqual(['custom']);
  expect(patchOf(base,draft)).toEqual({customFields:{y:'3',z:'4'}});
  expect(patchOf(a({x:'1'}),a({}))).toEqual({customFields:{x:null}});
  expect(dirtyKeys(a({x:'1'}),a({x:'1'}))).toEqual([]);
  expect(patchOf(a({}),a({f:false}))).toEqual({customFields:{f:false}});
 });
 it('merges one field at a time: take theirs where untouched, keep mine, flag only a real clash',()=>{
  const base=a({x:'1',y:'1',z:'1'}),draft=a({x:'mine',y:'1',z:'1'}),latest=a({x:'1',y:'theirs',z:'1',w:'new'});
  const m=mergeLatest(base,latest,draft);
  expect(m.draft.custom).toEqual({x:'mine',y:'theirs',z:'1',w:'new'});
  expect(m.conflicts).toEqual([]);expect(m.adopted).toContain('custom');
  const clash=mergeLatest(base,a({x:'theirs',y:'1',z:'1'}),draft);
  expect(clash.conflicts).toEqual(['custom']);expect(clash.draft.custom.x).toBe('mine');
  const same=mergeLatest(base,a({x:'mine',y:'1',z:'1'}),draft);
  expect(same.conflicts).toEqual([]);
  const removed=mergeLatest(base,a({x:'1',y:'1'}),a({x:'1',y:'1',z:'1'}));
  expect(removed.draft.custom).toEqual({x:'1',y:'1'});
 });
});
