import {describe,expect,it} from 'vitest';
import {applyIssues,inColumn,planKey,planMove,runBulk,sortIssues,visibleColumns} from '../../../packages/ui/board';
import {issue} from './testkit';
import type {Issue} from '../../../packages/client';

const mk=(id:string,status:Issue['status'],priority:Issue['priority'],rank:number)=>issue({id,identifier:id.toUpperCase(),status,priority,rank:String(rank)});
const list=[mk('a','draft','high',1000),mk('b','draft','high',2000),mk('c','draft','high',3000),mk('d','draft','low',1000),mk('e','triage','high',4000),mk('f','in_progress','high',5000),mk('g','done','low',9000)];

describe('order',()=>{
 it('sorts by priority group, then rank',()=>{
  expect(sortIssues(list).map(i=>i.id)).toEqual(['a','b','c','e','f','d','g']);
  expect(inColumn(list,'draft').map(i=>i.id)).toEqual(['a','b','c','d']);
 });
 it('shows the places work can go, and the others only when used',()=>{
  expect(visibleColumns([])).toEqual(['draft','triage','ready']);
  expect(visibleColumns(list)).toEqual(['draft','triage','ready','in_progress','done']);
 });
 it('applies the service\'s answers and re-sorts',()=>{
  const moved={...list[2],rank:'500'};
  expect(applyIssues(list,[moved]).map(i=>i.id).slice(0,3)).toEqual(['c','a','b']);
 });
});

describe('planMove',()=>{
 it('reorders inside a priority group relative to a neighbor',()=>{
  expect(planMove(list,'c',{status:'draft',placement:{kind:'before',neighborId:'a'}})).toEqual({reorder:{beforeId:'a'}});
  expect(planMove(list,'a',{status:'draft',placement:{kind:'after',neighborId:'c'}})).toEqual({reorder:{afterId:'c'}});
 });
 it('does nothing when the card is already there',()=>{
  expect(planMove(list,'b',{status:'draft',placement:{kind:'before',neighborId:'c'}})).toEqual({noop:true});
  expect(planMove(list,'b',{status:'draft',placement:{kind:'after',neighborId:'a'}})).toEqual({noop:true});
  expect(planMove(list,'a',{status:'draft',placement:{kind:'before',neighborId:'a'}})).toEqual({noop:true});
  expect(planMove(list,'a',{status:'draft',placement:{kind:'end'}})).toEqual({noop:true});
 });
 it('refuses to order across priority groups and says how to',()=>{
  const p=planMove(list,'a',{status:'draft',placement:{kind:'after',neighborId:'d'}});
  expect(p.reorder).toBeUndefined();expect(p.refusal).toMatch(/priority group.*A is high and D is low.*change the priority/);
 });
 it('changes status by transition, and places only when the neighbor is in the same group',()=>{
  expect(planMove(list,'a',{status:'triage',placement:{kind:'end'}})).toEqual({transition:'triage'});
  expect(planMove(list,'a',{status:'triage',placement:{kind:'before',neighborId:'e'}})).toEqual({transition:'triage',reorder:{beforeId:'e'}});
  const cross=planMove(list,'d',{status:'triage',placement:{kind:'before',neighborId:'e'}});
  expect(cross.transition).toBe('triage');expect(cross.reorder).toBeUndefined();expect(cross.note).toMatch(/priority group/);
 });
 it('never moves a card into progress, review or done',()=>{
  for(const s of ['in_progress','in_review','done'] as const){
   const p=planMove(list,'a',{status:s,placement:{kind:'end'}});
   expect(p.transition).toBeUndefined();expect(p.refusal).toBeTruthy();
  }
  expect(planMove(list,'a',{status:'in_progress',placement:{kind:'end'}}).refusal).toMatch(/claimed/);
 });
 it('does not move work that is in progress, in review or done except to cancel',()=>{
  expect(planMove(list,'f',{status:'triage',placement:{kind:'end'}}).refusal).toBeTruthy();
  expect(planMove(list,'f',{status:'canceled',placement:{kind:'end'}})).toEqual({transition:'canceled'});
  expect(planMove(list,'g',{status:'draft',placement:{kind:'end'}}).refusal).toMatch(/Reviews/);
 });
 it('copes with a card that is gone or a stale neighbor',()=>{
  expect(planMove(list,'zzz',{status:'draft',placement:{kind:'end'}}).refusal).toMatch(/no longer/);
  expect(planMove(list,'a',{status:'draft',placement:{kind:'before',neighborId:'gone'}}).refusal).toMatch(/try again/);
  expect(planMove(list,'a',{status:'triage',placement:{kind:'before',neighborId:'gone'}})).toEqual({transition:'triage',note:expect.stringMatching(/not placed/)});
 });
});

describe('planKey',()=>{
  it('moves up and down inside the group, and says at the ends',()=>{
  expect(planKey(list,'b','up')).toEqual({reorder:{beforeId:'a'}});
  expect(planKey(list,'b','down')).toEqual({reorder:{afterId:'c'}});
  expect(planKey(list,'a','up').refusal).toMatch(/already first/);
  expect(planKey(list,'d','up').refusal).toMatch(/priority group/); // the card above is higher priority
 });
 it('moves left and right between columns, but not into the ones that are not for moving into',()=>{
  expect(planKey(list,'a','right')).toEqual({transition:'triage'});
  expect(planKey(list,'e','left')).toEqual({transition:'draft'});
  expect(planKey(list,'a','left').refusal).toMatch(/no column/);
  expect(planKey([mk('r','ready','high',1)],'r','right').refusal).toMatch(/claimed/);
  expect(planKey([mk('r','in_progress','high',1)],'r','right').refusal).toMatch(/submits it with evidence/);
  expect(planKey([mk('r','canceled','high',1)],'r','right').refusal).toMatch(/no column/);
 });
});

describe('runBulk',()=>{
 it('is independent per issue: failures do not stop the rest or undo what worked',async()=>{
  const seen:string[]=[];
  const r=await runBulk(['1','2','3','4'],async id=>{seen.push(id);if(id==='2'||id==='4')throw new Error('not ready: '+id)},e=>(e as Error).message);
  expect(seen).toEqual(['1','2','3','4']);
  expect(r.moved).toEqual(['1','3']);
  expect(r.failed).toEqual([{issueId:'2',error:'not ready: 2'},{issueId:'4',error:'not ready: 4'}]);
 });
});
