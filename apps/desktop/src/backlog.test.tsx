// F09: the backlog and triage. The list is ordered work that is not committed; the preview carries the decisions.
import {afterEach,describe,expect,it,vi} from 'vitest';
import {cleanup,fireEvent,render,screen,waitFor,within} from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import {App} from './App';
import {agent,fakeClient,issue,person} from './testkit';
import {inDays} from './views/Backlog';
import {parseRoute} from '../../../packages/ui/format';
import {parseLink} from '../../../packages/ui/links';
import type {Issue,IssueProvenance,Query,Readiness} from '../../../packages/client';

afterEach(()=>{cleanup();location.hash=''});

const report=issue({id:'t1',identifier:'TI-31',title:'Login test fails on Mondays',status:'triage',priority:'high',creatorId:'a1',ownerId:null,revision:'3'});
const second=issue({id:'t2',identifier:'TI-32',title:'Typo on the settings page',status:'triage',priority:'high',creatorId:'p1',ownerId:null,revision:'1'});
const later=issue({id:'t3',identifier:'TI-33',title:'Upgrade the SDK',status:'triage',priority:'low',creatorId:'a1',deferredUntil:'2030-01-01',revision:'2'});
const draft=issue({id:'d1',identifier:'TI-40',title:'Cache the search index',status:'draft',priority:'medium',revision:'5'});
const ready=issue({id:'r1',identifier:'TI-50',title:'Persist drafts',status:'ready',priority:'high',revision:'7'});
const minor=issue({id:'t4',identifier:'TI-34',title:'Tooltip wording',status:'triage',priority:'medium',creatorId:'p1',revision:'1'});
const all=[report,second,minor,later,draft,ready];

/** Answers searches the way the service does for the filters the backlog uses. */
function searchOver(list:Issue[]){
 return vi.fn(async(q:Query)=>{
  const hit=list.filter(i=>(!q.status||i.status===q.status)&&(q.deferred!=='hide'||!i.deferredUntil)&&(q.deferred!=='only'||!!i.deferredUntil)&&(!q.text||i.title.toLowerCase().includes(q.text.toLowerCase())||i.identifier===q.text.toUpperCase()));
  return {issues:hit.slice(q.offset,q.offset+q.limit),hasMore:false,coverage:'local-workspace' as const,total:hit.length};
 });
}
const filed:IssueProvenance={issueId:'t1',creatorId:'a1',creatorKind:'agent',filedVia:'agent',sourceAttemptId:'att-9f3c2a1b77',sourceIssueId:'i5',sourceIssue:'TI-5',dedupeKey:null,mergedInto:null,duplicates:[],decisions:[]};
const notReady:Readiness={ready:false,missing:[{field:'acceptance',code:'required',message:'List at least one acceptance criterion'}],blocked:false,blockedBy:[],executable:true};

function mount(o:Record<string,unknown>={},hash='#/backlog'){
 location.hash=hash;
 const client=fakeClient({search:searchOver(all),teammates:async()=>[person(),agent()],provenance:vi.fn(async(id:string)=>id==='t1'?filed:{...filed,issueId:id,creatorKind:'human',filedVia:null,sourceAttemptId:null,sourceIssue:null,sourceIssueId:null}),
  readiness:vi.fn(async()=>({ready:true,missing:[],blocked:false,blockedBy:[],executable:true})),...o});
 render(<App client={client}/>);
 return client;
}
const open=async(u:ReturnType<typeof userEvent.setup>,name:RegExp)=>{await u.click(await screen.findByRole('button',{name}));return screen.findByRole('complementary',{name:'Preview'})};

describe('the backlog',()=>{
 it('is its own screen, with what waits in each view and in Triage on its tab',async()=>{
  mount();
  expect(await screen.findByRole('heading',{level:1,name:'Backlog'})).toBeInTheDocument();
  const views=screen.getByRole('group',{name:'Backlog views'});
  await waitFor(()=>expect(within(views).getByRole('button',{name:'Triage, 3 waiting'})).toHaveAttribute('aria-pressed','true'));
  expect(within(views).getByRole('button',{name:'Deferred, 1 waiting'})).toBeInTheDocument();
  expect(within(views).getByRole('button',{name:'Ready, unscheduled, 1 waiting'})).toBeInTheDocument();
  expect(within(screen.getByRole('navigation',{name:'Workspace navigation'})).getByRole('button',{name:'Backlog (3)'})).toBeInTheDocument();
  // The triage queue leaves out deferred reports; who filed a report is on its row.
  const list=screen.getByRole('list',{name:'Triage issues'});
  expect(within(list).getByText('Login test fails on Mondays')).toBeInTheDocument();
  expect(within(list).queryByText('Upgrade the SDK')).toBeNull();
  expect(within(list).getByText('Filed by Atlas')).toBeInTheDocument();
  expect(parseRoute('#/backlog/TI-31')).toEqual({name:'backlog',id:'TI-31'});
  expect(parseLink('tiimi://backlog')).toEqual({kind:'screen',screen:'backlog'});
 });
 it('previews a report with where it came from, so an agent discovery shows its author and run',async()=>{
  const u=userEvent.setup();
  mount();
  const pane=await open(u,/Login test fails on Mondays/);
  expect(within(pane).getByRole('heading',{name:'Login test fails on Mondays'})).toBeInTheDocument();
  expect(await within(pane).findByText(/while working on/)).toHaveTextContent('Filed by ✳ Atlas (agent) on its own while working on TI-5 in run att-9f3c.');
  expect(within(pane).getByRole('link',{name:'Open the full issue'})).toHaveAttribute('href','#/issues/t1');
  expect(location.hash).toBe('#/backlog/t1');
 });
 it('accepts a report into the backlog and moves on to the next one',async()=>{
  const u=userEvent.setup();
  const transition=vi.fn(async()=>({...report,status:'draft' as const,revision:'4'}));
  mount({transition});
  const pane=await open(u,/Login test fails on Mondays/);
  await u.click(within(pane).getByRole('button',{name:'ACCEPT'}));
  await waitFor(()=>expect(transition).toHaveBeenCalledWith(expect.objectContaining({id:'t1',expectedRevision:'3',to:'draft'})));
  expect(await screen.findByText('TI-31 accepted into the backlog as a draft.')).toBeInTheDocument();
  await waitFor(()=>expect(location.hash).toBe('#/backlog/t2'));
 });
 it('declines only with a reason, and a retried decline is the same request',async()=>{
  const u=userEvent.setup();
  let n=0;
  const decline=vi.fn(async()=>{if(n++===0)throw new Error('unavailable: The service is busy.');return {...report,status:'canceled' as const}});
  mount({decline});
  const pane=await open(u,/Login test fails on Mondays/);
  await u.click(within(pane).getByRole('button',{name:'DECLINE…'}));
  const button=within(pane).getByRole('button',{name:'DECLINE'});
  expect(button).toBeDisabled();
  await u.type(within(pane).getByLabelText('Why is it declined?'),'Works as intended: the test server restarts nightly');
  await u.click(button);
  expect(await within(pane).findByText('The service is busy.')).toBeInTheDocument();
  await u.click(within(pane).getByRole('button',{name:'DECLINE'}));
  await waitFor(()=>expect(decline).toHaveBeenCalledTimes(2));
  const [a,b]=decline.mock.calls.map(c=>(c as unknown[])[0] as {operationId:string;reason:string;expectedRevision:string});
  expect(a.operationId).toBe(b.operationId);
  expect(b).toMatchObject({reason:'Works as intended: the test server restarts nightly',expectedRevision:'3'});
  expect(await screen.findByText('TI-31 declined. The reason is kept on the issue.')).toBeInTheDocument();
 });
 it('defers to a date, and brings a deferred report back',async()=>{
  const u=userEvent.setup();
  const deferIssue=vi.fn(async()=>report);
  mount({deferIssue});
  let pane=await open(u,/Login test fails on Mondays/);
  await u.click(within(pane).getByRole('button',{name:'DEFER…'}));
  expect(within(pane).getByLabelText('Back in Triage on')).toHaveValue(inDays(7));
  await u.click(within(pane).getByRole('button',{name:'IN A MONTH'}));
  await u.type(within(pane).getByLabelText('Why wait? (optional)'),'after the SDK release');
  await u.click(within(pane).getByRole('button',{name:'DEFER'}));
  await waitFor(()=>expect(deferIssue).toHaveBeenCalledWith(expect.objectContaining({id:'t1',until:inDays(30),reason:'after the SDK release'})));
  await u.click(within(screen.getByRole('group',{name:'Backlog views'})).getByRole('button',{name:/^Deferred/}));
  pane=await open(u,/Upgrade the SDK/);
  expect(within(pane).getByText('deferred until 2030-01-01')).toBeInTheDocument();
  expect(within(pane).queryByRole('button',{name:'ACCEPT'})).toBeNull();
  await u.click(within(pane).getByRole('button',{name:'BRING BACK NOW'}));
  await waitFor(()=>expect(deferIssue).toHaveBeenLastCalledWith(expect.objectContaining({id:'t3',until:''})));
 });
 it('folds a duplicate into the issue it repeats, with a reason',async()=>{
  const u=userEvent.setup();
  const mergeDuplicate=vi.fn(async()=>({duplicate:{...report,status:'canceled' as const},into:second}));
  const client=mount({mergeDuplicate});
  const pane=await open(u,/Login test fails on Mondays/);
  await u.click(within(pane).getByRole('button',{name:'DUPLICATE OF…'}));
  // The report itself is never offered as the issue it repeats.
  await u.type(within(pane).getByLabelText('The issue it repeats'),'login');
  await waitFor(()=>expect(client.search).toHaveBeenCalledWith(expect.objectContaining({text:'login',open:true})));
  await new Promise(r=>setTimeout(r,250));
  expect(within(pane).queryByRole('radio',{name:/TI-31/})).toBeNull();
  await u.clear(within(pane).getByLabelText('The issue it repeats'));
  await u.type(within(pane).getByLabelText('The issue it repeats'),'typo');
  await u.click(await within(pane).findByRole('radio',{name:/TI-32/}));
  await u.type(within(pane).getByLabelText('Why is it the same?'),'same page');
  await u.click(within(pane).getByRole('button',{name:'MERGE INTO TI-32'}));
  await waitFor(()=>expect(mergeDuplicate).toHaveBeenCalledWith(expect.objectContaining({id:'t1',intoId:'t2',reason:'same page',expectedRevision:'3'})));
  expect(await screen.findByText('TI-31 merged into TI-32 as a duplicate.')).toBeInTheDocument();
 });
 it('says what is missing before work can be Ready, and plans Ready work into a sprint',async()=>{
  const u=userEvent.setup();
  const addToSprint=vi.fn(async()=>({}));
  const sprint={id:'s1',name:'Sprint 12',state:'planned',startDay:'2027-02-01',endDay:'2027-02-14'};
  const client=mount({readiness:vi.fn(async()=>notReady),addToSprint,sprints:vi.fn(async(q:{state:string})=>q.state==='planned'?[sprint]:[])});
  let pane=await open(u,/Login test fails on Mondays/);
  expect(await within(pane).findByText('List at least one acceptance criterion')).toBeInTheDocument();
  expect(within(pane).getByRole('button',{name:'MOVE TO READY'})).toBeDisabled();
  await u.click(within(screen.getByRole('group',{name:'Backlog views'})).getByRole('button',{name:/^Ready, unscheduled/}));
  // Ready work already in a sprint is planned: the view asks only for unscheduled work.
  expect(client.search).toHaveBeenCalledWith(expect.objectContaining({status:'ready',unscheduled:true,sort:'rank'}));
  pane=await open(u,/Persist drafts/);
  await u.click(within(pane).getByRole('button',{name:'ADD TO SPRINT…'}));
  expect(await within(pane).findByRole('option',{name:/Sprint 12 \(planned/})).toBeInTheDocument();
  await u.click(within(pane).getByRole('button',{name:'ADD TO SPRINT'}));
  await waitFor(()=>expect(addToSprint).toHaveBeenCalledWith(expect.objectContaining({sprintId:'s1',issueIds:['r1']})));
  expect(await screen.findByText('TI-50 added to Sprint 12.')).toBeInTheDocument();
 });
 it('assesses priority and owner in place, and orders work within its priority',async()=>{
  const u=userEvent.setup();
  const update=vi.fn(async(i:{priority?:string})=>({...report,priority:(i.priority??'high') as Issue['priority'],revision:'4'}));
  const reorder=vi.fn(async()=>({...second,revision:'2'}));
  mount({update,reorder});
  let pane=await open(u,/Login test fails on Mondays/);
  await u.selectOptions(within(pane).getByLabelText('Priority'),'urgent');
  await waitFor(()=>expect(update).toHaveBeenCalledWith(expect.objectContaining({id:'t1',expectedRevision:'3',priority:'urgent'})));
  // TI-32 sits under TI-31 in the same priority, so it can move up; TI-31 is already first.
  pane=await open(u,/Typo on the settings page/);
  await u.click(within(pane).getByRole('button',{name:'UP'}));
  await waitFor(()=>expect(reorder).toHaveBeenCalledWith(expect.objectContaining({id:'t2',beforeId:'t1'})));
  expect(within(pane).getByRole('button',{name:'DOWN'})).toBeDisabled(); // the next one is medium
  // Order is within a priority: a medium issue cannot move above high ones without changing its priority.
  pane=await open(u,/Tooltip wording/);
  expect(within(pane).getByRole('button',{name:'UP'})).toBeDisabled();
  expect(within(pane).getByRole('button',{name:'TOP'})).toBeDisabled();
  expect(within(pane).getByText(/The only medium issue here/)).toBeInTheDocument();
 });
 it('shows an agent the backlog without the decisions, which are a person’s',async()=>{
  const u=userEvent.setup();
  mount({hello:async()=>({protocol:1,workspaceId:'w',actor:{id:'a1',kind:'agent'}})});
  expect(await screen.findByText(/you can read the backlog/)).toBeInTheDocument();
  const pane=await open(u,/Login test fails on Mondays/);
  expect(within(pane).queryByRole('group',{name:/Decide on/})).toBeNull();
  expect(within(pane).getByLabelText('Priority')).toBeDisabled();
 });
 it('keeps a decline’s reason in the issue’s history for everyone to read',async()=>{
  const u=userEvent.setup();
  const declined:IssueProvenance={...filed,decisions:[{kind:'deferred',reason:'',until:'2027-03-01',byId:'p1',at:'2027-01-01T00:00:00.000000000Z'},{kind:'declined',reason:'Works as intended',until:null,byId:'p1',at:'2027-01-02T00:00:00.000000000Z'}]};
  mount({provenance:vi.fn(async()=>declined)});
  const pane=await open(u,/Login test fails on Mondays/);
  const lines=await within(pane).findAllByTestId('decision');
  expect(lines[0]).toHaveTextContent(/Deferred until 2027-03-01 by .*Maya/);
  expect(lines[1]).toHaveTextContent(/Declined by .*Maya.* ago\. Reason: Works as intended/);
 });
});

describe('deciding on several at once, ordering and splitting',()=>{
 it('accepts several reports in one go, and keeps the ones that failed ticked with the reason',async()=>{
  const u=userEvent.setup();
  const transition=vi.fn(async(i:{id:string})=>{if(i.id==='t2')throw new Error('revision_conflict: Issue changed; reload and reconcile');return {...report,id:i.id,status:'draft' as const}});
  mount({transition});
  const list=await screen.findByRole('list',{name:'Triage issues'});
  await u.click(await within(list).findByRole('checkbox',{name:'Select TI-31'}));
  // x on a focused row ticks it too.
  within(list).getByRole('button',{name:/Typo on the settings page/}).focus();
  await u.keyboard('x');
  const bar=screen.getByRole('toolbar',{name:'Bulk actions'});
  expect(within(bar).getByText('2 selected')).toBeInTheDocument();
  await u.click(within(bar).getByRole('button',{name:'ACCEPT'}));
  await waitFor(()=>expect(transition).toHaveBeenCalledTimes(2));
  expect(transition).toHaveBeenCalledWith(expect.objectContaining({id:'t1',expectedRevision:'3',to:'draft'}));
  expect(transition).toHaveBeenCalledWith(expect.objectContaining({id:'t2',expectedRevision:'1',to:'draft'}));
  expect(await screen.findByText('Accepted 1 of 2. The rest are still ticked:')).toBeInTheDocument();
  expect(screen.getByRole('list',{name:'Not done'})).toHaveTextContent('TI-32: Issue changed; reload and reconcile');
  expect(within(screen.getByRole('toolbar',{name:'Bulk actions'})).getByText('1 selected')).toBeInTheDocument();
 });
 it('declines several with one reason, and sets a priority on several',async()=>{
  const u=userEvent.setup();
  const decline=vi.fn(async()=>report),update=vi.fn(async()=>report);
  mount({decline,update});
  const list=await screen.findByRole('list',{name:'Triage issues'});
  await u.click(await within(list).findByRole('checkbox',{name:'Select TI-31'}));
  await u.click(within(list).getByRole('checkbox',{name:'Select TI-32'}));
  const bar=screen.getByRole('toolbar',{name:'Bulk actions'});
  await u.selectOptions(within(bar).getByLabelText('Priority'),'low');
  await waitFor(()=>expect(update).toHaveBeenCalledTimes(2));
  expect(update).toHaveBeenCalledWith(expect.objectContaining({id:'t2',priority:'low'}));
  await u.click(within(list).getByRole('checkbox',{name:'Select TI-31'}));
  await u.click(within(list).getByRole('checkbox',{name:'Select TI-32'}));
  await u.click(within(screen.getByRole('toolbar',{name:'Bulk actions'})).getByRole('button',{name:'DECLINE…'}));
  await u.type(screen.getByLabelText('Why is it declined?'),'Out of scope');
  await u.click(screen.getByRole('button',{name:'DECLINE'}));
  await waitFor(()=>expect(decline).toHaveBeenCalledTimes(2));
  expect(decline.mock.calls.every(c=>(c as unknown[])[0] && ((c as unknown[])[0] as {reason:string}).reason==='Out of scope')).toBe(true);
  expect(await screen.findByText('Declined 2 of 2.')).toBeInTheDocument();
 });
 it('offers each view only the decisions that fit it, and clears an owner in bulk',async()=>{
  const u=userEvent.setup();
  const update=vi.fn(async()=>draft),deferIssue=vi.fn(async()=>report);
  mount({update,deferIssue});
  let list=await screen.findByRole('list',{name:'Triage issues'});
  await u.click(await within(list).findByRole('checkbox',{name:'Select TI-31'}));
  await u.click(within(screen.getByRole('toolbar',{name:'Bulk actions'})).getByRole('button',{name:'DEFER…'}));
  await u.click(screen.getByRole('button',{name:'DEFER'}));
  await waitFor(()=>expect(deferIssue).toHaveBeenCalledWith(expect.objectContaining({id:'t1',timezone:Intl.DateTimeFormat().resolvedOptions().timeZone})));
  await u.click(within(screen.getByRole('group',{name:'Backlog views'})).getByRole('button',{name:/^Drafts/}));
  list=await screen.findByRole('list',{name:'Drafts issues'});
  await u.click(await within(list).findByRole('checkbox',{name:'Select TI-40'}));
  const bar=screen.getByRole('toolbar',{name:'Bulk actions'});
  expect(within(bar).queryByRole('button',{name:'ACCEPT'})).toBeNull();
  expect(within(bar).queryByRole('button',{name:'DEFER…'})).toBeNull();
  expect(within(bar).getByRole('button',{name:'MOVE TO READY'})).toBeInTheDocument();
  await u.selectOptions(within(bar).getByLabelText('Owner'),'none');
  await waitFor(()=>expect(update).toHaveBeenCalledWith(expect.objectContaining({id:'d1',ownerId:''})));
 });
 it('orders work by dragging or with Alt+arrows, only within a priority',async()=>{
  const u=userEvent.setup();
  const reorder=vi.fn(async(i:{id:string})=>({...second,id:i.id}));
  mount({reorder});
  const list=await screen.findByRole('list',{name:'Triage issues'});
  await within(list).findByRole('button',{name:/Typo on the settings page/});
  const row=(name:RegExp)=>within(list).getByRole('button',{name}).closest('[role=listitem]') as HTMLElement;
  // TI-32 dragged onto TI-31 (both high): it lands next to it.
  fireEvent.dragStart(within(list).getByRole('button',{name:/Typo on the settings page/}),{dataTransfer:{setData(){},effectAllowed:''}});
  fireEvent.dragOver(row(/Login test fails/),{clientY:0});
  fireEvent.drop(row(/Login test fails/));
  await waitFor(()=>expect(reorder).toHaveBeenCalledWith(expect.objectContaining({id:'t2',beforeId:'t1'})));
  // Onto a medium issue: refused, nothing is sent.
  fireEvent.dragStart(within(list).getByRole('button',{name:/Login test fails/}),{dataTransfer:{setData(){},effectAllowed:''}});
  fireEvent.dragOver(row(/Tooltip wording/),{clientY:0});
  expect(row(/Tooltip wording/).className).not.toMatch(/drop-/); // no marker where it cannot land
  fireEvent.drop(row(/Tooltip wording/));
  expect(reorder).toHaveBeenCalledTimes(1);
  // Alt+↓ on the last high issue would cross into medium: nothing is sent.
  const lastHigh=within(list).getAllByRole('button').find(b=>b.getAttribute('data-index')==='1')!;
  lastHigh.focus();
  await u.keyboard('{Alt>}{ArrowDown}{/Alt}');
  expect(reorder).toHaveBeenCalledTimes(1);
  // The keyboard does the same: Alt+↓ on the first high issue moves it below the second.
  const first=within(list).getAllByRole('button').find(b=>b.getAttribute('data-index')==='0')!;
  first.focus();
  await u.keyboard('{Alt>}{ArrowDown}{/Alt}');
  await waitFor(()=>expect(reorder).toHaveBeenCalledTimes(2));
  expect(reorder.mock.calls[1][0]).toMatchObject({afterId:expect.any(String)});
 });
 it('splits an issue into children, one per line',async()=>{
  const u=userEvent.setup();
  const split=vi.fn(async()=>({parent:{...report,revision:'4'},children:[]}));
  mount({split});
  const pane=await open(u,/Login test fails on Mondays/);
  await u.click(within(pane).getByRole('button',{name:'SPLIT…'}));
  await u.type(within(pane).getByLabelText('Children of TI-31, one per line'),'Reproduce on Monday{Enter}Fix the date math{Enter}{Enter}Add a regression test');
  expect(within(pane).getByText(/3 children: drafts under TI-31, at high priority/)).toBeInTheDocument();
  await u.click(within(pane).getByRole('button',{name:'SPLIT INTO 3'}));
  await waitFor(()=>expect(split).toHaveBeenCalledWith(expect.objectContaining({id:'t1',expectedRevision:'3',children:[{title:'Reproduce on Monday'},{title:'Fix the date math'},{title:'Add a regression test'}]})));
  expect(await screen.findByText('TI-31 split into 3 children, in Drafts.')).toBeInTheDocument();
 });
 it('defers in the viewer’s zone, and shows another zone when a deferral was made in one',async()=>{
  const u=userEvent.setup();
  const deferIssue=vi.fn(async()=>report);
  const far={...later,deferredTimezone:'Pacific/Kiritimati'};
  mount({deferIssue,search:searchOver([report,second,far])});
  let pane=await open(u,/Login test fails on Mondays/);
  await u.click(within(pane).getByRole('button',{name:'DEFER…'}));
  await u.click(within(pane).getByRole('button',{name:'DEFER'}));
  await waitFor(()=>expect(deferIssue).toHaveBeenCalledWith(expect.objectContaining({timezone:Intl.DateTimeFormat().resolvedOptions().timeZone})));
  await u.click(within(screen.getByRole('group',{name:'Backlog views'})).getByRole('button',{name:/^Deferred/}));
  pane=await open(u,/Upgrade the SDK/);
  expect(within(pane).getByText('deferred until 2030-01-01 (Pacific/Kiritimati)')).toBeInTheDocument();
 });
 it('gives an agent no ticking or dragging',async()=>{
  mount({hello:async()=>({protocol:1,workspaceId:'w',actor:{id:'a1',kind:'agent'}})});
  const list=await screen.findByRole('list',{name:'Triage issues'});
  const rows=await within(list).findAllByRole('button');
  expect(within(list).queryByRole('checkbox')).toBeNull();
  expect(rows[0]).toHaveAttribute('draggable','false');
 });
});
