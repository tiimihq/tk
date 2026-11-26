import {describe,expect,it} from 'vitest';
import {ago,compactTokens,digestUsage,hrefFor,parseRoute,parseStamp,usageSentence} from '../../../packages/ui/format';
import type {UsageTotals} from '../../../packages/client';

const totals=(o:Partial<UsageTotals>={}):UsageTotals=>({freshInput:0,cacheRead:0,cacheWrite5m:0,cacheWrite1h:0,output:0,reasoning:0,events:0,contained:0,conflicts:0,unknown:{},complete:true,...o});

describe('stamps',()=>{
 it('parses the service format with nine fractional digits',()=>{
  expect(parseStamp('2027-01-15T08:01:00.123456789Z')).toBe(Date.parse('2027-01-15T08:01:00.123Z'));
  expect(parseStamp('2027-01-15T08:01:00Z')).toBe(Date.parse('2027-01-15T08:01:00.000Z'));
 });
 it('refuses nonsense instead of inventing a time',()=>{
  expect(parseStamp('yesterday')).toBeNull();
  expect(ago('yesterday',0)).toBe('unknown');
 });
 it('says how long ago, coarsely',()=>{
  const t=Date.parse('2027-01-15T08:00:00Z');
  const at=(s:number)=>ago('2027-01-15T08:00:00.000000000Z',t+s*1000);
  expect([at(10),at(120),at(3*3600),at(2*86400)]).toEqual(['just now','2m','3h','2d']);
  expect(at(-50)).toBe('just now'); // a clock slightly behind never shows a negative age
 });
});

describe('tokens',()=>{
 it('abbreviates and never turns unknown into zero',()=>{
  expect([compactTokens(0),compactTokens(950),compactTokens(12_400),compactTokens(150_000),compactTokens(3_100_000)]).toEqual(['0','950','12.4k','150k','3.1M']);
  expect(compactTokens(null)).toBe('—');
  expect(compactTokens(undefined)).toBe('—');
 });
 it('sums input across fresh, cache reads and cache writes',()=>{
  const d=digestUsage(totals({freshInput:100,cacheRead:8000,cacheWrite5m:300,cacheWrite1h:20,output:450,events:2}));
  expect(d.input).toBe(8420);
  expect(d.output).toBe(450);
 });
 it('describes partial usage as partial and names what is missing',()=>{
  const s=usageSentence(totals({freshInput:1200,output:450,events:1,complete:false,unknown:{cacheWrite1h:1,output:0}}));
  expect(s).toBe('1.2k in · 450 out · 1 event · partial (not reported: 1-hour cache writes)');
  expect(usageSentence(totals())).toBe('No usage recorded.');
  expect(usageSentence(totals({freshInput:5,output:5,events:2}))).toBe('5 in · 5 out · 2 events');
 });
});

describe('routes',()=>{
 it('parses and builds hash routes',()=>{
  expect(parseRoute('')).toEqual({name:'issues'});
  expect(parseRoute('#/fields')).toEqual({name:'fields'});
  expect(hrefFor({name:'fields'})).toBe('#/fields');
  expect(parseRoute('#/reviews')).toEqual({name:'reviews'});
  expect(parseRoute('#/reviews/abc-1')).toEqual({name:'reviews',id:'abc-1'});
  expect(parseRoute('#/teammates/t%2F1')).toEqual({name:'teammates',id:'t/1'});
  expect(parseRoute('#/issues/TI-4')).toEqual({name:'issues',id:'TI-4'});
  expect(parseRoute('#/connections')).toEqual({name:'connections'});
  expect(parseRoute('#/usage')).toEqual({name:'usage'});
  expect(parseRoute('#/nope/x')).toEqual({name:'notfound',path:'nope/x'});
  expect(parseRoute('#/')).toEqual({name:'issues'});
  expect(parseRoute('#/reviews/%E0%A4%A')).toEqual({name:'reviews',id:'%E0%A4%A'}); // malformed escape does not throw
  for(const r of [{name:'usage'},{name:'connections'},{name:'issues'},{name:'issues',id:'TI-4'},{name:'reviews'},{name:'reviews',id:'a/b c'},{name:'teammates',id:'x'}] as const)expect(parseRoute(hrefFor(r))).toEqual(r);
 });
});

import {errorText} from '../../../packages/ui/format';
describe('errors',()=>{
 it('shows people the sentence, not the code',()=>{
  expect(errorText(Object.assign(new Error('stale_submission: You reviewed a different version'),{code:'stale_submission'}))).toBe('You reviewed a different version');
  expect(errorText(new Error('Something plain: with a colon'))).toBe('Something plain: with a colon');
  expect(errorText('boom')).toBe('boom');
 });
});

import {until} from '../../../packages/ui/format';
describe('until',()=>{
 it('says how long a lease has left',()=>{
  const t=Date.parse('2027-01-15T08:00:00Z'),at='2027-01-15T08:00:00.000000000Z';
  expect([until(at,t-30_000),until(at,t-600_000),until(at,t-3*3600_000),until(at,t),until(at,t+5000),until('x',t)]).toEqual(['in under a minute','in 10m','in 3h','expired','expired','unknown']);
 });
});

import {connectionLook} from '../../../packages/ui/format';
describe('connection look',()=>{
 it('says collecting only when enabled and a real usage record was read',()=>{
  expect(connectionLook({enabled:true,status:'available',detail:''}).label).toBe('Collecting');
  expect(connectionLook({enabled:false,status:'available',detail:''}).label).toBe('Ready to enable');
  for(const status of ['unverified','unrecognized','not_found','unreadable','unchecked'])expect(connectionLook({enabled:true,status,detail:'x'}).label).not.toBe('Collecting');
  expect(connectionLook(null).label).toBe('Not connected');
  expect(connectionLook({enabled:false,status:'unverified',detail:'No sessions yet'}).summary).toBe('No sessions yet');
 });
});

import {costLine,dollars} from '../../../packages/ui/format';
describe('money',()=>{
 it('shows exact amounts with the places they need',()=>{
  expect([dollars('0.0172'),dollars('12.3'),dollars('0.02750005'),dollars('1234.5'),dollars('0.00'),dollars('0.5'),dollars('0.000004')]).toEqual(['$0.0172','$12.30','$0.0275','$1234.50','$0.00','$0.50','$0.00']);
 });
 it('never words a floor, an unknown or an estimate as a plain amount',()=>{
  expect(costLine({status:'complete',amount:'0.0172'})).toEqual({text:'≈ $0.0172 estimated',qualifier:'complete'});
  expect(costLine({status:'partial',amount:'3.10'})).toEqual({text:'at least $3.10 estimated',qualifier:'floor'});
  expect(costLine({status:'unpriced',amount:null})).toEqual({text:'Not priced',qualifier:'unpriced'});
  expect(costLine({status:'none',amount:null})).toEqual({text:'No usage recorded',qualifier:'none'});
 });
});

import {confidenceText,parseTokenCount,positionText,rangeText} from '../../../packages/ui/format';
describe('forecast wording',()=>{
 it('reads token counts people actually type',()=>{
  expect([parseTokenCount('60k'),parseTokenCount('1.5M'),parseTokenCount('60,000'),parseTokenCount(' 750 '),parseTokenCount('')]).toEqual([60000,1500000,60000,750,null]);
  for(const bad of ['sixty','-5','1.2.3','5kk','1e6','NaN','99999999999999'])expect(parseTokenCount(bad)).toBeUndefined();
 });
 it('states only what was stated',()=>{
  expect(rangeText({low:40000,likely:60000,high:90000})).toBe('40k–90k, likely 60k');
  expect(rangeText({low:null,likely:60000,high:null})).toBe('likely 60k');
  expect(rangeText({low:null,likely:null,high:90000})).toBe('up to 90k');
  expect(rangeText({low:null,likely:null,high:null})).toBe('no token figure');
 });
 it('never says "within" on the strength of a lower bound',()=>{
  const a=(position:'within'|'over_likely',observedIsFloor=false)=>({position,total:{low:null,likely:null,high:null},remaining:{low:null,likely:null,high:null},observedIsFloor});
  expect(positionText(a('within'))).toBe('Within the forecast so far.');
  expect(positionText(a('within',true))).toMatch(/only a lower bound/);
  expect(positionText(a('over_likely'))).toBe('Past the likely figure.');
  expect(confidenceText('medium')).toMatch(/not a measured probability/);
  expect(confidenceText('')).toBe('No confidence stated.');
 });
});

import {budgetLevelLook,budgetMeasureText,budgetWhat} from '../../../packages/ui/format';
import type {BudgetStatus} from '../../../packages/client';
const bs=(o:Partial<BudgetStatus['measured']>&{metric?:'tokens'|'estimated_cost';limit?:string;fraction?:number}={}):BudgetStatus=>({budget:{id:'b',scope:'workspace',scopeId:'',scopeLabel:'the whole workspace',metric:o.metric??'tokens',window:'month',limit:o.limit??'1000000',warnPercent:80,timezone:'UTC',note:'',createdBy:'p',createdAt:'',retiredAt:null,replaces:null},level:'ok',windowStart:null,windowEnd:null,measured:{value:o.value??'850000',complete:o.complete??true,events:3,unmeasured:0},fraction:o.fraction??0.85,enforcement:{mode:'observe_only',canStop:false,statement:'x'},observedThrough:null,notes:[]});
describe('budget wording',()=>{
 it('says "within budget" only when everything was measured',()=>{
  expect(budgetLevelLook('ok').label).toBe('Within budget');
  expect(budgetLevelLook('unverified').label).toMatch(/Unverified/);
  expect(budgetLevelLook('unverified').label).not.toMatch(/Within/);
  expect([budgetLevelLook('approaching').label,budgetLevelLook('exceeded').label]).toEqual(['Approaching the limit','Over the limit']);
 });
 it('says "at least" for a floor and names the metric',()=>{
  expect(budgetMeasureText(bs())).toBe('850k of 1M tokens (85%)');
  expect(budgetMeasureText(bs({complete:false}))).toBe('at least 850k of 1M tokens (85%)');
  expect(budgetMeasureText(bs({metric:'estimated_cost',value:'8.00',limit:'10.00',fraction:0.8,complete:false}))).toBe('at least $8.00 of $10.00 (80%)');
  expect(budgetWhat(bs().budget)).toBe('Tokens per month · the whole workspace');
 });
});
