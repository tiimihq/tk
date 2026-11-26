import {describe,expect,it} from 'vitest';
import {dirtyKeys,fieldsOf,mergeLatest,offeredMoves,patchOf} from '../../../packages/ui/draft';
import {issue} from './testkit';

const base=fieldsOf(issue({status:'draft',ownerId:'p1',executorId:null,storyPoints:null,acceptance:['a']}));
const edit=(o:Partial<typeof base>)=>({...base,...o});

describe('patchOf',()=>{
 it('sends only what changed',()=>{
  expect(patchOf(base,base)).toEqual({});
  expect(patchOf(base,edit({title:'New',priority:'low'}))).toEqual({title:'New',priority:'low'});
 });
 it('uses the service conventions for clearing',()=>{
  const withPoints=edit({storyPoints:5,reviewerId:'p2',parentId:'x'});
  expect(patchOf(base,withPoints)).toEqual({storyPoints:5,reviewerId:'p2',parentId:'x'});
  expect(patchOf(withPoints,base)).toEqual({storyPoints:0,reviewerId:'',parentId:''});
 });
 it('trims acceptance criteria and drops empty ones',()=>{
  expect(patchOf(base,edit({acceptance:['a','  b  ','','   ']}))).toEqual({acceptance:['a','b']});
 });
 it('treats an unchanged list as unchanged',()=>{expect(dirtyKeys(base,edit({acceptance:['a']}))).toEqual([]);expect(dirtyKeys(base,edit({acceptance:['a','  ','']}))).toEqual([])});
});

describe('mergeLatest',()=>{
 it('adopts what the other side changed and the person did not touch',()=>{
  const m=mergeLatest(base,edit({title:'Theirs',priority:'urgent'}),edit({context:'mine'}));
  expect(m.draft.title).toBe('Theirs');expect(m.draft.priority).toBe('urgent');expect(m.draft.context).toBe('mine');
  expect(m.adopted.sort()).toEqual(['priority','title']);expect(m.conflicts).toEqual([]);
  expect(m.base.title).toBe('Theirs');
 });
 it('keeps the person\'s value and reports a conflict when both changed the same field differently',()=>{
  const m=mergeLatest(base,edit({title:'Theirs'}),edit({title:'Mine'}));
  expect(m.draft.title).toBe('Mine');expect(m.conflicts).toEqual(['title']);
  // after merging, saving sends the person's value against the latest revision
  expect(patchOf(m.base,m.draft)).toEqual({title:'Mine'});
 });
 it('is not a conflict when both made the same change',()=>{
  const m=mergeLatest(base,edit({title:'Same'}),edit({title:'Same'}));
  expect(m.conflicts).toEqual([]);expect(patchOf(m.base,m.draft)).toEqual({});
 });
 it('never loses an edit the other side did not also make',()=>{
  const draft=edit({description:'typed',acceptance:['a','b']});
  const m=mergeLatest(base,edit({priority:'low'}),draft);
  expect(m.draft.description).toBe('typed');expect(m.draft.acceptance).toEqual(['a','b']);
 });
});

describe('offeredMoves',()=>{
 it('never offers a plain move into in-progress, review or done',()=>{
  for(const s of ['draft','triage','ready','canceled'] as const){
   const moves=offeredMoves(s);
   expect(moves).not.toContain('in_progress');expect(moves).not.toContain('in_review');expect(moves).not.toContain('done');expect(moves).not.toContain(s);
  }
  expect(offeredMoves('done')).toEqual([]);
  expect(offeredMoves('in_review')).toEqual(['canceled']);
  expect(offeredMoves('draft')).toEqual(['triage','ready','canceled']);
 });
});
