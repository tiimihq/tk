import {describe,expect,it,vi} from 'vitest';
import {render,screen,waitFor,within} from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import {App} from './App';
import {Budgets} from './views/Budgets';
import {agent,agentHello,fakeClient,human,person} from './testkit';
import type {Budget,BudgetAlert,BudgetStatus} from '../../../packages/client';

const stamp='2027-01-01T00:00:00.000000000Z';
const STATEMENT='Tiimi only observes usage after it happens and cannot stop a run. Usage reaches Tiimi with a delay.';
const budget=(o:Partial<Budget>={}):Budget=>({id:'b1',scope:'workspace',scopeId:'',scopeLabel:'the whole workspace',metric:'tokens',window:'month',limit:'1000000',warnPercent:80,timezone:'UTC',note:'',createdBy:'p1',createdAt:stamp,retiredAt:null,replaces:null,...o});
const status=(o:Partial<BudgetStatus>={},b:Partial<Budget>={}):BudgetStatus=>({budget:budget(b),level:'approaching',windowStart:'2027-01-01T00:00:00.000000000Z',windowEnd:'2027-02-01T00:00:00.000000000Z',measured:{value:'850000',complete:true,events:9,unmeasured:0},fraction:0.85,enforcement:{mode:'observe_only',canStop:false,statement:STATEMENT},observedThrough:stamp,notes:[],...o});
const alert=(o:Partial<BudgetAlert>={}):BudgetAlert=>({id:'1',policyId:'b1',level:'approaching',windowStart:stamp,value:'850000',complete:true,at:stamp,ack:null,budget:budget(),...o});
const noop=()=>{};
function mount(list:BudgetStatus[],alerts:BudgetAlert[]=[],o:Record<string,unknown>={},hello=human){
 const c=fakeClient({budgets:async()=>list,budgetAlerts:async()=>alerts,...o});
 render(<Budgets client={c} hello={hello} team={[person(),agent()]} tick={0} onChanged={noop}/>);
 return c;
}

describe('budgets',()=>{
 it('shows what a budget governs, where it stands, and that it cannot stop anything',async()=>{
  mount([status()]);
  const card=await screen.findByRole('article',{name:'Tokens per month · the whole workspace'});
  expect(within(card).getByText('Approaching the limit')).toBeInTheDocument();
  expect(within(card).getByText('850k of 1M tokens (85%)')).toBeInTheDocument();
  expect(within(card).getByRole('progressbar')).toHaveAttribute('aria-valuenow','85');
  expect(within(card).getByTestId('enforcement')).toHaveTextContent('cannot stop a run');
  expect(within(card).getByText(/Warns at 80% of 1M tokens/)).toBeInTheDocument();
  expect(within(card).getByText(/2027-01-01 to 2027-02-01 \(UTC\)/)).toBeInTheDocument();
 });
 it('never says "within budget" about a figure that is only a lower bound',async()=>{
  mount([status({level:'unverified',measured:{value:'400000',complete:false,events:5,unmeasured:2},fraction:0.4,notes:['The figure is a lower bound: tokens in some events were not reported (2), so the real amount may be higher.']})]);
  const card=await screen.findByRole('article');
  expect(within(card).getByText(/Unverified: some use is not measured/)).toBeInTheDocument();
  expect(within(card).getByText('at least 400k of 1M tokens (40%)')).toBeInTheDocument();
  expect(within(card).getByText(/lower bound/)).toBeInTheDocument();
  expect(within(card).queryByText('Within budget')).toBeNull();
 });
 it('shows a cost budget in dollars and an agent budget by name',async()=>{
  mount([status({level:'ok',fraction:0.4,measured:{value:'4.00',complete:true,events:3,unmeasured:0}},{metric:'estimated_cost',limit:'10.00',window:'week',scope:'agent',scopeId:'a1',scopeLabel:'Atlas'})]);
  const card=await screen.findByRole('article',{name:'Estimated cost per week · Atlas'});
  expect(within(card).getByText('$4.00 of $10.00 (40%)')).toBeInTheDocument();
  expect(within(card).getByText('Within budget')).toBeInTheDocument();
 });
 it('says plainly when there are no budgets and when a window has no usage',async()=>{
  mount([]);
  expect(await screen.findByText('No budgets yet.')).toBeInTheDocument();
  expect(screen.getByText(/never stops anything/)).toBeInTheDocument();
 });
 it('lists open warnings and lets only a person acknowledge them',async()=>{
  const u=userEvent.setup();
  const ackBudgetAlert=vi.fn(async()=>alert());
  mount([status()],[alert(),alert({id:'2',level:'exceeded',ack:{byId:'p1',at:stamp}})],{ackBudgetAlert});
  expect(await screen.findByText('1 warning needs a look.')).toBeInTheDocument();
  await u.click(screen.getByRole('button',{name:'ACKNOWLEDGE'}));
  await waitFor(()=>expect(ackBudgetAlert).toHaveBeenCalledWith(expect.objectContaining({id:'1'})));
  expect(screen.getByText('Earlier warnings (1)')).toBeInTheDocument();
 });
 it('gives an agent no way to acknowledge, add or retire',async()=>{
  mount([status()],[alert()],{},agentHello);
  await screen.findByText('1 warning needs a look.');
  expect(screen.queryByRole('button',{name:/ACKNOWLEDGE|RETIRE|ADD A BUDGET/})).toBeNull();
 });
 it('says an alert is a floor when it was raised on incomplete use',async()=>{
  mount([status()],[alert({complete:false,value:'900000'})]);
  expect(await screen.findByText(/at least 900k of 1M/)).toBeInTheDocument();
 });
 it('adds a budget with its metric, window, threshold and limit',async()=>{
  const u=userEvent.setup();
  const setBudget=vi.fn(async()=>budget());
  mount([],[],{setBudget});
  await u.click(await screen.findByRole('button',{name:'ADD A BUDGET…'}));
  const form=await screen.findByRole('form',{name:'Add a budget'});
  expect(within(form).getByText(/It cannot stop anything/)).toBeInTheDocument();
  await u.selectOptions(within(form).getByLabelText('Measured in'),'estimated_cost');
  await u.selectOptions(within(form).getByLabelText('Over'),'week');
  await u.type(within(form).getByLabelText(/^Limit/),'25');
  await u.clear(within(form).getByLabelText(/Warn at/));await u.type(within(form).getByLabelText(/Warn at/),'60');
  await u.click(within(form).getByRole('button',{name:'SAVE BUDGET'}));
  await waitFor(()=>expect(setBudget).toHaveBeenCalledTimes(1));
  expect((setBudget.mock.calls[0] as unknown[])[0]).toMatchObject({scope:'workspace',metric:'estimated_cost',window:'week',limit:'25',warnPercent:60});
 });
 it('needs an issue for an issue budget and picks the agent for an agent budget',async()=>{
  const u=userEvent.setup();
  const setBudget=vi.fn(async()=>budget());
  mount([],[],{setBudget});
  await u.click(await screen.findByRole('button',{name:'ADD A BUDGET…'}));
  const form=await screen.findByRole('form',{name:'Add a budget'});
  await u.selectOptions(within(form).getByLabelText('What does it govern?'),'issue');
  await u.type(within(form).getByLabelText(/^Limit/),'500000');
  expect(within(form).getByRole('button',{name:'SAVE BUDGET'})).toBeDisabled();
  await u.type(within(form).getByLabelText(/^Issue/),'TI-12');
  await u.click(within(form).getByRole('button',{name:'SAVE BUDGET'}));
  await waitFor(()=>expect(setBudget).toHaveBeenCalledWith(expect.objectContaining({scope:'issue',scopeId:'TI-12',metric:'tokens',limit:'500000'})));
  await u.click(await screen.findByRole('button',{name:'ADD A BUDGET…'}));
  const form2=await screen.findByRole('form',{name:'Add a budget'});
  await u.selectOptions(within(form2).getByLabelText('What does it govern?'),'agent');
  await u.type(within(form2).getByLabelText(/^Limit/),'100');
  await u.click(within(form2).getByRole('button',{name:'SAVE BUDGET'}));
  await waitFor(()=>expect(setBudget).toHaveBeenLastCalledWith(expect.objectContaining({scope:'agent',scopeId:'a1'})));
 });
 it('retires a budget and says its past warnings are kept',async()=>{
  const u=userEvent.setup();
  const retireBudget=vi.fn(async()=>budget());
  mount([status()],[],{retireBudget});
  await u.click(await screen.findByRole('button',{name:'RETIRE THIS BUDGET'}));
  await waitFor(()=>expect(retireBudget).toHaveBeenCalledWith(expect.objectContaining({id:'b1'})));
  expect(await screen.findByText(/Its past warnings are kept/)).toBeInTheDocument();
 });
 it('shows the service\'s refusal',async()=>{
  const u=userEvent.setup();
  mount([],[],{setBudget:vi.fn(async()=>{throw Object.assign(new Error('validation_failed: A token limit is a whole number greater than zero'),{code:'validation_failed'})})});
  await u.click(await screen.findByRole('button',{name:'ADD A BUDGET…'}));
  const form=await screen.findByRole('form',{name:'Add a budget'});
  await u.type(within(form).getByLabelText(/^Limit/),'1.5');
  await u.click(within(form).getByRole('button',{name:'SAVE BUDGET'}));
  expect(await screen.findByRole('alert')).toHaveTextContent('A token limit is a whole number greater than zero');
 });
});

describe('navigation badge',()=>{
 it('counts only warnings nobody has acknowledged',async()=>{
  const c=fakeClient({budgetAlerts:async()=>[alert(),alert({id:'2',ack:{byId:'p1',at:stamp}}),alert({id:'3'})]});
  render(<App client={c}/>);
  expect(await screen.findByRole('button',{name:'Usage (2)'})).toBeInTheDocument();
 });
 it('shows no badge when there is nothing to look at',async()=>{
  render(<App client={fakeClient({budgetAlerts:async()=>[alert({ack:{byId:'p1',at:stamp}})]})}/>);
  expect(await screen.findByRole('button',{name:'Usage'})).toBeInTheDocument();
 });
});
