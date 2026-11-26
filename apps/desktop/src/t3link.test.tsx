import {describe,expect,it,vi} from 'vitest';
import {render,screen,waitFor,within} from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import {Connections} from './views/Connections';
import {canEnableLaunch,launchingLine,launchLine,T3Link} from './views/T3Link';
import {agentHello,fakeClient,human} from './testkit';
import {runLook,t3Expiry,t3Look} from '../../../packages/ui/format';
import type {T3Link as Link,T3Run,T3Status} from '../../../packages/client';

const NOW=Date.now();
const day=86400000;
const at=(ms:number)=>new Date(ms).toISOString().replace('Z','000Z');
const link=(o:Partial<Link>={}):Link=>({id:'l1',address:'http://127.0.0.1:3773',secretId:'s1',grantedScope:'orchestration:read',status:'connected',detail:'',signedInAt:at(NOW-10*day),expiresAt:at(NOW+20*day),expiresSoon:false,refreshable:false,grantsOperate:false,launchEnabled:false,serverName:'T3 Code',serverVersion:'0.1.9',protocol:'2025-06-18',features:{cancellation:true,asyncPolling:true,scheduledTasks:false},providers:2,models:5,tools:68,launch:{offered:true,retryKey:true},checkedAt:at(NOW-5*60000),createdAt:at(NOW-10*day),...o});
const linked=(l:Link|null):T3Status=>({linked:!!l,link:l});
const card=()=>screen.getByRole('region',{name:'T3 Code'}) as HTMLElement;
function mount(l:Link|null,o:Record<string,unknown>={},hello=human){
 const client=fakeClient({t3Status:async()=>linked(l),...o});
 render(<T3Link client={client} hello={hello} tick={0} onChanged={()=>{}}/>);
 return client;
}

describe('T3 link card',()=>{
 it('says T3 is not connected, shows how to connect, and offers no control that would pretend to',async()=>{
  mount(null);
  expect(await within(await screen.findByRole('region',{name:'T3 Code'})).findByText('Not connected')).toBeInTheDocument();
  expect(within(card()).getByText(/tk tiimi t3-connect/)).toBeInTheDocument();
  expect(within(card()).queryByRole('button')).toBeNull();
  expect(screen.queryByText('Connected')).toBeNull();
 });
 it('says exactly what a connected link reads and that it starts nothing',async()=>{
  mount(link());
  expect(await screen.findByText('Connected')).toBeInTheDocument();
  const c=card();
  expect(within(c).getByText('T3 Code 0.1.9')).toBeInTheDocument();
  expect(within(c).getByText('http://127.0.0.1:3773')).toBeInTheDocument();
  expect(within(c).getByText('Read only (orchestration:read)')).toBeInTheDocument();
  expect(within(c).getByText('Ends in 20 days.')).toBeInTheDocument();
  expect(within(c).getByText('2 providers, 5 models, 2 capabilities on')).toBeInTheDocument();
  expect(within(c).getByText(/Start, message or stop anything in T3/)).toBeInTheDocument();
  expect(within(c).getByText(/Your threads, prompts or replies/)).toBeInTheDocument();
  expect(within(c).getByText(/Tiimi does not start anything in T3 yet/)).toBeInTheDocument();
  expect(within(c).queryByRole('button',{name:/^(start|run|launch)/i})).toBeNull();
 });
 it('never presents the launch interface as something Tiimi uses',()=>{
  expect(launchLine(link())).toMatch(/does not start anything/);
  expect(launchLine(link({launch:{offered:true,retryKey:false}}))).toMatch(/would not use it/);
  expect(launchLine(link({launch:{offered:false,retryKey:false}}))).toMatch(/does not offer/);
  expect(launchLine(link({serverName:''}))).toMatch(/no check has succeeded/);
 });
 it('names each failure in its own words and asks for a new sign-in only where one is needed',async()=>{
  const cases:[Link['status'],string,boolean][]=[['sign_in_ended','Sign-in ended',true],['credential_missing','Sign-in missing',true],['unreachable','Not reachable',false],['not_t3','Not a T3 server',false]];
  for(const [status,label,again] of cases){
   const {unmount}=render(<T3Link client={fakeClient({t3Status:async()=>linked(link({status,detail:`because ${status}`}))})} hello={human} tick={0} onChanged={()=>{}}/>);
   expect(await screen.findByText(label)).toBeInTheDocument();
   expect(screen.getByText(`because ${status}`)).toBeInTheDocument();
   expect(screen.queryByText('Connected')).toBeNull();
   if(again)expect(await screen.findByRole('alert')).toHaveTextContent('t3-connect');else expect(screen.queryByRole('alert')).toBeNull();
   unmount();
  }
 });
 it('warns before a sign-in ends, with the days left',async()=>{
  mount(link({expiresAt:at(NOW+2*day),expiresSoon:true}));
  expect(await screen.findByRole('alert')).toHaveTextContent(/does not renew it: sign in again/);
 });
 it('checks now and shows what the service says; a failed check shows as a failed state',async()=>{
  const u=userEvent.setup();
  const t3Check=vi.fn(async()=>linked(link({status:'unreachable',detail:'T3 could not be reached: connection refused'})));
  mount(link(),{t3Check});
  await u.click(await screen.findByRole('button',{name:'CHECK NOW'}));
  await waitFor(()=>expect(t3Check).toHaveBeenCalledWith(expect.objectContaining({operationId:expect.any(String)})));
  expect(await screen.findByText('Not reachable')).toBeInTheDocument();
  expect(screen.getByText('Checked.')).toBeInTheDocument();
  expect(screen.queryByText('Connected')).toBeNull();
 });
 it('relays a refusal as it is',async()=>{
  const u=userEvent.setup();
  mount(link(),{t3Check:vi.fn(async()=>{throw Object.assign(new Error('secrets_unavailable: Tiimi cannot use the credential store'),{code:'secrets_unavailable'})})});
  await u.click(await screen.findByRole('button',{name:'CHECK NOW'}));
  expect(await screen.findByRole('alert')).toHaveTextContent('cannot use the credential store');
 });
 it('disconnects only after confirmation, and says it cannot revoke the sign-in in T3',async()=>{
  const u=userEvent.setup();
  const t3Disconnect=vi.fn(async()=>linked(null));
  mount(link(),{t3Disconnect});
  await u.click(await screen.findByRole('button',{name:'DISCONNECT…'}));
  expect(t3Disconnect).not.toHaveBeenCalled();
  expect(screen.getByText(/Tiimi cannot revoke it in T3/)).toBeInTheDocument();
  await u.click(screen.getByRole('button',{name:'CANCEL'}));
  expect(t3Disconnect).not.toHaveBeenCalled();
  await u.click(screen.getByRole('button',{name:'DISCONNECT…'}));
  await u.click(screen.getByRole('button',{name:'CONFIRM DISCONNECT'}));
  await waitFor(()=>expect(t3Disconnect).toHaveBeenCalledTimes(1));
  expect(await screen.findByText('Not connected')).toBeInTheDocument();
  expect(screen.getByText(/revoke it in T3 as well/)).toBeInTheDocument();
 });
 it('shows an agent nothing about the link and never asks the service for it',async()=>{
  const t3Status=vi.fn(async()=>linked(link()));
  mount(link(),{t3Status},agentHello);
  expect(await screen.findByText('Person only')).toBeInTheDocument();
  expect(t3Status).not.toHaveBeenCalled();
  expect(screen.queryByText('http://127.0.0.1:3773')).toBeNull();
 });
 it('sits on the Connections screen, which no longer lists T3 as planned',async()=>{
  render(<Connections client={fakeClient({connections:async()=>[],t3Status:async()=>linked(null)})} hello={human} tick={0} onChanged={()=>{}}/>);
  expect(screen.getByText(/Cursor, Gemini CLI: not implemented/)).toBeInTheDocument();
  await userEvent.click(screen.getByRole('button',{name:'T3 Code'}));
  expect(await screen.findByRole('region',{name:'T3 Code'})).toBeInTheDocument();
  expect(screen.queryByText(/T3 Code, Cursor/)).toBeNull();
 });
});

describe('T3 wording rules',()=>{
 it('looks',()=>{
  expect(t3Look(null).label).toBe('Not connected');
  expect(t3Look({status:'connected',detail:''}).tone).toBe('sage');
  expect(t3Look({status:'sign_in_ended',detail:'x'}).tone).toBe('rose');
  expect(t3Look({status:'unreachable',detail:''}).tone).toBe('note');
  expect(t3Look({status:'from-the-future',detail:'d'}).label).toBe('Unknown state');
 });
 it('says when a sign-in ends without inventing a date',()=>{
  const base={expiresAt:null,expiresSoon:false,status:'connected'};
  expect(t3Expiry(base,NOW)).toBe('The server did not say when it ends.');
  expect(t3Expiry({...base,expiresAt:'not a date'},NOW)).toBe('The server did not say when it ends.');
  expect(t3Expiry({...base,expiresAt:at(NOW+20*day)},NOW)).toBe('Ends in 20 days.');
  expect(t3Expiry({...base,expiresAt:at(NOW+2*day),expiresSoon:true},NOW)).toMatch(/Ends in 2 days.*sign in again/);
  expect(t3Expiry({...base,expiresAt:at(NOW+3600000),expiresSoon:true},NOW)).toMatch(/within a day/);
  expect(t3Expiry({...base,expiresAt:at(NOW-day)},NOW)).toMatch(/^Ended/);
  expect(t3Expiry({...base,status:'sign_in_ended',expiresAt:at(NOW+day)},NOW)).toMatch(/^Ended/);
 });
});

const run=(o:Partial<T3Run>={}):T3Run=>({id:'run_1',issueId:'i1',attemptId:'a1',claimId:'c1',agentId:'ag',phase:'active',t3Status:'running',outcome:'',threadId:'thr_1',t3RunId:'tr_1',title:'TI-1 Persist drafts [tiimi:abc]',prompt:'You are working on TI-1: Persist drafts',instance:'claude',model:'claude-haiku-5-5',runtimeMode:'approval-required',t3ProjectId:'proj-1',scratch:false,cancelRequestedAt:null,cancelAcknowledgedAt:null,cancelReason:'',launchTries:0,lastError:'',launchedBy:'p1',createdAt:at(NOW-5*60000),launchedAt:at(NOW-5*60000),lastSeenAt:at(NOW-1000),endedAt:null,logSessionBound:false,...o});
const operable=(o:Partial<Link>={})=>link({grantsOperate:true,...o});

describe('launching switch',()=>{
 it('says why launching is off and cannot be turned on without a sign-in that allows it',async()=>{
  const u=userEvent.setup();
  mount(link());
  expect(await screen.findByText(/This sign-in cannot start runs/)).toBeInTheDocument();
  const b=screen.getByRole('button',{name:'TURN ON LAUNCHING…'});
  expect(b).toBeDisabled();expect(b).toHaveAttribute('title','This sign-in cannot start runs.');
  await u.click(b);
  expect(screen.queryByText(/It spends tokens/)).toBeNull();
 });
 it('needs a confirmation that says it spends tokens and never starts by itself',async()=>{
  const u=userEvent.setup();
  const t3SetLaunch=vi.fn(async()=>linked(operable({launchEnabled:true})));
  mount(operable(),{t3SetLaunch});
  await u.click(await screen.findByRole('button',{name:'TURN ON LAUNCHING…'}));
  expect(t3SetLaunch).not.toHaveBeenCalled();
  expect(screen.getByText(/It spends tokens. It never starts one by itself/)).toBeInTheDocument();
  await u.click(screen.getByRole('button',{name:'CANCEL'}));
  expect(t3SetLaunch).not.toHaveBeenCalled();
  await u.click(screen.getByRole('button',{name:'TURN ON LAUNCHING…'}));
  await u.click(screen.getByRole('button',{name:'CONFIRM: TURN ON LAUNCHING'}));
  await waitFor(()=>expect(t3SetLaunch).toHaveBeenCalledWith(expect.objectContaining({enabled:true})));
  expect(await screen.findByText('TURN OFF LAUNCHING',{selector:'button'})).toBeInTheDocument();
  expect(screen.getByText(/Launching is on. Nothing starts until you choose a run./)).toBeInTheDocument();
 });
 it('turns launching off at once, without a confirmation, and says running runs are untouched',async()=>{
  const u=userEvent.setup();
  const t3SetLaunch=vi.fn(async()=>linked(operable()));
  mount(operable({launchEnabled:true}),{t3SetLaunch});
  expect(await screen.findByText(/it never starts one on its own/)).toBeInTheDocument();
  await u.click(screen.getByRole('button',{name:'TURN OFF LAUNCHING'}));
  await waitFor(()=>expect(t3SetLaunch).toHaveBeenCalledWith(expect.objectContaining({enabled:false})));
  expect(await screen.findByText(/Runs already going are not touched/)).toBeInTheDocument();
 });
 it('refuses to offer launching on a server that cannot retry safely or is not connected',()=>{
  expect(canEnableLaunch(operable()).ok).toBe(true);
  expect(canEnableLaunch(operable({status:'unreachable'})).ok).toBe(false);
  expect(canEnableLaunch(operable({launch:{offered:true,retryKey:false}})).why).toMatch(/retry keys/);
  expect(canEnableLaunch(operable({launch:{offered:false,retryKey:false}})).ok).toBe(false);
  expect(launchingLine(link())).toMatch(/--allow-launch/);
  expect(launchingLine(operable())).toMatch(/Turn it on/);
 });
 it('never shows a Start or Run button: starting is a deliberate command, not a click here',async()=>{
  mount(operable({launchEnabled:true}),{t3Runs:async()=>[run()]});
  await screen.findByText('Running in T3');
  expect(screen.queryByRole('button',{name:/^(start|run|launch)\b/i})).toBeNull();
 });
});

describe('runs started from Tiimi',()=>{
 it('lists a run with what T3 says, what it was started with, and exactly what was sent',async()=>{
  const u=userEvent.setup();
  mount(operable({launchEnabled:true}),{t3Runs:async()=>[run()]});
  const row=await screen.findByRole('listitem',{name:/TI-1 Persist drafts/});
  expect(within(row).getByText('Running in T3')).toBeInTheDocument();
  expect(within(row).getByText('claude-haiku-5-5 on claude')).toBeInTheDocument();
  expect(within(row).getByText('approval-required')).toBeInTheDocument();
  expect(within(row).getByText('a T3 project')).toBeInTheDocument();
  expect(within(row).getByText(/Not linked to a session log yet/)).toBeInTheDocument();
  await u.click(within(row).getByText('What was sent to T3'));
  expect(within(row).getByText(/You are working on TI-1/)).toBeInTheDocument();
 });
 it('says a completed run is not accepted',async()=>{
  mount(operable(),{t3Runs:async()=>[run({phase:'ended',t3Status:'completed',outcome:'completed',endedAt:at(NOW-60000)})]});
  const row=await screen.findByRole('listitem');
  expect(within(row).getByText('Completed in T3')).toBeInTheDocument();
  expect(within(row).getByText(/not acceptance/)).toBeInTheDocument();
  expect(within(row).queryByRole('button')).toBeNull();
  expect(within(row).queryByText(/accepted|approved|done/i,{selector:'.badge,strong'})).toBeNull();
 });
 it('stops a run only after confirmation, and says it is stopped when T3 says so',async()=>{
  const u=userEvent.setup();
  const t3CancelRun=vi.fn(async()=>run({cancelRequestedAt:at(NOW)}));
  mount(operable(),{t3Runs:async()=>[run()],t3CancelRun});
  await u.click(await screen.findByRole('button',{name:'STOP RUN…'}));
  expect(t3CancelRun).not.toHaveBeenCalled();
  expect(screen.getByText(/stopped only when T3 says so/)).toBeInTheDocument();
  await u.click(screen.getByRole('button',{name:'CANCEL'}));
  expect(t3CancelRun).not.toHaveBeenCalled();
  await u.click(screen.getByRole('button',{name:'STOP RUN…'}));
  await u.click(screen.getByRole('button',{name:'CONFIRM STOP'}));
  await waitFor(()=>expect(t3CancelRun).toHaveBeenCalledWith(expect.objectContaining({id:'run_1'})));
  expect(await screen.findByText(/The run is stopped when T3 says so/)).toBeInTheDocument();
 });
 it('offers no stop for a run already being stopped or ended',async()=>{
  mount(operable(),{t3Runs:async()=>[run({cancelRequestedAt:at(NOW),cancelAcknowledgedAt:at(NOW)})]});
  expect(await screen.findByText('Stopping')).toBeInTheDocument();
  expect(screen.queryByRole('button',{name:'STOP RUN…'})).toBeNull();
 });
 it('shows what is wrong with a run in its own words',async()=>{
  mount(operable(),{t3Runs:async()=>[run({phase:'launching',t3Status:'',threadId:null,t3RunId:null,launchedAt:null,launchTries:3,lastError:'connection reset'})]});
  const row=await screen.findByRole('listitem');
  expect(within(row).getByText('Starting')).toBeInTheDocument();
  expect(within(row).getByText(/3 tries.*same key, so it cannot start twice/)).toBeInTheDocument();
  expect(within(row).getByRole('alert')).toHaveTextContent('connection reset');
 });
 it('relays a refusal to stop',async()=>{
  const u=userEvent.setup();
  mount(operable(),{t3Runs:async()=>[run()],t3CancelRun:vi.fn(async()=>{throw Object.assign(new Error('already_ended: This run has already ended (completed)'),{code:'already_ended'})})});
  await u.click(await screen.findByRole('button',{name:'STOP RUN…'}));
  await u.click(screen.getByRole('button',{name:'CONFIRM STOP'}));
  expect(await screen.findByText(/already ended/)).toBeInTheDocument();
 });
 it('shows an agent no runs and asks for none',async()=>{
  const t3Runs=vi.fn(async()=>[run()]);
  mount(operable(),{t3Runs},agentHello);
  expect(await screen.findByText('Person only')).toBeInTheDocument();
  expect(t3Runs).not.toHaveBeenCalled();
 });
});

describe('run wording',()=>{
 const base={phase:'active',t3Status:'running',outcome:'',cancelRequestedAt:null,cancelAcknowledgedAt:null,launchTries:0};
 it('is exact about every state and never says accepted',()=>{
  expect(runLook(base).label).toBe('Running in T3');
  expect(runLook({...base,t3Status:'waiting'}).label).toBe('Waiting in T3');
  for(const s of ['preparing','queued','starting'])expect(runLook({...base,t3Status:s}).label).toBe('Starting in T3');
  expect(runLook({...base,t3Status:'unknown'}).label).toBe('Unknown status');
  expect(runLook({...base,t3Status:'',}).label).toBe('Running');
  expect(runLook({...base,cancelRequestedAt:'x'}).label).toBe('Stop requested');
  expect(runLook({...base,cancelRequestedAt:'x',cancelAcknowledgedAt:'y'}).summary).toMatch(/not stopped until T3 says it ended/);
  expect(runLook({...base,phase:'launching',t3Status:''}).label).toBe('Starting');
  expect(runLook({...base,phase:'launching',t3Status:'',cancelRequestedAt:'x'}).label).toBe('Stop requested');
  const ended=(outcome:string,c:string|null=null)=>runLook({...base,phase:'ended',outcome,cancelRequestedAt:c});
  expect(ended('completed').tone).toBe('blue');
  expect(ended('failed').tone).toBe('rose');
  expect(ended('interrupted','x').summary).toMatch(/from Tiimi/);
  expect(ended('interrupted').summary).toMatch(/in T3/);
  expect(ended('launch_abandoned').summary).toMatch(/A thread may exist in T3/);
  for(const o of ['completed','failed','cancelled','interrupted','rolled_back','launch_abandoned','lease_lapsed',''])expect(JSON.stringify(ended(o))).not.toMatch(/accepted\b(?! \()/i);
 });
});
