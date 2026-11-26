// B022: the states around the data (a list that failed to load, a service that is not there yet) and modal dialogs.
import {afterEach,describe,expect,it,vi} from 'vitest';
import {cleanup,render,screen,waitFor,within} from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import {App} from './App';
import {fakeClient} from './testkit';
import {reservedUses,SHORTCUTS} from '../../../packages/ui/commands';

afterEach(()=>{cleanup();location.hash=''});

describe('states around the data',()=>{
 it('does not call a list that failed to load empty',async()=>{
  location.hash='#/issues';
  const client=fakeClient({search:vi.fn(async()=>{throw Object.assign(new Error('internal: Tiimi could not read the workspace database.'),{code:'internal'})})});
  render(<App client={client}/>);
  expect(await screen.findByText('Tiimi could not read the workspace database.')).toBeInTheDocument();
  expect(screen.getByText('The issues could not be loaded (see above).')).toBeInTheDocument();
  expect(screen.queryByText('A fresh page.')).toBeNull();
  expect(screen.queryByText(/0 issues/)).toBeNull();
 });
 it('keeps trying a service that is not there yet, says so plainly, and can try at once',async()=>{
  location.hash='#/issues';
  let n=0;
  const hello=vi.fn(async()=>{if(n++<2)throw Object.assign(new Error('service_unavailable: The local service is unavailable.'),{code:'service_unavailable'});return {protocol:1 as const,workspaceId:'w',actor:{id:'p1',kind:'human' as const}}});
  render(<App client={fakeClient({hello})}/>);
  const alert=await screen.findByText(/The local service is unavailable\. Tiimi keeps trying\./);
  expect(alert.textContent).not.toMatch(/Error:|service_unavailable/);
  expect(screen.getByText('Waiting for the local service…')).toBeInTheDocument();
  await userEvent.setup().click(within(alert).getByRole('button',{name:'TRY AGAIN NOW'}));
  // The retry above, then the backoff, reach the service without a reload.
  await screen.findByText('● Local',{},{timeout:4000});
  expect(hello.mock.calls.length).toBeGreaterThanOrEqual(3);
 });
 it('does not retry when there is simply no workspace',async()=>{
  const hello=vi.fn(async()=>{throw Object.assign(new Error('no_workspace: No workspace is open.'),{code:'no_workspace'})});
  render(<App client={fakeClient({hello,workspaces:async()=>({current:null,workspaces:[],root:'/r'})})}/>);
  await screen.findByText('Start a workspace.');
  await new Promise(r=>setTimeout(r,1300));
  expect(hello).toHaveBeenCalledTimes(1);
 });
});

describe('modal dialogs',()=>{
 it('make everything behind them inert while open, and give it back after',async()=>{
  const u=userEvent.setup();
  location.hash='#/issues';
  render(<App client={fakeClient()}/>);
  await screen.findByText('● Local');
  await u.keyboard('{Meta>}k{/Meta}');
  const dlg=await screen.findByRole('dialog',{name:'Command palette'});
  const header=document.querySelector('header')!,main=document.querySelector('main')!;
  expect(header.closest('[inert]')).not.toBeNull();
  expect(main.closest('[inert]')).not.toBeNull();
  expect(dlg.closest('[inert]')).toBeNull();
  await u.keyboard('{Escape}');
  await waitFor(()=>expect(screen.queryByRole('dialog')).toBeNull());
  expect(document.querySelectorAll('[inert]').length).toBe(0);
 });
});

describe('text size',()=>{
 it('leaves the View menu its zoom and full-screen keys',()=>{
  const extra=[...SHORTCUTS,{id:'x.zoom',title:'',keys:'Mod+=',scope:'app' as const},{id:'x.full',title:'',keys:'Ctrl+Mod+F',scope:'app' as const}];
  expect(reservedUses(extra)).toEqual(['x.zoom takes Mod+=','x.full takes Mod+Ctrl+f']);
 });
});
