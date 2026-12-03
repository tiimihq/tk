// A project as a place to work (B037 follow-up): its own tabs, with the real issue list, board, backlog and figures
// scoped to the project, new work filed into it, and existing issues added to it.
import {afterEach,beforeEach,describe,expect,it,vi} from 'vitest';
import {cleanup,render,screen,waitFor,within} from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import {ProjectPage} from './views/Projects';
import {Issues} from './views/Issues';
import {agent,fakeClient,human,issue,person} from './testkit';
import {emptyMetrics} from '../../../packages/ui/analytics';
import {hrefFor,parseRoute} from '../../../packages/ui/format';
import type {Issue,MilestoneView,Progress,Project,ProjectDetail,Query} from '../../../packages/client';

afterEach(()=>cleanup());
beforeEach(()=>{location.hash=''});

const team=[person(),agent()];
const at=new Date(Date.now()-2*3600*1000).toISOString().replace('Z','000Z');
const prog=(o:Partial<Progress>={}):Progress=>({issues:8,done:3,byStatus:{done:3,ready:5},canceled:0,containers:0,pointsDone:5,pointsTotal:13,unpointed:2,pointedIssues:6,...o});
const project=(o:Partial<Project>={}):Project=>({id:'pr1',name:'Notebook v1',objective:'A usable notebook',ownerId:'p1',targetDate:'2027-06-30',health:'',healthNote:'',healthBy:null,healthAt:null,repositories:[],cover:{sticker:'compass',tone:'sand'},revision:'1',createdAt:at,updatedAt:at,createdBy:'p1',archivedAt:null,...o} as Project);
const ms=(o:Partial<MilestoneView>={}):MilestoneView=>({id:'m1',projectId:'pr1',name:'Beta',description:'',targetDate:'2027-05-01',state:'open',stateNote:'',stateAt:null,stateBy:null,revision:'1',createdAt:at,updatedAt:at,progress:prog(),...o} as MilestoneView);
const detail=(o:Partial<ProjectDetail>={}):ProjectDetail=>({...project(),progress:prog(),milestones:[ms()],unplanned:prog({issues:5}),...o});
const none=(o:Record<string,unknown>={})=>({issues:[] as Issue[],hasMore:false,coverage:'local-workspace' as const,...o});

function open(d:ProjectDetail,tab:'issues'|'backlog'|'insights'|'history'|undefined,o:Record<string,unknown>={},canEdit=true){
 const onChanged=vi.fn();
 const client=fakeClient({project:async()=>d,projects:async()=>[{...project(),progress:prog(),openMilestones:1,milestones:1},{...project({id:'pr2',name:'Other'}),progress:prog(),openMilestones:0,milestones:0}],projectEvents:async()=>[],teammates:async()=>team,...o});
 render(<ProjectPage client={client} hello={human} id={d.id} tab={tab} team={team} tick={0} canEdit={canEdit} onChanged={onChanged}/>);
 return {client,onChanged};
}

describe('the project addresses',()=>{
 it('has a page for each tab, and says so when a tab does not exist',()=>{
  expect(parseRoute('#/projects/pr1')).toEqual({name:'projects',id:'pr1'});
  for(const tab of ['issues','backlog','insights','history'] as const){
   expect(parseRoute(`#/projects/pr1/${tab}`)).toEqual({name:'projects',id:'pr1',tab});
   expect(hrefFor({name:'projects',id:'pr1',tab})).toBe(`#/projects/pr1/${tab}`);
  }
  expect(hrefFor({name:'projects',id:'pr1'})).toBe('#/projects/pr1');
  expect(parseRoute('#/projects/pr1/boards')).toEqual({name:'notfound',path:'projects/pr1/boards'});
  expect(parseRoute('#/projects/pr1/issues/x')).toEqual({name:'notfound',path:'projects/pr1/issues/x'});
 });
});

describe('the project page',()=>{
 it('offers its sections as tabs and moves between them by address',async()=>{
  const u=userEvent.setup();
  open(detail(),undefined);
  const nav=await screen.findByRole('navigation',{name:'Project sections'});
  expect(within(nav).getAllByRole('button').map(b=>b.textContent)).toEqual(['Overview','Issues','Backlog','Insights','History']);
  expect(within(nav).getByRole('button',{name:'Overview'})).toHaveAttribute('aria-current','page');
  await u.click(within(nav).getByRole('button',{name:'Issues'}));
  expect(location.hash).toBe('#/projects/pr1/issues');
  await u.click(within(nav).getByRole('button',{name:'Overview'}));
  expect(location.hash).toBe('#/projects/pr1');
 });

 it('shows where the work stands from counts the service gives for this project',async()=>{
  const search=vi.fn(async(q:Query)=>{
   if(q.limit===1){
    const n=({draft:1,triage:4,ready:2,in_progress:3,in_review:1,done:6,canceled:2} as Record<string,number>)[q.status??''];
    const k=({human:5,agent:4,none:3} as Record<string,number>)[q.executorKind??''];
    return none({total:n??k??0});
   }
   return none({issues:[issue({id:'i9',identifier:'TI-9',title:'Wire the sender',status:'in_progress',executorId:'a1'})]});
  });
  open(detail(),undefined,{search});
  const counts=await screen.findByRole('list',{name:'Issues by status'});
  await waitFor(()=>expect(within(counts).getAllByRole('listitem').map(li=>li.textContent)).toEqual(['Draft 1','Triage 4','Ready 2','In progress 3','In review 1','Done 6','Canceled 2']));
  expect(screen.getByText(/Open work is assigned to:/).textContent).toBe('Open work is assigned to: 5 people · 4 agents · 3 nobody yet.');
  expect(screen.getByRole('link',{name:'TI-9'})).toHaveAttribute('href','#/issues/i9');
  // Every question names this project and no other.
  expect(search.mock.calls.length).toBeGreaterThan(0);
  for(const [q] of search.mock.calls)expect(q.projectId).toBe('pr1');
 });

 it('says plainly when the figures cannot be loaded',async()=>{
  open(detail(),undefined,{search:async()=>{throw new Error('internal: no')}});
  expect(await screen.findByText('The project’s figures could not be loaded.')).toBeInTheDocument();
 });
});

describe('the project header',()=>{
 it('names the project as the page, with health and edit beside it, and no blank cover',async()=>{
  open(detail({cover:{sticker:'none',tone:'sand'}}),undefined,{search:async()=>none({total:0})});
  expect(await screen.findByRole('heading',{level:1,name:'Notebook v1'})).toBeInTheDocument();
  expect(screen.queryByRole('heading',{level:1,name:'Projects'})).toBeNull(); // one heading, not a page title over a project title
  expect(screen.getByText('No health set')).toBeInTheDocument();
  expect(screen.getByRole('button',{name:'EDIT PROJECT…'})).toBeInTheDocument();
  expect(document.querySelector('.cover')).toBeNull();
  expect(screen.getByRole('link',{name:'← All projects'})).toHaveAttribute('href','#/projects');
 });
 it('shows a cover when the project has a sticker',async()=>{
  open(detail(),undefined,{search:async()=>none({total:0})});
  await screen.findByRole('heading',{level:1,name:'Notebook v1'});
  expect(document.querySelector('.cover')).not.toBeNull();
 });
 it('points an empty project at the Issues tab instead of listing zeros',async()=>{
  open(detail({progress:prog({issues:0,done:0,byStatus:{}})}),undefined,{search:async()=>none({total:0})});
  expect(await screen.findByRole('link',{name:/File the first issue, or add existing ones/})).toHaveAttribute('href','#/projects/pr1/issues');
  expect(screen.queryByText('Where the work stands')).toBeNull();
  expect(screen.queryByRole('list',{name:'Issues by status'})).toBeNull();
 });
 it('keeps the project’s tabs apart from the workspace navigation',async()=>{
  open(detail(),undefined,{search:async()=>none({total:0})});
  const nav=await screen.findByRole('navigation',{name:'Project sections'});
  expect(nav.closest('.project-tabs')).not.toBeNull();
 });
});

describe('the Issues tab',()=>{
 it('lists only this project’s issues, as a list and as a board',async()=>{
  const u=userEvent.setup();
  const search=vi.fn(async(q:Query)=>none({issues:[issue({id:'i1',identifier:'TI-1',title:'In the project',status:'ready',projectId:'pr1'})],total:1,q}));
  open(detail(),'issues',{search});
  expect(await screen.findByText('In the project')).toBeInTheDocument();
  expect(screen.queryByRole('heading',{name:'Issues',level:1})).toBeNull(); // not a second page inside the page
  for(const [q] of search.mock.calls)expect(q.projectId).toBe('pr1');
  await u.click(screen.getByRole('button',{name:'Board'}));
  await waitFor(()=>expect(search.mock.calls.some(([q])=>q.sort==='rank')).toBe(true));
  for(const [q] of search.mock.calls)expect(q.projectId).toBe('pr1');
  expect(screen.getByRole('button',{name:'Board'})).toHaveAttribute('aria-pressed','true');
 });

 it('narrows by milestone, and never drops the project',async()=>{
  const u=userEvent.setup();
  const search=vi.fn(async(_q:Query)=>none());
  open(detail({milestones:[ms(),ms({id:'m2',name:'GA'})]}),'issues',{search});
  await screen.findByText('Nothing in this project yet.');
  await u.click(screen.getByRole('button',{name:/Filters/}));
  await u.selectOptions(screen.getByLabelText('Milestone'),'m2');
  await waitFor(()=>expect(search.mock.calls.some(([q])=>q.milestoneId==='m2')).toBe(true));
  const last=search.mock.calls[search.mock.calls.length-1][0];
  expect(last.projectId).toBe('pr1');
  expect(await screen.findByText('No matching issues.')).toBeInTheDocument();
  expect(screen.queryByRole('group',{name:'Saved views',hidden:true})).toBeNull(); // saved views belong to the whole workspace
 });

 it('files a new issue into the project, not into the workspace at large',async()=>{
  const u=userEvent.setup();
  const fileIssue=vi.fn(async(_i:object)=>issue({projectId:'pr1'}));
  const create=vi.fn(async()=>issue());
  const {onChanged}=open(detail(),'issues',{search:async()=>none(),fileIssue,create,templates:async()=>[]});
  await u.click(await screen.findByRole('button',{name:'+ NEW ISSUE IN THIS PROJECT'}));
  await u.type(await screen.findByLabelText('Title'),'Handle expired sessions');
  await u.click(screen.getByRole('button',{name:'SAVE DRAFT'}));
  await waitFor(()=>expect(fileIssue).toHaveBeenCalledTimes(1));
  expect(fileIssue.mock.calls[0][0]).toMatchObject({title:'Handle expired sessions',projectId:'pr1'});
  expect(create).not.toHaveBeenCalled();
  await waitFor(()=>expect(onChanged).toHaveBeenCalled());
 });

 it('can file into one milestone of the project',async()=>{
  const u=userEvent.setup();
  const fileIssue=vi.fn(async(_i:object)=>issue());
  open(detail(),'issues',{search:async()=>none(),fileIssue,templates:async()=>[]});
  await u.click(await screen.findByRole('button',{name:/Filters/}));
  await u.selectOptions(screen.getByLabelText('Milestone'),'m1');
  await u.click(screen.getByRole('button',{name:'+ NEW ISSUE IN THIS PROJECT'}));
  await u.type(await screen.findByLabelText('Title'),'Beta blocker');
  await u.click(screen.getByRole('button',{name:'SAVE DRAFT'}));
  await waitFor(()=>expect(fileIssue).toHaveBeenCalled());
  expect(fileIssue.mock.calls[0][0]).toMatchObject({projectId:'pr1',milestoneId:'m1'});
 });

 it('offers no new issue and no adding in an archived project, and says why',async()=>{
  open(detail({archivedAt:at}),'issues',{search:async()=>none()});
  expect(await screen.findByRole('button',{name:'+ NEW ISSUE IN THIS PROJECT'})).toBeDisabled();
  expect(screen.getByText(/archived: restore it to file new work in it/)).toBeInTheDocument();
  expect(screen.queryByRole('button',{name:'ADD EXISTING ISSUES…'})).toBeNull();
 });

 it('offers neither to an agent or an observer',async()=>{
  open(detail(),'issues',{search:async()=>none()},false);
  await screen.findByText('Nothing in this project yet.');
  expect(screen.queryByRole('button',{name:'ADD EXISTING ISSUES…'})).toBeNull();
 });
});

describe('adding existing issues',()=>{
 const inProject=issue({id:'a',identifier:'TI-1',title:'Already here',projectId:'pr1'});
 const loose=issue({id:'b',identifier:'TI-2',title:'Loose work',projectId:null,revision:'4'});
 const elsewhere=issue({id:'c',identifier:'TI-3',title:'Someone else’s work',projectId:'pr2',revision:'7'});
 const search=async(_q?:Query)=>none({issues:[inProject,loose,elsewhere]});

 it('lists open issues that are not in the project, says where they are now, and links the ticked ones',async()=>{
  const u=userEvent.setup();
  const update=vi.fn(async(i:{id:string})=>issue({id:i.id}));
  const {onChanged}=open(detail(),'issues',{search,update});
  await u.click(await screen.findByRole('button',{name:'ADD EXISTING ISSUES…'}));
  const panel=await screen.findByRole('region',{name:'Add existing issues'});
  const list=await within(panel).findByRole('list',{name:'Issues that can be added'});
  const items=within(list).getAllByRole('listitem');
  expect(items.map(li=>li.textContent)).toEqual(['TI-2 Loose work','TI-3 Someone else’s work · now in Other']); // TI-1 is already here
  const add=within(panel).getByRole('button',{name:'ADD TO THIS PROJECT'});
  expect(add).toBeDisabled();
  await u.click(within(items[0]).getByRole('checkbox'));
  await u.click(within(items[1]).getByRole('checkbox'));
  await u.click(within(panel).getByRole('button',{name:'ADD 2 TO THIS PROJECT'}));
  await waitFor(()=>expect(update).toHaveBeenCalledTimes(2));
  expect(update.mock.calls.map(c=>c[0])).toEqual([expect.objectContaining({id:'b',expectedRevision:'4',projectId:'pr1'}),expect.objectContaining({id:'c',expectedRevision:'7',projectId:'pr1'})]);
  expect(await within(panel).findByText('Added 2 issues to this project.')).toBeInTheDocument();
  expect(onChanged).toHaveBeenCalled();
 });

 it('says which issues could not be added and why, and still adds the rest',async()=>{
  const u=userEvent.setup();
  const update=vi.fn(async(i:{id:string})=>{if(i.id==='b')throw Object.assign(new Error('revision_conflict: Issue changed; reload and reconcile your edit'),{code:'revision_conflict'});return issue({id:i.id})});
  open(detail(),'issues',{search,update});
  await u.click(await screen.findByRole('button',{name:'ADD EXISTING ISSUES…'}));
  const panel=await screen.findByRole('region',{name:'Add existing issues'});
  for(const cb of await within(panel).findAllByRole('checkbox'))await u.click(cb);
  await u.click(within(panel).getByRole('button',{name:'ADD 2 TO THIS PROJECT'}));
  expect(await within(panel).findByText(/TI-2: Issue changed/)).toBeInTheDocument();
  expect(within(panel).getByText('Added 1 issue to this project.')).toBeInTheDocument();
 });

 it('searches the workspace for the words typed',async()=>{
  const u=userEvent.setup();
  const s=vi.fn(search);
  open(detail(),'issues',{search:s});
  await u.click(await screen.findByRole('button',{name:'ADD EXISTING ISSUES…'}));
  await u.type(await screen.findByLabelText('Find issues'),'loose');
  await waitFor(()=>expect(s.mock.calls.some(([q])=>q?.text==='loose'&&q.open===true)).toBe(true));
 });
});

describe('the Backlog and Insights tabs',()=>{
 it('shows this project’s backlog, with its own counts',async()=>{
  const search=vi.fn(async(_q:Query)=>none({total:2}));
  open(detail(),'backlog',{search});
  expect(await screen.findByRole('group',{name:'Backlog views'})).toBeInTheDocument();
  await waitFor(()=>expect(search.mock.calls.length).toBeGreaterThan(3));
  for(const [q] of search.mock.calls)expect(q.projectId).toBe('pr1');
 });

 it('shows this project’s figures and does not offer another project',async()=>{
  const metrics=vi.fn(async(_q:{projectId?:string})=>({...emptyMetrics({from:'2027-01-01T00:00:00.000Z',to:'2027-01-31T00:00:00.000Z'}),empty:false}));
  open(detail(),'insights',{metrics,metricDefinitions:async()=>[]});
  await waitFor(()=>expect(metrics).toHaveBeenCalled());
  for(const [q] of metrics.mock.calls)expect(q.projectId).toBe('pr1');
  expect(screen.queryByLabelText('Project')).toBeNull();
  expect(screen.getByLabelText('Type')).toBeInTheDocument();
 });
});

describe('the issue screen on its own',()=>{
 it('is unchanged without a project: no project in its questions, its own page and heading',async()=>{
  const search=vi.fn(async(_q:Query)=>none());
  render(<Issues client={fakeClient({search})} hello={human} tick={0} onOpen={()=>{}} onChanged={()=>{}}/>);
  expect(await screen.findByRole('heading',{name:'Issues'})).toBeInTheDocument();
  expect(screen.getByRole('button',{name:'+ NEW ISSUE'})).toBeInTheDocument();
  await waitFor(()=>expect(search).toHaveBeenCalled());
  for(const [q] of search.mock.calls)expect(q.projectId).toBeUndefined();
  expect(screen.getByRole('group',{name:'Saved views',hidden:true})).toBeInTheDocument();
 });
});
