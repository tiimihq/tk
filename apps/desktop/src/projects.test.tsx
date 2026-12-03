import {beforeEach,describe,expect,it,vi} from 'vitest';
import {render,screen,waitFor,within} from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import {ProgressLine,ProjectPage,Projects} from './views/Projects';
import {Inspector} from './views/Inspector';
import {agent,fakeClient,human,issue,person} from './testkit';
import {fieldsOf,patchOf} from '../../../packages/ui/draft';
import {hrefFor,parseRoute} from '../../../packages/ui/format';
import type {MilestoneView,Progress,Project,ProjectDetail,ProjectSummary} from '../../../packages/client';

const team=[person(),agent(),person({id:'p2',name:'Noor'})];
const at=new Date(Date.now()-2*3600*1000).toISOString().replace('Z','000Z');
const prog=(o:Partial<Progress>={}):Progress=>({issues:8,done:3,byStatus:{done:3,ready:5},canceled:0,containers:0,pointsDone:5,pointsTotal:13,unpointed:2,pointedIssues:6,...o});
const project=(o:Partial<Project>={}):Project=>({id:'pr1',name:'Notebook v1',objective:'A usable notebook for two people',ownerId:'p1',targetDate:'2027-06-30',health:'',healthNote:'',healthBy:null,healthAt:null,repositories:['github.com/acme/app'],cover:{sticker:'leaf',tone:'sage'},revision:'3',createdAt:at,createdBy:'p1',updatedAt:at,archivedAt:null,archivedBy:null,...o});
const summary=(o:Partial<ProjectSummary>={}):ProjectSummary=>({...project(),progress:prog(),openMilestones:1,milestones:2,...o});
const ms=(o:Partial<MilestoneView>={}):MilestoneView=>({id:'m1',projectId:'pr1',name:'Beta',description:'Two people use it daily',targetDate:'2027-05-01',state:'open',stateNote:'',stateAt:null,stateBy:null,revision:'1',createdAt:at,updatedAt:at,progress:prog({issues:3,done:1,pointsDone:1,pointsTotal:3,pointedIssues:2,unpointed:1}),...o});
const detail=(o:Partial<ProjectDetail>={}):ProjectDetail=>({...project(),progress:prog(),milestones:[ms()],unplanned:prog({issues:5}),...o});
const ok=(o:Partial<Project>={})=>vi.fn(async()=>project(o));

beforeEach(()=>{location.hash=''});

function list(items:ProjectSummary[],o:Record<string,unknown>={}){
 const client=fakeClient({projects:vi.fn(async()=>items),teammates:async()=>team,createProject:ok(),...o});
 render(<Projects client={client} hello={human} tick={0} onChanged={()=>{}}/>);
 return client;
}
function page(d:ProjectDetail,o:Record<string,unknown>={},canEdit=true,tab?:'issues'|'backlog'|'insights'|'history'){
 const onChanged=vi.fn();
 const client=fakeClient({project:async()=>d,search:async()=>({issues:[],hasMore:false,coverage:'local-workspace'}),projectEvents:async()=>[],updateProject:ok(),archiveProject:ok(),restoreProject:ok(),createMilestone:vi.fn(async()=>ms()),updateMilestone:vi.fn(async()=>ms()),setMilestoneState:vi.fn(async()=>ms()),...o});
 render(<ProjectPage client={client} hello={human} id={d.id} tab={tab} team={team} tick={0} canEdit={canEdit} onChanged={onChanged}/>);
 return {client,onChanged};
}

describe('progress line',()=>{
 it('always shows what a number is out of, and that it counts issues, not effort',()=>{
  render(<ProgressLine p={prog()}/>);
  expect(screen.getByText('3 of 8')).toBeInTheDocument();
  expect(screen.getByText(/5 of 13 points done, across the 6 of 8 issues that have points \(2 have none\)/)).toBeInTheDocument();
  expect(screen.getByText(/This counts issues, not effort/)).toBeInTheDocument();
  expect(screen.getByRole('progressbar',{name:'3 of 8 issues done'})).toHaveAttribute('max','8');
 });
 it('says what was left out of the count, instead of hiding it',()=>{
  render(<ProgressLine p={prog({canceled:2,containers:1})}/>);
  expect(screen.getByText(/2 canceled, not counted/)).toBeInTheDocument();
  expect(screen.getByText(/1 with children, not counted \(their children are\)/)).toBeInTheDocument();
 });
 it('is honest when there is nothing to count or no points',()=>{
  const {unmount}=render(<ProgressLine p={prog({issues:0,done:0,canceled:0,containers:0,byStatus:{}})}/>);
  expect(screen.getByText('No issues linked yet.')).toBeInTheDocument();
  expect(screen.queryByRole('progressbar')).toBeNull();
  unmount();
  render(<ProgressLine p={prog({pointedIssues:0,pointsTotal:0,pointsDone:0,unpointed:8})}/>);
  expect(screen.getByText(/No counted issue has points yet/)).toBeInTheDocument();
 });
});

describe('project list',()=>{
 it('shows each project with its goal, owner, target, health and progress',async()=>{
  list([summary(),summary({id:'pr2',name:'Docs',health:'at_risk',healthNote:'waiting on the key',healthBy:'p2',healthAt:at,cover:{sticker:'none',tone:'sky'},ownerId:null,targetDate:null,progress:prog({issues:0,done:0,byStatus:{}}),archivedAt:at})]);
  const a=await screen.findByRole('link',{name:'Project Notebook v1'});
  expect(within(a).getByText('No health set')).toBeInTheDocument();
  expect(within(a).getByText(/Owner: Maya · Target: 2027-06-30 · Milestones: 1 open of 2/)).toBeInTheDocument();
  expect(within(a).getByText('3 of 8')).toBeInTheDocument();
  expect(a).toHaveAttribute('href','#/projects/pr1');
  const b=screen.getByRole('link',{name:'Project Docs'});
  expect(within(b).getByText('At risk')).toBeInTheDocument();
  expect(within(b).getByText('Archived')).toBeInTheDocument();
  expect(within(b).getByText(/Health set by Noor 2h ago: waiting on the key/)).toBeInTheDocument();
  expect(within(b).getByText(/Owner: nobody yet · Target: no date/)).toBeInTheDocument();
  expect(within(b).getByText('No issues linked yet.')).toBeInTheDocument();
 });
 it('says how to start when there are none, and when a search finds none',async()=>{
  const u=userEvent.setup();
  const client=list([]);
  expect(await screen.findByText('No projects yet.')).toBeInTheDocument();
  await u.type(screen.getByLabelText('Search projects'),'zzz');
  expect(await screen.findByText('No project matches.')).toBeInTheDocument();
  await waitFor(()=>expect(client.projects).toHaveBeenLastCalledWith({includeArchived:false,text:'zzz'}));
 });
 it('can include archived projects',async()=>{
  const u=userEvent.setup();
  const client=list([summary()]);
  await screen.findByText('Notebook v1');
  await u.click(screen.getByRole('checkbox',{name:/Show archived/}));
  await waitFor(()=>expect(client.projects).toHaveBeenLastCalledWith({includeArchived:true,text:undefined}));
 });
 it('creates a project with exactly what was entered, then opens it',async()=>{
  const u=userEvent.setup();
  const createProject=vi.fn(async()=>project({id:'new1'}));
  list([],{createProject});
  await u.click(await screen.findByRole('button',{name:'NEW PROJECT…'}));
  const f=screen.getByRole('form',{name:'New project'});
  expect(within(f).getByRole('button',{name:'CREATE PROJECT'})).toBeDisabled();
  await u.type(within(f).getByLabelText('Name'),'  Launch  ');
  await u.selectOptions(within(f).getByLabelText(/^Owner/),'p2');
  expect([...(within(f).getByLabelText(/^Owner/) as HTMLSelectElement).options].map(o=>o.text)).toEqual(['Nobody yet','Maya','Noor']);
  await u.type(within(f).getByLabelText(/^Objective/),'Ship v1');
  await u.type(within(f).getByLabelText(/^Repositories/),'github.com/a/b{enter}github.com/c/d');
  await u.selectOptions(within(f).getByLabelText('Cover sticker'),'star');
  await u.selectOptions(within(f).getByLabelText('Cover tone'),'rose');
  await u.click(within(f).getByRole('button',{name:'CREATE PROJECT'}));
  expect(createProject).toHaveBeenCalledWith(expect.objectContaining({name:'Launch',objective:'Ship v1',ownerId:'p2',repositories:['github.com/a/b','github.com/c/d'],cover:{sticker:'star',tone:'rose'},targetDate:undefined}));
  await waitFor(()=>expect(location.hash).toBe('#/projects/new1'));
 });
 it('shows the refusal and keeps the form when a name is taken',async()=>{
  const u=userEvent.setup();
  list([],{createProject:async()=>{throw Object.assign(new Error('already_exists: An open project already has that name'),{code:'already_exists'})}});
  await u.click(await screen.findByRole('button',{name:'NEW PROJECT…'}));
  await u.type(screen.getByLabelText('Name'),'Dup');
  await u.click(screen.getByRole('button',{name:'CREATE PROJECT'}));
  expect(await screen.findByRole('alert')).toHaveTextContent('already has that name');
  expect(screen.getByRole('form',{name:'New project'})).toBeInTheDocument();
 });
});

describe('project page',()=>{
 it('shows the goal, who owns it, the date, repositories, and when and by whom health was set',async()=>{
  page(detail({health:'on_track',healthNote:'on plan',healthBy:'p2',healthAt:at}));
  expect(await screen.findByRole('heading',{name:'Notebook v1'})).toBeInTheDocument();
  expect(screen.getByText('A usable notebook for two people')).toBeInTheDocument();
  expect(screen.getByText(/Owner: Maya · Target: 2027-06-30 · Repositories: github.com\/acme\/app/)).toBeInTheDocument();
  expect(screen.getByText(/Set by a person, never worked out for you. Last set by Noor 2h ago: on plan\./)).toBeInTheDocument();
  expect(screen.getByText(/5 of these 8 issues belong to no milestone/)).toBeInTheDocument();
 });
 it('says plainly that nobody has set health',async()=>{
  page(detail());
  expect(await screen.findByText(/Nobody has set it\./)).toBeInTheDocument();
  expect(screen.getByLabelText('Note (why)')).toBeDisabled();
 });
 it('sets health with a note',async()=>{
  const u=userEvent.setup();
  const {client}=page(detail());
  const f=await screen.findByRole('form',{name:'Set health'});
  expect(within(f).getByRole('button',{name:'SAVE HEALTH'})).toBeDisabled();
  await u.selectOptions(within(f).getByLabelText('Health'),'at_risk');
  await u.type(within(f).getByLabelText('Note (why)'),'blocked on signing');
  await u.click(within(f).getByRole('button',{name:'SAVE HEALTH'}));
  expect(client.updateProject).toHaveBeenCalledWith(expect.objectContaining({id:'pr1',expectedRevision:'3',health:'at_risk',healthNote:'blocked on signing'}));
  expect(await screen.findByText('Health saved.')).toBeInTheDocument();
 });
 it('clears health by sending none',async()=>{
  const u=userEvent.setup();
  const {client}=page(detail({health:'off_track',healthNote:'late',healthBy:'p1',healthAt:at}));
  const f=await screen.findByRole('form',{name:'Set health'});
  await u.selectOptions(within(f).getByLabelText('Health'),'');
  await u.click(within(f).getByRole('button',{name:'SAVE HEALTH'}));
  expect(client.updateProject).toHaveBeenCalledWith(expect.objectContaining({health:'none',healthNote:''}));
 });
 it('lists milestones with their own progress, and closes one with or without a note',async()=>{
  const u=userEvent.setup();
  const {client}=page(detail({milestones:[ms(),ms({id:'m2',name:'GA',state:'reached',stateNote:'shipped',revision:'2',progress:prog({issues:2,done:2,pointedIssues:0,pointsTotal:0,pointsDone:0,unpointed:2})})]}));
  const beta=await screen.findByRole('article',{name:'Milestone Beta'});
  expect(within(beta).getByText('Open')).toBeInTheDocument();
  expect(within(beta).getByText(/What reached means: Two people use it daily/)).toBeInTheDocument();
  expect(within(beta).getByText('1 of 3')).toBeInTheDocument();
  const ga=screen.getByRole('article',{name:'Milestone GA'});
  expect(within(ga).getByText('Reached')).toBeInTheDocument();
  expect(within(ga).getByText('Note: shipped')).toBeInTheDocument();
  await u.click(within(beta).getByRole('button',{name:'MARK REACHED…'}));
  await u.click(within(screen.getByRole('form',{name:'Mark reached'})).getByRole('button',{name:'MARK REACHED'}));
  expect(client.setMilestoneState).toHaveBeenCalledWith(expect.objectContaining({id:'m1',expectedRevision:'1',state:'reached',note:undefined}));
  await u.click(within(ga).getByRole('button',{name:'REOPEN'}));
  expect(client.setMilestoneState).toHaveBeenLastCalledWith(expect.objectContaining({id:'m2',expectedRevision:'2',state:'open'}));
 });
 it('will not drop a milestone without a reason',async()=>{
  const u=userEvent.setup();
  const {client}=page(detail());
  await u.click(await screen.findByRole('button',{name:'DROP…'}));
  const f=screen.getByRole('form',{name:'Drop the milestone'});
  expect(within(f).getByLabelText('Why is it being dropped?')).toBeRequired();
  await u.type(within(f).getByLabelText('Why is it being dropped?'),'scope cut');
  await u.click(within(f).getByRole('button',{name:'DROP IT'}));
  expect(client.setMilestoneState).toHaveBeenCalledWith(expect.objectContaining({state:'dropped',note:'scope cut'}));
 });
 it('adds and edits a milestone',async()=>{
  const u=userEvent.setup();
  const {client}=page(detail());
  await u.click(await screen.findByRole('button',{name:'ADD A MILESTONE…'}));
  const f=screen.getByRole('form',{name:'New milestone'});
  await u.type(within(f).getByLabelText('Name'),'RC');
  await u.click(within(f).getByRole('button',{name:'ADD MILESTONE'}));
  expect(client.createMilestone).toHaveBeenCalledWith(expect.objectContaining({projectId:'pr1',name:'RC',targetDate:undefined}));
  await u.click(within(await screen.findByRole('article',{name:'Milestone Beta'})).getByRole('button',{name:'EDIT…'}));
  const e=screen.getByRole('form',{name:'Edit milestone Beta'});
  await u.clear(within(e).getByLabelText('Name'));
  await u.type(within(e).getByLabelText('Name'),'Beta 1');
  await u.click(within(e).getByRole('button',{name:'SAVE MILESTONE'}));
  expect(client.updateMilestone).toHaveBeenCalledWith(expect.objectContaining({id:'m1',expectedRevision:'1',name:'Beta 1',targetDate:'2027-05-01'}));
 });
 it('edits the project, sending the revision it was shown',async()=>{
  const u=userEvent.setup();
  const {client}=page(detail());
  await u.click(await screen.findByRole('button',{name:'EDIT PROJECT…'}));
  const f=screen.getByRole('form',{name:'Edit the project'});
  expect(within(f).getByLabelText('Name')).toHaveValue('Notebook v1');
  await u.clear(within(f).getByLabelText('Name'));
  await u.type(within(f).getByLabelText('Name'),'Notebook v2');
  await u.click(within(f).getByRole('button',{name:'SAVE PROJECT'}));
  expect(client.updateProject).toHaveBeenCalledWith(expect.objectContaining({id:'pr1',expectedRevision:'3',name:'Notebook v2',ownerId:'p1',targetDate:'2027-06-30',repositories:['github.com/acme/app']}));
 });
 it('archives only after confirming, and says what archiving keeps',async()=>{
  const u=userEvent.setup();
  const {client}=page(detail());
  await u.click(await screen.findByRole('button',{name:'ARCHIVE…'}));
  expect(screen.getByText(/keeps the project, its milestones and its linked work/)).toBeInTheDocument();
  expect(client.archiveProject).not.toHaveBeenCalled();
  await u.click(screen.getByRole('button',{name:'CONFIRM ARCHIVE'}));
  expect(client.archiveProject).toHaveBeenCalledWith(expect.objectContaining({id:'pr1',expectedRevision:'3'}));
 });
 it('shows an archived project as archived: no editing, restore offered',async()=>{
  const u=userEvent.setup();
  const {client}=page(detail({archivedAt:at,archivedBy:'p1'}));
  expect(await screen.findByText(/This project is archived\. Its work stays linked and counted/)).toBeInTheDocument();
  expect(screen.queryByRole('button',{name:'EDIT PROJECT…'})).toBeNull();
  expect(screen.queryByRole('form',{name:'Set health'})).toBeNull();
  expect(screen.queryByRole('button',{name:'ADD A MILESTONE…'})).toBeNull();
  expect(screen.queryByRole('button',{name:'ARCHIVE…'})).toBeNull();
  await u.click(screen.getByRole('button',{name:'RESTORE THE PROJECT'}));
  expect(client.restoreProject).toHaveBeenCalledWith(expect.objectContaining({id:'pr1'}));
 });
 it('offers an agent no controls at all',async()=>{
  page(detail(),{},false);
  await screen.findByRole('heading',{name:'Notebook v1'});
  for(const name of ['EDIT PROJECT…','ARCHIVE…','ADD A MILESTONE…','MARK REACHED…','EDIT…'])expect(screen.queryByRole('button',{name})).toBeNull();
  expect(screen.queryByRole('form',{name:'Set health'})).toBeNull();
  expect(screen.getByRole('article',{name:'Milestone Beta'})).toBeInTheDocument();
 });
 it('shows what is in progress now, with a link to each issue',async()=>{
  page(detail(),{search:async(q:{status?:string;limit:number})=>({issues:q.status==='in_progress'&&q.limit>1?[issue({id:'i9',identifier:'TI-9',title:'Wire the sender',status:'in_progress',executorId:'a1'})]:[],hasMore:false,total:q.limit===1?0:undefined,coverage:'local-workspace' as const})});
  const link=await screen.findByRole('link',{name:'TI-9'});
  expect(link).toHaveAttribute('href','#/issues/i9');
  expect(screen.getByText(/Wire the sender/)).toBeInTheDocument();
  expect(screen.getByRole('link',{name:/See all the issues/})).toHaveAttribute('href','#/projects/pr1/issues');
 });
 it('keeps the history on its own tab',async()=>{
  page(detail(),{projectEvents:async()=>[{id:'3',projectId:'pr1',milestoneId:'m1',at,actorId:'p2',kind:'milestone_state',detail:{from:'open',to:'dropped',note:'scope cut'}},{id:'2',projectId:'pr1',milestoneId:null,at,actorId:'p1',kind:'health_set',detail:{from:'',to:'at_risk',note:'late'}},{id:'1',projectId:'pr1',milestoneId:null,at,actorId:'p1',kind:'created',detail:{name:'Notebook v1'}}]},true,'history');
  expect(await screen.findByText(/Noor moved a milestone from open to dropped: scope cut/)).toBeInTheDocument();
  expect(screen.getByText(/Maya set health to At risk: late/)).toBeInTheDocument();
  expect(screen.getByText(/Maya created the project/)).toBeInTheDocument();
  expect(screen.queryByText('Progress')).toBeNull();
 });
 it('shows a stale save as a refusal and keeps the page',async()=>{
  const u=userEvent.setup();
  page(detail(),{updateProject:async()=>{throw Object.assign(new Error('revision_conflict: Project changed; reload and reconcile your edit'),{code:'revision_conflict'})}});
  const f=await screen.findByRole('form',{name:'Set health'});
  await u.selectOptions(within(f).getByLabelText('Health'),'on_track');
  await u.click(within(f).getByRole('button',{name:'SAVE HEALTH'}));
  expect(await screen.findByRole('alert')).toHaveTextContent('Project changed');
  expect(screen.getByRole('heading',{name:'Notebook v1'})).toBeInTheDocument();
 });
 it('reports a project that cannot be found',async()=>{
  page(detail(),{project:async()=>{throw Object.assign(new Error('not_found: Project not found'),{code:'not_found'})}});
  expect(await screen.findByRole('alert')).toHaveTextContent('Project not found');
  expect(screen.getByRole('link',{name:'← All projects'})).toHaveAttribute('href','#/projects');
 });
});

describe('who may change projects',()=>{
 it('gives an agent session no way to create, edit or archive, from the screen that mounts them',async()=>{
  const client=fakeClient({projects:async()=>[summary()],project:async()=>detail(),search:async()=>({issues:[],hasMore:false,coverage:'local-workspace'}),projectEvents:async()=>[],teammates:async()=>team});
  const {unmount}=render(<Projects client={client} hello={{...human,actor:{id:'a1',kind:'agent'}}} tick={0} id="pr1" onChanged={()=>{}}/>);
  await screen.findByRole('heading',{name:'Notebook v1'});
  for(const name of ['EDIT PROJECT…','ARCHIVE…','ADD A MILESTONE…'])expect(screen.queryByRole('button',{name})).toBeNull();
  unmount();
  render(<Projects client={client} hello={human} tick={0} id="pr1" onChanged={()=>{}}/>);
  expect(await screen.findByRole('button',{name:'EDIT PROJECT…'})).toBeInTheDocument();
 });
});

describe('project routes and the issue panel',()=>{
 it('parses and builds project routes',()=>{
  expect(parseRoute('#/projects')).toEqual({name:'projects'});
  expect(parseRoute('#/projects/p%2F1')).toEqual({name:'projects',id:'p/1'});
  expect(hrefFor({name:'projects',id:'a b'})).toBe('#/projects/a%20b');
  expect(hrefFor({name:'projects'})).toBe('#/projects');
 });
 it('patches the project and milestone only when they changed, clearing with an empty string',()=>{
  const base=fieldsOf(issue({projectId:'pr1',milestoneId:'m1'}));
  expect(patchOf(base,base)).toEqual({});
  expect(patchOf(base,{...base,milestoneId:''})).toEqual({milestoneId:''});
  expect(patchOf(base,{...base,projectId:'pr2',milestoneId:''})).toEqual({projectId:'pr2',milestoneId:''});
  expect(patchOf(base,{...base,projectId:'',milestoneId:''})).toEqual({projectId:'',milestoneId:''});
  expect(patchOf(fieldsOf(issue()),{...fieldsOf(issue()),projectId:'pr1'})).toEqual({projectId:'pr1'});
 });
 function openIssue(i:Parameters<typeof issue>[0],o:Record<string,unknown>={}){
  const base=issue({status:'draft',executorId:null,ownerId:'p1',acceptance:[],revision:'3',...i});
  const update=vi.fn(async(x:object)=>({...base,...x,revision:'4'}));
  const client=fakeClient({get:async()=>base,readiness:async()=>({ready:true,blocked:false,blockedBy:[],executable:true,missing:[]}),claims:async()=>[],attempts:async()=>[],update,
   projects:async()=>[summary(),summary({id:'pr2',name:'Docs'}),summary({id:'pr3',name:'Old one',archivedAt:at})],
   project:async(id:string)=>detail({id,milestones:id==='pr1'?[ms(),ms({id:'m2',name:'Done one',state:'reached'})]:[ms({id:'m9',projectId:'pr2',name:'Docs beta'})]}),...o});
  render(<Inspector client={client} issue={base} team={team} tick={0} canEdit onSaved={()=>{}} onClose={()=>{}}/>);
  return {update};
 }
 it('offers open projects, and the current one even when archived',async()=>{
  openIssue({projectId:'pr3'});
  const sel=await screen.findByLabelText(/^Project/) as HTMLSelectElement;
  await waitFor(()=>expect([...sel.options].map(o=>o.text)).toEqual(['No project','Notebook v1','Docs','Old one (archived)']));
  expect(sel.value).toBe('pr3');
 });
 it('does not offer an archived project to an issue that is not in it',async()=>{
  openIssue({projectId:null});
  const sel=await screen.findByLabelText(/^Project/) as HTMLSelectElement;
  await waitFor(()=>expect([...sel.options].map(o=>o.text)).toEqual(['No project','Notebook v1','Docs']));
  expect(screen.queryByLabelText(/^Milestone/)).toBeNull();
 });
 it('shows the project’s open milestones, and a closed one only while it is the current choice',async()=>{
  const u=userEvent.setup();
  openIssue({projectId:'pr1',milestoneId:'m2'});
  const sel=await screen.findByLabelText(/^Milestone/) as HTMLSelectElement;
  await waitFor(()=>expect([...sel.options].map(o=>o.text)).toEqual(['No milestone','Beta','Done one (reached)']));
  await u.selectOptions(sel,'m1');
  expect([...sel.options].map(o=>o.text)).toEqual(['No milestone','Beta']);
 });
 it('clears the milestone when the project changes, and saves both',async()=>{
  const u=userEvent.setup();
  const {update}=openIssue({projectId:'pr1',milestoneId:'m1'});
  await waitFor(()=>expect((screen.getByLabelText(/^Milestone/) as HTMLSelectElement).value).toBe('m1'));
  await u.selectOptions(screen.getByLabelText(/^Project/),'pr2');
  await waitFor(()=>expect((screen.getByLabelText(/^Milestone/) as HTMLSelectElement).value).toBe(''));
  await u.selectOptions(screen.getByLabelText(/^Milestone/),'m9');
  await u.click(screen.getByRole('button',{name:'SAVE CHANGES'}));
  await waitFor(()=>expect(update).toHaveBeenCalledWith(expect.objectContaining({projectId:'pr2',milestoneId:'m9'})));
 });
 it('removes the project and milestone together',async()=>{
  const u=userEvent.setup();
  const {update}=openIssue({projectId:'pr1',milestoneId:'m1'});
  await waitFor(()=>expect((screen.getByLabelText(/^Project/) as HTMLSelectElement).value).toBe('pr1'));
  await u.selectOptions(screen.getByLabelText(/^Project/),'');
  await u.click(screen.getByRole('button',{name:'SAVE CHANGES'}));
  await waitFor(()=>expect(update).toHaveBeenCalledWith(expect.objectContaining({projectId:'',milestoneId:''})));
  expect(screen.queryByLabelText(/^Milestone/)).toBeNull();
 });
});
