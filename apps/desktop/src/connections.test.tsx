import {describe,expect,it,vi} from 'vitest';
import {render,screen,waitFor,within} from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import {Connections,scanLine} from './views/Connections';
import {agentHello,fakeClient,human} from './testkit';
import type {Connection,ScanSummary} from '../../../packages/client';

const sum=(o:Partial<ScanSummary>={}):ScanSummary=>({sessions:0,found:0,lines:0,observations:0,created:0,deduplicated:0,duplicate:0,rejected:0,unattributed:0,skipped:0,problems:[],caughtUp:true,...o});
const conn=(o:Partial<Connection>={}):Connection=>({id:'c1',kind:'claude-code-logs',harness:'claude-code',label:'Claude Code session logs',root:'/home/x/.claude/projects',enabled:false,status:'available',detail:'Usage records were read from a recent session log.',checkedAt:'2027-01-01T00:00:00.000000000Z',lastScanAt:null,lastScan:sum(),tracked:0,createdAt:'2027-01-01T00:00:00.000000000Z',...o});
const card=(name:string)=>screen.getByRole('region',{name}) as HTMLElement;
function mount(list:Connection[],o:Record<string,unknown>={},hello=human){
 const client=fakeClient({connections:async()=>list,...o});
 render(<Connections client={client} hello={hello} tick={0} onChanged={()=>{}}/>);
}

describe('connections screen',()=>{
 it('lists both tools, says what is planned is not built, and claims nothing for a tool that is not connected',async()=>{
  mount([]);
  expect(await within(await screen.findByRole('region',{name:'Claude Code'})).findByText('Not connected')).toBeInTheDocument();
  expect(within(card('Codex')).getByText('Not connected')).toBeInTheDocument();
  expect(screen.getByText(/Cursor, Gemini CLI: not implemented/)).toBeInTheDocument();
  expect(screen.queryByText('Collecting')).toBeNull();
 });
 it('connects a tool with its default folder',async()=>{
  const u=userEvent.setup();
  const addConnection=vi.fn(async()=>conn());
  mount([],{addConnection});
  await u.click(await within(await screen.findByRole('region',{name:'Codex'})).findByRole('button',{name:'CONNECT'}));
  await waitFor(()=>expect(addConnection).toHaveBeenCalledWith(expect.objectContaining({kind:'codex-logs'})));
  expect((addConnection.mock.calls[0] as unknown[])[0]).not.toHaveProperty('root');
 });
 it('will not offer to start collecting until a real usage record was read, and says why',async()=>{
  mount([conn({status:'unverified',detail:'The folder exists but holds no session logs yet, so the format cannot be confirmed.'})]);
  const c=await screen.findByRole('region',{name:'Claude Code'});
  expect(within(c).getByText('Not confirmed')).toBeInTheDocument();
  const start=within(c).getByRole('button',{name:'START COLLECTING'});
  expect(start).toBeDisabled();expect(start).toHaveAttribute('title',expect.stringContaining('format cannot be confirmed'));
 });
 it('shows each failure state in its own words',async()=>{
  for(const [status,label] of [['not_found','Not found'],['unreadable','Cannot read'],['unrecognized','Format not understood']] as const){
   const {unmount}=render(<Connections client={fakeClient({connections:async()=>[conn({status,detail:'because'})]})} hello={human} tick={0} onChanged={()=>{}}/>);
   expect(await within(await screen.findByRole('region',{name:'Claude Code'})).findByText(label)).toBeInTheDocument();
   unmount();
  }
 });
 it('starts collecting only when it is confirmed, and shows a refusal from the service as it is',async()=>{
  const u=userEvent.setup();
  const enableConnection=vi.fn(async()=>conn({enabled:true}));
  mount([conn()],{enableConnection});
  await u.click(await screen.findByRole('button',{name:'START COLLECTING'}));
  await waitFor(()=>expect(enableConnection).toHaveBeenCalledWith(expect.objectContaining({id:'c1'})));
  expect(await screen.findByText('Collecting started.')).toBeInTheDocument();
 });
 it('relays the service\'s refusal',async()=>{
  const u=userEvent.setup();
  mount([conn()],{enableConnection:vi.fn(async()=>{throw Object.assign(new Error('not_verified: Tiimi has not confirmed it can read this tool\'s usage: the log format changed'),{code:'not_verified'})})});
  await u.click(await screen.findByRole('button',{name:'START COLLECTING'}));
  expect(await screen.findByRole('alert')).toHaveTextContent('the log format changed');
 });
 it('says collecting only when enabled, and offers to stop and to scan now',async()=>{
  const u=userEvent.setup();
  const scanConnections=vi.fn(async()=>({scans:[]})),disableConnection=vi.fn(async()=>conn());
  mount([conn({enabled:true,lastScanAt:'2027-01-01T00:00:00.000000000Z',lastScan:sum({sessions:3,found:2,created:31,deduplicated:4,unattributed:2,rejected:1,caughtUp:false,problems:['A session log could not be read: x']}),tracked:2})],{scanConnections,disableConnection});
  const c=await screen.findByRole('region',{name:'Claude Code'});
  expect(within(c).getByText('Collecting')).toBeInTheDocument();
  expect(within(c).getByText(/2 of 3 linked sessions had a log · 31 new usage events · 4 already known from another source · 2 could not be placed on an attempt · 1 refused · still catching up/)).toBeInTheDocument();
  expect(within(c).getByText('A session log could not be read: x')).toBeInTheDocument();
  await u.click(within(c).getByRole('button',{name:'SCAN NOW'}));
  await waitFor(()=>expect(scanConnections).toHaveBeenCalledWith(expect.objectContaining({id:'c1'})));
  await u.click(within(c).getByRole('button',{name:'STOP COLLECTING'}));
  await waitFor(()=>expect(disableConnection).toHaveBeenCalled());
 });
 it('will not scan a connection that is not collecting',async()=>{
  mount([conn({enabled:false})]);
  expect(await screen.findByRole('button',{name:'SCAN NOW'})).toBeDisabled();
 });
 it('removes only after confirmation and says the usage is kept',async()=>{
  const u=userEvent.setup();
  const removeConnection=vi.fn(async()=>conn());
  mount([conn()],{removeConnection});
  await u.click(await screen.findByRole('button',{name:'REMOVE…'}));
  expect(removeConnection).not.toHaveBeenCalled();
  expect(screen.getByText('Usage already collected is kept.')).toBeInTheDocument();
  await u.click(screen.getByRole('button',{name:'CONFIRM REMOVE'}));
  await waitFor(()=>expect(removeConnection).toHaveBeenCalledTimes(1));
 });
 it('states exactly what is and is not read',async()=>{
  mount([]);
  const c=await screen.findByRole('region',{name:'Claude Code'});
  expect(within(c).getByText(/prompts, replies, tool output or files/)).toBeInTheDocument();
  expect(within(c).getByText(/Launch, resume or control the tool/)).toBeInTheDocument();
  expect(within(c).getByText(/Sessions you or an agent have linked to an attempt/)).toBeInTheDocument();
 });
 it('gives an agent no controls',async()=>{
  mount([conn()],{},agentHello);
  await screen.findByRole('region',{name:'Claude Code'});
  expect(screen.queryByRole('button',{name:/CONNECT|START COLLECTING|SCAN NOW|REMOVE/})).toBeNull();
 });
 it('summarizes a scan honestly',()=>{
  expect(scanLine(conn())).toBe('Not scanned yet.');
  expect(scanLine(conn({lastScanAt:'2027-01-01T00:00:00.000000000Z',lastScan:sum({sessions:1,found:0})}))).toBe('0 of 1 linked session had a log · 0 new usage events');
 });
});
