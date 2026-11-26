// Reopening accepted work (B030) from the app: in Reviews and in the issue itself, always with a reason.
import {afterEach,describe,expect,it,vi} from 'vitest';
import {cleanup,render,screen,waitFor,within} from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import {App} from './App';
import {detail,fakeClient,issue,submission} from './testkit';
import {Inspector} from './views/Inspector';

afterEach(()=>{cleanup();location.hash=''});

const accepted=()=>detail({issue:issue({status:'done',revision:'9'})},{state:'accepted',decidedAt:'2027-01-02T00:00:00.000000000Z',decidedBy:'p1',decisionReason:'Looks right'});

function reviews(o:Record<string,unknown>={},d=accepted()){
 location.hash='#/reviews/s1';
 const client=fakeClient({submissions:async()=>[d.submission],submission:vi.fn(async()=>d),...o});
 render(<App client={client}/>);
 return client;
}

describe('reopening accepted work in Reviews',()=>{
 it('reopens with a reason, says where the work went, and keeps one request across a retry',async()=>{
  const u=userEvent.setup();
  let n=0;
  const reopenWork=vi.fn(async()=>{if(n++===0)throw new Error('unavailable: The service is busy.');return detail({issue:issue({status:'ready',revision:'10'})},{state:'accepted'})});
  reviews({reopenWork});
  const sheet=await screen.findByRole('region',{name:'Review TI-1'}).catch(()=>screen.findByLabelText('Review TI-1'));
  await u.click(await within(sheet).findByRole('button',{name:'REOPEN…'}));
  const go=within(sheet).getByRole('button',{name:'REOPEN WORK'});
  expect(go).toBeDisabled();
  await u.type(within(sheet).getByLabelText('What is wrong with the accepted work?'),'Drafts are lost when the lid closes');
  await u.click(go);
  expect(await screen.findByText('The service is busy.')).toBeInTheDocument();
  await u.click(within(sheet).getByRole('button',{name:'REOPEN WORK'}));
  await waitFor(()=>expect(reopenWork).toHaveBeenCalledTimes(2));
  const [a,b]=reopenWork.mock.calls.map(c=>(c as unknown[])[0] as {operationId:string;issueId:string;reason:string});
  expect(a.operationId).toBe(b.operationId);
  expect(b).toMatchObject({issueId:'i1',reason:'Drafts are lost when the lid closes'});
  expect(await screen.findByText('TI-1 reopened: it is Ready again. The acceptance and your reason stay on record.')).toBeInTheDocument();
 });
 it('offers no reopening for work still waiting, or to an agent',async()=>{
  reviews({},detail({issue:issue({status:'in_review'})},{state:'pending'}));
  expect(await screen.findByRole('button',{name:'ACCEPT'})).toBeInTheDocument();
  expect(screen.queryByRole('button',{name:'REOPEN…'})).toBeNull();
  // Returned work, and accepted work that was already reopened, have nothing to reopen.
  for(const d of [detail({issue:issue({status:'ready'})},{state:'returned',decisionReason:'Needs tests'}),detail({issue:issue({status:'ready'})},{state:'accepted',decisionReason:'Looks right'})]){
   cleanup();
   reviews({},d);
   expect(await screen.findByText(/Needs tests|Looks right/)).toBeInTheDocument();
   expect(screen.queryByRole('button',{name:'REOPEN…'})).toBeNull();
  }
  cleanup();
  reviews({hello:async()=>({protocol:1,workspaceId:'w',actor:{id:'a1',kind:'agent'}})});
  expect(await screen.findByText(/Looks right/)).toBeInTheDocument();
  expect(screen.queryByRole('button',{name:'REOPEN…'})).toBeNull();
 });
});

describe('reopening from the issue',()=>{
 it('reopens in place, and says plainly when the work was never accepted through review',async()=>{
  const u=userEvent.setup();
  let n=0;
  const reopenWork=vi.fn(async()=>{if(n++===0)throw Object.assign(new Error('no_accepted_work: This issue was not accepted through review (for example it was imported as done); move it with a status change instead'),{code:'no_accepted_work'});return detail({issue:issue({status:'ready',revision:'10'})})});
  const onSaved=vi.fn();
  const done=issue({status:'done',revision:'9'});
  render(<Inspector client={fakeClient({reopenWork})} issue={done} team={[]} tick={0} canEdit onSaved={onSaved} onClose={()=>{}}/>);
  await u.click(await screen.findByRole('button',{name:'REOPEN…'}));
  await u.type(screen.getByLabelText('What is wrong with the accepted work?'),'It breaks offline mode');
  await u.click(screen.getByRole('button',{name:'REOPEN WORK'}));
  expect(await screen.findByText(/not accepted through review \(for example it was imported as done\)/)).toBeInTheDocument();
  await u.click(screen.getByRole('button',{name:'REOPEN WORK'}));
  await waitFor(()=>expect(onSaved).toHaveBeenCalledWith(expect.objectContaining({status:'ready',revision:'10'})));
  expect(reopenWork).toHaveBeenLastCalledWith(expect.objectContaining({issueId:'i1',reason:'It breaks offline mode'}));
  expect(screen.queryByText('Reopening finished work is done from Reviews.')).toBeNull();
 });
 it('offers nothing to someone who cannot edit',async()=>{
  render(<Inspector client={fakeClient()} issue={issue({status:'done'})} team={[]} tick={0} canEdit={false} onSaved={()=>{}} onClose={()=>{}}/>);
  await screen.findByText(/Ready\?/);
  expect(screen.queryByRole('button',{name:'REOPEN…'})).toBeNull();
 });
});
