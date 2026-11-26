import {afterEach,beforeEach,describe,expect,it,vi} from 'vitest';
import {cleanup,render,screen,waitFor,within} from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import {Analytics,MeterList,SpreadFigure} from './views/Analytics';
import {App} from './App';
import {fakeClient,human} from './testkit';
import {barShare,compact,csvHref,duration,emptyMetrics,ranked,ratioText,recordsCsv,reportCsv,spreadLine,windowFor} from '../../../packages/ui/analytics';
import type {MetricDefinition,MetricRecords,MetricsQuery,MetricsReport,Spread} from '../../../packages/client';

afterEach(()=>{cleanup();vi.useRealTimers()});

const H=3_600_000,M=60_000;
const spread=(o:Partial<Spread>={}):Spread=>({n:6,enough:true,min:5*M,max:30*H,p25:H,median:2*H,p75:5*H,p90:20*H,...o});
const DEFS:MetricDefinition[]=[
 {id:'delivery.accepted',panel:'delivery',name:'Accepted throughput',counts:'Distinct issues with an acceptance by a person in the window.',denominator:'None.',treatment:'An issue accepted twice counts once, "even" so.',records:'accepted'},
 {id:'cycle.time',panel:'cycle',name:'Cycle time',counts:'First attempt to acceptance.',denominator:'Accepted issues with a recorded start.',treatment:'Wall-clock.',records:'cycle_time'},
];
function full(o:Partial<MetricsReport>={}):MetricsReport{
 const e=emptyMetrics({from:'2027-01-01T00:00:00.000Z',to:'2027-01-31T00:00:00.000Z'});
 return {...e,empty:false,generatedAt:'2027-01-31T00:00:00.000Z',notes:['Every figure is computed from recorded events.'],
  delivery:{accepted:4,byType:{task:3,bug:1},byExecutor:{agent:3,human:1},reopenedSince:1,stillAccepted:3,canceled:2,merged:1,closedWithoutReview:1},
  cycle:{spread:spread(),unmeasured:1},
  review:{delay:spread({n:5}),accepted:4,returned:1,withdrawn:0,returnRate:{num:1,den:5},reopenRate:{num:1,den:4},pending:1,pendingAge:spread({n:1,enough:false,min:H,max:H,p25:null,median:null,p75:null,p90:null}),asOf:'2027-01-31T09:30:00.000Z'},
  agents:{attempts:{succeeded:5,failed:1,interrupted:0,canceled:0},total:6,humanAttempts:1,reviewedAccepted:3,reviewedReturned:1},
  commitment:{sprints:[{sprintId:'sp1',name:'Sprint 1',closedAt:'2027-01-20T00:00:00.000Z',committedHumanPoints:8,completedHumanPoints:5,committedHumanIssues:2,completedHumanIssues:1,humanUnpointed:0,committedAgentIssues:1,completedAgentIssues:1,added:1,removed:0,estimateChanges:0,reassigned:0}],notes:['Human points are shown apart from agent work.']},
  usage:{cost:{...e.usage.cost,amount:'1.25',status:'complete',events:4,models:[{provider:'anthropic',model:'claude-sonnet-5-5',events:3,tokens:{} as never,amount:'1.20',status:'complete',priced:3,partial:0,unpriced:0,reasons:{},rates:[],approximate:0,assumedStandard:0} as never],notes:['An estimate of API list prices.']},unattributed:1,filtered:false},
  costPerAccepted:{issues:4,complete:2,partial:1,unpriced:0,noUsage:1,completeTotal:'2.00',average:'1.00',floorTotal:'2.50',currency:'USD',basis:'list'},
  forecast:{accepted:4,baseline:{within:1,overLikely:0,overHigh:1,unknown:0,none:2,incompleteObserved:1},current:{within:0,overLikely:1,overHigh:1,unknown:0,none:2,incompleteObserved:0}},...o};
}
const projects=[{id:'proj-1',name:'Platform',archivedAt:null},{id:'proj-2',name:'Old',archivedAt:'2027-01-01T00:00:00.000Z'}];
function mount(c:Record<string,unknown>={}){
 const client=fakeClient({metrics:vi.fn(async()=>full()),metricDefinitions:async()=>DEFS,projects:async()=>projects,...c});
 render(<Analytics client={client} hello={human} tick={0}/>);
 return client;
}
const lastQuery=(client:ReturnType<typeof fakeClient>)=>{const m=client.metrics as unknown as ReturnType<typeof vi.fn>;return m.mock.calls[m.mock.calls.length-1][0] as MetricsQuery};

describe('analytics wording',()=>{
 it('turns a period into a window: presets end now, custom days are whole local days with the last included',()=>{
  const now=new Date('2027-01-31T12:00:00.000Z');
  expect(windowFor('30',now)).toEqual({from:'2027-01-01T12:00:00.000Z',to:'2027-01-31T12:00:00.000Z'});
  const w=windowFor('custom',now,{from:'2027-01-05',to:'2027-01-05'})!;
  expect(new Date(w.from).getDate()).toBe(5);expect(new Date(w.to).getTime()-new Date(w.from).getTime()).toBe(24*H);
  expect(new Date(w.from).getHours()).toBe(0);
  expect(windowFor('custom',now,{from:'2027-01-06',to:'2027-01-05'})).toBeNull();
  expect(windowFor('custom',now,{from:'',to:'2027-01-05'})).toBeNull();
  expect(windowFor('custom',now)).toBeNull();
 });
 it('says durations, ratios and counts plainly, and never a rate out of nothing',()=>{
  expect(duration(null)).toBe('—');expect(duration(30_000)).toBe('under a minute');expect(duration(45*M)).toBe('45 min');
  expect(duration(2*H)).toBe('2 h');expect(duration(2*H+30*M)).toBe('2 h 30 min');expect(duration(84*H)).toBe('3.5 days');expect(duration(20*24*H)).toBe('20 days');
  expect(ratioText({num:1,den:5})).toBe('1 of 5 (20%)');expect(ratioText({num:0,den:0})).toBe('no rate: nothing to count it against');
  expect(compact(1284)).toBe('1,284');expect(compact(12_900)).toBe('12.9K');expect(compact(250_000)).toBe('250K');expect(compact(4_200_000)).toBe('4.2M');
  expect(barShare(1,4)).toBe(25);expect(barShare(0,4)).toBe(0);expect(barShare(3,0)).toBe(0);expect(barShare(9,4)).toBe(100);
  expect(ranked({b:2,a:2,c:5})).toEqual([['c',5],['a',2],['b',2]]);
 });
 it('only quotes percentiles that were computed',()=>{
  expect(spreadLine(spread({n:0,min:null,max:null}))).toBe('Nothing was measured.');
  expect(spreadLine(spread({n:3,enough:false,min:M*5,max:H,median:null}))).toBe('3 measured, from 5 min to 1 h. Percentiles need at least 5.');
  expect(spreadLine(spread())).toBe('Median 2 h; half fall between 1 h and 5 h; 9 in 10 within 20 h. 6 measured.');
 });
 it('writes a CSV with the window, the filters, every figure and its definition, safe for a spreadsheet',()=>{
  const r=full({filters:{from:'a',to:'b',executor:'agent'}});
  r.commitment.sprints[0].name='=HYPERLINK("x")';
  const csv=reportCsv(r,DEFS);
  const lines=csv.split('\r\n');
  expect(lines[0]).toBe('Tiimi metrics');
  expect(lines).toContain('from (included),2027-01-01T00:00:00.000Z');
  expect(lines).toContain('to (excluded),2027-01-31T00:00:00.000Z');
  expect(lines).toContain('who did the work,agent');
  expect(csv).toContain('Accepted issues,4,,issues,delivery.accepted,Distinct issues with an acceptance by a person in the window.,None.,"An issue accepted twice counts once, ""even"" so."');
  expect(csv).toContain('Cycle time: median,7200000,,milliseconds,cycle.time');
  expect(csv).toContain('Reopen rate,1,4,issues');
  expect(csv).toContain('Cost of accepted work: average per fully priced issue,1.00,2,USD');
  expect(csv).not.toMatch(/\n=HYPERLINK|,=HYPERLINK/);
  expect(csv).toContain(`"'Sprint =HYPERLINK(""x""): human points completed"`.replace(`'Sprint`,'Sprint'));
  expect(csvHref('a,b')).toBe('data:text/csv;charset=utf-8,a%2Cb');
  // A filtered report has no "charged to no issue" row, since that usage is in no project or type.
  expect(reportCsv(full({usage:{...full().usage,filtered:true}}),DEFS)).not.toContain('Usage charged to no issue');
  expect(csv).toContain('Usage charged to no issue,1,4,events');
 });
 it('keeps a leading formula character from running in a spreadsheet',()=>{
  const csv=recordsCsv('x',[{metric:'accepted',issueId:'i',identifier:'TI-1',title:'=1+1',at:'t',label:'@agent'}]);
  expect(csv).toContain(",'=1+1,");expect(csv).toContain(",'@agent,");
 });
});

describe('the charts',()=>{
 it('writes every figure as text beside its bar, so nothing depends on colour or hover',()=>{
  render(<MeterList caption="Things" unit="Count" rows={[{key:'a',label:'Alpha',value:3,of:4},{key:'b',label:'Beta',value:1}]}/>);
  const t=screen.getByRole('table',{name:'Things'});
  expect(within(t).getByRole('rowheader',{name:'Alpha'})).toBeInTheDocument();
  expect(within(t).getByText('3 of 4')).toBeInTheDocument();expect(within(t).getByText('1')).toBeInTheDocument();
  const bars=t.querySelectorAll('.mbar span') as NodeListOf<HTMLElement>;
  expect(bars[0].style.width).toBe('75%');expect(bars[1].style.width).toBe('25%');
  cleanup();
  render(<MeterList caption="Rates" unit="Share" rows={[{key:'a',label:'Small',value:1,of:2},{key:'b',label:'Big',value:3,of:10}]}/>);
  const r=screen.getByRole('table',{name:'Rates'}).querySelectorAll('.mbar span') as NodeListOf<HTMLElement>;
  expect(r[0].style.width).toBe('50%');expect(r[1].style.width).toBe('30%'); // each against its own whole
 });
 it('draws percentiles only when there are enough, and every mark can be focused and read',()=>{
  const {unmount}=render(<SpreadFigure label="Cycle" s={spread()}/>);
  const img=screen.getByRole('img',{name:/Cycle\. Median 2 h/});
  expect(img.querySelector('.spread-median')).not.toBeNull();expect(img.querySelector('.spread-mid')).not.toBeNull();
  for(const name of ['Shortest: 5 min','Longest: 30 h','Median: 2 h','90th percentile: 20 h'])expect(screen.getByLabelText(name)).toHaveAttribute('tabindex','0');
  unmount();
  render(<SpreadFigure label="Few" s={spread({n:2,enough:false,min:M*10,max:H,median:null,p25:null,p75:null,p90:null})}/>);
  const few=screen.getByRole('img',{name:/Percentiles need at least 5/});
  expect(few.querySelector('.spread-median')).toBeNull();expect(few.querySelector('.spread-mid')).toBeNull();
  expect(screen.queryByLabelText(/Median/)).toBeNull();
  cleanup();
  // Even if values arrive, percentiles the service did not vouch for are not drawn.
  render(<SpreadFigure label="Odd" s={spread({n:3,enough:false})}/>);
  const odd=screen.getByRole('img',{name:/Odd/});
  expect(odd.querySelector('.spread-median')).toBeNull();expect(odd.querySelector('.spread-mid')).toBeNull();expect(odd.querySelector('.spread-p90')).toBeNull();
 });
 it('draws nothing for nothing',()=>{
  render(<SpreadFigure label="None" s={spread({n:0,min:null,max:null})}/>);
  expect(screen.queryByRole('img')).toBeNull();expect(screen.getByText('Nothing was measured.')).toBeInTheDocument();
 });
});

describe('the analytics screen',()=>{
 beforeEach(()=>{vi.useFakeTimers({shouldAdvanceTime:true});vi.setSystemTime(new Date('2027-01-31T12:00:00.000Z'))});
 it('asks for the last 30 days by default and shows each panel with its figures and its definitions',async()=>{
  const client=mount();
  expect(await screen.findByText('Analytics')).toBeInTheDocument();
  const delivery=await screen.findByRole('region',{name:'Delivery'});
  expect(lastQuery(client)).toEqual({from:'2027-01-01T12:00:00.000Z',to:'2027-01-31T12:00:00.000Z'});
  expect(within(delivery).getByText('ACCEPTED').nextSibling).toHaveTextContent('4');
  expect(within(delivery).getByText('1 of them merged duplicates; not throughput')).toBeInTheDocument();
  expect(within(delivery).getByRole('table',{name:'Accepted issues by who did the work'})).toHaveTextContent('An agent3 of 4');
  expect(within(delivery).getByText('How this is counted')).toBeInTheDocument();
  expect(within(delivery).getByText(/An issue accepted twice counts once/)).toBeInTheDocument();
  const review=screen.getByRole('region',{name:'Review'});
  expect(within(review).getByRole('table',{name:'Review rates'})).toHaveTextContent('Returned for changes1 of 5 (20%)');
  expect(within(review).getByText('as of 09:30 UTC, whatever the period')).toBeInTheDocument();
  const agents=screen.getByRole('region',{name:'Agents'});
  expect(within(agents).getByRole('table',{name:'Agent runs by how they ended'})).toHaveTextContent('Finished (succeeded)5 of 6');
  expect(within(agents).queryByText('Interrupted')).toBeNull(); // nothing to draw
  expect(within(agents).getByText(/A finished run is not good work/)).toBeInTheDocument();
  const commit=screen.getByRole('region',{name:'Human commitment'});
  expect(within(commit).getByText('5 of 8 human points')).toBeInTheDocument();
  expect(within(commit).getByRole('link',{name:'Sprint 1'})).toHaveAttribute('href','#/sprints/sp1');
  const cost=screen.getByRole('region',{name:'Usage and cost'});
  expect(within(cost).getByText('over the 2 of 4 accepted issues that are fully priced')).toBeInTheDocument();
  expect(within(cost).getByText('at least $2.50 with the partly priced')).toBeInTheDocument();
  expect(within(cost).getByText('Not in the average: 1 partly priced, 0 unpriced, 1 with no usage recorded.')).toBeInTheDocument();
  expect(within(cost).getByText('CHARGED TO NO ISSUE')).toBeInTheDocument();
  const fc=screen.getByRole('region',{name:'Forecasts'});
  expect(within(fc).getByRole('row',{name:/Over the high figure/})).toHaveTextContent('Over the high figure11');
  expect(within(fc).getByText(/for 1 issue the recorded figure is a floor/)).toBeInTheDocument();
  expect(screen.getByText(/1 accepted issue has no usable start/)).toBeInTheDocument();
 });
 it('offers the whole report as CSV with its window and definitions',async()=>{
  mount();
  const link=await screen.findByRole('link',{name:'DOWNLOAD CSV'});
  expect(link).toHaveAttribute('download','tiimi-metrics-2027-01-01-2027-01-31.csv');
  const csv=decodeURIComponent(link.getAttribute('href')!.replace('data:text/csv;charset=utf-8,',''));
  expect(csv).toContain('from (included),2027-01-01T00:00:00.000Z');expect(csv).toContain('Distinct issues with an acceptance');
 });
 it('narrows every figure with the same filters, and leaves out archived projects',async()=>{
  const u=userEvent.setup({advanceTimers:vi.advanceTimersByTime});
  const client=mount();
  await screen.findByRole('region',{name:'Delivery'});
  const proj=screen.getByLabelText('Project') as HTMLSelectElement;
  expect([...proj.options].map(o=>o.textContent)).toEqual(['Any project','Platform']);
  await u.selectOptions(proj,'proj-1');
  await u.selectOptions(screen.getByLabelText('Type'),'bug');
  await u.selectOptions(screen.getByLabelText('Who did the work'),'agent');
  await waitFor(()=>expect(lastQuery(client)).toEqual({from:'2027-01-01T12:00:00.000Z',to:'2027-01-31T12:00:00.000Z',projectId:'proj-1',type:'bug',executor:'agent'}));
  vi.setSystemTime(new Date('2027-02-01T12:00:00.000Z'));
  await u.selectOptions(screen.getByLabelText('Period'),'7');
  await waitFor(()=>expect(lastQuery(client).to.startsWith('2027-02-01T12:00')).toBe(true)); // a new period is counted up to now
  await waitFor(()=>{const q=lastQuery(client);expect(new Date(q.to).getTime()-new Date(q.from).getTime()).toBe(7*24*H);expect(q.type).toBe('bug')});
 });
 it('takes custom dates as whole days and asks nothing until both make sense',async()=>{
  const u=userEvent.setup({advanceTimers:vi.advanceTimersByTime});
  const client=mount();
  await screen.findByRole('region',{name:'Delivery'});
  const calls=(client.metrics as unknown as ReturnType<typeof vi.fn>).mock.calls.length;
  await u.selectOptions(screen.getByLabelText('Period'),'custom');
  expect(screen.getByText('Choose a first and a last day, with the last on or after the first.')).toBeInTheDocument();
  expect((client.metrics as unknown as ReturnType<typeof vi.fn>).mock.calls.length).toBe(calls);
  await u.type(screen.getByLabelText('First day'),'2027-01-05');
  await u.type(screen.getByLabelText('Last day'),'2027-01-06');
  await waitFor(()=>{const q=lastQuery(client);expect(new Date(q.to).getTime()-new Date(q.from).getTime()).toBe(48*H)});
 });
 it('lists the issues behind a figure, linked, a page at a time',async()=>{
  const u=userEvent.setup({advanceTimers:vi.advanceTimersByTime});
  const page=(offset:number):MetricRecords=>({metric:'accepted',total:30,offset,limit:25,records:[{metric:'accepted',issueId:'iss-'+offset,identifier:'TI-'+(offset+1),title:'Fix login',at:'2027-01-10T08:00:00.000Z',label:'agent',submissionId:'s'+offset}]});
  const metricRecords=vi.fn(async(q:{offset?:number})=>page(q.offset??0));
  mount({metricRecords});
  await u.click(await screen.findByRole('button',{name:'List the 4 behind “Accepted issues”'}));
  const recs=await screen.findByRole('region',{name:'Records: Accepted issues'});
  expect(metricRecords).toHaveBeenLastCalledWith({from:'2027-01-01T12:00:00.000Z',to:'2027-01-31T12:00:00.000Z',metric:'accepted',limit:25,offset:0});
  expect(within(recs).getByRole('link',{name:'TI-1'})).toHaveAttribute('href','#/issues/iss-0');
  expect(within(recs).getByText('30 records, newest first. Showing 1–1.')).toBeInTheDocument();
  expect(within(recs).getByRole('button',{name:'PREVIOUS'})).toBeDisabled();
  await u.click(within(recs).getByRole('button',{name:'NEXT'}));
  await waitFor(()=>expect(metricRecords).toHaveBeenLastCalledWith(expect.objectContaining({offset:25})));
  expect(await within(recs).findByRole('link',{name:'TI-26'})).toBeInTheDocument();
  expect(within(recs).getByRole('button',{name:'NEXT'})).toBeDisabled();
  expect(within(recs).getByRole('link',{name:'DOWNLOAD THIS PAGE (CSV)'})).toHaveAttribute('download','tiimi-accepted.csv');
  await u.click(within(recs).getByRole('button',{name:'CLOSE'}));
  expect(screen.queryByRole('region',{name:'Records: Accepted issues'})).toBeNull();
 });
 it('stops at a last page that is exactly full, and closes the list when the figures change',async()=>{
  const u=userEvent.setup({advanceTimers:vi.advanceTimersByTime});
  const metricRecords=vi.fn(async(q:{offset?:number})=>({metric:'accepted' as const,total:50,offset:q.offset??0,limit:25,records:[{metric:'accepted' as const,issueId:'i'+(q.offset??0),identifier:'TI-'+(q.offset??0),title:'x',at:'2027-01-10T08:00:00.000Z'}]}));
  mount({metricRecords});
  await u.click(await screen.findByRole('button',{name:'List the 4 behind “Accepted issues”'}));
  const recs=await screen.findByRole('region',{name:'Records: Accepted issues'});
  await u.click(within(recs).getByRole('button',{name:'NEXT'}));
  await within(recs).findByRole('link',{name:'TI-25'});
  expect(within(recs).getByRole('button',{name:'NEXT'})).toBeDisabled();
  await u.selectOptions(screen.getByLabelText('Type'),'bug');
  await waitFor(()=>expect(screen.queryByRole('region',{name:'Records: Accepted issues'})).toBeNull());
 });
 it('shows durations and amounts in the records',async()=>{
  const u=userEvent.setup({advanceTimers:vi.advanceTimersByTime});
  mount({metricRecords:async()=>({metric:'cycle_time',total:2,offset:0,limit:25,records:[
   {metric:'cycle_time',issueId:'a',identifier:'TI-1',title:'A',at:'2027-01-10T08:00:00.000Z',label:'agent',durationMs:2*H,note:'reopened since'},
   {metric:'cost_per_accepted',issueId:'b',identifier:'TI-2',title:'B',at:'2027-01-09T08:00:00.000Z',label:'complete',amount:'1.20'}]})});
  await u.click(await screen.findByRole('button',{name:'List the 6 behind “Cycle times”'}));
  const recs=await screen.findByRole('region',{name:'Records: Cycle times'});
  expect(within(recs).getByRole('row',{name:/TI-1/})).toHaveTextContent('agent · reopened since2 h');
  expect(within(recs).getByRole('row',{name:/TI-2/})).toHaveTextContent('$1.20');
 });
 it('offers no list for a figure of zero',async()=>{
  mount({metrics:vi.fn(async()=>full({delivery:{...full().delivery,closedWithoutReview:0},cycle:{spread:spread(),unmeasured:0}}))});
  await screen.findByRole('region',{name:'Delivery'});
  expect(screen.queryByRole('button',{name:/behind “Closed without review”/})).toBeNull();
  expect(screen.queryByText(/no usable start/)).toBeNull();
  expect(screen.getByRole('button',{name:/behind “Canceled”/})).toBeInTheDocument();
 });
 it('shows an empty state, not charts of zeros, when nothing was recorded',async()=>{
  mount({metrics:vi.fn(async(q:MetricsQuery)=>({...emptyMetrics(q),review:{...emptyMetrics(q).review,pending:2}}))});
  expect(await screen.findByText('Nothing was recorded in this period.')).toBeInTheDocument();
  expect(screen.getByText(/2 submissions are waiting for review right now/)).toBeInTheDocument();
  expect(screen.queryByRole('region',{name:'Delivery'})).toBeNull();
  expect(screen.queryByRole('table')).toBeNull();expect(screen.queryByRole('img')).toBeNull();
 });
 it('leaves out usage charged to no issue when the figures are filtered, since it belongs to no project or type',async()=>{
  mount({metrics:vi.fn(async()=>full({usage:{...full().usage,filtered:true}}))});
  await screen.findByRole('region',{name:'Usage and cost'});
  expect(screen.queryByText('CHARGED TO NO ISSUE')).toBeNull();
 });
 it('relays a refusal as it is and keeps the last figures while it asks again',async()=>{
  const u=userEvent.setup({advanceTimers:vi.advanceTimersByTime});
  let resolve:(r:MetricsReport)=>void=()=>{};
  const metrics=vi.fn().mockResolvedValueOnce(full()).mockImplementationOnce(()=>new Promise<MetricsReport>(r=>{resolve=r})).mockRejectedValueOnce(Object.assign(new Error('window_too_large: More than 5,000 issues are in this window'),{code:'window_too_large'}));
  mount({metrics});
  await screen.findByRole('region',{name:'Delivery'});
  await u.selectOptions(screen.getByLabelText('Type'),'bug');
  await waitFor(()=>expect(metrics).toHaveBeenCalledTimes(2));
  const busy=document.querySelector('[aria-busy="true"]');
  expect(busy).not.toBeNull();expect(busy).toHaveClass('refetching');
  expect(screen.getByRole('region',{name:'Delivery'})).toBeInTheDocument(); // the frame stays
  resolve(full({delivery:{...full().delivery,accepted:9}}));
  await waitFor(()=>expect(document.querySelector('[aria-busy="true"]')).toBeNull());
  await u.selectOptions(screen.getByLabelText('Type'),'task');
  expect(await screen.findByRole('alert')).toHaveTextContent('More than 5,000 issues are in this window');
 });
 it('is a tab, reachable by its own address',async()=>{
  const u=userEvent.setup({advanceTimers:vi.advanceTimersByTime});
  location.hash='';
  render(<App client={fakeClient({metrics:vi.fn(async()=>full())})}/>);
  await u.click(within(screen.getByRole('navigation',{name:'Workspace navigation'})).getByRole('button',{name:'Analytics'}));
  expect(location.hash).toBe('#/analytics');
  expect(await screen.findByRole('region',{name:'Delivery'})).toBeInTheDocument();
  location.hash='';
 });
});
