// The runs on an issue (B025): attempts, their sessions and everything they recorded.
import {afterEach,describe,expect,it,vi} from 'vitest';
import {cleanup,render,screen,waitFor,within} from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import {agent,fakeClient,person} from './testkit';
import {AttemptTimeline} from './views/AttemptTimeline';
import type {Attempt,AttemptDetail,AttemptEvent} from '../../../packages/client';

afterEach(()=>cleanup());

const T='2027-01-01T00:00:00.000000000Z';
const attempt=(o:Partial<Attempt>={}):Attempt=>({id:'at1',issueId:'i1',number:1,actorId:'a1',claimId:'c1',state:'running',resumesAttemptId:null,issueRevision:'3',profileRevision:1,startedAt:T,endedAt:null,endReason:'',summary:'',sessions:1,events:3,briefStale:false,...o});
const ev=(id:string,kind:AttemptEvent['kind'],payload:unknown,o:Partial<AttemptEvent>={}):AttemptEvent=>({id,attemptId:'at1',actorId:'a1',at:T,kind,late:false,dedupeKey:null,sessionId:null,payload,...o});
const detailOf=(a:Attempt,events:AttemptEvent[],o:Partial<AttemptDetail>={}):AttemptDetail=>({attempt:a,brief:{identifier:'TI-1',title:'x',type:'task',description:'',acceptance:[],context:'',validationPlan:'',executionPolicy:'',workKind:'coding',repository:'',baseRef:''},profile:null,briefChanged:[],
 sessions:[{id:'s1',attemptId:a.id,parentId:null,kind:'session',harness:'claude-code',externalId:'sess-1',externalUrl:'https://example.com/s/1',label:'Claude Code',attachedAt:T,endedAt:null},{id:'s2',attemptId:a.id,parentId:'s1',kind:'child',harness:'claude-code',externalId:'sub-2',externalUrl:'javascript:alert(1)',label:'',attachedAt:T,endedAt:T}],
 events,hasMoreEvents:false,...o});
const team=[person(),agent()];

function show(attempts:Attempt[],o:Record<string,unknown>={},canAct=true){
 const onChanged=vi.fn();
 const client=fakeClient({attemptContext:async()=>({issue:{},active:null,previous:[],lastHandoff:{id:'h',issueId:'i1',attemptId:'at0',actorId:'a1',submissionId:null,kind:'pause',done:'Lists work',next:'The board',failedApproaches:['A global key listener'],questions:[],createdAt:T}}),...o});
 render(<AttemptTimeline client={client} issueId="i1" attempts={attempts} team={team} tick={0} canAct={canAct} onChanged={onChanged}/>);
 return {client,onChanged};
}

describe('the runs on an issue',()=>{
 it('lists attempts newest first, opens the live one, and says in words what each recorded',async()=>{
  const live=attempt({id:'at2',number:2,state:'waiting',resumesAttemptId:'at1'}),old=attempt({state:'failed',endedAt:T,summary:'Tests stayed red'});
  const events=[ev('e1','started',{number:2,resumes:'at1'}),ev('e2','progress',{text:'Wrote **the** fix'}),ev('e3','question',{text:'Keep both versions?'}),ev('e4','answer',{questionId:'e3',text:'Keep the newest'}),
   ev('e5','brief_changed',{fields:['acceptance']}),ev('e6','note',{text:'after the end'},{late:true})];
  const attemptFn=vi.fn(async(i:{id:string})=>detailOf(i.id==='at2'?live:old,i.id==='at2'?events:[ev('x1','finished',{outcome:'failed',summary:'Tests stayed red'})]));
  show([old,live],{attempt:attemptFn});
  const runs=screen.getAllByRole('group');
  expect(runs[0]).toHaveTextContent(/Attempt 2 by .*Atlas.*waiting for an answer.*resumes an earlier attempt/);
  expect(runs[0]).toHaveAttribute('open');
  expect(runs[1]).not.toHaveAttribute('open'); // an ended run stays closed until asked
  const list=await screen.findByRole('list',{name:'What attempt 2 recorded'});
  const items=within(list).getAllByRole('listitem').map(li=>li.textContent);
  expect(items[0]).toMatch(/^Started.*Resuming an earlier attempt/);
  expect(items[1]).toContain('Wrote **the** fix'); // what an agent wrote is plain text, never rendered
  expect(items[3]).toContain('To “Keep both versions?”: Keep the newest');
  expect(items[4]).toContain('Changed: acceptance.');
  expect(items[5]).toContain('Arrived after the attempt ended');
  expect(screen.queryByLabelText('Your answer')).toBeNull(); // its one question is answered already
  expect(within(runs[0]).getByRole('button',{name:'CANCEL THE ATTEMPT…'})).toBeInTheDocument();
  expect(within(runs[1]).queryByRole('button',{name:/CANCEL THE ATTEMPT/})).toBeNull(); // an ended run cannot be canceled
  expect(attemptFn).toHaveBeenCalledTimes(1); // the closed one is not read until opened
  await userEvent.setup().click(within(runs[1]).getByText(/Attempt 1 by/));
  expect(await screen.findByText('Finished: failed')).toBeInTheDocument();
  expect(screen.getByText('Lists work')).toBeInTheDocument(); // the latest handoff
  expect(screen.getByText('A global key listener')).toBeInTheDocument();
 });
 it('links a session only to a web address, and opens it outside the app',async()=>{
  const u=userEvent.setup();
  const openExternal=vi.fn(async()=>({}));
  show([attempt()],{attempt:async()=>detailOf(attempt(),[]),openExternal});
  const sessions=await screen.findAllByText(/sess-1|sub-2/);
  expect(sessions).toHaveLength(2);
  const links=screen.getAllByRole('link',{name:'open'});
  expect(links).toHaveLength(1); // the javascript: address is shown as text, never as a link
  await u.click(links[0]);
  expect(openExternal).toHaveBeenCalledWith('https://example.com/s/1');
 });
 it('answers a waiting question, with one request across a retry',async()=>{
  const u=userEvent.setup();
  let n=0;
  const answerQuestion=vi.fn(async()=>{if(n++===0)throw new Error('unavailable: The service is busy.');return ev('e9','answer',{})});
  const live=attempt({state:'waiting'});
  const {onChanged}=show([live],{attempt:async()=>detailOf(live,[ev('e3','question',{text:'Which column?'})]),answerQuestion});
  await u.type(await screen.findByLabelText('Your answer'),'The first one');
  await u.click(screen.getByRole('button',{name:'ANSWER'}));
  expect(await screen.findByText('The service is busy.')).toBeInTheDocument();
  await u.click(screen.getByRole('button',{name:'ANSWER'}));
  await waitFor(()=>expect(answerQuestion).toHaveBeenCalledTimes(2));
  const [a,b]=answerQuestion.mock.calls.map(c=>(c as unknown[])[0] as {operationId:string;questionId:string;text:string;attemptId:string});
  expect(a.operationId).toBe(b.operationId);
  expect(b).toMatchObject({attemptId:'at1',questionId:'e3',text:'The first one'});
  await waitFor(()=>expect(onChanged).toHaveBeenCalled());
 });
 it('cancels a live run with a reason, and offers neither to someone who cannot act',async()=>{
  const u=userEvent.setup();
  const cancelAttempt=vi.fn(async()=>attempt({state:'canceled'}));
  const live=attempt({state:'waiting'});
  const {onChanged}=show([live],{attempt:async()=>detailOf(live,[ev('e3','question',{text:'Which column?'})]),cancelAttempt});
  await u.click(await screen.findByRole('button',{name:'CANCEL THE ATTEMPT…'}));
  await u.type(screen.getByLabelText('Why? (optional, kept)'),'Wrong approach');
  await u.click(screen.getByRole('button',{name:'CANCEL THE ATTEMPT'}));
  await waitFor(()=>expect(cancelAttempt).toHaveBeenCalledWith(expect.objectContaining({attemptId:'at1',reason:'Wrong approach'})));
  expect(onChanged).toHaveBeenCalled();
  cleanup();
  show([live],{attempt:async()=>detailOf(live,[ev('e3','question',{text:'Which column?'})])},false);
  expect(await screen.findByText('Which column?')).toBeInTheDocument();
  expect(screen.queryByLabelText('Your answer')).toBeNull();
  expect(screen.queryByRole('button',{name:/CANCEL THE ATTEMPT/})).toBeNull();
 });
 it('reads more of a long run on request',async()=>{
  const u=userEvent.setup();
  const attemptFn=vi.fn(async(i:{afterEventId?:string})=>i.afterEventId?detailOf(attempt(),[ev('e2','note',{text:'second page'})]):detailOf(attempt(),[ev('e1','note',{text:'first page'})],{hasMoreEvents:true}));
  show([attempt()],{attempt:attemptFn});
  await u.click(await screen.findByRole('button',{name:'SHOW MORE'}));
  expect(await screen.findByText('second page')).toBeInTheDocument();
  expect(attemptFn).toHaveBeenLastCalledWith({id:'at1',afterEventId:'e1'});
  expect(screen.queryByRole('button',{name:'SHOW MORE'})).toBeNull();
 });
 it('says when there are no runs',()=>{
  show([]);
  expect(screen.getByText('No attempts yet.')).toBeInTheDocument();
 });
});
