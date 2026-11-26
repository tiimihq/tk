import {describe,expect,it,vi} from 'vitest';
import {render,screen,waitFor,within} from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import {CostBlock,rateLine,priceSummary} from './views/Cost';
import {Usage} from './views/Usage';
import {UsagePanel} from './views/UsagePanel';
import {agentHello,fakeClient,human,issue,totals,usage} from './testkit';
import type {CostSummary,ModelCost,PricingRate,RatesView} from '../../../packages/client';

const card={id:'c',version:'list-2026-11-19',checkedAt:'2026-11-19',ageDays:3,basis:'API list prices. Never an invoice.',notModeled:['batch','fast mode'],sources:[{provider:'anthropic',url:'https://x',checkedAt:'2026-11-19'}]};
const rate=(o:Partial<PricingRate>={}):PricingRate=>({provider:'anthropic',model:'claude-opus-5-5',base:{input:'4',output:'20'},source:'https://x',checkedAt:'2026-11-19',origin:'card',...o});
const model=(o:Partial<ModelCost>={}):ModelCost=>({provider:'anthropic',model:'claude-opus-5-5',events:2,tokens:totals({freshInput:1000,cacheRead:9000,output:500,events:2}),amount:'0.0172',status:'complete',priced:2,partial:0,unpriced:0,rates:[rate()],reasons:{},assumedStandard:0,approximate:0,...o});
const cost=(o:Partial<CostSummary>={}):CostSummary=>({currency:'USD',basis:card.basis,amount:'0.0172',status:'complete',events:2,priced:2,partial:0,unpriced:0,contained:0,models:[model()],card,notes:['An estimate of API list prices for these tokens. It is not an invoice, and a subscription is billed differently.'],...o});
const noop=()=>{};

describe('CostBlock',()=>{
 it('words a complete figure as an estimate and shows its source and the card it came from',()=>{
  render(<CostBlock cost={cost()} canManage={false} onAddRate={noop}/>);
  expect(screen.getAllByText('≈ $0.0172 estimated').length).toBe(2); // the headline and the model's own line
  expect(screen.getByText(/not an invoice/)).toBeInTheDocument();
  expect(screen.getByText(/list price, checked 2026-11-19/)).toBeInTheDocument();
  expect(screen.getByText(/Rate card list-2026-11-19, checked 2026-11-19 \(3 days ago\)\. Not modelled: batch, fast mode/)).toBeInTheDocument();
  expect(screen.getByText('priced')).toBeInTheDocument();
  expect(screen.queryByText(/at least/)).toBeNull();
 });
 it('words a partial figure as a floor and says why each model is not fully priced',()=>{
  render(<CostBlock canManage={false} onAddRate={noop} cost={cost({status:'partial',amount:'3.10',priced:1,partial:1,unpriced:1,events:3,
   models:[model({status:'partial',partial:1,priced:0,reasons:{'not reported: cache reads':1}}),model({provider:'openai',model:'mystery',status:'unpriced',amount:null,rates:[],reasons:{'no rate for this model on 2027-01-15':2},unpriced:2})]})}/>);
  expect(screen.getByText('at least $3.10 estimated')).toBeInTheDocument();
  expect(screen.getByText('1× not reported: cache reads')).toBeInTheDocument();
  expect(screen.getByText('2× no rate for this model on 2027-01-15')).toBeInTheDocument();
  expect(screen.getByText('Not priced')).toBeInTheDocument(); // an unpriced model shows no number at all
  expect(screen.queryByText(/\$0\.00/)).toBeNull();
 });
 it('says nothing was priced rather than showing a zero',()=>{
  render(<CostBlock canManage={false} onAddRate={noop} cost={cost({status:'unpriced',amount:null,models:[model({status:'unpriced',amount:null,rates:[]})]})}/>);
  expect(screen.getAllByText('Not priced').length).toBeGreaterThan(0);
  expect(screen.queryByText(/≈|at least/)).toBeNull();
 });
 it('says "no usage" when there is none',()=>{
  render(<CostBlock canManage={false} onAddRate={noop} cost={cost({status:'none',amount:null,events:0,priced:0,models:[]})}/>);
  expect(screen.getByText('No usage recorded')).toBeInTheDocument();
 });
 it('discloses assumptions it made',()=>{
  render(<CostBlock canManage={false} onAddRate={noop} cost={cost({models:[model({assumedStandard:2,approximate:1})]})}/>);
  expect(screen.getByText('2× tier not stated; standard assumed')).toBeInTheDocument();
  expect(screen.getByText('1× summed batch priced at the base tier')).toBeInTheDocument();
 });
 it('warns when the card is old',()=>{
  render(<CostBlock canManage={false} onAddRate={noop} cost={cost({card:{...card,ageDays:45}})}/>);
  expect(screen.getByRole('status')).toHaveTextContent('45 days old');
 });
 it('offers to state a rate only to a person, and only where a model is not fully priced',async()=>{
  const u=userEvent.setup(),onAdd=vi.fn();
  const partial=cost({status:'partial',models:[model({status:'unpriced',amount:null,rates:[]}),model({model:'ok'})]});
  const {rerender}=render(<CostBlock cost={partial} canManage onAddRate={onAdd}/>);
  const buttons=screen.getAllByRole('button',{name:'STATE A RATE…'});
  expect(buttons).toHaveLength(1);
  await u.click(buttons[0]);
  expect(onAdd).toHaveBeenCalledWith(expect.objectContaining({model:'claude-opus-5-5',status:'unpriced'}));
  rerender(<CostBlock cost={partial} canManage={false} onAddRate={onAdd}/>);
  expect(screen.queryByRole('button',{name:'STATE A RATE…'})).toBeNull();
 });
 it('describes where a rate came from in words',()=>{
  expect(rateLine(rate())).toBe('list price, checked 2026-11-19');
  expect(rateLine(rate({from:'2027-01-01'}))).toBe('list price from 2027-01-01, checked 2026-11-19');
  expect(rateLine(rate({origin:'manual',note:'contract',from:''}))).toBe('your rate (contract)');
  expect(priceSummary({input:'4',output:'20'})).toBe('$4 in · $20 out per million tokens');
 });
});

describe('Usage page',()=>{
 const rates=(manual:RatesView['manual']=[]):RatesView=>({card,rates:[rate(),rate({provider:'openai',model:'gpt-x'})],manual});
 const mount=(o:Record<string,unknown>={},hello=human)=>{
  const c=fakeClient({usageCost:async()=>cost({status:'partial',amount:'1.00',models:[model({status:'unpriced',amount:null,rates:[],model:'brand-new'})]}),pricingRates:async()=>rates(),...o});
  render(<Usage client={c} hello={hello} tick={0} onChanged={noop}/>);
 };
 it('states a rate for an unpriced model and says every estimate was recalculated',async()=>{
  const u=userEvent.setup();
  const setRate=vi.fn(async()=>({rate:rate({origin:'manual'}),byId:'p1',at:'',note:'x'}));
  mount({setRate});
  await u.click(await screen.findByRole('button',{name:'STATE A RATE…',description:''}).catch(()=>screen.getAllByRole('button',{name:'STATE A RATE…'})[0]));
  const form=await screen.findByRole('form',{name:'Add a rate'});
  expect(within(form).getByLabelText('Model')).toHaveValue('brand-new');
  expect(within(form).getByRole('button',{name:'SAVE RATE'})).toBeDisabled(); // needs a price and a note
  await u.type(within(form).getByLabelText('Input'),'3');
  await u.type(within(form).getByLabelText('Output'),'9');
  expect(within(form).getByRole('button',{name:'SAVE RATE'})).toBeDisabled(); // prices alone are not enough: where it came from is required
  await u.type(within(form).getByLabelText(/Where does this rate come from/),'invoice 4411');
  await u.click(within(form).getByRole('button',{name:'SAVE RATE'}));
  await waitFor(()=>expect(setRate).toHaveBeenCalledTimes(1));
  expect((setRate.mock.calls[0] as unknown[])[0]).toMatchObject({provider:'anthropic',model:'brand-new',base:{input:'3',output:'9'},note:'invoice 4411'});
  expect(await screen.findByText(/recalculated/)).toBeInTheDocument();
 });
 it('lists the rates a person stated, with their notes, and can clear one',async()=>{
  const u=userEvent.setup();
  const clearRate=vi.fn(async()=>rates());
  mount({pricingRates:async()=>rates([{rate:rate({origin:'manual',note:'contract',model:'claude-sonnet-5-5'}),byId:'p1',at:'',note:'contract'}]),clearRate});
  await u.click(screen.getByRole('button',{name:'Rates'}));
  expect(await screen.findByText(/your rate \(contract\)/)).toBeInTheDocument();
  await u.click(screen.getByRole('button',{name:'CLEAR'}));
  await waitFor(()=>expect(clearRate).toHaveBeenCalledWith(expect.objectContaining({provider:'anthropic',model:'claude-sonnet-5-5'})));
  expect(await screen.findByText(/list price applies again/)).toBeInTheDocument();
 });
 it('shows the whole rate card on request, with each rate\'s check date',async()=>{
  const u=userEvent.setup();
  mount();
  await u.click(screen.getByRole('button',{name:'Rates'}));
  await u.click(await screen.findByRole('button',{name:'SHOW THE RATE CARD'}));
  const t=await screen.findByRole('table',{name:''}).catch(()=>screen.getAllByRole('table').at(-1)!);
  expect(within(t as HTMLElement).getAllByText('2026-11-19').length).toBeGreaterThan(0);
  expect(screen.getByRole('button',{name:'HIDE THE RATE CARD'})).toHaveAttribute('aria-expanded','true');
 });
 it('gives an agent no way to change rates',async()=>{
  mount({},agentHello);
  await screen.findByText(/Everything in this workspace/);
  expect(screen.queryByRole('button',{name:/STATE A RATE|CLEAR|RATE CARD/})).toBeNull();
 });
 it('shows the service\'s refusal',async()=>{
  const u=userEvent.setup();
  mount({setRate:vi.fn(async()=>{throw Object.assign(new Error('validation_failed: A note of 1–300 characters saying where this rate comes from is required'),{code:'validation_failed'})})});
  await u.click((await screen.findAllByRole('button',{name:'STATE A RATE…'}))[0]);
  const form=await screen.findByRole('form',{name:'Add a rate'});
  await u.type(within(form).getByLabelText('Input'),'3');await u.type(within(form).getByLabelText(/Where does this rate come from/),'x');
  await u.click(within(form).getByRole('button',{name:'SAVE RATE'}));
  expect(await screen.findByRole('alert')).toHaveTextContent('A note of 1–300 characters');
 });
});

describe('usage panel on an issue',()=>{
 it('shows the estimate with its qualifier and the basis when opened',async()=>{
  const u=userEvent.setup();
  const c=fakeClient({usageSummary:async()=>usage({freshInput:1000,output:500,events:2}),usageCost:async()=>cost({status:'partial',amount:'0.40'})});
  render(<UsagePanel client={c} issue={issue()} tick={0}/>);
  const summary=await screen.findByText(/Cost: at least \$0\.40 estimated/);
  expect(screen.getByText(/It is not an invoice/)).toBeInTheDocument();
  await u.click(summary);
  expect(screen.getByText(/Rate card list-2026-11-19/)).toBeInTheDocument();
 });
 it('says there is nothing to estimate when there is no cost, and survives a cost failure',async()=>{
  render(<UsagePanel client={fakeClient({usageSummary:async()=>usage(),usageCost:async()=>{throw new Error('x')}})} issue={issue()} tick={0}/>);
  expect(await screen.findByText('Tokens only; no cost to estimate yet.')).toBeInTheDocument();
 });
});
