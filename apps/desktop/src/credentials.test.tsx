import {describe,expect,it,vi} from 'vitest';
import {fireEvent,render,screen,waitFor,within} from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import {Connections} from './views/Connections';
import {agentHello,fakeClient,human} from './testkit';
import type {ServiceSecret} from '../../../packages/client';

const rec=(o:Partial<ServiceSecret>={}):ServiceSecret=>({id:'s1',service:'github',label:'work token',declaredScopes:['repo:read'],store:'macOS Keychain',status:'stored',detail:'Kept in macOS Keychain. Tiimi has not checked that the service still accepts it.',createdAt:'2027-01-01T00:00:00.000000000Z',replacedAt:null,createdBy:'p',...o});
function mount(list:ServiceSecret[],o:Record<string,unknown>={},hello=human){
 const client=fakeClient({connections:async()=>[],secrets:async()=>list,...o});
 render(<Connections client={client} hello={hello} tick={0} onChanged={()=>{}}/>);
 if(hello.actor.kind==='human')fireEvent.click(screen.getByRole('button',{name:'Credentials'}));
 return client;
}
const SECRET='ghp_UiTestSecret0123456789';

describe('credentials section',()=>{
 it('says what Stored means and that no connector uses it',async()=>{
  mount([rec()]);
  const row=await screen.findByRole('article',{name:'GitHub work token'});
  expect(within(row).getByText('Stored')).toBeInTheDocument();
  expect(screen.getByText(/has not checked that the service still accepts it, and no connector uses these yet/)).toBeInTheDocument();
  expect(within(row).getByText(/as you described it, not checked.*repo:read/)).toBeInTheDocument();
  expect(document.body.textContent).not.toContain(SECRET);
 });
 it('shows a missing secret as needing a reconnect, with the reconnect action first',async()=>{
  mount([rec({status:'missing',detail:'Nothing is stored for this record any more. Reconnect to enter it again.'})]);
  const row=await screen.findByRole('article',{name:'GitHub work token'});
  expect(within(row).getByText('Missing: reconnect')).toBeInTheDocument();
  expect(within(row).getByRole('button',{name:'RECONNECT…'})).toBeInTheDocument();
  expect(within(row).queryByText('Stored')).toBeNull();
 });
 it('shows an unreachable store as such, not as stored or missing',async()=>{
  mount([rec({status:'unavailable',detail:'The credential store could not be asked: locked'})]);
  const row=await screen.findByRole('article',{name:'GitHub work token'});
  expect(within(row).getByText('Cannot reach the store')).toBeInTheDocument();
 });
 it('adds a credential through a hidden field, sends the secret once, and clears it',async()=>{
  const u=userEvent.setup();
  const addSecret=vi.fn(async()=>rec());
  mount([],{addSecret});
  await u.click(await screen.findByRole('button',{name:'ADD A CREDENTIAL…'}));
  const form=screen.getByRole('form',{name:'Add a credential'});
  const field=within(form).getByLabelText('Secret') as HTMLInputElement;
  expect(field.type).toBe('password');expect(field.autocomplete).toBe('off');
  await u.type(within(form).getByLabelText(/Label/),'  work token ');
  await u.type(within(form).getByLabelText(/What it allows/),'repo:read, repo:read , issues');
  await u.type(field,SECRET);
  await u.click(within(form).getByRole('button',{name:'STORE IN KEYCHAIN'}));
  await waitFor(()=>expect(addSecret).toHaveBeenCalledTimes(1));
  expect(addSecret).toHaveBeenCalledWith(expect.objectContaining({service:'github',label:'work token',declaredScopes:['repo:read','repo:read','issues'],secret:SECRET}));
  expect(await screen.findByText('Stored in the Keychain.')).toBeInTheDocument();
  expect(document.body.textContent).not.toContain(SECRET);
  expect(document.body.innerHTML).not.toContain(SECRET);
  expect(screen.queryByRole('form',{name:'Add a credential'})).toBeNull();
 });
 it('never shows the secret in an error either, and clears the secret after a failed save',async()=>{
  const u=userEvent.setup();
  const addSecret=vi.fn(async()=>{throw Object.assign(new Error('secrets_unavailable: Tiimi cannot use the credential store, so nothing was changed: locked'),{code:'secrets_unavailable'})});
  mount([],{addSecret});
  await u.click(await screen.findByRole('button',{name:'ADD A CREDENTIAL…'}));
  const form=screen.getByRole('form',{name:'Add a credential'});
  await u.type(within(form).getByLabelText(/Label/),'x');
  await u.type(within(form).getByLabelText('Secret'),SECRET);
  await u.click(within(form).getByRole('button',{name:'STORE IN KEYCHAIN'}));
  expect(await screen.findByText(/cannot use the credential store/)).toBeInTheDocument();
  expect(document.body.innerHTML).not.toContain(SECRET);
 });
 it('replaces a secret and clears the field; cancelling clears it too',async()=>{
  const u=userEvent.setup();
  const replaceSecret=vi.fn(async()=>rec());
  mount([rec()],{replaceSecret});
  let row=await screen.findByRole('article',{name:'GitHub work token'});
  await u.click(within(row).getByRole('button',{name:'REPLACE SECRET…'}));
  await u.type(within(row).getByLabelText('New secret'),'half-typed');
  await u.click(within(row).getByRole('button',{name:'CANCEL'}));
  await u.click(within(row).getByRole('button',{name:'REPLACE SECRET…'}));
  expect((within(row).getByLabelText('New secret') as HTMLInputElement).value).toBe('');
  await u.type(within(row).getByLabelText('New secret'),SECRET);
  await u.click(within(row).getByRole('button',{name:'STORE NEW SECRET'}));
  await waitFor(()=>expect(replaceSecret).toHaveBeenCalledWith(expect.objectContaining({id:'s1',secret:SECRET})));
  expect(document.body.innerHTML).not.toContain(SECRET);
  row=await screen.findByRole('article',{name:'GitHub work token'});
  expect(within(row).queryByLabelText('New secret')).toBeNull();
 });
 it('asks before removing, and says what removal does',async()=>{
  const u=userEvent.setup();
  const removeSecret=vi.fn(async()=>rec({status:'removed'}));
  mount([rec()],{removeSecret});
  const row=await screen.findByRole('article',{name:'GitHub work token'});
  await u.click(within(row).getByRole('button',{name:'REMOVE…'}));
  expect(removeSecret).not.toHaveBeenCalled();
  expect(within(row).getByText('This deletes the secret from your Keychain.')).toBeInTheDocument();
  await u.click(within(row).getByRole('button',{name:'CONFIRM REMOVE'}));
  await waitFor(()=>expect(removeSecret).toHaveBeenCalledWith(expect.objectContaining({id:'s1'})));
 });
 it('does not show the section, or ask for the list, to an agent',async()=>{
  const secrets=vi.fn(async()=>[rec()]);
  mount([rec()],{secrets},agentHello);
  await screen.findByRole('heading',{name:'Connections'});
  expect(screen.queryByText('Credentials')).toBeNull();
  expect(secrets).not.toHaveBeenCalled();
 });
});
