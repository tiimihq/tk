import {afterEach,describe,expect,it,vi} from 'vitest';
import {cleanup,render,screen,waitFor,within} from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import {Workspaces} from './views/Workspaces';
import {App} from './App';
import {agentHello,fakeClient,wsStatus,wsView} from './testkit';
import type {WorkspaceStatus} from '../../../packages/client';

afterEach(()=>{cleanup();location.hash=''});

const two=():WorkspaceStatus=>wsStatus({workspaces:[wsView(),wsView({key:'k2',name:'Side project',dir:'/Users/me/Side project',current:false}),wsView({key:'k3',name:'On the drive',dir:'/Volumes/Work/tiimi',current:false,available:false,problem:'There is no folder at /Volumes/Work/tiimi. If it is on a drive, connect the drive and try again.'})]});
const none=(o:Partial<WorkspaceStatus>={}):WorkspaceStatus=>({current:null,workspaces:[],root:'/Users/me/Library/Application Support/Tiimi/w',...o});

function mount(c:Record<string,unknown>={},firstRun=false){
 const onEntered=vi.fn();
 const client=fakeClient({workspaces:vi.fn(async()=>two()),...c});
 render(<Workspaces client={client} firstRun={firstRun} onEntered={onEntered}/>);
 return {client,onEntered};
}

describe('the first run',()=>{
 it('shows only the welcome when no workspace is open, and creating one enters it',async()=>{
  const u=userEvent.setup();
  location.hash='#/issues/TI-9';
  const created=wsStatus({current:wsView({key:'new',name:'Engineering'})});
  const createWorkspace=vi.fn(async()=>created);
  const client=fakeClient({hello:async()=>{throw Object.assign(new Error('no_workspace: No workspace is open.'),{code:'no_workspace'})},workspaces:async()=>none(),createWorkspace});
  render(<App client={client}/>);
  expect(await screen.findByText('Start a workspace.')).toBeInTheDocument();
  expect(screen.queryByRole('navigation',{name:'Workspace navigation'})).toBeNull();
  expect(screen.queryByRole('alert')).toBeNull(); // no "not connected" error for a first run
  expect(screen.getByText(/No account is needed, and nothing leaves this Mac/)).toBeInTheDocument();
  expect(screen.getByText('/Users/me/Library/Application Support/Tiimi/w')).toBeInTheDocument();
  await u.type(screen.getByLabelText('Name'),'Engineering');
  const reload=vi.fn();
  const loc=window.location;
  Object.defineProperty(window,'location',{configurable:true,value:{...loc,hash:loc.hash,reload}});
  try{
   await u.click(screen.getByRole('button',{name:'CREATE'}));
   await waitFor(()=>expect(reload).toHaveBeenCalled());
   expect(createWorkspace).toHaveBeenCalledWith('Engineering');
   expect(window.location.hash).toBe('#/issues'); // an address from before never carries over
  }finally{Object.defineProperty(window,'location',{configurable:true,value:loc})}
 });
 it('says why the last workspace did not open, and that nothing was made in its place',async()=>{
  mount({workspaces:async()=>none({notice:'The last workspace you used, On the drive, could not be opened from /Volumes/Work/tiimi: There is no folder there. Nothing was created in its place.'})},true);
  expect(await screen.findByRole('alert')).toHaveTextContent('Nothing was created in its place');
 });
});

describe('the workspace list',()=>{
 it('shows the open workspace and the others, with a missing one marked and not openable',async()=>{
  mount();
  const cur=await screen.findByRole('region',{name:'This workspace'});
  expect(within(cur).getByText('Engineering')).toBeInTheDocument();
  expect(within(cur).getByText('open now')).toBeInTheDocument();
  const side=screen.getByRole('group',{name:'Side project'});
  expect(within(side).getByRole('button',{name:'OPEN'})).toBeEnabled();
  const drive=screen.getByRole('group',{name:'On the drive'});
  expect(within(drive).queryByRole('button',{name:'OPEN'})).toBeNull();
  expect(within(drive).getByText('not found')).toBeInTheDocument();
  expect(within(drive).getByText(/connect the drive and try again/)).toBeInTheDocument();
  expect(screen.queryByRole('group',{name:'Engineering'})).toBeNull(); // the open one is not offered again below
 });
 it('opening the folder of the workspace already open changes nothing and does not reload',async()=>{
  const u=userEvent.setup();
  const openWorkspace=vi.fn(async()=>two());
  const {onEntered}=mount({openWorkspace});
  await u.click(await screen.findByRole('button',{name:'OPEN A FOLDER…'}));
  await waitFor(()=>expect(openWorkspace).toHaveBeenCalled());
  await waitFor(()=>expect(screen.getByRole('button',{name:'OPEN A FOLDER…'})).not.toHaveAttribute('aria-busy'));
  expect(onEntered).not.toHaveBeenCalled();
 });
 it('opens another workspace and enters it fresh',async()=>{
  const u=userEvent.setup();
  const switchWorkspace=vi.fn(async()=>wsStatus({current:wsView({key:'k2',name:'Side project'})}));
  const {onEntered}=mount({switchWorkspace});
  await u.click(within(await screen.findByRole('group',{name:'Side project'})).getByRole('button',{name:'OPEN'}));
  await waitFor(()=>expect(onEntered).toHaveBeenCalledTimes(1));
  expect(switchWorkspace).toHaveBeenCalledWith('k2');
 });
 it('says a failed switch as it is and stays where it is',async()=>{
  const u=userEvent.setup();
  const {onEntered}=mount({switchWorkspace:vi.fn(async()=>{throw Object.assign(new Error('folder_missing: The folder no longer holds a workspace.'),{code:'folder_missing'})})});
  await u.click(within(await screen.findByRole('group',{name:'Side project'})).getByRole('button',{name:'OPEN'}));
  expect(await screen.findByRole('alert')).toHaveTextContent('The folder no longer holds a workspace.');
  expect(onEntered).not.toHaveBeenCalled();
 });
 it('forgets only after saying the folder is kept, and does not leave the workspace',async()=>{
  const u=userEvent.setup();
  const forgetWorkspace=vi.fn(async()=>wsStatus());
  const {onEntered}=mount({forgetWorkspace});
  await u.click(within(await screen.findByRole('group',{name:'On the drive'})).getByRole('button',{name:'FORGET'}));
  expect(forgetWorkspace).not.toHaveBeenCalled();
  expect(screen.getByText(/its folder and everything in it stay where they are/)).toBeInTheDocument();
  await u.click(screen.getByRole('button',{name:'KEEP IT'}));
  expect(forgetWorkspace).not.toHaveBeenCalled();
  await u.click(within(screen.getByRole('group',{name:'On the drive'})).getByRole('button',{name:'FORGET'}));
  await u.click(screen.getByRole('button',{name:'FORGET IT'}));
  await waitFor(()=>expect(forgetWorkspace).toHaveBeenCalledWith('k3'));
  expect(onEntered).not.toHaveBeenCalled();
  await waitFor(()=>expect(screen.queryByRole('group',{name:'On the drive'})).toBeNull());
 });
 it('renames the open workspace without leaving it',async()=>{
  const u=userEvent.setup();
  const renameWorkspace=vi.fn(async(name:string)=>wsStatus({current:wsView({name}),workspaces:[wsView({name})]}));
  const {onEntered}=mount({renameWorkspace});
  await u.click(await screen.findByRole('button',{name:'RENAME'}));
  const input=screen.getByLabelText('New name');
  await u.clear(input);await u.type(input,'Platform');
  await u.click(screen.getByRole('button',{name:'SAVE NAME'}));
  await waitFor(()=>expect(renameWorkspace).toHaveBeenCalledWith('Platform'));
  expect(await within(screen.getByRole('region',{name:'This workspace'})).findByText('Platform')).toBeInTheDocument();
  expect(onEntered).not.toHaveBeenCalled();
 });
 it('opens a chosen folder, and says so when the chooser was cancelled',async()=>{
  const u=userEvent.setup();
  const openWorkspace=vi.fn().mockResolvedValueOnce({...two(),canceled:true}).mockResolvedValueOnce(wsStatus({current:wsView({key:'k9',name:'Chosen'})}));
  const {onEntered}=mount({openWorkspace});
  await u.click(await screen.findByRole('button',{name:'OPEN A FOLDER…'}));
  expect(await screen.findByRole('status')).toHaveTextContent('Nothing was chosen, so nothing changed.');
  expect(onEntered).not.toHaveBeenCalled();
  await u.click(screen.getByRole('button',{name:'OPEN A FOLDER…'}));
  await waitFor(()=>expect(onEntered).toHaveBeenCalledTimes(1));
 });
 it('starts from a backup with an optional name',async()=>{
  const u=userEvent.setup();
  const restoreWorkspace=vi.fn(async()=>wsStatus({current:wsView({key:'k8',name:'Restored'})}));
  const {onEntered}=mount({restoreWorkspace});
  await u.type(await screen.findByLabelText(/Name \(optional/),'Restored');
  await u.click(screen.getByRole('button',{name:'CHOOSE A BACKUP…'}));
  await waitFor(()=>expect(onEntered).toHaveBeenCalled());
  expect(restoreWorkspace).toHaveBeenCalledWith('Restored');
 });
 it('marks the action under way and keeps the others from starting',async()=>{
  const u=userEvent.setup();
  let finish:(s:WorkspaceStatus)=>void=()=>{};
  mount({openWorkspace:vi.fn(()=>new Promise<WorkspaceStatus>(r=>{finish=r}))});
  await u.click(await screen.findByRole('button',{name:'OPEN A FOLDER…'}));
  expect(screen.getByRole('button',{name:'OPEN A FOLDER…'})).toHaveAttribute('aria-busy','true');
  expect(screen.getByRole('button',{name:'CHOOSE A BACKUP…'})).toBeDisabled();
  finish({...two(),canceled:true});
  await waitFor(()=>expect(screen.getByRole('button',{name:'CHOOSE A BACKUP…'})).toBeEnabled());
 });
});

describe('the header',()=>{
 it('names the workspace and leads to the list; an agent sees the name only',async()=>{
  const u=userEvent.setup();
  render(<App client={fakeClient({workspaceInfo:async()=>({id:'w',name:'Engineering'})})}/>);
  await u.click(await screen.findByRole('button',{name:'Workspace: Engineering. Switch or manage workspaces'}));
  expect(location.hash).toBe('#/workspaces');
  expect(await screen.findByText('Your workspaces.')).toBeInTheDocument();
  cleanup();location.hash='';
  render(<App client={fakeClient({hello:async()=>agentHello,workspaceInfo:async()=>({id:'w',name:'Engineering'})})}/>);
  expect(await screen.findByText('Engineering')).toBeInTheDocument();
  expect(screen.queryByRole('button',{name:/Switch or manage workspaces/})).toBeNull();
 });
});
