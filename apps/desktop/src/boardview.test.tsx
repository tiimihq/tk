import {useState} from 'react';
import {describe,expect,it,vi} from 'vitest';
import {createEvent,fireEvent,render,screen,waitFor,within} from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import {Board} from './views/Board';
import {applyIssues} from '../../../packages/ui/board';
import {fakeClient,issue,person,agent} from './testkit';
import type {Issue} from '../../../packages/client';

const mk=(id:string,status:Issue['status'],priority:Issue['priority'],rank:number,o:Partial<Issue>={})=>issue({id,identifier:id.toUpperCase(),title:`Task ${id}`,status,priority,rank:String(rank),revision:'1',...o});
const base=()=>[mk('a','draft','high',1000),mk('b','draft','high',2000),mk('c','draft','high',3000),mk('d','draft','low',1000),mk('e','triage','high',4000),mk('r','ready','high',5000)];
const readinessErr=()=>Object.assign(new Error('readiness_failed: Not ready: priority'),{code:'readiness_failed',details:{ready:false,missing:[{field:'acceptance',code:'required',message:'List at least one acceptance criterion'}]}});
const err=(code:string,msg='x')=>Object.assign(new Error(`${code}: ${msg}`),{code});

function mount(o:{issues?:Issue[];client?:Record<string,unknown>;canEdit?:boolean;filtered?:boolean}={}){
 const onOpen=vi.fn(),onRefresh=vi.fn();
 const reorder=vi.fn(async(i:{id:string;expectedRevision:string})=>({...base().find(x=>x.id===i.id)!,rank:'1',revision:String(Number(i.expectedRevision)+1)}));
 const transition=vi.fn(async(i:{id:string;to:Issue['status'];expectedRevision:string})=>({...base().find(x=>x.id===i.id)!,status:i.to,revision:String(Number(i.expectedRevision)+1)}));
 const client=fakeClient({reorder,transition,get:async(id:string)=>base().find(x=>x.id===id)!,...o.client});
 function Harness(){const [list,setList]=useState(o.issues??base());return <Board client={client} issues={list} team={[person(),agent()]} filtered={!!o.filtered} canEdit={o.canEdit??true} onUpdated={u=>setList(l=>applyIssues(l,u))} onRefresh={onRefresh} onOpen={onOpen}/>}
 render(<Harness/>);
 return {reorder,transition,onOpen,onRefresh};
}
const card=(id:string)=>document.querySelector(`button.card[data-id="${id}"]`) as HTMLElement;
const order=(status:string)=>[...document.querySelectorAll(`section[data-status="${status}"] button.card`)].map(b=>(b as HTMLElement).dataset.id);
const dt=()=>{const store:Record<string,string>={};return {setData:(k:string,v:string)=>{store[k]=v},getData:(k:string)=>store[k]??'',effectAllowed:''}};
/** jsdom drops clientY from drag events, so set it explicitly: negative is the upper half of the (zero-height) card. */
const dragAt=(kind:'dragOver'|'drop',el:Element,data:object,y:number)=>{const ev=createEvent[kind](el,{dataTransfer:data});Object.defineProperty(ev,'clientY',{value:y});fireEvent(el,ev)};
const altKey=(el:HTMLElement,key:string)=>fireEvent.keyDown(el,{key,altKey:true});

describe('keyboard',()=>{
 it('reorders inside the priority group with Alt+arrows, against the revision read',async()=>{
  const {reorder}=mount();
  altKey(card('a'),'ArrowDown');
  await waitFor(()=>expect(reorder).toHaveBeenCalledTimes(1));
  expect(reorder.mock.calls[0][0]).toMatchObject({id:'a',expectedRevision:'1',afterId:'b'});
  expect(await screen.findByRole('status')).toHaveTextContent('A moved.');
 });
 it('changes column with Alt+left/right, by a status move',async()=>{
  const {transition}=mount();
  altKey(card('a'),'ArrowRight');
  await waitFor(()=>expect(transition).toHaveBeenCalledWith(expect.objectContaining({id:'a',to:'triage',expectedRevision:'1'})));
  await waitFor(()=>expect(order('triage')).toContain('a'));
  expect(order('draft')).not.toContain('a');
  expect(screen.getByRole('status')).toHaveTextContent('A moved to Triage.');
 });
 it('says where it cannot go instead of failing quietly',async()=>{
  const {reorder,transition}=mount();
  altKey(card('a'),'ArrowUp');
  expect(await screen.findByRole('alert')).toHaveTextContent(/already first/);
  altKey(card('r'),'ArrowRight');
  await waitFor(()=>expect(screen.getByRole('alert')).toHaveTextContent(/claimed/));
  expect(reorder).not.toHaveBeenCalled();expect(transition).not.toHaveBeenCalled();
 });
 it('ignores plain arrows, which belong to the page',()=>{
  const {reorder,transition}=mount();
  fireEvent.keyDown(card('a'),{key:'ArrowDown'});
  expect(reorder).not.toHaveBeenCalled();expect(transition).not.toHaveBeenCalled();
 });
 it('does not start a second move while one is still being saved',async()=>{
  let release:(v:Issue)=>void=()=>{};
  const reorder=vi.fn(()=>new Promise<Issue>(r=>{release=r}));
  mount({client:{reorder}});
  altKey(card('a'),'ArrowDown');
  await waitFor(()=>expect(reorder).toHaveBeenCalledTimes(1));
  altKey(card('b'),'ArrowDown');
  await waitFor(()=>expect(screen.getByRole('status')).toHaveTextContent(/Still saving/));
  expect(reorder).toHaveBeenCalledTimes(1);
  release({...base()[0],rank:'2500',revision:'2'});
  await waitFor(()=>expect(card('a')).not.toHaveAttribute('aria-busy'));
 });
});

describe('dragging',()=>{
 it('moves a card to another column',async()=>{
  const {transition}=mount();
  const data=dt();
  fireEvent.dragStart(card('a'),{dataTransfer:data});
  const col=document.querySelector('section[data-status="ready"]')!;
  fireEvent.dragOver(col,{dataTransfer:data});
  fireEvent.drop(col,{dataTransfer:data});
  await waitFor(()=>expect(transition).toHaveBeenCalledWith(expect.objectContaining({id:'a',to:'ready'})));
 });
 it('places a card next to another in the same priority group',async()=>{
  const {reorder}=mount();
  const data=dt();
  fireEvent.dragStart(card('a'),{dataTransfer:data});
  const target=card('c').parentElement!;
  dragAt('dragOver',target,data,5);dragAt('drop',target,data,5);
  await waitFor(()=>expect(reorder).toHaveBeenCalledWith(expect.objectContaining({id:'a',afterId:'c'})));
 });
 it('places before when dropped on the upper half',async()=>{
  const {reorder}=mount();
  const data=dt();
  fireEvent.dragStart(card('c'),{dataTransfer:data});
  const target=card('a').parentElement!;
  dragAt('dragOver',target,data,-5);dragAt('drop',target,data,-5);
  await waitFor(()=>expect(reorder).toHaveBeenCalledWith(expect.objectContaining({id:'c',beforeId:'a'})));
 });
 it('refuses to order across priority groups and explains',async()=>{
  const {reorder}=mount();
  const data=dt();
  fireEvent.dragStart(card('a'),{dataTransfer:data});
  const target=card('d').parentElement!;
  dragAt('dragOver',target,data,5);dragAt('drop',target,data,5);
  expect(await screen.findByRole('alert')).toHaveTextContent(/priority group.*change the priority/);
  expect(reorder).not.toHaveBeenCalled();
 });
 it('will not drop work into progress, review or done',async()=>{
  const {transition}=mount({issues:[...base(),mk('p','in_progress','high',6000)]});
  const data=dt();
  fireEvent.dragStart(card('a'),{dataTransfer:data});
  const col=document.querySelector('section[data-status="in_progress"]')!;
  fireEvent.dragOver(col,{dataTransfer:data});fireEvent.drop(col,{dataTransfer:data});
  expect(await screen.findByRole('alert')).toHaveTextContent(/claimed/);
  expect(transition).not.toHaveBeenCalled();
 });
});

describe('a move that changes status and places the card',()=>{
 it('places it against the revision the status change produced, not the one it started with',async()=>{
  const reorder=vi.fn(async()=>({...base()[0],status:'triage' as const,rank:'1',revision:'3'}));
  const transition=vi.fn(async()=>({...base()[0],status:'triage' as const,revision:'2'}));
  mount({client:{reorder,transition}});
  const data=dt();
  fireEvent.dragStart(card('a'),{dataTransfer:data});
  const target=card('e').parentElement!;
  dragAt('dragOver',target,data,-1);dragAt('drop',target,data,-1);
  await waitFor(()=>expect(reorder).toHaveBeenCalledTimes(1));
  expect((transition.mock.calls[0] as unknown[])[0]).toMatchObject({id:'a',to:'triage',expectedRevision:'1'});
  expect((reorder.mock.calls[0] as unknown[])[0]).toMatchObject({id:'a',beforeId:'e',expectedRevision:'2'});
  await waitFor(()=>expect(order('triage')[0]).toBe('a'));
 });
});

describe('when the service says no',()=>{
 it('leaves the card where it was and shows exactly what Ready is missing',async()=>{
  const u=userEvent.setup();
  const {onOpen}=mount({client:{transition:vi.fn(async()=>{throw readinessErr()})}});
  altKey(card('e'),'ArrowRight');
  const alert=await screen.findByRole('alert');
  expect(alert).toHaveTextContent(/E is not ready yet, so it stayed where it was/);
  expect(alert).toHaveTextContent('List at least one acceptance criterion');
  expect(order('triage')).toContain('e');expect(order('ready')).not.toContain('e');
  await u.click(screen.getByRole('button',{name:'OPEN IT TO FIX'}));
  expect(onOpen).toHaveBeenCalledWith(expect.objectContaining({id:'e'}));
 });
 it('refreshes and asks to try again when the issue changed elsewhere',async()=>{
  const get=vi.fn(async()=>({...base()[0],title:'Changed elsewhere',revision:'9'}));
  mount({client:{transition:vi.fn(async()=>{throw err('revision_conflict')}),get}});
  altKey(card('a'),'ArrowRight');
  expect(await screen.findByRole('alert')).toHaveTextContent(/A was changed elsewhere.*try the move again/);
  await waitFor(()=>expect(screen.getByText('Changed elsewhere')).toBeInTheDocument());
 });
 it('refreshes the whole board when the neighbor it was placed next to has changed',async()=>{
  const {onRefresh}=mount({client:{reorder:vi.fn(async()=>{throw err('rank_conflict')})}});
  altKey(card('a'),'ArrowDown');
  expect(await screen.findByRole('alert')).toHaveTextContent(/has changed.*try again/);
  expect(onRefresh).toHaveBeenCalled();
 });
 it('keeps a status change that succeeded when the placement afterwards fails, and says so',async()=>{
  mount({client:{reorder:vi.fn(async()=>{throw err('rank_conflict','neighbor left')})}});
  const data=dt();
  fireEvent.dragStart(card('a'),{dataTransfer:data});
  const target=card('e').parentElement!;
  dragAt('dragOver',target,data,-1);dragAt('drop',target,data,-1);
  expect(await screen.findByRole('alert')).toHaveTextContent(/E?A moved to Triage, but could not be placed there.*The status did change/);
  expect(order('triage')).toContain('a');
 });
 it('treats an order that did not change as success',async()=>{
  mount({client:{reorder:vi.fn(async()=>{throw err('no_change')})}});
  altKey(card('a'),'ArrowDown');
  await waitFor(()=>expect(card('a')).not.toHaveAttribute('aria-busy'));
  expect(screen.queryByRole('alert')).toBeNull();
 });
});

describe('read-only and filtered',()=>{
 it('gives a caller who cannot edit no way to move anything',()=>{
  const {reorder,transition}=mount({canEdit:false});
  expect(card('a')).toHaveAttribute('draggable','false');
  expect(screen.queryByLabelText('Select A')).toBeNull();
  expect(screen.queryByText(/Drag a card to move it/)).toBeNull();
  altKey(card('a'),'ArrowDown');
  expect(reorder).not.toHaveBeenCalled();expect(transition).not.toHaveBeenCalled();
 });
 it('explains how ordering works on a filtered board',()=>{
  mount({filtered:true});
  expect(screen.getByText(/hidden by the filter keep their order/)).toBeInTheDocument();
 });
});

describe('bulk moves',()=>{
 it('are independent: some move, some do not, and the failures stay selected with their reasons',async()=>{
  const u=userEvent.setup();
  const transition=vi.fn(async(i:{id:string;to:Issue['status'];expectedRevision:string})=>{if(i.id==='b')throw readinessErr();return {...base().find(x=>x.id===i.id)!,status:i.to,revision:'2'}});
  mount({client:{transition}});
  for(const id of ['a','b','c'])await u.click(screen.getByLabelText(`Select ${id.toUpperCase()}`));
  expect(screen.getByRole('toolbar',{name:'Bulk actions'})).toHaveTextContent('3 selected');
  await u.click(screen.getByRole('button',{name:'MOVE TO TRIAGE'}));
  await waitFor(()=>expect(transition).toHaveBeenCalledTimes(3));
  expect(await screen.findByText(/2 moved to Triage, 1 could not move and stay selected/)).toBeInTheDocument();
  expect(order('triage')).toEqual(expect.arrayContaining(['a','c']));expect(order('draft')).toContain('b');
  expect(screen.getByLabelText('Select B')).toBeChecked();expect(screen.getByLabelText('Select A')).not.toBeChecked();
  expect(screen.getByRole('toolbar')).toHaveTextContent('1 selected');
  expect(within(screen.getByText(/could not move and stay selected/).closest('.notice')!).getByText(/Not ready: priority/)).toBeInTheDocument();
  const ops=transition.mock.calls.map(c=>(c[0] as unknown as {operationId:string}).operationId);
  expect(new Set(ops).size).toBe(3); // one operation per issue
 });
 it('skips what is already there and refuses what cannot move, without stopping',async()=>{
  const u=userEvent.setup();
  const {transition}=mount({issues:[...base(),mk('p','in_progress','high',7000)]});
  await u.click(screen.getByLabelText('Select E'));await u.click(screen.getByLabelText('Select P'));await u.click(screen.getByLabelText('Select A'));
  await u.click(screen.getByRole('button',{name:'MOVE TO TRIAGE'}));
  expect(await screen.findByText(/2 moved to Triage, 1 could not move/)).toBeInTheDocument(); // e is already there (counts as done), a moves, p cannot
  expect(transition).toHaveBeenCalledTimes(1);
  expect(screen.getByText(/cannot move there/)).toBeInTheDocument();
 });
});
