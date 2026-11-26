import {describe,expect,it,vi} from 'vitest';
import {render,screen,waitFor,within} from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import {ForecastPanel} from './views/Forecast';
import {agent,fakeClient,issue,person} from './testkit';
import type {Forecast,ForecastView} from '../../../packages/client';

const stamp='2027-01-01T00:00:00.000000000Z';
const fc=(o:Partial<Forecast>={}):Forecast=>({id:'f1',issueId:'i1',revision:1,kind:'manual',status:'active',basis:'total',byId:'p1',at:stamp,method:'comparable tasks',confidence:'medium',tokens:{low:40000,likely:60000,high:90000},cost:{low:null,likely:null,high:null},assumptions:['One agent, one review round'],reason:'',briefRevision:'3',executorId:'a1',profileRevision:1,model:'claude-sonnet',cardVersion:'',observedTokens:0,observedComplete:true,adoptedFrom:null,decision:null,...o});
const view=(o:Partial<ForecastView>={}):ForecastView=>({issueId:'i1',current:fc(),baseline:fc(),revisions:[fc()],proposals:[],observed:{tokens:30000,complete:true,events:4},assessment:{position:'within',total:{low:40000,likely:60000,high:90000},remaining:{low:10000,likely:30000,high:60000},observedIsFloor:false},cost:null,...o});
const none=():ForecastView=>view({current:null,baseline:null,revisions:[],observed:{tokens:0,complete:true,events:0},assessment:{position:'none',total:{low:null,likely:null,high:null},remaining:{low:null,likely:null,high:null},observedIsFloor:false}});
const team=[person(),agent()];
function mount(v:ForecastView,o:Record<string,unknown>={},canEdit=true){
 const c=fakeClient({forecast:async()=>v,...o});
 render(<ForecastPanel client={c} issue={issue()} team={team} tick={0} canEdit={canEdit}/>);
 return c;
}

describe('forecast panel',()=>{
 it('says a forecast is optional and offers to set one only to a person',async()=>{
  const {unmount}=render(<ForecastPanel client={fakeClient({forecast:async()=>none()})} issue={issue()} team={team} tick={0} canEdit/>);
  expect(await screen.findByText(/No forecast\. A forecast is optional and never needed for Ready/)).toBeInTheDocument();
  expect(screen.getByRole('button',{name:'SET A FORECAST'})).toBeInTheDocument();
  unmount();
  mount(none(),{},false);
  await screen.findByText(/No forecast/);
  expect(screen.queryByRole('button',{name:/FORECAST/})).toBeNull();
 });
 it('shows the range, who stated it, the confidence as a judgment, the assumptions and what it was written against',async()=>{
  mount(view());
  expect(await screen.findByText('40k–90k, likely 60k tokens in total')).toBeInTheDocument();
  expect(screen.getByText(/Stated confidence: medium\. A judgment, not a measured probability\. Method: comparable tasks/)).toBeInTheDocument();
  expect(screen.getByText('One agent, one review round')).toBeInTheDocument();
  expect(screen.getByText(/Written when 0 tokens had been used, against brief revision 3, assuming claude-sonnet/)).toBeInTheDocument();
  expect(screen.getAllByText(/Maya/).length).toBeGreaterThan(0);
 });
 it('keeps forecast, observed use and remaining as separate statements',async()=>{
  mount(view());
  expect((await screen.findByText(/Observed so far:/)).closest('p')).toHaveTextContent('30k tokens across 4 recorded events. Within the forecast so far.');
  expect(screen.getByText(/Still expected:/).closest('p')).toHaveTextContent('about 30k more, up to 60k');
  expect(screen.getByText(/Estimate at completion: 60k tokens/)).toBeInTheDocument();
 });
 it('says lower bound when observed use is incomplete, and never promises "within"',async()=>{
  mount(view({observed:{tokens:30000,complete:false,events:4},assessment:{...view().assessment,observedIsFloor:true}}));
  expect(await screen.findByText(/at least: some categories were not reported/)).toBeInTheDocument();
  expect(screen.getByText(/observed use is only a lower bound/)).toBeInTheDocument();
 });
 it('says plainly when the task has run past the forecast',async()=>{
  mount(view({observed:{tokens:100000,complete:true,events:9},assessment:{position:'over_high',total:{low:40000,likely:60000,high:90000},remaining:{low:0,likely:0,high:0},observedIsFloor:false}}));
  expect(await screen.findByText(/Past the high figure\./)).toBeInTheDocument();
  expect(screen.getByText(/Estimate at completion: 100k tokens/)).toBeInTheDocument();
 });
 it('shows the original plan beside a revision, and the history with reasons',async()=>{
  const first=fc({id:'f0',revision:1,tokens:{low:40000,likely:60000,high:90000}}),second=fc({id:'f1',revision:2,tokens:{low:null,likely:120000,high:200000},reason:'Scope grew'});
  mount(view({current:second,baseline:first,revisions:[second,first],assessment:{...view().assessment,total:second.tokens}}));
  expect(await screen.findByText(/original plan: 40k–90k, likely 60k/)).toBeInTheDocument();
  const history=screen.getByText('History (2)').closest('details')!;
  expect(within(history).getByText('original plan')).toBeInTheDocument();
  expect(within(history).getByText(/Scope grew/)).toBeInTheDocument();
 });
 it('records Unknown as a statement, not a missing number',async()=>{
  const u=fc({kind:'unknown',tokens:{low:null,likely:null,high:null},confidence:''});
  mount(view({current:u,baseline:u,revisions:[u],assessment:{position:'unknown',total:{low:null,likely:null,high:null},remaining:{low:null,likely:null,high:null},observedIsFloor:false}}));
  expect(await screen.findByText(/nothing to compare with/)).toBeInTheDocument();
  expect(screen.getAllByText('Unknown').length).toBeGreaterThan(0);
  expect(screen.queryByText(/Still expected/)).toBeNull();
 });
 it('keeps a cost forecast apart from the recorded estimate and says the latter is not billing',async()=>{
  mount(view({cost:{forecast:{low:'3.00',likely:'5.00',high:'8.50'},forecastCardVersion:'list-2026-11-19',recorded:'2.10',recordedStatus:'partial'}}));
  const p=await screen.findByText(/you forecast \$3\.00–\$8\.50, likely \$5\.00/);
  expect(p).toHaveTextContent('(rate card list-2026-11-19)');
  expect(p).toHaveTextContent('at least $2.10 at list prices; that is a different measure and not billing');
 });
 it('lets a person adopt or dismiss an agent proposal, and nothing else changes meanwhile',async()=>{
  const u=userEvent.setup();
  const prop=fc({id:'f9',revision:2,kind:'agent_proposed',status:'proposed',byId:'a1',tokens:{low:null,likely:300000,high:null},confidence:'low',assumptions:['Needs a migration']});
  const adoptForecast=vi.fn(async()=>fc()),dismissForecast=vi.fn(async()=>prop);
  mount(view({proposals:[prop],revisions:[prop,fc()]}),{adoptForecast,dismissForecast});
  expect(await screen.findByText('An agent has proposed a forecast.')).toBeInTheDocument();
  expect(screen.getByText(/Atlas: likely 300k, low confidence · Needs a migration/)).toBeInTheDocument();
  expect(screen.getByText('40k–90k, likely 60k tokens in total')).toBeInTheDocument(); // still the person's forecast
  await u.click(screen.getByRole('button',{name:'ADOPT'}));
  await waitFor(()=>expect(adoptForecast).toHaveBeenCalledWith(expect.objectContaining({id:'f9'})));
  await u.click(screen.getByRole('button',{name:'DISMISS'}));
  await waitFor(()=>expect(dismissForecast).toHaveBeenCalledWith(expect.objectContaining({id:'f9'})));
 });
 it('gives a caller who cannot edit no way to decide on a proposal',async()=>{
  const prop=fc({id:'f9',kind:'agent_proposed',status:'proposed',byId:'a1'});
  mount(view({proposals:[prop]}),{},false);
  await screen.findByText('An agent has proposed a forecast.');
  expect(screen.queryByRole('button',{name:/ADOPT|DISMISS/})).toBeNull();
 });
 it('never converts story points, and says so',async()=>{
  mount(view());
  expect(await screen.findByText('Story points are for people and are never converted into tokens or dollars.')).toBeInTheDocument();
 });
 it('degrades quietly when the forecast cannot be read',async()=>{
  mount(view(),{forecast:async()=>{throw new Error('x')}});
  expect(await screen.findByText('The forecast is unavailable right now.')).toBeInTheDocument();
 });
});

describe('forecast form',()=>{
 const open=async(v:ForecastView,o:Record<string,unknown>={})=>{
  const u=userEvent.setup();
  const setForecast=vi.fn(async()=>fc());
  mount(v,{setForecast,...o});
  await u.click(await screen.findByRole('button',{name:/SET A FORECAST|REVISE THE FORECAST/}));
  return {u,setForecast,form:await screen.findByRole('form',{name:'Set a forecast'})};
 };
 it('reads "60k"-style figures and sends a range with its stated confidence and assumptions',async()=>{
  const {u,setForecast,form}=await open(none());
  await u.type(within(form).getByLabelText('Low'),'40k');await u.type(within(form).getByLabelText('Likely'),'60k');await u.type(within(form).getByLabelText('High'),'1.5M');
  await u.selectOptions(within(form).getByLabelText('Confidence'),'medium');
  await u.type(within(form).getByLabelText(/Assumptions/),'One review round\n\nNo migration');
  await u.type(within(form).getByLabelText(/Cost likely/),'5.00');
  await u.click(within(form).getByRole('button',{name:'SAVE FORECAST'}));
  await waitFor(()=>expect(setForecast).toHaveBeenCalledTimes(1));
  expect((setForecast.mock.calls[0] as unknown[])[0]).toMatchObject({issueId:'i1',kind:'manual',basis:'total',tokens:{low:40000,likely:60000,high:1500000},cost:{likely:'5.00'},confidence:'medium',assumptions:['One review round','No migration']});
 });
 it('refuses figures it cannot read without calling the service',async()=>{
  const {u,setForecast,form}=await open(none());
  await u.type(within(form).getByLabelText('Likely'),'about sixty');
  await u.click(within(form).getByRole('button',{name:'SAVE FORECAST'}));
  expect(await screen.findByRole('alert')).toHaveTextContent('numbers such as 60000, 60k or 1.5M');
  expect(setForecast).not.toHaveBeenCalled();
 });
 it('records Unknown with no figures at all',async()=>{
  const {u,setForecast,form}=await open(none());
  await u.selectOptions(within(form).getByLabelText('What is it?'),'unknown');
  expect(within(form).queryByLabelText('Likely')).toBeNull();
  await u.click(within(form).getByRole('button',{name:'SAVE FORECAST'}));
  await waitFor(()=>expect(setForecast).toHaveBeenCalledTimes(1));
  const sent=(setForecast.mock.calls[0] as unknown[])[0] as Record<string,unknown>;
  expect(sent.kind).toBe('unknown');expect(sent.tokens).toBeUndefined();expect(sent.cost).toBeUndefined();
 });
 it('requires a reason to revise, because the original plan is kept',async()=>{
  const {u,setForecast,form}=await open(view());
  const save=within(form).getByRole('button',{name:'SAVE FORECAST'});
  await u.type(within(form).getByLabelText('Likely'),'120k');
  expect(save).toBeDisabled();
  await u.type(within(form).getByLabelText(/Why are you revising it/),'Scope grew');
  expect(save).toBeEnabled();
  await u.click(save);
  await waitFor(()=>expect(setForecast).toHaveBeenCalledWith(expect.objectContaining({reason:'Scope grew'})));
 });
 it('offers "still to come" without a cost, because cost is for the whole task',async()=>{
  const {u,setForecast,form}=await open(none());
  await u.selectOptions(within(form).getByLabelText('These figures are for'),'remaining');
  expect(within(form).queryByLabelText(/Cost likely/)).toBeNull();
  await u.type(within(form).getByLabelText('Likely'),'50k');
  await u.click(within(form).getByRole('button',{name:'SAVE FORECAST'}));
  await waitFor(()=>expect(setForecast).toHaveBeenCalledTimes(1));
  const sent=(setForecast.mock.calls[0] as unknown[])[0] as {basis:string;cost?:unknown};
  expect(sent.basis).toBe('remaining');expect(sent.cost).toBeUndefined();
 });
 it('shows the service\'s refusal',async()=>{
  const {u,form}=await open(none(),{setForecast:vi.fn(async()=>{throw Object.assign(new Error('validation_failed: A range must run low ≤ likely ≤ high'),{code:'validation_failed'})})});
  await u.type(within(form).getByLabelText('Low'),'90k');await u.type(within(form).getByLabelText('Likely'),'60k');
  await u.click(within(form).getByRole('button',{name:'SAVE FORECAST'}));
  expect(await screen.findByRole('alert')).toHaveTextContent('A range must run low ≤ likely ≤ high');
 });
});
