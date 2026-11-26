import {describe,expect,it} from 'vitest';
import {render,screen,within} from '@testing-library/react';
import {Provenance} from './views/Provenance';
import {agent,fakeClient,issue,person} from './testkit';
import type {IssueProvenance} from '../../../packages/client';

const team=[person(),agent()];
const prov=(o:Partial<IssueProvenance>={}):IssueProvenance=>({issueId:'i1',creatorId:'a1',creatorKind:'agent',filedVia:'agent',sourceAttemptId:null,sourceIssueId:null,sourceIssue:null,dedupeKey:null,mergedInto:null,duplicates:[],...o});
function mount(p:IssueProvenance|Error){
 const client=fakeClient({provenance:async()=>{if(p instanceof Error)throw p;return p}});
 return render(<Provenance client={client} issue={issue({id:'i1'})} team={team} tick={0}/>);
}
const region=()=>screen.findByRole('region',{name:'Where this came from'});

describe('provenance note',()=>{
 it('drops the note when a later read fails, rather than showing what may no longer be true',async()=>{
  let fail=false;
  const client=fakeClient({provenance:async()=>{if(fail)throw new Error('gone');return prov({sourceIssue:'TI-12'})}});
  const view=render(<Provenance client={client} issue={issue({id:'i1'})} team={team} tick={0}/>);
  await region();
  fail=true;
  view.rerender(<Provenance client={client} issue={issue({id:'i1'})} team={team} tick={1}/>);
  await new Promise(r=>setTimeout(r,20));
  expect(screen.queryByRole('region',{name:'Where this came from'})).toBeNull();
 });
 it('says an agent filed it, and which work it was doing',async()=>{
  mount(prov({sourceIssue:'TI-12',sourceAttemptId:'att'}));
  const r=await region();
  expect(within(r).getByText(/Atlas/)).toBeInTheDocument();
  expect(r.textContent).toMatch(/Filed by .*Atlas.* on its own while working on TI-12/);
 });
 it('says plainly when an agent filed it with no source run, instead of implying one',async()=>{
  mount(prov());
  expect((await region()).textContent).toContain('no source run recorded');
 });
 it('names a person as the filer without "on its own"',async()=>{
  mount(prov({creatorId:'p1',creatorKind:'human',filedVia:'person'}));
  const r=await region();
  expect(r.textContent).toMatch(/Filed by .*Maya/);
  expect(r.textContent).not.toContain('on its own');
  expect(r.textContent).not.toContain('no source run');
 });
 it('shows a merge with its reason, and the duplicates merged into this issue',async()=>{
  mount(prov({filedVia:null,mergedInto:{intoId:'i0',intoIdentifier:'TI-3',byId:'p1',at:'2027-01-01T00:00:00.000000000Z',reason:'same failure'},duplicates:['TI-8','TI-9']}));
  const r=await region();
  expect(r.textContent).toMatch(/Merged into TI-3 as a duplicate by .*Maya/);
  expect(r.textContent).toContain('Reason: same failure');
  expect(r.textContent).toContain('2 duplicates were merged into this issue: TI-8, TI-9');
 });
 it('says "One duplicate was" for a single one',async()=>{
  mount(prov({filedVia:null,duplicates:['TI-8']}));
  expect((await region()).textContent).toContain('One duplicate was merged into this issue: TI-8');
 });
 it('shows nothing for an issue made the plain way, or when provenance cannot be read',async()=>{
  const a=mount(prov({filedVia:null}));
  await new Promise(r=>setTimeout(r,20));
  expect(screen.queryByRole('region',{name:'Where this came from'})).toBeNull();
  a.unmount();
  mount(new Error('boom'));
  await new Promise(r=>setTimeout(r,20));
  expect(screen.queryByRole('region',{name:'Where this came from'})).toBeNull();
 });
});
