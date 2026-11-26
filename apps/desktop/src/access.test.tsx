// An agent's access (B023/B024): credentials issued and revoked by a person, with the secret shown once.
import {afterEach,describe,expect,it,vi} from 'vitest';
import {cleanup,fireEvent,render,screen,waitFor,within} from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import {App} from './App';
import {agent,fakeClient,person} from './testkit';
import {mcpConfig} from './views/AgentAccess';
import type {AgentCredential} from '../../../packages/client';

afterEach(()=>{cleanup();location.hash=''});

const cred=(o:Partial<AgentCredential>={}):AgentCredential=>({id:'c1',agentId:'a1',label:'Claude Code on this Mac',prefix:'tiimi_c1ab',scopes:['issues:read','work:claim'],createdAt:'2027-01-01T00:00:00.000000000Z',createdBy:'p1',expiresAt:'2027-04-01T00:00:00.000000000Z',lastUsedAt:null,revokedAt:null,revokeReason:'',status:'active',...o});
const SECRET='tiimi_c9xy_0123456789abcdef0123456789abcdef';

function mount(o:Record<string,unknown>={},who=agent()){
 location.hash=`#/teammates/${who.id}`;
 const client=fakeClient({teammates:async()=>[person(),who],credentials:vi.fn(async()=>[cred(),cred({id:'c0',label:'Old laptop',prefix:'tiimi_c0zz',scopes:['issues:read'],status:'revoked',revokedAt:'2027-01-02T00:00:00.000000000Z',revokeReason:'Laptop retired'})]),...o});
 render(<App client={client}/>);
 return client;
}
const access=()=>screen.findByRole('region',{name:'Access'}).catch(()=>screen.findByLabelText('Access'));

describe('an agent’s access',()=>{
 it('lists its credentials with what each may do and its state',async()=>{
  mount();
  const a=await access();
  expect(await within(a).findByText('Claude Code on this Mac')).toBeInTheDocument();
  expect(within(a).getByText('tiimi_c1ab…')).toBeInTheDocument();
  expect(within(a).getByText('Read issues, Claim and run work')).toBeInTheDocument();
  expect(within(a).getByText('active')).toBeInTheDocument();
  expect(within(a).getByText(/: Laptop retired/)).toBeInTheDocument();
  expect(within(a).getAllByRole('button',{name:'REVOKE…'})).toHaveLength(1); // only the live one
 });
 it('issues one credential however often the button is pressed, and shows the secret once with what a tool needs',async()=>{
  const u=userEvent.setup();
  let release:()=>void=()=>{};
  const issueCredential=vi.fn(()=>new Promise(r=>{release=()=>r({credential:cred({id:'c9',label:'Codex',prefix:'tiimi_c9xy'}),secret:SECRET})}));
  const copyText=vi.fn(async()=>{});
  const client=mount({issueCredential,copyText});
  const a=await access();
  await u.click(within(a).getByRole('button',{name:'ISSUE A CREDENTIAL…'}));
  const issue=within(a).getByRole('button',{name:'ISSUE'});
  expect(issue).toBeDisabled(); // a label is needed
  await u.type(within(a).getByLabelText('Label'),'Codex');
  // The service's defaults are chosen to begin with.
  for(const name of ['Read issues','File issues','Edit issues','Claim and run work'])expect(within(a).getByRole('checkbox',{name:new RegExp('^'+name)})).toBeChecked();
  expect(within(a).getByRole('checkbox',{name:/^Move status/})).not.toBeChecked();
  for(const name of ['Read issues','File issues','Edit issues','Claim and run work'])await u.click(within(a).getByRole('checkbox',{name:new RegExp('^'+name)}));
  expect(within(a).getByRole('alert')).toHaveTextContent('Choose at least one.');
  await u.click(within(a).getByRole('checkbox',{name:/^Read issues/}));
  await u.click(within(a).getByRole('checkbox',{name:/^Move status/}));
  await u.selectOptions(within(a).getByLabelText('Expires after'),'30');
  await u.dblClick(within(a).getByRole('button',{name:'ISSUE'}));
  release();
  await waitFor(()=>expect(within(a).getByLabelText('Secret for “Codex”')).toHaveValue(SECRET));
  expect(issueCredential).toHaveBeenCalledTimes(1);
  expect(issueCredential).toHaveBeenCalledWith({id:'a1',label:'Codex',scopes:['issues:read','issues:transition'],expiresInDays:30});
  expect(within(a).getByText(/only time the secret is shown/)).toBeInTheDocument();
  const config=within(a).getByLabelText('MCP configuration').textContent!;
  expect(JSON.parse(config).mcpServers.tiimi).toEqual({command:'tk',args:['tiimi','mcp','/Users/me/Library/Application Support/Tiimi/w/k1'],env:{TIIMI_CREDENTIAL:SECRET}});
  await u.click(within(a).getByRole('button',{name:'COPY THE SECRET'}));
  expect(copyText).toHaveBeenLastCalledWith(SECRET);
  expect(within(a).getByRole('button',{name:'COPIED'})).toBeInTheDocument();
  await u.click(within(a).getByRole('button',{name:'DONE, HIDE IT'}));
  expect(screen.queryByDisplayValue(SECRET)).toBeNull();
  expect(document.body.textContent).not.toContain(SECRET);
  expect(client.credentials).toHaveBeenCalledTimes(2); // the list is read again with the new one
 });
 it('never issues twice from one form, even when submitted twice at once, and lets a failed issue be tried again',async()=>{
  const u=userEvent.setup();
  let n=0;
  const issueCredential=vi.fn(async()=>{if(n++===0)throw new Error('limit_reached: This agent already has the maximum number of live credentials; revoke one first');return {credential:cred({id:'c9'}),secret:SECRET}});
  mount({issueCredential});
  const a=await access();
  await u.click(within(a).getByRole('button',{name:'ISSUE A CREDENTIAL…'}));
  await u.type(within(a).getByLabelText('Label'),'Codex');
  const form=within(a).getByLabelText('Label').closest('form')!;
  // Two submissions in the same moment (two quick Enter presses) go past the button: the form itself refuses the second.
  fireEvent.submit(form);fireEvent.submit(form);
  expect(await within(a).findByText(/maximum number of live credentials/)).toBeInTheDocument();
  expect(issueCredential).toHaveBeenCalledTimes(1);
  // After the failure, trying again works.
  await u.click(within(a).getByRole('button',{name:'ISSUE'}));
  await waitFor(()=>expect(issueCredential).toHaveBeenCalledTimes(2));
  expect(await within(a).findByLabelText('Secret for “Claude Code on this Mac”')).toHaveValue(SECRET);
 });
 it('revokes a credential, with an optional reason that is kept',async()=>{
  const u=userEvent.setup();
  const revokeCredential=vi.fn(async()=>cred({status:'revoked'}));
  mount({revokeCredential});
  const a=await access();
  await u.click(await within(a).findByRole('button',{name:'REVOKE…'}));
  await u.type(within(a).getByLabelText('Why? (optional, kept)'),'Rotating');
  await u.click(within(a).getByRole('button',{name:'REVOKE NOW'}));
  await waitFor(()=>expect(revokeCredential).toHaveBeenCalledWith(expect.objectContaining({credentialId:'c1',reason:'Rotating'})));
 });
 it('says why no more can be issued, and gives a deactivated agent none',async()=>{
  mount({credentials:async()=>Array.from({length:5},(_,n)=>cred({id:'c'+n}))});
  let a=await access();
  await waitFor(()=>expect(within(a).getByRole('button',{name:'ISSUE A CREDENTIAL…'})).toBeDisabled());
  expect(within(a).getByRole('button',{name:'ISSUE A CREDENTIAL…'})).toHaveAttribute('title','Five live credentials at most; revoke one first');
  cleanup();
  mount({},agent({active:false}));
  a=await access();
  expect(within(a).queryByRole('button',{name:'ISSUE A CREDENTIAL…'})).toBeNull();
  expect(within(a).getByText(/deactivated, so it cannot be given a credential/)).toBeInTheDocument();
 });
 it('is not shown to an agent',async()=>{
  location.hash='#/teammates/a1';
  render(<App client={fakeClient({hello:async()=>({protocol:1,workspaceId:'w',actor:{id:'a2',kind:'agent'}}),teammates:async()=>[person(),agent()]})}/>);
  expect(await screen.findByRole('heading',{name:/Atlas/})).toBeInTheDocument();
  expect(screen.queryByLabelText('Access')).toBeNull();
  expect(screen.queryByText('ISSUE A CREDENTIAL…')).toBeNull();
 });
 it('writes a configuration any MCP client can read',()=>{
  expect(JSON.parse(mcpConfig('s3cret','/tmp/w'))).toEqual({mcpServers:{tiimi:{command:'tk',args:['tiimi','mcp','/tmp/w'],env:{TIIMI_CREDENTIAL:'s3cret'}}}});
 });
});
