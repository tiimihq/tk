import {beforeEach,describe,expect,it,vi} from 'vitest';
import {render,screen,waitFor,within} from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import {Sprints} from './views/Sprints';
import {changeText} from './views/SprintReport';
import {agent,fakeClient,human,issue,person} from './testkit';
import {against,carryoverOf,declaredText,defaultRange,dayOf,unfinished,windowText} from '../../../packages/ui/sprint';
import {errorProblems,hrefFor,parseRoute} from '../../../packages/ui/format';
import type {ClosedItem,ScopeChange,Sprint,SprintDetail,SprintMember,SprintReport,SprintSummary,SprintTotals} from '../../../packages/client';

const team=[person(),agent({profile:{...agent().profile!,maxConcurrent:2}}),person({id:'p2',name:'Noor'})];
const at=new Date(Date.now()-3*3600*1000).toISOString().replace('Z','000Z');
const totals=(o:Partial<SprintTotals>={}):SprintTotals=>({issues:3,humanIssues:2,humanPoints:6,humanUnpointed:0,agentIssues:1,unassigned:0,blocked:0,containers:0,...o});
const sprint=(o:Partial<Sprint>={}):Sprint=>({id:'sp1',name:'Sprint 1',goal:'Two people use it daily',startDay:'2027-05-03',endDay:'2027-05-16',timezone:'Europe/London',startsAt:at,endsAt:at,state:'planned',capacity:{humanPoints:20,agentRuns:2,reviews:5},revision:'1',createdAt:at,updatedAt:at,startedAt:null,closedAt:null,canceledAt:null,closeNote:'',cancelReason:'',overdue:false,...o});
const summary=(o:Partial<SprintSummary>={}):SprintSummary=>({...sprint(),totals:totals(),...o});
const member=(o:Partial<SprintMember>={}):SprintMember=>({issueId:'i1',identifier:'TI-1',title:'Persist drafts',status:'ready',priority:'high',points:3,executorId:'p1',executorKind:'human',hasChildren:false,blocked:false,projectId:null,addedAt:at,addedAfterStart:false,statusAtAdd:'ready',pointsAtAdd:3,blockedBy:[],problems:[],...o});
const detail=(o:Partial<SprintDetail>={}):SprintDetail=>({...sprint(),members:[member(),member({issueId:'i2',identifier:'TI-2',title:'Wire the sender',points:3,executorId:'p2'}),member({issueId:'i3',identifier:'TI-3',title:'Agent job',executorKind:'agent',executorId:'a1',points:null})],totals:totals(),committed:null,changes:[],...o});
const ready={ready:true,blocked:false,blockedBy:[],executable:true,missing:[]};
const tot=(o:Partial<SprintTotals>={})=>totals(o);
const closedItem=(o:Partial<ClosedItem>={}):ClosedItem=>({issueId:'i1',identifier:'TI-1',status:'done',priority:'high',points:3,executorId:'p1',executorKind:'human',hasChildren:false,blocked:false,projectId:null,outcome:'done',carriedTo:null,addedAfterStart:false,reassigned:false,...o});
const change=(o:Partial<ScopeChange>={}):ScopeChange=>({at,actorId:'p1',kind:'scope_added',issueId:'i9',identifier:'TI-9',points:2,...o});
const report=(o:Partial<SprintReport>={}):SprintReport=>({...sprint({state:'closed',closedAt:at,startedAt:at}),committed:{at,byId:'p1',items:[],totals:tot({issues:5,humanPoints:11})},acceptedAfterClose:[],acceptedUnknown:0,
 closing:{at,byId:'p1',note:'Good sprint',early:true,late:false,items:[closedItem(),closedItem({issueId:'i2',identifier:'TI-2',outcome:'carried_over',status:'in_progress',carriedTo:'sp2'}),closedItem({issueId:'i3',identifier:'TI-3',outcome:'done',addedAfterStart:true,executorKind:'agent',points:null}),closedItem({issueId:'i4',identifier:'TI-4',outcome:'returned_to_backlog',status:'ready',reassigned:true})],
  added:[change()],removed:[change({kind:'scope_removed',identifier:'TI-8',reason:'not needed'})],estimateChanges:[change({kind:'estimate_changed',identifier:'TI-4',fromPoints:3,toPoints:5})],reassigned:[change({kind:'executor_changed',identifier:'TI-4',from:'a1',to:'p1',fromKind:'agent',toKind:'human'})],
  committed:tot({issues:3,humanPoints:11}),completed:tot({issues:2,humanPoints:3,humanIssues:1,agentIssues:1}),carried:1,returned:1,canceled:0},...o});

beforeEach(()=>{location.hash=''});

function view(o:Record<string,unknown>={},id?:string,hello=human){
 const onChanged=vi.fn();
 const client=fakeClient({teammates:async()=>team,sprints:vi.fn(async()=>[]),sprint:vi.fn(async()=>detail()),sprintReport:vi.fn(async()=>report()),readiness:vi.fn(async()=>ready),budgets:async()=>[],submissions:async()=>[],
  search:vi.fn(async()=>({issues:[],hasMore:false,coverage:'local-workspace'})),createSprint:vi.fn(async()=>sprint({id:'new1'})),updateSprint:vi.fn(async()=>sprint()),addToSprint:vi.fn(async()=>detail()),removeFromSprint:vi.fn(async()=>detail()),
  startSprint:vi.fn(async()=>detail({state:'active'})),closeSprint:vi.fn(async()=>report()),cancelSprint:vi.fn(async()=>sprint({state:'canceled'})),...o});
 render(<Sprints client={client} hello={hello} tick={0} id={id} onChanged={onChanged}/>);
 return {client,onChanged};
}

describe('sprint helpers',()=>{
 it('proposes two weeks, both days included, in local days',()=>{
  const r=defaultRange(new Date(2027,0,25));
  expect(r).toEqual({start:'2027-01-25',end:'2027-02-07'});
  expect(dayOf(new Date(2027,2,5))).toBe('2027-03-05');
  expect(windowText({startDay:'2027-05-03',endDay:'2027-05-16',timezone:'Europe/London'})).toBe('2027-05-03 to 2027-05-16 (both days included) · Europe/London');
 });
 it('says what a number is against without judging it',()=>{
  expect(against(6,null,'points')).toEqual({text:'6 points committed · no capacity declared',over:false});
  expect(against(6,20,'points')).toEqual({text:'6 of 20 points declared · 14 left',over:false});
  expect(against(20,20,'points').over).toBe(false);
  expect(against(23,20,'points')).toEqual({text:'23 points committed against 20 declared · 3 over',over:true});
  expect(against(0,0,'reviews').over).toBe(false);
  expect(declaredText({humanPoints:20,agentRuns:null,reviews:5})).toBe('20 human points · 5 reviews');
  expect(declaredText({humanPoints:null,agentRuns:null,reviews:null})).toBe('none declared');
  expect(unfinished('done')).toBe(false);expect(unfinished('canceled')).toBe(false);expect(unfinished('in_review')).toBe(true);
 });
 it('builds the carryover request: one default, overrides only where they differ, a sprint only when used',()=>{
  expect(carryoverOf([],'backlog',{},'')).toBeUndefined();
  expect(carryoverOf(['a','b'],'backlog',{},'sp2')).toEqual({default:'backlog'});
  expect(carryoverOf(['a','b'],'backlog',{b:'next'},'sp2')).toEqual({default:'backlog',overrides:{b:'next'},nextSprintId:'sp2'});
  expect(carryoverOf(['a','b'],'next',{a:'backlog'},'sp2')).toEqual({default:'next',overrides:{a:'backlog'},nextSprintId:'sp2'});
  expect(carryoverOf(['a'],'next',{a:'next'},'sp2')).toEqual({default:'next',nextSprintId:'sp2'});
  expect(carryoverOf(['a'],'backlog',{a:'backlog',zzz:'next'},'sp2')).toEqual({default:'backlog'});
 });
 it('lists every problem a refusal names',()=>{
  const e=Object.assign(new Error('validation_failed: first'),{details:{problems:[{message:'TI-1 needs points'},{message:'TI-2 is a container'}]}});
  expect(errorProblems(e)).toEqual(['TI-1 needs points','TI-2 is a container']);
  expect(errorProblems(new Error('already_exists: A sprint with that name already exists'))).toEqual(['A sprint with that name already exists']);
 });
 it('routes',()=>{
  expect(parseRoute('#/sprints')).toEqual({name:'sprints'});
  expect(parseRoute('#/sprints/s%2F1')).toEqual({name:'sprints',id:'s/1'});
  expect(hrefFor({name:'sprints',id:'a b'})).toBe('#/sprints/a%20b');
 });
 it('words each recorded change',()=>{
  expect(changeText(change(),team)).toBe('TI-9 added after the start by Maya (2 points)');
  expect(changeText(change({kind:'scope_removed',reason:'not needed'}),team)).toBe('TI-9 taken out by Maya: not needed');
  expect(changeText(change({kind:'estimate_changed',fromPoints:null,toPoints:5}),team)).toBe('TI-9 re-estimated from no points to 5 by Maya');
  expect(changeText(change({kind:'executor_changed',fromKind:'agent',toKind:'human',from:'a1',to:'p2'}),team)).toBe('TI-9 reassigned from agent (Atlas) to human (Noor) by Maya');
 });
});

describe('sprint list',()=>{
 it('shows each sprint with its window, state, scope and declared capacity',async()=>{
  view({sprints:async()=>[summary(),summary({id:'sp2',name:'Sprint 0',state:'active',overdue:true,capacity:{humanPoints:null,agentRuns:null,reviews:null},totals:totals({humanUnpointed:1}),goal:''})]});
  const a=await screen.findByRole('link',{name:'Sprint Sprint 1'});
  expect(within(a).getByText('Planned')).toBeInTheDocument();
  expect(within(a).getByText(/2027-05-03 to 2027-05-16 \(both days included\) · Europe\/London/)).toBeInTheDocument();
  expect(within(a).getByText(/3 issues · 6 human points · 1 agent-executed · capacity declared: 20 human points · 2 agent runs · 5 reviews/)).toBeInTheDocument();
  expect(a).toHaveAttribute('href','#/sprints/sp1');
  const b=screen.getByRole('link',{name:'Sprint Sprint 0'});
  expect(within(b).getByText('Active')).toBeInTheDocument();
  expect(within(b).getByText('Past its end')).toBeInTheDocument();
  expect(within(b).getByText(/\(1 person-executed without points\)/)).toBeInTheDocument();
  expect(within(b).getByText(/capacity declared: none declared/)).toBeInTheDocument();
 });
 it('says sprints are optional when there are none',async()=>{
  view();
  expect(await screen.findByText('No sprints.')).toBeInTheDocument();
  expect(screen.getByText(/Plan one to commit a set of work to a time box/)).toBeInTheDocument();
 });
 it('proposes a two-week range and this zone, and creates with only the capacity that was declared',async()=>{
  const u=userEvent.setup();
  const {client}=view();
  await u.click(await screen.findByRole('button',{name:'PLAN A SPRINT…'}));
  const f=screen.getByRole('form',{name:'New sprint'});
  const r=defaultRange();
  expect(within(f).getByLabelText('First day')).toHaveValue(r.start);
  expect(within(f).getByLabelText(/^Last day/)).toHaveValue(r.end);
  expect((within(f).getByLabelText('Time zone') as HTMLInputElement).value.length).toBeGreaterThan(0);
  expect(within(f).getByRole('button',{name:'CREATE SPRINT'})).toBeDisabled();
  await u.type(within(f).getByLabelText('Name'),'Sprint 5');
  await u.type(within(f).getByLabelText('Human points'),'20');
  await u.click(within(f).getByRole('button',{name:'CREATE SPRINT'}));
  expect(client.createSprint).toHaveBeenCalledWith(expect.objectContaining({name:'Sprint 5',startDay:r.start,endDay:r.end,capacity:{humanPoints:20},goal:undefined}));
  await waitFor(()=>expect(location.hash).toBe('#/sprints/new1'));
 });
 it('shows every problem when a sprint is refused',async()=>{
  const u=userEvent.setup();
  view({createSprint:async()=>{throw Object.assign(new Error('sprint_overlap: These dates overlap the sprint Sprint 4'),{code:'sprint_overlap'})}});
  await u.click(await screen.findByRole('button',{name:'PLAN A SPRINT…'}));
  await u.type(screen.getByLabelText('Name'),'Clash');
  await u.click(screen.getByRole('button',{name:'CREATE SPRINT'}));
  expect(await screen.findByRole('alert')).toHaveTextContent('overlap the sprint Sprint 4');
  expect(screen.getByRole('form',{name:'New sprint'})).toBeInTheDocument();
 });
});

describe('planning a sprint',()=>{
 it('shows the goal, window and members with who does each and what each needs',async()=>{
  view({sprint:async()=>detail({members:[member({problems:[{field:'storyPoints',code:'required',message:'TI-1 will be done by a person, so it needs a story point estimate before it is committed'}],points:null}),member({issueId:'i2',identifier:'TI-2',title:'Blocked one',blocked:true,blockedBy:['TI-7']}),member({issueId:'i3',identifier:'TI-3',title:'Agent job',executorKind:'agent',executorId:'a1',points:null}),member({issueId:'i4',identifier:'TI-4',title:'Nobody yet',executorKind:'',executorId:null,points:null})]})},'sp1');
  expect(await screen.findByRole('heading',{name:'Sprint 1'})).toBeInTheDocument();
  expect(screen.getByText('Two people use it daily')).toBeInTheDocument();
  const one=screen.getByRole('listitem',{name:'TI-1 Persist drafts'});
  expect(within(one).getByText(/Person: Maya · no points/)).toBeInTheDocument();
  expect(within(one).getByText(/needs a story point estimate before it is committed/)).toBeInTheDocument();
  expect(within(one).getByRole('link',{name:'open it'})).toHaveAttribute('href','#/issues/i1');
  const two=screen.getByRole('listitem',{name:'TI-2 Blocked one'});
  expect(within(two).getByText('Blocked')).toBeInTheDocument();
  expect(within(two).getByText(/blocked by TI-7: it can be planned, but it will not be picked up until that is done/)).toBeInTheDocument();
  expect(within(screen.getByRole('listitem',{name:'TI-3 Agent job'})).getByText(/Agent: Atlas · no points/)).toBeInTheDocument();
  expect(within(screen.getByRole('listitem',{name:'TI-4 Nobody yet'})).getByText('No executor chosen yet')).toBeInTheDocument();
 });
 it('keeps human points, agents and the review queue as three separate panels against what was declared',async()=>{
  view({sprint:async()=>detail({totals:totals({humanPoints:23,humanIssues:3,humanUnpointed:1,agentIssues:1}),capacity:{humanPoints:20,agentRuns:null,reviews:5}})},'sp1');
  const hp=await screen.findByRole('region',{name:'Human points'});
  expect(within(hp).getByText(/23 points committed against 20 declared · 3 over/)).toBeInTheDocument();
  expect(within(hp).getByText('Over what was declared')).toBeInTheDocument();
  expect(within(hp).getByText(/3 such issues, 1 without points \(they must be estimated before the sprint can start\)/)).toBeInTheDocument();
  const ag=screen.getByRole('region',{name:'Agent readiness, concurrency and budget'});
  expect(within(ag).getByText(/1 agent-executed issues committed · no capacity declared/)).toBeInTheDocument();
  expect(within(ag).getByText(/Atlas/)).toBeInTheDocument();
  const rq=screen.getByRole('region',{name:'Review queue'});
  expect(within(rq).getByText(/3 reviews expected declared|3 of 5 reviews expected declared · 2 left/)).toBeInTheDocument();
 });
 it('lists per agent its share, concurrency, readiness and budget, separately from points',async()=>{
  view({sprint:async()=>detail(),readiness:async(id:string)=>id==='i3'?{ready:false,missing:[{field:'context',code:'required',message:'x'}],blocked:false,blockedBy:[],executable:true}:ready,
   budgets:async()=>[{budget:{id:'b1',scope:'agent',scopeId:'a1',scopeLabel:'Atlas',metric:'tokens',window:'day',limit:'1000',warnPercent:80,timezone:'UTC',note:'',createdBy:'p1',createdAt:at,retiredAt:null,replaces:null},level:'approaching',windowStart:null,windowEnd:null,measured:{},fraction:0.9,enforcement:'observer',observedThrough:null,notes:[]}]},'sp1');
  const ag=await screen.findByRole('region',{name:'Agent readiness, concurrency and budget'});
  await waitFor(()=>expect(within(ag).getByText(/1 not ready/)).toBeInTheDocument());
  expect(within(ag).getByText(/runs 2 at a time, so the rest wait their turn/)).toBeInTheDocument();
  expect(within(ag).getByRole('link',{name:'TI-3'})).toHaveAttribute('href','#/issues/i3');
  expect(within(ag).getByText(/budget: day tokens \(approaching\)/)).toBeInTheDocument();
  expect(within(ag).getByText(/Budgets are warnings only: nothing here stops work/)).toBeInTheDocument();
 });
 it('shows only the agent’s own live budgets, not retired ones or other scopes',async()=>{
  const b=(id:string,scope:string,scopeId:string,retiredAt:string|null,metric:string)=>({budget:{id,scope,scopeId,scopeLabel:'x',metric,window:'day',limit:'1',warnPercent:80,timezone:'UTC',note:'',createdBy:'p1',createdAt:at,retiredAt,replaces:null},level:'ok',windowStart:null,windowEnd:null,measured:{},fraction:0,enforcement:'observer',observedThrough:null,notes:[]});
  view({sprint:async()=>detail(),budgets:async()=>[b('1','agent','a1',at,'tokens'),b('2','issue','a1',null,'estimated_cost'),b('3','agent','other',null,'tokens'),b('4','workspace','',null,'tokens')]},'sp1');
  const ag=await screen.findByRole('region',{name:'Agent readiness, concurrency and budget'});
  await waitFor(()=>expect(within(ag).getByText(/no budget set/)).toBeInTheDocument());
  expect(within(ag).queryByText(/budget: /)).toBeNull();
 });
 it('says an agent’s work has no points because points measure person-executed work',async()=>{
  view({sprint:async()=>detail()},'sp1');
  expect(await screen.findByText(/Agent: Atlas · no points \(an agent’s work is not measured in points\)/)).toBeInTheDocument();
 });
 it('says when an agent has no profile or no budget, and when the queue cannot be read',async()=>{
  view({sprint:async()=>detail(),teammates:async()=>[person(),agent({profile:null}),person({id:'p2',name:'Noor'})],submissions:async()=>{throw new Error('x')}},'sp1');
  const ag=await screen.findByRole('region',{name:'Agent readiness, concurrency and budget'});
  await waitFor(()=>expect(within(ag).getByText(/no profile, concurrency unknown/)).toBeInTheDocument());
  expect(within(ag).getByText(/no budget set/)).toBeInTheDocument();
  expect(within(screen.getByRole('region',{name:'Review queue'})).getByText(/current queue could not be read/)).toBeInTheDocument();
 });
 it('shows the live review queue next to the declared number',async()=>{
  view({sprint:async()=>detail(),submissions:async()=>[{id:'s1'},{id:'s2'}]},'sp1');
  expect(await within(await screen.findByRole('region',{name:'Review queue'})).findByText(/2 submissions are waiting for a person right now/)).toBeInTheDocument();
 });
 it('takes work out with an optional reason, and only after asking',async()=>{
  const u=userEvent.setup();
  const {client}=view({},'sp1');
  const row=await screen.findByRole('listitem',{name:'TI-1 Persist drafts'});
  await u.click(within(row).getByRole('button',{name:'TAKE OUT…'}));
  expect(client.removeFromSprint).not.toHaveBeenCalled();
  await u.type(within(row).getByLabelText(/^Why is it coming out/),'descoped');
  await u.click(within(row).getByRole('button',{name:'TAKE IT OUT'}));
  expect(client.removeFromSprint).toHaveBeenCalledWith(expect.objectContaining({sprintId:'sp1',issueIds:['i1'],reason:'descoped'}));
 });
 it('offers only work in no open sprint, filtered by status and search, and adds what was chosen',async()=>{
  const u=userEvent.setup();
  const search=vi.fn(async(q:{status?:string})=>({issues:q.status==='triage'?[issue({id:'t1',identifier:'TI-20',title:'Triaged thing',status:'triage',storyPoints:null})]:[issue({id:'c1',identifier:'TI-10',title:'Candidate one',status:'ready',storyPoints:2}),issue({id:'c2',identifier:'TI-11',title:'Candidate two',status:'ready'})],hasMore:false,coverage:'local-workspace' as const}));
  const {client}=view({search},'sp1');
  const box=await screen.findByRole('checkbox',{name:/TI-10 Candidate one/});
  expect(search).toHaveBeenCalledWith(expect.objectContaining({unscheduled:true,status:'ready'}));
  expect(screen.getByRole('button',{name:/^ADD\s*TO THE SPRINT/})).toBeDisabled();
  await u.click(box);
  await u.click(screen.getByRole('checkbox',{name:/TI-11 Candidate two/}));
  await u.click(screen.getByRole('button',{name:'ADD 2 TO THE SPRINT'}));
  expect(client.addToSprint).toHaveBeenCalledWith(expect.objectContaining({sprintId:'sp1',issueIds:['c1','c2']}));
  await u.selectOptions(screen.getByLabelText('Show'),'triage');
  expect(await screen.findByRole('checkbox',{name:/TI-20 Triaged thing/})).toBeInTheDocument();
  expect(search).toHaveBeenLastCalledWith(expect.objectContaining({status:'triage',unscheduled:true}));
 });
 it('shows every problem when work cannot be committed, and keeps what was chosen planned as it was',async()=>{
  const u=userEvent.setup();
  view({search:async()=>({issues:[issue({id:'c1',identifier:'TI-10',title:'Candidate one',status:'ready'})],hasMore:false,coverage:'local-workspace'}),
   addToSprint:async()=>{throw Object.assign(new Error('validation_failed: first'),{details:{problems:[{message:'TI-10 has children; add its children instead'},{message:'TI-11 needs a story point estimate'}]}})}},'sp1');
  await u.click(await screen.findByRole('checkbox',{name:/TI-10/}));
  await u.click(screen.getByRole('button',{name:'ADD 1 TO THE SPRINT'}));
  const alert=await screen.findByRole('alert');
  expect(within(alert).getByText('TI-10 has children; add its children instead')).toBeInTheDocument();
  expect(within(alert).getByText('TI-11 needs a story point estimate')).toBeInTheDocument();
 });
 it('explains why a sprint cannot start yet, and starts it only after asking',async()=>{
  const u=userEvent.setup();
  const {client}=view({sprint:async()=>detail({members:[member({problems:[{field:'storyPoints',code:'required',message:'TI-1 needs a story point estimate'}]})]})},'sp1');
  await u.click(await screen.findByRole('button',{name:'START THE SPRINT…'}));
  const g=screen.getByRole('group',{name:'Start the sprint'});
  expect(within(g).getByText(/It cannot start yet: 1 issue has a missing prerequisite, listed below/)).toBeInTheDocument();
  expect(within(g).getByRole('button',{name:'START NOW'})).toBeDisabled();
  expect(client.startSprint).not.toHaveBeenCalled();
 });
 it('starts a clean sprint and says its commitment is frozen',async()=>{
  const u=userEvent.setup();
  const {client}=view({},'sp1');
  await u.click(await screen.findByRole('button',{name:'START THE SPRINT…'}));
  const g=screen.getByRole('group',{name:'Start the sprint'});
  expect(within(g).getByText(/freezes the commitment: 3 issues, 6 human points, 1 agent-executed/)).toBeInTheDocument();
  await u.click(within(g).getByRole('button',{name:'START NOW'}));
  expect(client.startSprint).toHaveBeenCalledWith(expect.objectContaining({id:'sp1',expectedRevision:'1'}));
  expect(await screen.findByText(/The sprint has started\. Its commitment is frozen\./)).toBeInTheDocument();
 });
 it('will not start an empty sprint',async()=>{
  const u=userEvent.setup();
  view({sprint:async()=>detail({members:[],totals:totals({issues:0,humanPoints:0,humanIssues:0,agentIssues:0})})},'sp1');
  await u.click(await screen.findByRole('button',{name:'START THE SPRINT…'}));
  expect(screen.getByText(/It cannot start with nothing in it/)).toBeInTheDocument();
  expect(screen.getByRole('button',{name:'START NOW'})).toBeDisabled();
 });
 it('edits dates, zone and capacity while planned, clearing a capacity by name',async()=>{
  const u=userEvent.setup();
  const {client}=view({},'sp1');
  await u.click(await screen.findByRole('button',{name:'EDIT SPRINT…'}));
  const f=screen.getByRole('form',{name:'Edit the sprint'});
  await u.clear(within(f).getByLabelText('Agent runs'));
  await u.clear(within(f).getByLabelText('Human points'));
  await u.type(within(f).getByLabelText('Human points'),'25');
  await u.click(within(f).getByRole('button',{name:'SAVE SPRINT'}));
  expect(client.updateSprint).toHaveBeenCalledWith(expect.objectContaining({id:'sp1',expectedRevision:'1',startDay:'2027-05-03',endDay:'2027-05-16',timezone:'Europe/London',capacity:{humanPoints:25,reviews:5},clearCapacity:['agentRuns']}));
 });
 it('cancels only with a reason',async()=>{
  const u=userEvent.setup();
  const {client}=view({},'sp1');
  await u.click(await screen.findByRole('button',{name:'CANCEL THE SPRINT…'}));
  const f=screen.getByRole('form',{name:'Cancel the sprint'});
  expect(within(f).getByRole('button',{name:'CANCEL THE SPRINT'})).toBeDisabled();
  await u.type(within(f).getByLabelText('Why is it being canceled?'),'plans changed');
  await u.click(within(f).getByRole('button',{name:'CANCEL THE SPRINT'}));
  expect(client.cancelSprint).toHaveBeenCalledWith(expect.objectContaining({id:'sp1',reason:'plans changed'}));
 });
});

describe('an active sprint',()=>{
 const active=(o:Partial<SprintDetail>={})=>detail({state:'active',startedAt:at,revision:'2',committed:{at,byId:'p1',items:[],totals:tot({issues:3,humanPoints:6,agentIssues:1})},...o});
 it('shows the commitment beside the live numbers, and every change since the start in words',async()=>{
  view({sprint:async()=>active({totals:totals({issues:4,humanPoints:9}),changes:[change(),change({kind:'estimate_changed',identifier:'TI-1',fromPoints:3,toPoints:6}),change({kind:'executor_changed',identifier:'TI-3',fromKind:'agent',toKind:'human',from:'a1',to:'p2'})]})},'sp1');
  expect(await screen.findByText(/Committed at the start:/)).toBeInTheDocument();
  expect(screen.getByText(/Now: 4 issues, 9 human points, 1 agent-executed/)).toBeInTheDocument();
  expect(screen.getByText('TI-9 added after the start by Maya (2 points)')).toBeInTheDocument();
  expect(screen.getByText('TI-1 re-estimated from 3 to 6 by Maya')).toBeInTheDocument();
  expect(screen.getByText(/TI-3 reassigned from agent \(Atlas\) to human \(Noor\) by Maya/)).toBeInTheDocument();
  expect(screen.queryByRole('button',{name:'START THE SPRINT…'})).toBeNull();
  expect(screen.queryByRole('button',{name:'CANCEL THE SPRINT…'})).toBeNull();
 });
 it('says nothing has changed when nothing has',async()=>{
  view({sprint:async()=>active()},'sp1');
  expect(await screen.findByText('Nothing has changed since the start.')).toBeInTheDocument();
 });
 it('marks work added after the start, and flags a sprint past its end',async()=>{
  view({sprint:async()=>active({overdue:true,members:[member({addedAfterStart:true})]})},'sp1');
  const row=await screen.findByRole('listitem',{name:'TI-1 Persist drafts'});
  expect(within(row).getByText('Added after the start')).toBeInTheDocument();
  expect(screen.getByText(/last day has passed and it is still active/)).toBeInTheDocument();
  expect(screen.getByText('Past its end')).toBeInTheDocument();
 });
 it('fixes the dates and zone of an active sprint and sends only name, goal and capacity',async()=>{
  const u=userEvent.setup();
  const {client}=view({sprint:async()=>active()},'sp1');
  await u.click(await screen.findByRole('button',{name:'EDIT SPRINT…'}));
  const f=screen.getByRole('form',{name:'Edit the sprint'});
  expect(within(f).getByLabelText('First day')).toBeDisabled();
  expect(within(f).getByLabelText('Time zone')).toBeDisabled();
  expect(within(f).getByText(/dates and zone are fixed/)).toBeInTheDocument();
  await u.clear(within(f).getByLabelText('Goal'));
  await u.type(within(f).getByLabelText('Goal'),'Sharper goal');
  await u.click(within(f).getByRole('button',{name:'SAVE SPRINT'}));
  const sent=(client.updateSprint as ReturnType<typeof vi.fn>).mock.calls[0][0];
  expect(sent).toMatchObject({id:'sp1',expectedRevision:'2',goal:'Sharper goal'});
  expect('startDay' in sent||'endDay' in sent||'timezone' in sent).toBe(false);
 });
 it('closes with every unfinished issue decided: backlog by default, a planned sprint where chosen',async()=>{
  const u=userEvent.setup();
  const {client}=view({sprint:async()=>active({members:[member({issueId:'a',identifier:'TI-1',title:'Unfinished A',status:'in_progress'}),member({issueId:'b',identifier:'TI-2',title:'Unfinished B',status:'ready'}),member({issueId:'d',identifier:'TI-3',title:'Finished',status:'done'})]}),
   sprints:async(q?:{state?:string})=>q?.state==='planned'?[summary({id:'sp2',name:'Sprint 2',startDay:'2027-05-17'})]:[]},'sp1');
  await u.click(await screen.findByRole('button',{name:'CLOSE THE SPRINT…'}));
  const f=screen.getByRole('form',{name:'Close the sprint'});
  expect(within(f).getByText('2 unfinished issues')).toBeInTheDocument();
  expect(within(f).queryByText(/Finished/)).toBeNull();
  await u.selectOptions(within(f).getByLabelText('Where TI-2 goes'),'next');
  await waitFor(()=>expect(within(f).getByLabelText('Next sprint')).toBeInTheDocument());
  await u.type(within(f).getByLabelText(/^Note/),'Good one');
  await u.click(within(f).getByRole('button',{name:'CLOSE THE SPRINT'}));
  expect(client.closeSprint).toHaveBeenCalledWith(expect.objectContaining({id:'sp1',expectedRevision:'2',note:'Good one',carryover:{default:'backlog',overrides:{b:'next'},nextSprintId:'sp2'}}));
 });
 it('does not offer the next sprint when none is planned',async()=>{
  const u=userEvent.setup();
  view({sprint:async()=>active({members:[member({issueId:'a',status:'in_progress'})]})},'sp1');
  await u.click(await screen.findByRole('button',{name:'CLOSE THE SPRINT…'}));
  const f=screen.getByRole('form',{name:'Close the sprint'});
  expect(within(f).getByRole('option',{name:'The next sprint (none planned)'})).toBeDisabled();
  expect(within(f).getByRole('option',{name:'Next sprint'})).toBeDisabled();
 });
 it('closes without a carryover when nothing is unfinished',async()=>{
  const u=userEvent.setup();
  const {client}=view({sprint:async()=>active({members:[member({status:'done'})]})},'sp1');
  await u.click(await screen.findByRole('button',{name:'CLOSE THE SPRINT…'}));
  expect(screen.getByText('Nothing is unfinished.')).toBeInTheDocument();
  await u.click(screen.getByRole('button',{name:'CLOSE THE SPRINT'}));
  expect(client.closeSprint).toHaveBeenCalledWith(expect.objectContaining({carryover:undefined,note:undefined}));
 });
 it('shows a refused close and stays on the sprint',async()=>{
  const u=userEvent.setup();
  view({sprint:async()=>active({members:[member({status:'done'})]}),closeSprint:async()=>{throw Object.assign(new Error('revision_conflict: Sprint changed; reload and reconcile'),{code:'revision_conflict'})}},'sp1');
  await u.click(await screen.findByRole('button',{name:'CLOSE THE SPRINT…'}));
  await u.click(screen.getByRole('button',{name:'CLOSE THE SPRINT'}));
  expect(await screen.findByRole('alert')).toHaveTextContent('Sprint changed');
  expect(screen.getByRole('heading',{name:'Sprint 1'})).toBeInTheDocument();
 });
});

describe('a closed sprint report',()=>{
 it('shows each number beside what it is out of, and says counts are not effort',async()=>{
  view({sprint:async()=>detail({state:'closed',closedAt:at,startedAt:at,members:[]})},'sp1');
  const r=await screen.findByLabelText('Sprint report');
  expect(within(r).getByText('1 of 3')).toBeInTheDocument(); // committed issues done: only TI-1 of the three planned (TI-3 was added later)
  expect(within(r).getByText(/committed issues done/)).toBeInTheDocument();
  expect(within(r).getByText(/\(plus 1 added after the start\)/)).toBeInTheDocument();
  expect(within(r).getByText('3 of 11')).toBeInTheDocument();
  expect(within(r).getByText(/human-executed leaf work only; an agent’s work has no points; issue counts are not effort/)).toBeInTheDocument();
  expect(within(r).getByText(/before the end of its window · Good sprint/)).toBeInTheDocument();
  expect(within(r).getByText(/never rewritten/)).toBeInTheDocument();
 });
 it('annotates every change after the start and where each issue ended',async()=>{
  view({sprint:async()=>detail({state:'closed',closedAt:at,startedAt:at,members:[]})},'sp1');
  const r=await screen.findByLabelText('Sprint report');
  expect(within(r).getByText('TI-9 added after the start by Maya (2 points)')).toBeInTheDocument();
  expect(within(r).getByText('TI-8 taken out by Maya: not needed')).toBeInTheDocument();
  expect(within(r).getByText('TI-4 re-estimated from 3 to 5 by Maya')).toBeInTheDocument();
  expect(within(r).getByText(/TI-4 reassigned from agent \(Atlas\) to human \(Maya\) by Maya/)).toBeInTheDocument();
  const rows=within(r).getAllByRole('row');
  const row=(id:string)=>rows.find(x=>x.textContent?.includes(id))!;
  expect(within(row('TI-2')).getByText('Carried to the next sprint')).toBeInTheDocument();
  expect(within(row('TI-3')).getByText('Added after the start')).toBeInTheDocument();
  expect(within(row('TI-4')).getByText('Returned to the backlog')).toBeInTheDocument();
  expect(within(row('TI-4')).getByText('Reassigned')).toBeInTheDocument();
  expect(within(row('TI-1')).getByRole('link',{name:'TI-1'})).toHaveAttribute('href','#/issues/i1');
 });
 it('reports work accepted after the close separately, and unknown acceptance as unknown',async()=>{
  view({sprint:async()=>detail({state:'closed',closedAt:at,startedAt:at,members:[]}),sprintReport:async()=>report({acceptedAfterClose:[{issueId:'i2',identifier:'TI-2',acceptedAt:at}],acceptedUnknown:2})},'sp1');
  const r=await screen.findByLabelText('Sprint report');
  expect(within(r).getByText(/was accepted after the sprint closed\. This is not part of the summary above\./)).toBeInTheDocument();
  expect(within(r).getByText(/2 unfinished issues are done now with no recorded review time, so when they finished is unknown/)).toBeInTheDocument();
  expect(within(r).queryByText(/Nothing that was unfinished/)).toBeNull();
 });
 it('says nothing was accepted later when that is so, and offers no editing',async()=>{
  view({sprint:async()=>detail({state:'closed',closedAt:at,startedAt:at,members:[]})},'sp1');
  const r=await screen.findByLabelText('Sprint report');
  expect(within(r).getByText(/Nothing that was unfinished at the close has been accepted since/)).toBeInTheDocument();
  for(const name of ['EDIT SPRINT…','START THE SPRINT…','CLOSE THE SPRINT…','CANCEL THE SPRINT…'])expect(screen.queryByRole('button',{name})).toBeNull();
  expect(screen.queryByText('Work to plan')).toBeNull();
 });
 it('describes a canceled sprint as never started',async()=>{
  view({sprint:async()=>detail({state:'canceled',canceledAt:at,cancelReason:'plans changed',members:[]})},'sp1');
  expect(await screen.findByText(/canceled before it started, so it has no commitment and no report/)).toBeInTheDocument();
  expect(screen.getByText(/canceled: plans changed/)).toBeInTheDocument();
 });
 it('reports a sprint that cannot be found',async()=>{
  view({sprint:async()=>{throw Object.assign(new Error('not_found: Sprint not found'),{code:'not_found'})}},'nope');
  expect(await screen.findByRole('alert')).toHaveTextContent('Sprint not found');
  expect(screen.getByRole('link',{name:'All sprints'})).toHaveAttribute('href','#/sprints');
 });
});

describe('who may plan',()=>{
 it('gives an agent session no way to plan, start, close or cancel',async()=>{
  view({sprint:async()=>detail()},'sp1',{...human,actor:{id:'a1',kind:'agent'}});
  await screen.findByRole('heading',{name:'Sprint 1'});
  for(const name of ['EDIT SPRINT…','START THE SPRINT…','CLOSE THE SPRINT…','CANCEL THE SPRINT…','TAKE OUT…'])expect(screen.queryByRole('button',{name})).toBeNull();
  expect(screen.queryByText('Work to plan')).toBeNull();
  expect(screen.getByRole('region',{name:'Human points'})).toBeInTheDocument();
 });
});
