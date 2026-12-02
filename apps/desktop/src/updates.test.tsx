// The app's own updates (B050): what the Updates screen shows and asks the shell to do.
import {afterEach,describe,expect,it,vi} from 'vitest';
import {act,cleanup,render,screen,waitFor,within} from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import {fakeClient} from './testkit';
import {Updates} from './views/Updates';
import {Settings} from './views/Settings';
import {App} from './App';
import type {UpdateStatus} from '../../../packages/client';
import {hrefFor,parseRoute} from '../../../packages/ui/format';

afterEach(()=>cleanup());

const base:UpdateStatus={version:'0.2.0',channel:'stable',state:'idle',autoCheck:true};
const offer={version:'0.3.0',name:'Tiimi 0.3.0',notes:'Comments with **mentions**.\nTimeline.',publishedAt:new Date(Date.now()-3600_000).toISOString(),size:31457280};

describe('the Updates screen',()=>{
 it('says why a build cannot update itself and offers nothing to press',async()=>{
  render(<Updates client={fakeClient()}/>);
  expect(await screen.findByText('This is a local build. It does not update itself; release builds do.')).toBeInTheDocument();
  expect(screen.getByText('Tiimi dev · Preview channel')).toBeInTheDocument();
  expect(screen.queryByRole('button',{name:/CHECK/})).toBeNull();
  expect(screen.getByRole('checkbox',{name:/Check for updates once a day/})).toBeDisabled();
 });

 it('checks, downloads with progress, and restarts only when asked',async()=>{
  const u=userEvent.setup();
  let progress:((d?:unknown)=>void)|undefined;
  let finishInstall:(s:UpdateStatus)=>void=()=>{};
  const checkForUpdate=vi.fn(async()=>({...base,state:'available' as const,offer,checkedAt:new Date().toISOString()}));
  const installUpdate=vi.fn(()=>new Promise<UpdateStatus>(r=>{finishInstall=r}));
  const restartToUpdate=vi.fn(async()=>({...base,state:'ready' as const,offer}));
  render(<Updates client={fakeClient({updateStatus:async()=>base,checkForUpdate,installUpdate,restartToUpdate,
   subscribe:(e:string,cb:(d?:unknown)=>void)=>{if(e==='update-progress')progress=cb;return()=>{}}})}/>);
  expect(await screen.findByText('Tiimi has not checked for updates yet.')).toBeInTheDocument();
  expect(screen.getByText('Never checked.')).toBeInTheDocument();
  await u.click(screen.getByRole('button',{name:'CHECK NOW'}));
  expect(await screen.findByText('Tiimi 0.3.0 is available.')).toBeInTheDocument();
  expect(screen.getByText(/Released 1h ago\. 30 MB\./)).toBeInTheDocument();
  // Release notes are text from the feed: shown as written, never rendered.
  expect(screen.getByText(/Comments with \*\*mentions\*\*\./)).toBeInTheDocument();
  expect(restartToUpdate).not.toHaveBeenCalled();
  await u.click(screen.getByRole('button',{name:'DOWNLOAD AND INSTALL'}));
  expect(screen.getByText('Downloading and checking Tiimi 0.3.0…')).toBeInTheDocument();
  act(()=>progress?.({written:10485760,total:31457280}));
  expect(screen.getByRole('progressbar',{name:'Download progress'})).toHaveAttribute('value','10485760');
  expect(screen.getByText('10 MB of 30 MB')).toBeInTheDocument();
  expect(screen.getByRole('button',{name:'CHECK NOW'})).toBeDisabled();
  await act(async()=>finishInstall({...base,state:'ready',offer}));
  expect(await screen.findByText('Tiimi 0.3.0 is downloaded and its signature checked.')).toBeInTheDocument();
  expect(screen.queryByRole('button',{name:'CHECK NOW'})).toBeNull();
  expect(restartToUpdate).not.toHaveBeenCalled();
  await u.click(screen.getByRole('button',{name:'RESTART TO UPDATE'}));
  expect(restartToUpdate).toHaveBeenCalledTimes(1);
 });

 it('keeps the offer when a download is refused, and says why',async()=>{
  const u=userEvent.setup();
  render(<Updates client={fakeClient({updateStatus:async()=>({...base,state:'available',offer}),
   installUpdate:async()=>({...base,state:'available',offer,error:'The update was not installed: digest mismatch'})})}/>);
  await u.click(await screen.findByRole('button',{name:'DOWNLOAD AND INSTALL'}));
  expect(await screen.findByText('The update was not installed: digest mismatch')).toBeInTheDocument();
  expect(screen.getByRole('button',{name:'DOWNLOAD AND INSTALL'})).toBeEnabled();
  expect(screen.queryByRole('button',{name:'RESTART TO UPDATE'})).toBeNull();
 });

 it('offers to check again after a failed check, and turns the daily check off',async()=>{
  const u=userEvent.setup();
  const setUpdateAutoCheck=vi.fn(async(on:boolean)=>({...base,state:'error' as const,error:'Could not check for updates: offline',autoCheck:on}));
  render(<Updates client={fakeClient({updateStatus:async()=>({...base,state:'error',error:'Could not check for updates: offline',checkedAt:new Date().toISOString()}),setUpdateAutoCheck})}/>);
  expect(await screen.findByText('Could not check for updates: offline')).toBeInTheDocument();
  expect(screen.getByRole('button',{name:'CHECK AGAIN'})).toBeInTheDocument();
  expect(screen.getByText('Last checked just now.')).toBeInTheDocument();
  await u.click(screen.getByRole('checkbox',{name:/Check for updates once a day/}));
  await waitFor(()=>expect(setUpdateAutoCheck).toHaveBeenCalledWith(false));
  expect(screen.getByRole('checkbox',{name:/Check for updates once a day/})).not.toBeChecked();
 });

 it('has its own address under Settings',()=>{
  expect(parseRoute('#/settings/updates')).toEqual({name:'updates'});
  expect(hrefFor({name:'updates'})).toBe('#/settings/updates');
  expect(parseRoute('#/settings/updates/x')).toEqual({name:'notfound',path:'settings/updates/x'});
 });
 it('is listed in Settings for the person, not for an agent',()=>{
  render(<Settings human/>);
  expect(screen.getByRole('link',{name:/Updates/})).toHaveAttribute('href','#/settings/updates');
  cleanup();
  render(<Settings human={false}/>);
  expect(screen.queryByRole('link',{name:/Updates/})).toBeNull();
 });
});

describe('the notice that an update was found',()=>{
 afterEach(()=>{location.hash=''});
 const withEvents=()=>{
  const handlers:Record<string,(d?:unknown)=>void>={};
  const subscribe=(e:string,cb:(d?:unknown)=>void)=>{handlers[e]=cb;return()=>{delete handlers[e]}};
  return {handlers,client:fakeClient({subscribe,updateStatus:async()=>({...base,state:'available',offer})})};
 };
 it('appears when the app finds one, leads to the Updates screen, and can be dismissed',async()=>{
  const u=userEvent.setup();
  location.hash='#/issues';
  const {handlers,client}=withEvents();
  render(<App client={client}/>);
  await screen.findByText('● Local');
  expect(screen.queryByText(/is available\./)).toBeNull();
  act(()=>handlers['update']?.({offer}));
  const notice=await screen.findByText(/Tiimi 0\.3\.0 is available\./);
  expect(within(notice.closest('.dismissable') as HTMLElement).getByRole('link',{name:'Review the update'})).toHaveAttribute('href','#/settings/updates');
  await u.click(screen.getByRole('button',{name:'Dismiss'}));
  expect(screen.queryByText(/Tiimi 0\.3\.0 is available\./)).toBeNull();
 });
 it('is not repeated on the Updates screen itself',async()=>{
  location.hash='#/settings/updates';
  const {handlers,client}=withEvents();
  render(<App client={client}/>);
  expect(await screen.findByRole('button',{name:'DOWNLOAD AND INSTALL'})).toBeInTheDocument();
  act(()=>handlers['update']?.({offer}));
  expect(screen.queryByText('Review the update')).toBeNull();
 });
});
