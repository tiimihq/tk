import {afterEach,describe,expect,it,vi} from 'vitest';
import {cleanup,fireEvent,render,screen,waitFor,within} from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import {Issues} from './views/Issues';
import {fakeClient,human,agentHello,issue} from './testkit';
import {filtersOf,nextIndex,NO_FILTERS,queryOf,sameQuery,totalLine,windowRange} from '../../../packages/ui/search';
import type {Issue,Match,Query,Results,SavedView} from '../../../packages/client';

afterEach(()=>cleanup());

const many=(n:number,from=0):Issue[]=>Array.from({length:n},(_,k)=>issue({id:`i${from+k}`,identifier:`TI-${from+k+1}`,title:`Issue number ${from+k+1}`,status:'draft'}));
const results=(issues:Issue[],o:Partial<Results>={}):Results=>({issues,hasMore:false,coverage:'local-workspace',total:issues.length,totalCapped:false,matches:[],...o});

function mount(c:Record<string,unknown>={},hello=human){
 const search=vi.fn(async(_q:Query)=>results(many(3)));
 const client=fakeClient({search,...c});
 render(<Issues client={client} hello={hello} tick={0} onOpen={()=>{}} onChanged={()=>{}}/>);
 return {client,search:(c.search as typeof search)??search};
}
const lastQ=(search:ReturnType<typeof vi.fn>)=>search.mock.calls[search.mock.calls.length-1][0] as Query;

describe('search wording and helpers',()=>{
 it('turns the filters into one query and back, and says what a view uses that the list cannot show',()=>{
  const q=queryOf('login',{status:'open',type:'bug',priority:'high',owner:'me',executor:'agent'});
  expect(q).toEqual({text:'login',open:true,type:'bug',priority:'high',ownerId:'me',executorKind:'agent'});
  expect(queryOf('',{...NO_FILTERS,status:'ready',executor:'me'})).toEqual({text:'',status:'ready',executorId:'me'});
  expect(queryOf('',NO_FILTERS)).toEqual({text:''});
  const back=filtersOf({...q,projectId:'p1',reviewerId:'x'});
  expect(back.filters).toEqual({status:'open',type:'bug',priority:'high',owner:'me',executor:'agent'});
  expect(back.hidden).toEqual(['a reviewer','a project']);
  expect(filtersOf({text:'x',executorId:'someone'}).hidden).toEqual(['a particular executor']);
  const owned=filtersOf({text:'',ownerId:'someone'});
  expect(owned.filters.owner).toBe('');expect(owned.hidden).toEqual(['a particular owner']);
 });
 it('compares queries by what they ask, not by spacing, paging or sort',()=>{
  expect(sameQuery({text:' login '},{text:'login',limit:100,offset:200,sort:'rank'})).toBe(true);
  expect(sameQuery({text:'',open:false},{text:''})).toBe(true);
  expect(sameQuery({text:'a',type:'bug'},{text:'a'})).toBe(false);
 });
 it('draws only the rows in view, and moves by key within bounds',()=>{
  expect(windowRange(0,560,56,1000,0)).toEqual({start:0,end:10});
  expect(windowRange(5600,560,56,1000,2)).toEqual({start:98,end:112});
  expect(windowRange(0,560,56,3)).toEqual({start:0,end:3});
  expect(windowRange(0,0,56,0)).toEqual({start:0,end:0});
  expect(nextIndex(-1,'ArrowDown',5)).toBe(0);expect(nextIndex(4,'ArrowDown',5)).toBe(4);expect(nextIndex(0,'ArrowUp',5)).toBe(0);
  expect(nextIndex(2,'End',5)).toBe(4);expect(nextIndex(3,'Home',5)).toBe(0);expect(nextIndex(0,'PageDown',50,10)).toBe(10);expect(nextIndex(5,'PageUp',50,10)).toBe(0);
  expect(nextIndex(1,'a',5)).toBeNull();expect(nextIndex(0,'ArrowDown',0)).toBeNull();
 });
 it('says how many match, and "at least" when the count stopped',()=>{
  expect(totalLine({total:3},3)).toBe('3 issues');expect(totalLine({total:1},1)).toBe('1 issue');
  expect(totalLine({total:250},100)).toBe('Showing 100 of 250 issues');
  expect(totalLine({total:10000,totalCapped:true},100)).toBe('Showing 100 of at least 10,000 issues');
 });
});

describe('the issue list',()=>{
 it('lets a filter replace what a view set for the same control',async()=>{
  const u=userEvent.setup();
  const view:SavedView={id:'v1',name:'Mine',query:{text:'',executorId:'me',ownerId:'me'},createdBy:'p1',createdAt:'',updatedAt:'',revision:'1'};
  const {search}=mount({views:async()=>[view]});
  await screen.findByText('Issue number 1');
  expect(screen.queryByRole('combobox',{name:'Status'})).toBeNull();
  await userEvent.click(screen.getByRole('button',{name:'Filters'}));
  await u.selectOptions(screen.getByLabelText('Saved view'),'v1');
  await waitFor(()=>expect(lastQ(search)).toMatchObject({executorId:'me',ownerId:'me'}));
  await u.selectOptions(screen.getByLabelText('Who does it'),'agent');
  await u.selectOptions(screen.getByLabelText('Owner'),'');
  await waitFor(()=>expect(lastQ(search)).toEqual({text:'',executorKind:'agent',limit:100,offset:0}));
 });
 it('sends every filter with the words, together',async()=>{
  const u=userEvent.setup();
  const {search}=mount();
  await screen.findByText('Issue number 1');
  expect(screen.queryByRole('combobox',{name:'Status'})).toBeNull();
  await userEvent.click(screen.getByRole('button',{name:'Filters'}));
  await u.selectOptions(screen.getByLabelText('Status'),'open');
  await u.selectOptions(screen.getByLabelText('Type'),'bug');
  await u.selectOptions(screen.getByLabelText('Priority'),'high');
  await u.selectOptions(screen.getByLabelText('Owner'),'me');
  await u.selectOptions(screen.getByLabelText('Who does it'),'agent');
  await u.type(screen.getByLabelText('Search issues'),'login');
  await waitFor(()=>expect(lastQ(search)).toEqual({text:'login',open:true,type:'bug',priority:'high',ownerId:'me',executorKind:'agent',limit:100,offset:0}));
  await u.selectOptions(screen.getByLabelText('Who does it'),'none');
  await waitFor(()=>expect(lastQ(search).executorKind).toBe('none'));
  await u.selectOptions(screen.getByLabelText('Who does it'),'me');
  await waitFor(()=>expect(lastQ(search)).toMatchObject({executorId:'me'}));
  expect(lastQ(search).executorKind).toBeUndefined();
 });
 it('says the total and marks the matched words, keeping text as text',async()=>{
  const hit:Match[]=[{issueId:'i0',reason:'text',fields:['title','description'],title:[{text:'Persist '},{text:'drafts',hit:true}],snippet:[{text:'…the '},{text:'draft',hit:true},{text:' is <b>written</b>'}]}];
  mount({search:vi.fn(async()=>results([issue({id:'i0',identifier:'TI-1',title:'Persist drafts'})],{total:250,hasMore:true,matches:hit}))});
  const row=(await screen.findAllByRole('listitem'))[0];
  expect(within(row).getByText('drafts').tagName).toBe('MARK');
  expect(within(row).getByText('draft').tagName).toBe('MARK');
  expect(row.querySelector('b')).toBeNull(); // the markup is characters on screen
  expect(row).toHaveTextContent('is <b>written</b>');
  expect(screen.getByText('Showing 1 of 250 issues')).toBeInTheDocument();
 });
 it('draws only the rows in view of a long list, and the rest as it scrolls',async()=>{
  mount({search:vi.fn(async()=>results(many(500),{total:500}))});
  const list=await screen.findByRole('list',{name:'Issues'});
  await within(list).findByText('Issue number 1');
  const drawn=within(list).getAllByRole('listitem').length;
  expect(drawn).toBeLessThan(40);
  expect(within(list).getAllByRole('button')[0]).toHaveAttribute('aria-setsize','500');
  list.scrollTop=56*300;fireEvent.scroll(list);
  expect(await within(list).findByText('Issue number 301')).toBeInTheDocument();
  expect(within(list).queryByText('Issue number 1')).toBeNull();
 });
 it('loads the next page near the end and by button, without repeating any issue',async()=>{
  const u=userEvent.setup();
  const search=vi.fn(async(q:Query)=>q.offset===0?results(many(100),{hasMore:true,total:150}):results([...many(50,100),...many(1,99)],{total:150}));
  mount({search});
  const list=await screen.findByRole('list',{name:'Issues'});
  await within(list).findByText('Issue number 1');
  await u.click(screen.getByRole('button',{name:'LOAD MORE'}));
  await waitFor(()=>expect(search).toHaveBeenCalledWith(expect.objectContaining({offset:100})));
  await screen.findByText('150 issues');
  expect(screen.queryByRole('button',{name:'LOAD MORE'})).toBeNull();
  list.scrollTop=56*149;fireEvent.scroll(list);
  expect(await within(list).findByText('Issue number 150')).toBeInTheDocument();
  expect(within(list).getAllByRole('button')[0]).toHaveAttribute('aria-setsize','150'); // issue 100 came back twice and is listed once
 });
 it('asks for more on its own when scrolled to the end',async()=>{
  const search=vi.fn(async(q:Query)=>q.offset===0?results(many(100),{hasMore:true,total:200}):results(many(100,100),{total:200}));
  mount({search});
  const list=await screen.findByRole('list',{name:'Issues'});
  await within(list).findByText('Issue number 1');
  list.scrollTop=56*95;fireEvent.scroll(list);
  await waitFor(()=>expect(search).toHaveBeenCalledWith(expect.objectContaining({offset:100})));
 });
 it('moves between rows by keyboard, and / and Escape work the search box',async()=>{
  const u=userEvent.setup();
  const onOpen=vi.fn();
  const client=fakeClient({search:vi.fn(async()=>results(many(200),{total:200}))});
  render(<Issues client={client} hello={human} tick={0} onOpen={onOpen} onChanged={()=>{}}/>);
  const list=await screen.findByRole('list',{name:'Issues'});
  await within(list).findByText('Issue number 1');
  const first=within(list).getAllByRole('button')[0];
  expect(first).toHaveAttribute('tabindex','0');
  expect(within(list).getAllByRole('button').filter(b=>b.getAttribute('tabindex')==='0').length).toBe(1); // one stop in the tab order
  expect(fireEvent.keyDown(first,{key:'ArrowDown'})).toBe(false); // the key moves focus and does not also scroll the page
  first.focus();
  first.focus();
  await u.keyboard('{ArrowDown}');
  await u.keyboard('{ArrowDown}');
  expect(document.activeElement).toHaveTextContent('Issue number 3');
  await u.keyboard('{End}');
  await waitFor(()=>expect(document.activeElement).toHaveTextContent('Issue number 200'));
  await u.keyboard('{Home}');
  await waitFor(()=>expect(document.activeElement).toHaveTextContent('Issue number 1'));
  // "/" from anywhere but a field goes to search; Escape clears it.
  (document.activeElement as HTMLElement).blur();
  await u.keyboard('/');
  const box=screen.getByLabelText('Search issues');
  expect(document.activeElement).toBe(box);
  await u.type(box,'a/b');
  expect(box).toHaveValue('a/b'); // typing "/" in a field is just a character
  await u.keyboard('{Escape}');
  expect(box).toHaveValue('');
  // Enter on a row opens it.
  within(list).getAllByRole('button')[0].focus();
  await u.keyboard('{Enter}');
  expect(onOpen).toHaveBeenCalledWith('i0');
 });
 it('opens a saved view, keeps what it narrows by that has no control here, and saves changes to it',async()=>{
  const u=userEvent.setup();
  const view:SavedView={id:'v1',name:'Agent bugs',query:{text:'crash',type:'bug',executorKind:'agent',projectId:'p1'},createdBy:'p1',createdAt:'',updatedAt:'',revision:'3'};
  const updateView=vi.fn(async(i:{query:unknown})=>({...view,query:i.query,revision:'4'}));
  const {search}=mount({views:async()=>[view],updateView});
  await screen.findByText('Issue number 1');
  expect(screen.queryByRole('combobox',{name:'Status'})).toBeNull();
  await userEvent.click(screen.getByRole('button',{name:'Filters'}));
  await u.selectOptions(screen.getByLabelText('Saved view'),'v1');
  await waitFor(()=>expect(lastQ(search)).toEqual({text:'crash',type:'bug',executorKind:'agent',projectId:'p1',limit:100,offset:0}));
  expect(screen.getByLabelText('Search issues')).toHaveValue('crash');
  expect(screen.getByLabelText('Type')).toHaveValue('bug');
  expect(screen.getByText('This view also narrows by a project; that still applies here.')).toBeInTheDocument();
  expect(screen.getByRole('button',{name:'SAVE AS VIEW…'})).toBeInTheDocument(); // nothing changed yet
  await u.selectOptions(screen.getByLabelText('Priority'),'high');
  await u.click(await screen.findByRole('button',{name:'SAVE CHANGES…'}));
  expect(screen.getByLabelText('View name')).toHaveValue('Agent bugs');
  await u.click(screen.getByRole('button',{name:'SAVE'}));
  await waitFor(()=>expect(updateView).toHaveBeenCalledTimes(1));
  expect(updateView.mock.calls[0][0]).toMatchObject({id:'v1',expectedRevision:'3',query:{text:'crash',type:'bug',priority:'high',executorKind:'agent',projectId:'p1'}});
  expect((updateView.mock.calls[0][0] as {query:{sort?:string;limit?:number}}).query.sort).toBeUndefined();
  expect(await screen.findByRole('status')).toHaveTextContent('Saved “Agent bugs”.');
 });
 it('saves the current search as a new view, and deletes one only after saying no issue changes',async()=>{
  const u=userEvent.setup();
  let list:SavedView[]=[];
  const createView=vi.fn(async(i:{name:string;query:SavedView['query']})=>{const v={id:'v9',name:i.name,query:i.query,createdBy:'p1',createdAt:'',updatedAt:'',revision:'1'};list=[v];return v});
  const deleteView=vi.fn(async()=>{const v=list[0];list=[];return v});
  mount({views:async()=>list,createView,deleteView});
  await screen.findByText('Issue number 1');
  expect(screen.queryByRole('combobox',{name:'Status'})).toBeNull();
  await userEvent.click(screen.getByRole('button',{name:'Filters'}));
  expect(screen.getByRole('button',{name:'SAVE AS VIEW…'})).toBeDisabled(); // nothing to save yet
  await u.selectOptions(screen.getByLabelText('Owner'),'me');
  await u.click(screen.getByRole('button',{name:'SAVE AS VIEW…'}));
  await u.type(screen.getByLabelText('View name'),'Mine');
  await u.click(screen.getByRole('button',{name:'SAVE'}));
  await waitFor(()=>expect(createView).toHaveBeenCalledWith(expect.objectContaining({name:'Mine',query:{text:'',ownerId:'me'}})));
  await waitFor(()=>expect(screen.getByLabelText('Saved view')).toHaveValue('v9'));
  await u.click(screen.getByRole('button',{name:'DELETE VIEW…'}));
  expect(screen.getByText(/Only the saved search goes; no issue changes/)).toBeInTheDocument();
  expect(deleteView).not.toHaveBeenCalled();
  await u.click(screen.getByRole('button',{name:'DELETE'}));
  await waitFor(()=>expect(deleteView).toHaveBeenCalledWith(expect.objectContaining({id:'v9',expectedRevision:'1'})));
  expect(await screen.findByRole('status')).toHaveTextContent('Deleted the view “Mine”. No issue changed.');
 });
 it('lets an agent use views but not change them',async()=>{
  const view:SavedView={id:'v1',name:'Mine',query:{text:'',executorId:'me'},createdBy:'p1',createdAt:'',updatedAt:'',revision:'1'};
  mount({views:async()=>[view]},agentHello);
  await screen.findByText('Issue number 1');
  expect(screen.queryByRole('combobox',{name:'Status'})).toBeNull();
  await userEvent.click(screen.getByRole('button',{name:'Filters'}));
  expect(screen.getByLabelText('Saved view')).toBeInTheDocument();
  expect(screen.queryByRole('button',{name:/SAVE AS VIEW|DELETE VIEW/})).toBeNull();
 });
 it('says when text search is incomplete, and a person can rebuild it',async()=>{
  const u=userEvent.setup();
  const rebuildSearch=vi.fn(async()=>({issues:3,indexed:3,missing:0,orphaned:0,outdated:0,current:true,checkedAt:''}));
  mount({searchStatus:async()=>({issues:3,indexed:2,missing:1,orphaned:0,outdated:1,current:false,checkedAt:''}),rebuildSearch});
  const alert=await screen.findByRole('alert');
  expect(alert).toHaveTextContent('Text search is not complete: 1 issue is missing from it, 1 outdated. Filters and issue numbers still work.');
  await u.click(within(alert).getByRole('button',{name:'REBUILD SEARCH'}));
  await waitFor(()=>expect(screen.queryByRole('alert')).toBeNull());
  expect(rebuildSearch).toHaveBeenCalledTimes(1);
  cleanup();
  mount({searchStatus:async()=>({issues:3,indexed:2,missing:1,orphaned:0,outdated:0,current:false,checkedAt:''})},agentHello);
  expect(await screen.findByRole('alert')).toHaveTextContent('A person can rebuild it.');
 });
 it('says nothing matched, differently from an empty workspace',async()=>{
  const u=userEvent.setup();
  mount({search:vi.fn(async()=>results([]))});
  expect(await screen.findByText('A fresh page.')).toBeInTheDocument();
  await u.selectOptions(screen.getByLabelText('Type'),'bug');
  expect(await screen.findByText('No matching issues.')).toBeInTheDocument();
 });
});
