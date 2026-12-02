import {afterEach,describe,expect,it,vi} from 'vitest';
import {cleanup,render,screen,waitFor,within} from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import {Import} from './views/Import';
import {Provenance} from './views/Provenance';
import {App} from './App';
import {agent,agentHello,fakeClient,human,issue,person} from './testkit';
import {hasWork,previewLine,runLine,setEntry} from '../../../packages/ui/import';
import type {ExternalOrigin,ImportPreview,ImportRun,ImportSource,IssueProvenance} from '../../../packages/client';

afterEach(()=>cleanup());

const SOURCES:ImportSource[]=[
 {id:'github',name:'GitHub Issues',supported:true,how:'From a file you save: the issue list the GitHub REST API returns.',command:'gh api "repos/OWNER/REPO/issues?state=all&per_page=100" --paginate --slurp > github-issues.json',steps:['Install gh and sign in.','Run the command below.','Choose the saved file below.','Read the preview.','Confirm, then make the work you want done Ready.'],limits:['Pull requests are skipped and counted.']},
 {id:'linear',name:'Linear',supported:true,how:'From a file you save: the issue nodes Linear returns.',limits:['Comments are kept in the record but not imported.']},
 {id:'jira',name:'Jira',supported:false,how:'Not importable into Tiimi yet. The tk command line keeps working with Jira; that path is unchanged.',limits:['No Jira mapping exists in Tiimi, so nothing is guessed.']},
];
const run=(o:Partial<ImportRun>={}):ImportRun=>({id:'imp_1',source:'github',sourceRef:'',digest:'d',state:'completed',total:5,created:3,updated:1,unchanged:0,conflicts:0,skipped:1,done:4,mapping:{},warnings:[],skips:[],error:'',startedAt:'2027-01-01T10:20:30.000000000Z',startedBy:'p1',finishedAt:'2027-01-01T10:21:00.000000000Z',...o});
const preview=(o:Partial<ImportPreview>={}):ImportPreview=>({source:'github',digest:'dig-1',total:5,create:3,update:1,unchanged:0,conflict:0,skipped:1,
 samples:[{sourceId:'github:a/b#1',ref:'a/b#1',title:'Crash on save',action:'create',externalStatus:'open',status:'triage',type:'bug',priority:'high'}],
 skips:[{sourceId:'github:a/b#9',reason:'it is a pull request, not an issue'}],statuses:[{state:'open',count:3,mapsTo:'triage',rule:'default'},{state:'closed',count:1,mapsTo:'done',rule:'default'}],
 people:[{name:'alice',count:2,mapped:false}],unmapped:{comments:4,milestone:1},warnings:['1 assignee in the file is not mapped to a person, so no one is made the owner for them.'],alreadyApplied:null,...o});

function mount(c:Record<string,unknown>={},hello=human){
 const client=fakeClient({importSources:async()=>SOURCES,importRuns:async()=>[],projects:async()=>[],teammates:async()=>[person(),agent()],...c});
 render(<Import client={client} hello={hello} tick={0} onChanged={()=>{}}/>);
 return client;
}
const file=(body:string,name='issues.json')=>new File([body],name,{type:'application/json'});
async function pick(u:ReturnType<typeof userEvent.setup>,body='[{"number":1}]',name?:string){
 const input=document.querySelector('input[type=file]') as HTMLInputElement;
 await u.upload(input,file(body,name));
}

describe('import wording',()=>{
 it('says a preview in the order a person decides',()=>{
  expect(previewLine({total:5,create:3,update:1,unchanged:0,conflict:0,skipped:1})).toBe('5 records: 3 to create, 1 to update, 1 skipped.');
  expect(previewLine({total:1,create:0,update:0,unchanged:1,conflict:0,skipped:0})).toBe('1 record: 1 already imported.');
  expect(previewLine({total:2,create:0,update:0,unchanged:0,conflict:2,skipped:0})).toBe('2 records: 2 where Tiimi’s copy is kept.');
  expect(previewLine({total:0,create:0,update:0,unchanged:0,conflict:0,skipped:0})).toBe('0 records: nothing to do.');
  expect(hasWork({create:0,update:0,conflict:0})).toBe(false);expect(hasWork({create:0,update:0,conflict:1})).toBe(true);
  expect(runLine({created:3,updated:1,unchanged:2,conflicts:1,skipped:1})).toBe('3 created, 1 updated, 2 left alone, 1 kept as Tiimi’s copy, 1 skipped.');
 });
 it('builds a mapping entry by entry and drops it when cleared',()=>{
  let m=setEntry({},'statuses','open','draft');
  expect(m).toEqual({statuses:{open:'draft'}});
  m=setEntry(m,'identities','alice','p1');expect(m).toEqual({statuses:{open:'draft'},identities:{alice:'p1'}});
  m=setEntry(m,'statuses','open','');expect(m).toEqual({identities:{alice:'p1'}});
  expect(setEntry({},'types','bug','')).toEqual({});
 });
});

describe('the import screen',()=>{
 it('lists every tracker, says which cannot be imported and why, and that the existing path is unchanged',async()=>{
  mount();
  const jira=await screen.findByRole('region',{name:'Jira'});
  expect(within(jira).getByText('Cannot import yet')).toBeInTheDocument();
  expect(within(jira).getByText(/path is unchanged/)).toBeInTheDocument();
  expect(within(screen.getByRole('region',{name:'GitHub Issues'})).getByText('Can import')).toBeInTheDocument();
  expect(screen.getByText(/never connects to the tracker and never changes it/)).toBeInTheDocument();
  const select=screen.getByLabelText('Tracker') as HTMLSelectElement;
  expect([...select.options].map(o=>o.value)).toEqual(['github','linear']); // Jira is not offered
 });
 it('walks a person through bringing work in, with a command to copy, and offers no steps for a tracker it cannot import',async()=>{
  const u=userEvent.setup();
  const copyText=vi.fn(async()=>{});
  mount({copyText});
  const gh=await screen.findByRole('region',{name:'GitHub Issues'});
  expect(within(gh).getByText('HOW TO BRING IT IN')).toBeInTheDocument();
  const steps=within(gh).getAllByRole('listitem').filter(li=>li.closest('ol'));
  expect(steps.map(li=>li.textContent)).toEqual(['Install gh and sign in.','Run the command below.','Choose the saved file below.','Read the preview.','Confirm, then make the work you want done Ready.']);
  expect(within(gh).getByLabelText('GitHub Issues export command').textContent).toContain('state=all');
  expect(within(gh).getByLabelText('GitHub Issues export command').textContent).toContain('--slurp');
  await u.click(within(gh).getByRole('button',{name:'COPY COMMAND'}));
  expect(copyText).toHaveBeenCalledWith(expect.stringContaining('gh api'));
  expect(await within(gh).findByRole('button',{name:'COPIED'})).toBeInTheDocument();
  const jira=screen.getByRole('region',{name:'Jira'});
  expect(within(jira).queryByText('HOW TO BRING IT IN')).toBeNull();
  expect(within(jira).queryByRole('button',{name:'COPY COMMAND'})).toBeNull();
 });
 it('previews a chosen file at once, writes nothing, and shows everything a person needs to decide',async()=>{
  const u=userEvent.setup();
  const previewImport=vi.fn(async()=>preview()),applyImport=vi.fn();
  mount({previewImport,applyImport});
  await screen.findByRole('region',{name:'Jira'});
  await pick(u,'[{"number":1,"title":"Crash"}]');
  await waitFor(()=>expect(previewImport).toHaveBeenCalledTimes(1));
  expect(previewImport).toHaveBeenCalledWith({source:'github',payload:[{number:1,title:'Crash'}],sourceRef:undefined,mapping:{}});
  expect(await screen.findByText('5 records: 3 to create, 1 to update, 1 skipped.')).toBeInTheDocument();
  expect(screen.getByText(/not mapped to a person, so no one is made the owner/)).toBeInTheDocument();
  expect(screen.getByText('comments')).toBeInTheDocument();
  expect(screen.getByText(/every issue keeps the source’s whole record/)).toBeInTheDocument();
  expect(screen.getByText(/it is a pull request, not an issue/)).toBeInTheDocument();
  expect(screen.getByText('Crash on save')).toBeInTheDocument();
  expect(screen.getByText('Will create')).toBeInTheDocument();
  expect(applyImport).not.toHaveBeenCalled();
 });
 it('applies exactly the preview that was shown, only after a confirmation that says it never touches the tracker',async()=>{
  const u=userEvent.setup();
  const applyImport=vi.fn(async()=>run({warnings:['a parent was not found']}));
  mount({previewImport:async()=>preview({digest:'the-digest'}),applyImport});
  await screen.findByRole('region',{name:'Jira'});
  await pick(u);
  await u.click(await screen.findByRole('button',{name:'IMPORT…'}));
  expect(applyImport).not.toHaveBeenCalled();
  expect(screen.getByText(/writes 3 new and 1 changed issues in Tiimi\. It does not touch GitHub\./)).toBeInTheDocument();
  await u.click(screen.getByRole('button',{name:'CANCEL'}));
  expect(applyImport).not.toHaveBeenCalled();
  await u.click(screen.getByRole('button',{name:'IMPORT…'}));
  await u.click(screen.getByRole('button',{name:'CONFIRM IMPORT'}));
  await waitFor(()=>expect(applyImport).toHaveBeenCalledTimes(1));
  const sent=(applyImport.mock.calls[0] as unknown[])[0] as {expectedDigest:string;operationId:string;source:string};
  expect(sent.expectedDigest).toBe('the-digest');expect(sent.source).toBe('github');expect(sent.operationId.length).toBeGreaterThan(8);
  const n=await screen.findByRole('status');
  expect(n).toHaveTextContent('Imported (imp_1): 3 created, 1 updated, 0 left alone, 0 kept as Tiimi’s copy, 1 skipped.');
  expect(n).toHaveTextContent('Note: a parent was not found');
  expect(screen.queryByRole('button',{name:'IMPORT…'})).toBeNull(); // the preview is gone: the file was used
 });
 it('offers nothing to apply when there is nothing to do, and says an applied import was applied',async()=>{
  const u=userEvent.setup();
  mount({previewImport:async()=>preview({create:0,update:0,conflict:0,unchanged:4,skipped:0,total:4,alreadyApplied:run()})});
  await screen.findByRole('region',{name:'Jira'});
  await pick(u);
  expect(await screen.findByText('4 records: 4 already imported.')).toBeInTheDocument();
  expect(screen.getByRole('button',{name:'IMPORT…'})).toBeDisabled();
  expect(screen.getByText(/This exact import was already applied \(imp_1\)/)).toBeInTheDocument();
 });
 it('re-previews when a state is sent somewhere else, and only offers places an import can reach',async()=>{
  const u=userEvent.setup();
  const previewImport=vi.fn(async()=>preview());
  mount({previewImport});
  await screen.findByRole('region',{name:'Jira'});
  await pick(u);
  const sel=await screen.findByLabelText('Where open lands') as HTMLSelectElement;
  expect([...sel.options].map(o=>o.value)).toEqual(['','draft','triage','done','canceled']);
  for(const bad of ['ready','in_progress','in_review'])expect([...sel.options].map(o=>o.value)).not.toContain(bad);
  await u.selectOptions(sel,'draft');
  await waitFor(()=>expect(previewImport).toHaveBeenCalledTimes(2));
  expect((previewImport.mock.calls[1] as unknown[])[0]).toMatchObject({mapping:{statuses:{open:'draft'}}});
 });
 it('maps an assignee to a person only when asked, and offers people, never agents',async()=>{
  const u=userEvent.setup();
  const previewImport=vi.fn(async()=>preview());
  mount({previewImport});
  await screen.findByRole('region',{name:'Jira'});
  await pick(u);
  const sel=await screen.findByLabelText('Owner for alice') as HTMLSelectElement;
  expect([...sel.options].map(o=>o.textContent)).toEqual(['No owner',person().name]);
  await u.selectOptions(sel,person().id);
  await waitFor(()=>expect(previewImport).toHaveBeenCalledTimes(2));
  expect((previewImport.mock.calls[1] as unknown[])[0]).toMatchObject({mapping:{identities:{alice:person().id}}});
 });
 it('puts the issues in a project when asked',async()=>{
  const u=userEvent.setup();
  const previewImport=vi.fn(async()=>preview());
  mount({previewImport,projects:async()=>[{id:'proj-1',name:'Platform',archivedAt:null},{id:'proj-2',name:'Old',archivedAt:'2027-01-01T00:00:00.000000000Z'}]});
  await screen.findByRole('region',{name:'Jira'});
  await pick(u);
  await screen.findByText('5 records: 3 to create, 1 to update, 1 skipped.');
  const sel=screen.getByLabelText('Put every imported issue in a project (optional)') as HTMLSelectElement;
  expect([...sel.options].map(o=>o.textContent)).toEqual(['No project','Platform']);
  await u.selectOptions(sel,'proj-1');
  await waitFor(()=>expect(previewImport).toHaveBeenCalledTimes(2));
  expect((previewImport.mock.calls[1] as unknown[])[0]).toMatchObject({mapping:{projectId:'proj-1'}});
 });
 it('passes the repository when the records do not name it',async()=>{
  const u=userEvent.setup();
  const previewImport=vi.fn(async()=>preview());
  mount({previewImport});
  await screen.findByRole('region',{name:'Jira'});
  await u.type(screen.getByLabelText('Repository (only if the records do not name it)'),'acme/web');
  await pick(u);
  await waitFor(()=>expect(previewImport).toHaveBeenCalled());
  expect((previewImport.mock.calls[0] as unknown[])[0]).toMatchObject({sourceRef:'acme/web'});
 });
 it('says a file that is not JSON is not, and sends nothing',async()=>{
  const u=userEvent.setup();
  const previewImport=vi.fn();
  mount({previewImport});
  await screen.findByRole('region',{name:'Jira'});
  await pick(u,'this is not json','notes.txt');
  expect(await screen.findByRole('alert')).toHaveTextContent('notes.txt is not valid JSON');
  expect(previewImport).not.toHaveBeenCalled();
 });
 it('relays a refusal from the service as it is',async()=>{
  const u=userEvent.setup();
  mount({previewImport:vi.fn(async()=>{throw Object.assign(new Error('invalid_payload: the file is an object with no list of issues in it'),{code:'invalid_payload'})})});
  await screen.findByRole('region',{name:'Jira'});
  await pick(u,'{"a":1}');
  expect(await screen.findByRole('alert')).toHaveTextContent('no list of issues in it');
  expect(screen.queryByRole('button',{name:'IMPORT…'})).toBeNull();
 });
 it('says a failed apply and keeps the preview so it can be repeated',async()=>{
  const u=userEvent.setup();
  const applyImport=vi.fn(async()=>{throw Object.assign(new Error('stale_preview: the file or the mapping is not the one that was previewed'),{code:'stale_preview'})});
  mount({previewImport:async()=>preview(),applyImport});
  await screen.findByRole('region',{name:'Jira'});
  await pick(u);
  await u.click(await screen.findByRole('button',{name:'IMPORT…'}));
  await u.click(screen.getByRole('button',{name:'CONFIRM IMPORT'}));
  expect(await screen.findByRole('alert')).toHaveTextContent('the file or the mapping is not the one that was previewed');
  expect(screen.getByRole('button',{name:'IMPORT…'})).toBeInTheDocument();
 });
 it('discards a preview without writing',async()=>{
  const u=userEvent.setup();
  const applyImport=vi.fn();
  mount({previewImport:async()=>preview(),applyImport});
  await screen.findByRole('region',{name:'Jira'});
  await pick(u);
  await u.click(await screen.findByRole('button',{name:'DISCARD'}));
  expect(screen.queryByRole('button',{name:'IMPORT…'})).toBeNull();
  expect(applyImport).not.toHaveBeenCalled();
 });
 it('lists past imports and says a stopped one is resumed by repeating it',async()=>{
  mount({importRuns:async()=>[run(),run({id:'imp_2',state:'failed',error:'disk full',created:200,done:200,total:450,skipped:0})]});
  const stopped=await screen.findByRole('region',{name:'Import imp_2'});
  expect(within(stopped).getByText('Stopped: repeat it to resume')).toBeInTheDocument();
  expect(within(stopped).getByRole('alert')).toHaveTextContent('disk full');
  expect(within(stopped).getByText('200 of 450 records')).toBeInTheDocument();
  expect(within(screen.getByRole('region',{name:'Import imp_1'})).getByText('Done')).toBeInTheDocument();
 });
 it('shows an agent nothing and asks for nothing',async()=>{
  const importSources=vi.fn(async()=>SOURCES);
  mount({importSources},agentHello);
  expect(await screen.findByText('Only a person can import work.')).toBeInTheDocument();
  expect(importSources).not.toHaveBeenCalled();
 });
 it('has a Settings link for a person only',async()=>{
  const u=userEvent.setup();
  location.hash='';
  render(<App client={fakeClient({importSources:async()=>SOURCES,importRuns:async()=>[]})}/>);
  await u.click(await screen.findByRole('button',{name:'Settings'}));
  const b=await screen.findByRole('link',{name:/^Import/});
  await u.click(b);
  expect(location.hash).toBe('#/import');
  expect(await screen.findByText('Bring work in.')).toBeInTheDocument();
  location.hash='';cleanup();
  render(<App client={fakeClient({hello:async()=>agentHello})}/>);
  await screen.findByText('● Local');
  await u.click(screen.getByRole('button',{name:'Settings'}));
  expect(screen.queryByRole('link',{name:/^Import/})).toBeNull();
 });
});

const origin=(o:Partial<ExternalOrigin>={}):ExternalOrigin=>({source:'github',sourceId:'github:a/b#12',ref:'a/b#12',url:'https://github.com/a/b/issues/12',externalStatus:'open',startedAtSource:false,labels:['bug'],assignees:['alice'],creator:'carol',unmapped:['comments','milestone'],runId:'imp_1',importedAt:new Date(Date.now()-3600000).toISOString(),updatedAt:new Date().toISOString(),diverged:false,...o});
const prov=(external:ExternalOrigin|null):IssueProvenance=>({issueId:'i1',creatorId:'p1',creatorKind:'human',filedVia:null,sourceAttemptId:null,sourceIssueId:null,sourceIssue:null,dedupeKey:null,mergedInto:null,duplicates:[],external});

describe('an imported issue',()=>{
 const show=(p:IssueProvenance)=>render(<Provenance client={fakeClient({provenance:async()=>p})} issue={issue()} team={[person(),agent()]} tick={0}/>);
 it('says where it came from, what the source called it, and that the link is one way',async()=>{
  show(prov(origin()));
  const b=await screen.findByTestId('external-origin');
  expect(b).toHaveTextContent('Imported from GitHub as a/b#12');
  expect(b).toHaveTextContent('nothing here changes the source');
  expect(b).toHaveTextContent('At the source it was “open”.');
  expect(b).toHaveTextContent('Assigned there to alice.');
  expect(b).toHaveTextContent('Kept in the import record, not in Tiimi’s fields: comments, milestone.');
  expect(within(b).queryByRole('alert')).toBeNull();
 });
 it('notes work that was started at the source but is not In progress here',async()=>{
  show(prov(origin({source:'linear',ref:'ENG-1',startedAtSource:true,externalStatus:'In Review',assignees:[],unmapped:[]})));
  expect(await screen.findByTestId('external-origin')).toHaveTextContent('started there; imported as Triage, not In progress');
 });
 it('says when the source changed after the issue was edited here',async()=>{
  show(prov(origin({diverged:true})));
  expect(await screen.findByRole('alert')).toHaveTextContent('Tiimi’s copy was kept');
 });
 it('shows nothing for an issue that was not imported',async()=>{
  show(prov(null));
  await waitFor(()=>expect(screen.queryByTestId('provenance')).toBeNull());
 });
});
