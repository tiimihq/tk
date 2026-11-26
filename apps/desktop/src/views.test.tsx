import {describe,expect,it,vi,beforeEach} from 'vitest';
import {render,screen,within,waitFor} from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import {App} from './App';
import {Reviews} from './views/Reviews';
import {Teammates,describeEvent} from './views/Teammates';
import {UsagePanel} from './views/UsagePanel';
import {agent,agentHello,detail,fakeClient,human,issue,person,submission,usage} from './testkit';

const stale=()=>Object.assign(new Error('stale_submission: You reviewed a different version of this submission; read it again before deciding'),{code:'stale_submission'});
beforeEach(()=>{location.hash=''});

describe('shell',()=>{
 it('shows what exists, marks what does not, and navigates by hash',async()=>{
  const u=userEvent.setup();
  render(<App client={fakeClient()}/>);
  const nav=screen.getByRole('navigation',{name:'Workspace navigation'});
  expect(within(nav).getByRole('button',{name:'Issues'})).toHaveAttribute('aria-current','page');
  expect(within(nav).queryByRole('button',{name:'Fields'})).toBeNull();
  expect(within(nav).getByRole('button',{name:'Analytics'})).toBeEnabled();
  await u.click(within(nav).getByRole('button',{name:'Reviews'}));
  expect(location.hash).toBe('#/reviews');
  expect(await screen.findByText('Nothing to review.')).toBeInTheDocument();
  await u.click(within(nav).getByRole('button',{name:'Teammates'}));
  expect(await screen.findByText('Atlas')).toBeInTheDocument();
 });
 it('opens field rules from Settings and returns to the settings index',async()=>{
  const u=userEvent.setup();
  render(<App client={fakeClient()}/>);
  await u.click(await screen.findByRole('button',{name:'Settings'}));
  await u.click(await screen.findByRole('link',{name:/Fields & readiness rules/}));
  expect(location.hash).toBe('#/fields');
  await u.click(screen.getByRole('button',{name:'Readiness rules'}));
  expect(await screen.findByRole('button',{name:'ADD A RULE…'})).toBeVisible();
  await u.click(screen.getByRole('link',{name:'← Settings'}));
  expect(await screen.findByRole('heading',{name:'Settings'})).toBeVisible();
 });
 it('opens a deep link directly',async()=>{
  location.hash='#/reviews/s1';
  render(<App client={fakeClient({submissions:async()=>[submission()],submission:async()=>detail()})}/>);
  expect(await screen.findByRole('heading',{name:/TI-1 · Persist drafts/})).toBeInTheDocument();
 });
 it('opens an issue from a link, and from a click, in the inspector',async()=>{
  const u=userEvent.setup();
  const i=issue({status:'draft'});
  const c=fakeClient({search:async()=>({issues:[i],hasMore:false,coverage:'local-workspace' as const}),get:async()=>i,readiness:async()=>({ready:false,missing:[],blocked:false,blockedBy:[],executable:true}),claims:async()=>[],attempts:async()=>[]});
  location.hash='#/issues/i1';
  const first=render(<App client={c}/>);
  expect(await screen.findByLabelText(/^Title/)).toHaveValue('Persist drafts');
  first.unmount();
  location.hash='';
  render(<App client={c}/>);
  await u.click(await screen.findByRole('button',{name:/TI-1/}));
  expect(location.hash).toBe('#/issues/i1');
  expect(await screen.findByLabelText(/^Title/)).toBeInTheDocument();
  await u.click(screen.getByRole('button',{name:'CLOSE'}));
  expect(location.hash).toBe('#/issues');
 });
 it('says so when the service is unreachable',async()=>{
  render(<App client={fakeClient({hello:async()=>{throw new Error('connection refused')}})}/>);
  expect(await screen.findByRole('alert')).toHaveTextContent('connection refused');
  expect(screen.getByText(/Not connected/)).toBeInTheDocument();
 });
});

describe('teammates',()=>{
 it('groups people, agents and the deactivated, and never calls a declared profile verified',async()=>{
  render(<Teammates client={fakeClient({teammates:async()=>[person(),agent(),agent({id:'a2',name:'Borealis',active:false,deactivatedAt:'2027-01-02T00:00:00.000000000Z'})]})} hello={human} tick={0} onOpen={()=>{}} onChanged={()=>{}}/>);
  expect(await screen.findByText('People')).toBeInTheDocument();
  expect(screen.getByText('Agents')).toBeInTheDocument();expect(screen.getByText('Deactivated')).toBeInTheDocument();
  expect(screen.getAllByText('declared, not verified').length).toBeGreaterThan(0);
  expect(screen.getAllByText('Steward: Maya')).toHaveLength(2);
  expect(screen.getAllByText(/1 executing · 0 to review · 1 active/)).toHaveLength(2);
 });
 it('lets a person add an agent, sending the steward and the declared profile',async()=>{
  const u=userEvent.setup();
  const createAgent=vi.fn(async(i:{name:string})=>agent({id:'a9',name:i.name}));
  const onOpen=vi.fn();
  render(<Teammates client={fakeClient({createAgent})} hello={human} tick={0} onOpen={onOpen} onChanged={()=>{}}/>);
  await u.click(await screen.findByRole('button',{name:'+ NEW AGENT'}));
  await u.type(screen.getByLabelText('Name'),'  Cygnus ');
  await u.selectOptions(screen.getByLabelText('Harness'),'codex');
  await u.click(screen.getByText('Execution defaults'));
  await u.type(screen.getByLabelText(/^Model/),'gpt-x');
  await u.click(screen.getByRole('button',{name:'CREATE AGENT'}));
  await waitFor(()=>expect(createAgent).toHaveBeenCalledTimes(1));
  const sent=createAgent.mock.calls[0][0] as unknown as {name:string;stewardId:string;profile:{harness:string;model:string;maxConcurrent:number};operationId:string};
  expect(sent).toMatchObject({name:'Cygnus',stewardId:'p1',profile:{harness:'codex',model:'gpt-x',maxConcurrent:1}});
  expect(sent.operationId.length).toBeGreaterThanOrEqual(8);
  await waitFor(()=>expect(onOpen).toHaveBeenCalledWith('a9'));
 });
 it('offers no management to an agent',async()=>{
  render(<Teammates client={fakeClient()} hello={agentHello} tick={0} onOpen={()=>{}} onChanged={()=>{}}/>);
  await screen.findByText('Atlas');
  expect(screen.queryByRole('button',{name:'+ NEW AGENT'})).toBeNull();
 });
 it('deactivates only after confirmation and reports what now needs attention',async()=>{
  const u=userEvent.setup();
  const deactivate=vi.fn(async()=>({teammate:agent({active:false}),releasedClaims:1,needsTotal:1,needsAttention:[{id:'i1',identifier:'TI-1',title:'Persist drafts',status:'in_progress' as const,roles:['executor' as const]}]}));
  render(<Teammates client={fakeClient({deactivate,teammateEvents:async()=>[{id:'1',at:'2027-01-01T00:00:00.000000000Z',byId:'p1',kind:'created',detail:{name:'Atlas'}}]})} hello={human} tick={0} id="a1" onOpen={()=>{}} onChanged={()=>{}}/>);
  await u.click(await screen.findByRole('button',{name:'DEACTIVATE…'}));
  expect(deactivate).not.toHaveBeenCalled();
  await u.type(screen.getByLabelText(/Why/),'retired');
  await u.click(screen.getByRole('button',{name:'CONFIRM DEACTIVATE'}));
  await waitFor(()=>expect(deactivate).toHaveBeenCalledWith(expect.objectContaining({id:'a1',reason:'retired'})));
  expect(await screen.findByText(/1 active claim was released/)).toBeInTheDocument();
  expect(screen.getByText('Persist drafts')).toBeInTheDocument();
  expect(screen.getByText(/Created as Atlas/)).toBeInTheDocument();
 });
 it('describes audit events in words and survives shapes it does not know',()=>{
  expect(describeEvent({id:'1',at:'',byId:'',kind:'renamed',detail:{from:'A',to:'B'}})).toBe('Renamed from “A” to “B”');
  expect(describeEvent({id:'1',at:'',byId:'',kind:'deactivated',detail:{reason:'done',releasedClaims:2}})).toBe('Deactivated: done · released 2 claims');
  expect(describeEvent({id:'1',at:'',byId:'',kind:'profile_revised',detail:null})).toBe('Execution profile revised');
 });
});

describe('reviews',()=>{
 const setup=(d=detail(),extra:Record<string,unknown>={},hello=human)=>{
  const acceptWork=vi.fn(async()=>d),returnWork=vi.fn(async()=>d),submissionFn=vi.fn(async()=>d);
  const c=fakeClient({submissions:async()=>[d.submission],submission:submissionFn,acceptWork,returnWork,usageSummary:async()=>usage({freshInput:1200,output:450,events:1,complete:false,unknown:{cacheWrite1h:1}}),...extra});
  render(<Reviews client={c} hello={hello} tick={0} id="s1" onOpen={()=>{}} onChanged={()=>{}}/>);
  return {acceptWork,returnWork,submissionFn};
 };
 it('shows evidence as reported, never as verified, and surfaces failures',async()=>{
  setup(detail({evidence:[{id:'e1',position:0,evidence:{kind:'check',label:'Unit tests',result:'fail',command:'go test',output:'FAIL x'}}]},{failedChecks:1}));
  expect(await screen.findByText(/Tiimi has not run the checks/)).toBeInTheDocument();
  const row=screen.getByText('Unit tests').closest('.evidence')!;
  expect(row).toHaveClass('fail');expect(row).toHaveTextContent('check · fail');
 });
 it('accepts exactly the version that was read',async()=>{
  const u=userEvent.setup();
  const {acceptWork}=setup(detail({},{reviewToken:'tok-xyz'}));
  await u.type(await screen.findByLabelText(/Note/),'Thanks');
  await u.click(screen.getByRole('button',{name:'ACCEPT'}));
  await waitFor(()=>expect(acceptWork).toHaveBeenCalledWith(expect.objectContaining({submissionId:'s1',reviewToken:'tok-xyz',note:'Thanks'})));
 });
 it('refuses to offer acceptance when the brief changed, and says why',async()=>{
  setup(detail({briefChanged:['acceptance']},{briefStale:true}));
  expect(await screen.findByRole('alert')).toHaveTextContent(/brief changed after this was submitted.*acceptance/);
  expect(screen.getByRole('button',{name:'ACCEPT'})).toBeDisabled();
 });
 it('re-reads when the version it judged is gone, and keeps the person informed',async()=>{
  const u=userEvent.setup();
  const {acceptWork,submissionFn}=setup(detail(),{acceptWork:vi.fn(async()=>{throw stale()})});
  void acceptWork;
  await u.click(await screen.findByRole('button',{name:'ACCEPT'}));
  expect(await screen.findByText(/reviewed a different version/)).toBeInTheDocument();
  await waitFor(()=>expect(submissionFn.mock.calls.length).toBeGreaterThanOrEqual(2));
 });
 it('requires a reason to return work',async()=>{
  const u=userEvent.setup();
  const {returnWork}=setup();
  await u.click(await screen.findByRole('button',{name:'RETURN…'}));
  expect(screen.getByRole('button',{name:'RETURN WORK'})).toBeDisabled();
  await u.type(screen.getByLabelText(/What needs to change/),'Add a regression test');
  await u.click(screen.getByRole('button',{name:'RETURN WORK'}));
  await waitFor(()=>expect(returnWork).toHaveBeenCalledWith(expect.objectContaining({reason:'Add a regression test'})));
 });
 it('gives an agent no way to decide',async()=>{
  setup(detail(),{},agentHello);
  await screen.findByText(/Only a person can accept or return work/);
  expect(screen.queryByRole('button',{name:'ACCEPT'})).toBeNull();
 });
 it('shows what the work consumed, honestly partial',async()=>{
  setup();
  expect(await screen.findByText(/1.2k in · 450 out · 1 event · partial \(not reported: 1-hour cache writes\)/)).toBeInTheDocument();
  expect(screen.getByText('Tokens only; no cost to estimate yet.')).toBeInTheDocument();
 });
 it('lists the inbox with waiting time and failed checks',async()=>{
  const c=fakeClient({submissions:async()=>[submission({failedChecks:2,briefStale:true})]});
  render(<Reviews client={c} hello={human} tick={0} onOpen={()=>{}} onChanged={()=>{}}/>);
  expect(await screen.findByText('2 failed checks')).toBeInTheDocument();
  expect(screen.getByText('brief changed')).toBeInTheDocument();
  expect(screen.getByText('1 waiting')).toBeInTheDocument();
 });
});

describe('usage panel',()=>{
 it('degrades quietly when usage cannot be read',async()=>{
  render(<UsagePanel client={fakeClient({usageSummary:async()=>{throw new Error('x')}})} issue={issue()} tick={0}/>);
  expect(await screen.findByText('Usage is unavailable right now.')).toBeInTheDocument();
 });
 it('breaks usage out per attempt when there is more than one',async()=>{
  const u=usage({freshInput:150,output:15,events:2});
  u.attempts=[{attemptId:'a',number:1,state:'failed',actorId:'a1',totals:usage({freshInput:100,output:10,events:1}).totals},{attemptId:'b',number:2,state:'succeeded',actorId:'a1',totals:usage({freshInput:50,output:5,events:1}).totals}];
  render(<UsagePanel client={fakeClient({usageSummary:async()=>u})} issue={issue()} tick={0}/>);
  expect(await screen.findByText(/Attempt 1 \(failed\): 100 in/)).toBeInTheDocument();
  expect(screen.getByText(/Attempt 2 \(succeeded\): 50 in/)).toBeInTheDocument();
 });
});
