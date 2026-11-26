import {describe,expect,it,vi} from 'vitest';
import {render,screen,waitFor,within,fireEvent} from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import {Inspector} from './views/Inspector';
import {agent,fakeClient,issue,person} from './testkit';
import type {Issue,Readiness} from '../../../packages/client';

const team=[person(),agent(),person({id:'p2',name:'Noor'})];
const notReady:Readiness={ready:false,blocked:false,blockedBy:[],executable:true,missing:[{field:'acceptance',code:'required',message:'List at least one acceptance criterion'},{field:'storyPoints',code:'required',message:'A person will execute this work, so it needs a story point estimate'}]};
const isReady:Readiness={ready:true,blocked:false,blockedBy:[],executable:true,missing:[]};
/** The first read is the issue as opened; later reads see the newer revision. */
const laterGet=(first:Issue,latest:Issue)=>vi.fn().mockResolvedValueOnce(first).mockResolvedValue(latest);
const conflictErr=()=>Object.assign(new Error('revision_conflict: Issue changed; reload and reconcile your edit'),{code:'revision_conflict'});

function open(o:{issue?:Issue;client?:Record<string,unknown>;canEdit?:boolean;tick?:number;onSaved?:(i:Issue)=>void}={}){
 const base=o.issue??issue({status:'draft',executorId:null,ownerId:'p1',acceptance:[],revision:'3'});
 const update=vi.fn(async(i:{title?:string})=>({...base,...i,revision:'4'}) as Issue);
 const client=fakeClient({get:async()=>base,readiness:async()=>notReady,claims:async()=>[],attempts:async()=>[],update,transition:vi.fn(async()=>base),...o.client});
 const view=render(<Inspector client={client} issue={base} team={team} tick={o.tick??0} canEdit={o.canEdit??true} onSaved={o.onSaved??(()=>{})} onClose={()=>{}}/>);
 return {update,client,base,...view,rerender:(tick:number)=>view.rerender(<Inspector client={client} issue={base} team={team} tick={tick} canEdit={o.canEdit??true} onSaved={()=>{}} onClose={()=>{}}/>)};
}

describe('roles',()=>{
 it('keeps creator, owner, executor and reviewer distinct, with agents marked and only people as owner or reviewer',async()=>{
  open();
  expect(screen.getByText('Creator',{selector:'label'})).toBeInTheDocument();
  const owner=screen.getByLabelText(/^Owner/),executor=screen.getByLabelText(/^Executor/),reviewer=screen.getByLabelText(/^Reviewer/);
  expect([...(owner as HTMLSelectElement).options].map(o=>o.text)).toEqual(['Unassigned','Maya','Noor']);
  expect([...(reviewer as HTMLSelectElement).options].map(o=>o.text)).toEqual(['Owner reviews','Maya','Noor']);
  expect([...(executor as HTMLSelectElement).options].map(o=>o.text)).toEqual(['Unassigned','Maya','Noor','✳ Atlas']);
  expect(within(screen.getByText(/Four different roles/).parentElement!).getByText(/The creator is who captured it/)).toBeInTheDocument();
 });
 it('asks for what Ready needs from the kind of executor chosen',async()=>{
  const u=userEvent.setup();
  open();
  expect(screen.getByText(/Choose an executor/)).toBeInTheDocument();
  await u.selectOptions(screen.getByLabelText(/^Executor/),'p2');
  expect(screen.getAllByText(/needs a story point estimate/).length).toBeGreaterThan(0);
  expect(screen.getByLabelText(/^Story points/)).toBeInTheDocument();
  expect(screen.queryByLabelText(/^Validation plan/)).toBeNull();
  await u.selectOptions(screen.getByLabelText(/^Executor/),'a1');
  expect(screen.getByText(/context, a validation plan and a supported execution policy instead of points/)).toBeInTheDocument();
  expect(screen.getByLabelText(/^Validation plan/)).toBeInTheDocument();
  expect(screen.queryByLabelText(/^Story points/)).toBeNull();
 });
 it('marks the fields Ready is missing',async()=>{
  open({issue:issue({status:'draft',executorId:'p2',ownerId:'p1',acceptance:[],revision:'3'})});
  const label=await screen.findByText('Acceptance criteria',{selector:'label'});
  await waitFor(()=>expect(within(label).getByText('needed for Ready')).toBeInTheDocument());
 });
});

describe('saving',()=>{
 it('sends only what changed, against the revision that was read',async()=>{
  const u=userEvent.setup();
  const {update}=open();
  await u.clear(screen.getByLabelText(/^Title/));await u.type(screen.getByLabelText(/^Title/),'Renamed');
  await u.selectOptions(screen.getByLabelText(/^Priority/),'low');
  expect(screen.getByText('2 unsaved changes')).toBeInTheDocument();
  await u.click(screen.getByRole('button',{name:'SAVE CHANGES'}));
  await waitFor(()=>expect(update).toHaveBeenCalledTimes(1));
  expect(update.mock.calls[0][0]).toMatchObject({id:'i1',expectedRevision:'3',title:'Renamed',priority:'low'});
  expect(Object.keys(update.mock.calls[0][0]).sort()).toEqual(['expectedRevision','id','operationId','priority','title']);
  expect(await screen.findByText('Saved.')).toBeInTheDocument();
  expect(screen.getByText('Revision 4')).toBeInTheDocument();
 });
 it('reuses the operation ID when the same save is retried after a failure',async()=>{
  const u=userEvent.setup();
  const update=vi.fn().mockRejectedValueOnce(new Error('service_unavailable: down')).mockImplementation(async(i:object)=>({...issue(),...i,revision:'4'}));
  open({client:{update}});
  await u.type(screen.getByLabelText(/^Title/),'!');
  await u.click(screen.getByRole('button',{name:'SAVE CHANGES'}));
  expect(await screen.findByRole('alert')).toHaveTextContent('down');
  await u.click(screen.getByRole('button',{name:'SAVE CHANGES'}));
  await waitFor(()=>expect(update).toHaveBeenCalledTimes(2));
  expect(update.mock.calls[1][0].operationId).toBe(update.mock.calls[0][0].operationId);
 });
 it('does not read blank lines in the criteria as a change',async()=>{
  const u=userEvent.setup();
  open({issue:issue({status:'draft',acceptance:['It works'],revision:'3'})});
  const box=screen.getByLabelText(/^Acceptance criteria/);
  await u.type(box,'{Enter}');
  expect(screen.queryByText(/unsaved/)).toBeNull();
  await u.type(box,'Second');
  expect(screen.getByText('1 unsaved change')).toBeInTheDocument();
 });
 it('lets a person discard, and asks before closing over unsaved work',async()=>{
  const u=userEvent.setup();
  const onClose=vi.fn();
  const base=issue({status:'draft',revision:'3'});
  render(<Inspector client={fakeClient({get:async()=>base,readiness:async()=>notReady,claims:async()=>[],attempts:async()=>[]})} issue={base} team={team} tick={0} canEdit onSaved={()=>{}} onClose={onClose}/>);
  await u.type(screen.getByLabelText(/^Title/),'x');
  await u.click(screen.getByRole('button',{name:'CLOSE'}));
  expect(onClose).not.toHaveBeenCalled();
  expect(screen.getByText(/Discard 1 unsaved change\?/)).toBeInTheDocument();
  await u.click(screen.getByRole('button',{name:'KEEP EDITING'}));
  await u.click(screen.getByRole('button',{name:'DISCARD CHANGES'}));
  expect(screen.getByLabelText(/^Title/)).toHaveValue(base.title);
  await u.click(screen.getByRole('button',{name:'CLOSE'}));
  expect(onClose).toHaveBeenCalledTimes(1);
 });
 it('lets nobody edit when the caller is not a person',()=>{
  open({canEdit:false});
  expect(screen.getByLabelText(/^Title/)).toBeDisabled();
  expect(screen.queryByRole('button',{name:'SAVE CHANGES'})).toBeNull();
  expect(screen.getByText(/Only a person can edit issues/)).toBeInTheDocument();
 });
});

describe('revision conflicts',()=>{
 it('keeps what the person typed, brings in what they did not touch, and flags what both changed',async()=>{
  const u=userEvent.setup();
  const latest=issue({status:'draft',executorId:null,ownerId:'p1',acceptance:[],revision:'5',title:'Their title',priority:'urgent'});
  const update=vi.fn().mockRejectedValueOnce(conflictErr()).mockImplementation(async(i:object)=>({...latest,...i,revision:'6'}));
  open({client:{update,get:laterGet(issue({status:'draft',executorId:null,ownerId:'p1',acceptance:[],revision:'3'}),latest)}});
  await u.clear(screen.getByLabelText(/^Title/));await u.type(screen.getByLabelText(/^Title/),'My title');
  await u.type(screen.getByRole('textbox',{name:'Description'}),' more');
  await u.click(screen.getByRole('button',{name:'SAVE CHANGES'}));
  expect(await screen.findByText(/Someone else saved first\. Your changes are kept; Title was also changed there/)).toBeInTheDocument();
  expect(screen.getByLabelText(/^Title/)).toHaveValue('My title');
  expect(screen.getByRole('textbox',{name:'Description'})).toHaveValue(latest.description+' more');
  expect(screen.getByLabelText(/^Priority/)).toHaveValue('urgent'); // theirs, untouched by the person
  expect(screen.getByText(/Changed elsewhere to “Their title”/)).toBeInTheDocument();
  // Saving again sends the person's values against the latest revision.
  await u.click(screen.getByRole('button',{name:'SAVE CHANGES'}));
  await waitFor(()=>expect(update).toHaveBeenCalledTimes(2));
  expect(update.mock.calls[1][0]).toMatchObject({expectedRevision:'5',title:'My title'});
  expect(update.mock.calls[1][0].priority).toBeUndefined();
  expect(update.mock.calls[1][0].operationId).not.toBe(update.mock.calls[0][0].operationId);
 });
 it('can take their value for a conflicted field',async()=>{
  const u=userEvent.setup();
  const latest=issue({status:'draft',executorId:null,ownerId:'p1',acceptance:[],revision:'5',title:'Their title'});
  open({client:{update:vi.fn().mockRejectedValue(conflictErr()),get:laterGet(issue({status:'draft',executorId:null,ownerId:'p1',acceptance:[],revision:'3'}),latest)}});
  await u.type(screen.getByLabelText(/^Title/),'!');
  await u.click(screen.getByRole('button',{name:'SAVE CHANGES'}));
  await u.click(await screen.findByRole('button',{name:'Use the latest instead'}));
  expect(screen.getByLabelText(/^Title/)).toHaveValue('Their title');
  expect(screen.queryByText(/Changed elsewhere to/)).toBeNull();
 });
 it('quietly adopts a change made elsewhere when nothing is being edited',async()=>{
  const latest=issue({status:'draft',executorId:null,ownerId:'p1',acceptance:[],revision:'9',title:'Updated elsewhere'});
  const get=vi.fn(async()=>latest);
  const r=open({client:{get}});
  r.rerender(1);
  await waitFor(()=>expect(screen.getByLabelText(/^Title/)).toHaveValue('Updated elsewhere'));
  expect(screen.getByText('Revision 9')).toBeInTheDocument();
 });
 it('offers to merge, and never overwrites, when a change arrives mid-edit',async()=>{
  const u=userEvent.setup();
  const latest=issue({status:'draft',executorId:null,ownerId:'p1',acceptance:[],revision:'9',priority:'urgent'});
  const r=open({client:{get:laterGet(issue({status:'draft',executorId:null,ownerId:'p1',acceptance:[],revision:'3'}),latest)}});
  await u.type(screen.getByLabelText(/^Title/),'!');
  r.rerender(1);
  expect(await screen.findByText(/changed elsewhere \(now revision 9\)/)).toBeInTheDocument();
  expect(screen.getByLabelText(/^Title/)).toHaveValue(r.base.title+'!');
  await u.click(screen.getByRole('button',{name:'BRING IN THEIR CHANGES'}));
  expect(screen.getByLabelText(/^Priority/)).toHaveValue('urgent');
  expect(screen.getByLabelText(/^Title/)).toHaveValue(r.base.title+'!');
 });
});

describe('readiness and status',()=>{
 it('lists what is missing in plain words and will not offer Ready',async()=>{
  open();
  expect(await screen.findByText(/List at least one acceptance criterion/)).toBeInTheDocument();
  expect(screen.getByRole('button',{name:'MOVE TO READY'})).toBeDisabled();
  expect(screen.getByRole('button',{name:'MOVE TO TRIAGE'})).toBeEnabled();
 });
 it('moves to Ready against the revision that was read, once ready and saved',async()=>{
  const u=userEvent.setup();
  const transition=vi.fn(async()=>issue({status:'ready',revision:'4'}));
  open({client:{readiness:async()=>isReady,transition}});
  const go=await screen.findByRole('button',{name:'MOVE TO READY'});
  await waitFor(()=>expect(go).toBeEnabled());
  await u.click(go);
  await waitFor(()=>expect(transition).toHaveBeenCalledWith(expect.objectContaining({id:'i1',expectedRevision:'3',to:'ready'})));
  expect(await screen.findByText('Moved to Ready.')).toBeInTheDocument();
 });
 it('will not move while there are unsaved changes',async()=>{
  const u=userEvent.setup();
  open({client:{readiness:async()=>isReady}});
  await u.type(screen.getByLabelText(/^Title/),'x');
  const go=await screen.findByRole('button',{name:'MOVE TO TRIAGE'});
  expect(go).toBeDisabled();expect(go).toHaveAttribute('title','Save your changes first');
 });
 it('shows the service\'s refusal when a move is not allowed',async()=>{
  const u=userEvent.setup();
  open({client:{readiness:async()=>isReady,transition:vi.fn(async()=>{throw Object.assign(new Error('readiness_failed: Not ready: priority'),{code:'readiness_failed'})})}});
  await u.click(await screen.findByRole('button',{name:'MOVE TO TRIAGE'}));
  expect(await screen.findByRole('alert')).toHaveTextContent('Not ready: priority');
 });
 it('never offers a plain move into progress, review or done',async()=>{
  const {unmount}=open({issue:issue({status:'in_review'})});
  expect(screen.getByRole('button',{name:'CANCEL ISSUE'})).toBeInTheDocument();
  expect(screen.queryByRole('button',{name:/MOVE TO/})).toBeNull();
  expect(screen.getByText(/claimed and then reviewed/)).toBeInTheDocument();
  unmount();
  open({issue:issue({status:'done'})});
  expect(screen.queryByRole('button',{name:/MOVE TO|CANCEL ISSUE/})).toBeNull();
  // Finished work is reopened in place, with a reason (reopen.test.tsx covers it), not moved by a plain status change.
  expect(screen.getByRole('button',{name:'REOPEN…'})).toBeInTheDocument();
 });
 it('shows who holds the claim and the attempts so far',async()=>{
  open({client:{claims:async()=>[{id:'c1',issueId:'i1',holderId:'a1',generation:'1',state:'active',leaseSeconds:900,acquiredAt:'2027-01-01T00:00:00.000000000Z',heartbeatAt:'2027-01-01T00:00:00.000000000Z',expiresAt:'2099-01-01T00:00:00.000000000Z',endedAt:null,endReason:'',profileRevision:1}],
   attempts:async()=>[{id:'at1',issueId:'i1',number:1,actorId:'a1',claimId:'c1',state:'failed',resumesAttemptId:null,issueRevision:'3',profileRevision:1,startedAt:'',endedAt:null,endReason:'',summary:'Tests red',sessions:0,events:2,briefStale:false}]}});
  // The run, its state and its summary (the timeline itself is covered in timeline.test.tsx).
  const run=(await screen.findByText(/Attempt 1 by/)).closest('details')!;
  expect(run).toHaveTextContent(/Attempt 1 by.*failed/);
  expect(run).toHaveTextContent('Summary: Tests red');
  expect(screen.getByText(/lease in/)).toBeInTheDocument();
 });
});
void fireEvent;
