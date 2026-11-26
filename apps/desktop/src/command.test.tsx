import {afterEach,describe,expect,it,vi} from 'vitest';
import {act,cleanup,fireEvent,render,screen,waitFor,within} from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import {App} from './App';
import {fakeClient,issue,wsStatus,wsView} from './testkit';
import {conflicts,displayKeys,eventKeys,matchScore,mayFire,normalizeKeys,reservedUses,SHADOWS,SHORTCUTS,type Shortcut} from '../../../packages/ui/commands';
import {issueLink,parseLink,SCREENS} from '../../../packages/ui/links';
import {ROUTE_NAMES} from '../../../packages/ui/format';
import type {DesktopEvent} from '../../../packages/client';

afterEach(()=>{cleanup();location.hash='';document.title=''});

const WS='0b1c2d3e-4f50-4617-8899-aabbccddeeff',OTHER='11111111-2222-4333-8444-555555555555';

describe('the shortcut table',()=>{
 it('has no two shortcuts answering the same key in the same place, and takes no key macOS or text fields need',()=>{
  expect(conflicts()).toEqual([]);
  expect(reservedUses()).toEqual([]);
  // Every declared shadow names real shortcuts that really share a key, so a stale excuse cannot hide a new clash.
  for(const s of SHADOWS){
   const a=SHORTCUTS.find(x=>x.id===s.inner),b=SHORTCUTS.find(x=>x.id===s.outer);
   expect(a&&b,`${s.inner}/${s.outer}`).toBeTruthy();
   expect(normalizeKeys(a!.keys)).toBe(normalizeKeys(b!.keys));
  }
  expect(new Set(SHORTCUTS.map(s=>s.id)).size).toBe(SHORTCUTS.length);
 });
 it('notices a clash or a reserved key when one is added',()=>{
  const extra:Shortcut[]=[...SHORTCUTS,{id:'x.copy',title:'Copy something',keys:'cmd+c',scope:'app'},{id:'x.new',title:'Another new',keys:'C',scope:'list'}];
  expect(conflicts(extra)).toEqual(['issue.new and x.new both use c']);
  expect(reservedUses(extra)).toEqual(['x.copy takes Mod+c']);
  // Without its declared shadow, the editor's ⌘K is reported against the palette's.
  expect(conflicts(SHORTCUTS,SHADOWS.filter(s=>s.inner!=='editor.link'))).toEqual(['palette.open and editor.link both use Mod+k']);
  // A system-wide shortcut lives outside the window, so it is never compared with in-window keys.
  expect(conflicts([...SHORTCUTS,{id:'x.sys',title:'',keys:'c',scope:'system'}])).toEqual([]);
 });
 it('reads keys one way however they are written or pressed',()=>{
  expect(normalizeKeys('shift+cmd+K')).toBe('Mod+Shift+k');
  expect(normalizeKeys('Option+Control+t')).toBe('Ctrl+Alt+t');
  expect(normalizeKeys('?')).toBe('Shift+?');
  expect(eventKeys({key:'k',metaKey:true,ctrlKey:false,altKey:false,shiftKey:false})).toBe('Mod+k');
  expect(eventKeys({key:'K',metaKey:false,ctrlKey:true,altKey:false,shiftKey:true},false)).toBe('Mod+Shift+k');
  expect(eventKeys({key:'?',metaKey:false,ctrlKey:false,altKey:false,shiftKey:true})).toBe('Shift+?');
  // On a Mac, Control is its own modifier, so ⌃⌥T is not read as ⌥T.
  expect(eventKeys({key:'t',metaKey:false,ctrlKey:true,altKey:true,shiftKey:false})).toBe(normalizeKeys('Ctrl+Alt+T'));
  expect(displayKeys('Mod+K')).toBe('⌘K');
  expect(displayKeys('Ctrl+Alt+T')).toBe('⌃⌥T');
  expect(displayKeys('Shift+?')).toBe('⇧?');
 });
 it('never fires a bare key while a person is typing, but lets a modified one through',()=>{
  const field=document.createElement('input'),box=document.createElement('input'),area=document.createElement('textarea'),btn=document.createElement('button'),edit=document.createElement('div');
  box.type='checkbox';edit.contentEditable='true';
  Object.defineProperty(edit,'isContentEditable',{value:true});
  expect(mayFire('c',field)).toBe(false);
  expect(mayFire('c',area)).toBe(false);
  expect(mayFire('c',edit)).toBe(false);
  expect(mayFire('Shift+?',field)).toBe(false);
  expect(mayFire('c',box)).toBe(true);
  expect(mayFire('c',btn)).toBe(true);
  expect(mayFire('Mod+K',field)).toBe(true);
 });
 it('ranks commands by whole words first and needs every word',()=>{
  expect(matchScore('Go to Inbox','inb')).toBeGreaterThan(matchScore('Go to Inbox','box'));
  expect(matchScore('Go to Inbox','go zz')).toBe(0);
  expect(matchScore('Anything','')).toBe(1);
 });
});

describe('tiimi:// links',()=>{
 it('reads each kind of link',()=>{
  expect(parseLink('tiimi://issue/ti-12')).toEqual({kind:'issue',issue:'TI-12'});
  expect(parseLink(`tiimi://w/${WS}/issue/TI-3`)).toEqual({kind:'issue',workspaceId:WS,issue:'TI-3'});
  expect(parseLink(`tiimi://w/${WS}`)).toEqual({kind:'workspace',workspaceId:WS});
  expect(parseLink('tiimi://capture?title=Flaky%20test&description=Seen%20twice')).toEqual({kind:'capture',title:'Flaky test',description:'Seen twice'});
  expect(parseLink('tiimi://inbox')).toEqual({kind:'screen',screen:'inbox'});
  expect(parseLink(issueLink(WS,'TI-7'))).toEqual({kind:'issue',workspaceId:WS,issue:'TI-7'});
 });
 it('refuses anything it does not understand, and says why',()=>{
  for(const [raw,why] of [
   ['https://example.com/issue/TI-1','Only tiimi://'],['not a link','not a link'],['tiimi://u:p@issue/TI-1','login'],
   ['tiimi://issue/<script>','issue number'],['tiimi://issue','issue number'],['tiimi://issue/TI-1/extra','more in it'],
   ['tiimi://w/nope/issue/TI-1','workspace'],[`tiimi://w/${WS}/inbox`,'does not know'],['tiimi://delete-everything','does not know'],
   ['tiimi://issue/%E0%A4%A','not written correctly'],['tiimi://capture/now?title=x','does not know'],[`tiimi://w/${WS}/capture?title=x`,'does not know'],['tiimi://'+'a'.repeat(5000),'too long'],
  ] as const){
   const l=parseLink(raw);
   expect(l.kind,raw).toBe('invalid');
   expect(l.kind==='invalid'&&l.reason,raw).toContain(why);
  }
 });
 it('caps what a capture link may fill in',()=>{
  const l=parseLink('tiimi://capture?title='+'t'.repeat(900));
  expect(l.kind==='capture'&&l.title.length).toBe(500);
 });
 it('only names screens the app has',()=>{
  for(const s of SCREENS)expect(ROUTE_NAMES as readonly string[]).toContain(s);
 });
});

/** A client whose desktop events a test can raise. */
function shell(o:Record<string,unknown>={}){
 const handlers=new Map<DesktopEvent,(d?:unknown)=>void>();
 const client=fakeClient({
  hello:async()=>({protocol:1,workspaceId:WS,actor:{id:'p1',kind:'human'}}),
  subscribe:(e:DesktopEvent,cb:(d?:unknown)=>void)=>{handlers.set(e,cb);return()=>handlers.delete(e)},
  ...o,
 });
 const fire=(e:DesktopEvent,d?:unknown)=>act(()=>{handlers.get(e)!(d)});
 return {client,fire,handlers};
}
const ready=()=>screen.findByText('● Local');

describe('the command palette',()=>{
 it('opens with ⌘K, finds a command by typing, runs it with Enter and gives focus back on Escape',async()=>{
  const u=userEvent.setup();
  location.hash='#/issues';
  const {client}=shell();
  render(<App client={client}/>);
  await ready();
  const opener=screen.getByRole('button',{name:'Command palette'});
  opener.focus();
  await u.keyboard('{Meta>}k{/Meta}');
  const dlg=await screen.findByRole('dialog',{name:'Command palette'});
  const box=within(dlg).getByRole('combobox');
  expect(document.activeElement).toBe(box);
  await u.type(box,'go inb');
  const opts=within(dlg).getAllByRole('option');
  expect(opts[0]).toHaveTextContent('Go to Inbox');
  expect(opts[0]).toHaveAttribute('aria-selected','true');
  expect(box).toHaveAttribute('aria-activedescendant',opts[0].id);
  await u.keyboard('{Enter}');
  await waitFor(()=>expect(location.hash).toBe('#/inbox'));
  expect(screen.queryByRole('dialog')).toBeNull();
  // Escape closes without running anything, and focus returns to where it was.
  opener.focus();
  await u.keyboard('{Meta>}k{/Meta}');
  await screen.findByRole('dialog',{name:'Command palette'});
  await u.keyboard('{ArrowDown}{Escape}');
  expect(screen.queryByRole('dialog')).toBeNull();
  expect(location.hash).toBe('#/inbox');
  expect(document.activeElement).toBe(opener);
 });
 it('moves through options with the arrow keys and keeps Tab inside the dialog',async()=>{
  const u=userEvent.setup();
  const {client}=shell();
  render(<App client={client}/>);
  await ready();
  await u.keyboard('{Meta>}k{/Meta}');
  const dlg=await screen.findByRole('dialog',{name:'Command palette'});
  await u.keyboard('{ArrowDown}{ArrowDown}');
  const opts=within(dlg).getAllByRole('option');
  expect(opts[2]).toHaveAttribute('aria-selected','true');
  await u.keyboard('{ArrowUp}');
  expect(opts[1]).toHaveAttribute('aria-selected','true');
  await u.tab();
  expect(dlg.contains(document.activeElement)).toBe(true);
 });
 it('finds issues and offers to capture what was typed',async()=>{
  const u=userEvent.setup();
  const search=vi.fn(async()=>({issues:[issue({id:'i9',identifier:'TI-9',title:'Flaky restart test'})],hasMore:false,coverage:'local-workspace'}));
  const {client}=shell({search});
  render(<App client={client}/>);
  await ready();
  await u.keyboard('{Meta>}k{/Meta}');
  const dlg=await screen.findByRole('dialog',{name:'Command palette'});
  await u.type(within(dlg).getByRole('combobox'),'flaky');
  const found=await within(dlg).findByRole('option',{name:'TI-9 Flaky restart test'});
  expect(search).toHaveBeenLastCalledWith(expect.objectContaining({text:'flaky',limit:6}));
  expect(within(dlg).getByRole('option',{name:'Create an issue: “flaky”'})).toBeInTheDocument();
  await u.click(found);
  await waitFor(()=>expect(location.hash).toBe('#/issues/i9'));
  // Choosing "Create an issue" opens the capture box filled in; nothing is created until it is saved.
  await u.keyboard('{Meta>}k{/Meta}');
  const again=await screen.findByRole('dialog',{name:'Command palette'});
  await u.type(within(again).getByRole('combobox'),'Crash on quit');
  await u.click(within(again).getByRole('option',{name:'Create an issue: “Crash on quit”'}));
  const cap=await screen.findByRole('dialog',{name:'Capture an issue'});
  expect(within(cap).getByLabelText('Title')).toHaveValue('Crash on quit');
  expect(client.create).not.toHaveBeenCalled();
 });
 it('offers "Copy link" only while an issue is open, and copies a link that names the workspace',async()=>{
  const u=userEvent.setup();
  const copyText=vi.fn(async()=>{});
  const {client}=shell({copyText,get:vi.fn(async()=>issue({id:'i3',identifier:'TI-3'}))});
  location.hash='#/issues';
  render(<App client={client}/>);
  await ready();
  await u.keyboard('{Meta>}k{/Meta}');
  let dlg=await screen.findByRole('dialog',{name:'Command palette'});
  expect(within(dlg).queryByRole('option',{name:/Copy link/})).toBeNull();
  await u.keyboard('{Escape}');
  act(()=>{location.hash='#/issues/TI-3';dispatchEvent(new HashChangeEvent('hashchange'))});
  await u.keyboard('{Meta>}k{/Meta}');
  dlg=await screen.findByRole('dialog',{name:'Command palette'});
  await u.type(within(dlg).getByRole('combobox'),'copy');
  await u.keyboard('{Enter}');
  await waitFor(()=>expect(copyText).toHaveBeenCalledWith(`tiimi://w/${WS}/issue/TI-3`));
  expect(await screen.findByText(/Copied the link to TI-3/)).toBeInTheDocument();
 });
 it('leaves ⌘K to the description editor, where it writes a link',async()=>{
  const u=userEvent.setup();
  const {client}=shell({templates:async()=>[]});
  location.hash='#/issues';
  render(<App client={client}/>);
  await ready();
  await u.click(screen.getByRole('button',{name:'+ NEW ISSUE'}));
  const editor=await screen.findByRole('textbox',{name:'Context'});
  await u.click(editor);
  await u.keyboard('{Meta>}k{/Meta}');
  expect(screen.queryByRole('dialog',{name:'Command palette'})).toBeNull();
  expect(editor).toHaveValue('[link text](https://)');
 });
});

describe('app shortcuts',()=>{
 it('"c" starts a new issue, but not while typing, and Shift+? lists every shortcut with the capture key\'s state',async()=>{
  const u=userEvent.setup();
  const captureStatus=vi.fn(async()=>({keys:'Ctrl+Alt+T',active:false,problem:'Another app already uses ⌃⌥T.'}));
  const {client}=shell({templates:async()=>[],captureStatus});
  location.hash='#/inbox';
  render(<App client={client}/>);
  await ready();
  await u.keyboard('c');
  await waitFor(()=>expect(location.hash).toBe('#/issues'),{timeout:4000});
  expect(await screen.findByRole('textbox',{name:'Title'},{timeout:4000})).toBeInTheDocument(); // the form loads templates first
  await u.type(screen.getByRole('textbox',{name:'Title'}),'cc?');
  expect(screen.getByRole('textbox',{name:'Title'})).toHaveValue('cc?');
  expect(screen.queryByRole('dialog')).toBeNull();
  (document.activeElement as HTMLElement).blur();
  await u.keyboard('?');
  const help=await screen.findByRole('dialog',{name:'Keyboard shortcuts'});
  for(const s of SHORTCUTS)expect(within(help).getAllByText(s.title).length).toBeGreaterThan(0);
  expect(await within(help).findByText(/not available: Another app already uses ⌃⌥T\./)).toBeInTheDocument();
  // No shortcut fires under an open dialog.
  await u.keyboard('c{Meta>}k{/Meta}');
  expect(screen.getByRole('dialog',{name:'Keyboard shortcuts'})).toBeInTheDocument();
  expect(screen.queryByRole('dialog',{name:'Command palette'})).toBeNull();
 });
 it('"/" from another screen goes to the issue search',async()=>{
  const u=userEvent.setup();
  const {client}=shell();
  location.hash='#/usage';
  render(<App client={client}/>);
  await ready();
  await u.keyboard('/');
  await waitFor(()=>expect(document.activeElement).toBe(screen.getByLabelText('Search issues')));
  expect(location.hash).toBe('#/issues');
 });
 it('gives an agent no way to create from the shell',async()=>{
  const u=userEvent.setup();
  const {client,fire}=shell({hello:async()=>({protocol:1,workspaceId:WS,actor:{id:'a1',kind:'agent'}})});
  location.hash='#/inbox';
  render(<App client={client}/>);
  await ready();
  await u.keyboard('c');
  expect(location.hash).toBe('#/inbox');
  await u.keyboard('{Meta>}k{/Meta}');
  const dlg=await screen.findByRole('dialog',{name:'Command palette'});
  expect(within(dlg).queryByRole('option',{name:/New issue|Capture/})).toBeNull();
  await u.keyboard('{Escape}');
  fire('capture');
  expect(await screen.findByText('Only a person can capture an issue here.')).toBeInTheDocument();
  expect(screen.queryByRole('dialog')).toBeNull();
 });
});

describe('quick capture',()=>{
 it('opens from the system-wide shortcut and files a draft, retrying with the same operation',async()=>{
  const u=userEvent.setup();
  let n=0;
  const create=vi.fn(async(i:{title:string})=>{if(n++===0)throw new Error('unavailable: The service is busy.');return issue({id:'i44',identifier:'TI-44',title:i.title,status:'draft'})});
  const {client,fire}=shell({create});
  render(<App client={client}/>);
  await ready();
  fire('capture');
  const dlg=await screen.findByRole('dialog',{name:'Capture an issue'});
  expect(document.activeElement).toBe(within(dlg).getByLabelText('Title'));
  expect(within(dlg).getByRole('button',{name:'SAVE AS DRAFT'})).toBeDisabled();
  await u.type(within(dlg).getByLabelText('Title'),'  Crash when the lid closes ');
  await u.type(within(dlg).getByLabelText('Context (optional)'),'Seen twice today.');
  await u.click(within(dlg).getByRole('button',{name:'SAVE AS DRAFT'}));
  expect(await within(dlg).findByText('The service is busy.')).toBeInTheDocument();
  await u.click(within(dlg).getByRole('button',{name:'SAVE AS DRAFT'}));
  await waitFor(()=>expect(location.hash).toBe('#/issues/i44'));
  expect(create).toHaveBeenCalledTimes(2);
  const [a,b]=create.mock.calls.map(c=>c[0] as {operationId:string;title:string;description:string});
  expect(a.operationId).toBe(b.operationId);
  expect(b).toMatchObject({title:'Crash when the lid closes',description:'Seen twice today.'});
  expect(screen.getByText('Captured TI-44 as a draft.')).toBeInTheDocument();
  expect(screen.queryByRole('dialog')).toBeNull();
 });
 it('asks for a workspace first when none is open',async()=>{
  const {client,fire}=shell({hello:async()=>{throw Object.assign(new Error('no_workspace: No workspace is open.'),{code:'no_workspace'})},workspaces:async()=>({current:null,workspaces:[],root:'/r'})});
  render(<App client={client}/>);
  await screen.findByText('Start a workspace.');
  fire('capture');
  expect(await screen.findByText(/Open or create a workspace first/)).toBeInTheDocument();
  expect(screen.queryByRole('dialog')).toBeNull();
 });
 it('opens the palette and the shortcut list from the menu',async()=>{
  const {client,fire}=shell();
  render(<App client={client}/>);
  await ready();
  fire('palette');
  expect(await screen.findByRole('dialog',{name:'Command palette'})).toBeInTheDocument();
  fireEvent.keyDown(within(screen.getByRole('dialog',{name:'Command palette'})).getByRole('combobox'),{key:'Escape'});
  fire('shortcuts');
  expect(await screen.findByRole('dialog',{name:'Keyboard shortcuts'})).toBeInTheDocument();
 });
});

describe('following a link',()=>{
 it('follows the link Tiimi was opened with, once',async()=>{
  const takeLink=vi.fn().mockResolvedValueOnce('tiimi://issue/TI-5').mockResolvedValue('');
  const {client}=shell({takeLink});
  render(<App client={client}/>);
  await waitFor(()=>expect(location.hash).toBe('#/issues/TI-5'));
  expect(takeLink).toHaveBeenCalledTimes(1);
 });
 it('opens an issue in this workspace, a screen, or a filled-in capture box; refuses a bad link out loud',async()=>{
  const {client,fire}=shell({takeLink:vi.fn().mockResolvedValueOnce('').mockResolvedValue(`tiimi://w/${WS}/issue/TI-8`)});
  render(<App client={client}/>);
  await ready();
  fire('link');
  await waitFor(()=>expect(location.hash).toBe('#/issues/TI-8'));
  fire('link','tiimi://workspaces');
  await waitFor(()=>expect(location.hash).toBe('#/workspaces'));
  fire('link','tiimi://capture?title=From%20chat');
  const cap=await screen.findByRole('dialog',{name:'Capture an issue'});
  expect(within(cap).getByLabelText('Title')).toHaveValue('From chat');
  expect(within(cap).getByText(/Nothing is created until you save it/)).toBeInTheDocument();
  fireEvent.keyDown(within(cap).getByLabelText('Title'),{key:'Escape'});
  fire('link','tiimi://issue/../../etc');
  expect(await screen.findByRole('alert')).toHaveTextContent('That link could not be opened.');
  expect(location.hash).toBe('#/workspaces');
 });
 it('asks before switching to the workspace a link names, and stays if told to',async()=>{
  const u=userEvent.setup();
  const status=wsStatus({workspaces:[wsView({workspaceId:WS}),wsView({key:'k2',name:'Side project',current:false,workspaceId:OTHER})]});
  const switchWorkspace=vi.fn(async()=>status);
  const {client,fire}=shell({workspaces:async()=>status,switchWorkspace,workspaceInfo:async()=>({id:WS,name:'Engineering'})});
  location.hash='#/inbox';
  render(<App client={client}/>);
  await ready();
  fire('link',`tiimi://w/${OTHER}/issue/SP-2`);
  const dlg=await screen.findByRole('dialog',{name:'Open another workspace?'});
  expect(dlg).toHaveTextContent('Opening it closes Engineering in this window');
  await u.click(within(dlg).getByRole('button',{name:'STAY HERE'}));
  expect(screen.queryByRole('dialog')).toBeNull();
  expect(switchWorkspace).not.toHaveBeenCalled();
  expect(location.hash).toBe('#/inbox');
  // Agreeing switches, then reloads the window at the linked issue.
  const reload=vi.fn(),loc=window.location;
  Object.defineProperty(window,'location',{configurable:true,value:{...loc,hash:loc.hash,reload}});
  try{
   fire('link',`tiimi://w/${OTHER}/issue/SP-2`);
   await u.click(await screen.findByRole('button',{name:'OPEN SIDE PROJECT'}));
   await waitFor(()=>expect(reload).toHaveBeenCalled());
   expect(switchWorkspace).toHaveBeenCalledWith('k2');
   expect(window.location.hash).toBe('#/issues/SP-2');
  }finally{Object.defineProperty(window,'location',{configurable:true,value:loc})}
 });
 it('says so when the workspace is unknown or its folder is gone',async()=>{
  const gone='99999999-2222-4333-8444-555555555555';
  const status=wsStatus({workspaces:[wsView({workspaceId:WS}),wsView({key:'k3',name:'On the drive',current:false,available:false,problem:'There is no folder at /Volumes/Work.',workspaceId:gone})]});
  const {client,fire}=shell({workspaces:async()=>status});
  render(<App client={client}/>);
  await ready();
  fire('link',`tiimi://w/${OTHER}`);
  expect(await screen.findByRole('alert')).toHaveTextContent('this Mac does not know');
  fire('link',`tiimi://w/${gone}/issue/TI-1`);
  await waitFor(()=>expect(screen.getByRole('alert')).toHaveTextContent('On the drive, whose folder cannot be found (There is no folder at /Volumes/Work.)'));
  expect(screen.queryByRole('dialog')).toBeNull();
 });
});

describe('moving between screens',()=>{
 it('says "page not found" for an address the app does not have',async()=>{
  const u=userEvent.setup();
  location.hash='#/settings/old';
  const {client}=shell();
  render(<App client={client}/>);
  expect(await screen.findByRole('heading',{level:1,name:'There is no page here.'})).toBeInTheDocument();
  expect(screen.getByText('#/settings/old')).toBeInTheDocument();
  expect(document.title).toBe('Page not found · Tiimi');
  await u.click(screen.getByRole('button',{name:'GO TO ISSUES'}));
  await waitFor(()=>expect(location.hash).toBe('#/issues'));
 });
 it('retitles the window, moves focus to the new screen\'s heading and announces it',async()=>{
  const u=userEvent.setup();
  location.hash='#/issues';
  const {client}=shell();
  render(<App client={client}/>);
  await ready();
  expect(document.title).toBe('Issues · Tiimi');
  // Opening the app is not a move: nothing is announced and focus is left alone.
  await new Promise(r=>setTimeout(r,150));
  expect(document.querySelector('.route-announcer')).toHaveTextContent('');
  expect(document.activeElement).toBe(document.body);
  await u.click(screen.getByRole('button',{name:'Settings'}));
  await u.click(await screen.findByRole('link',{name:/^Templates/}));
  await waitFor(()=>expect(document.title).toBe('Templates · Tiimi'));
  await waitFor(()=>expect(document.activeElement?.tagName).toBe('H1'));
  const live=document.querySelector('.route-announcer')!;
  expect(live).toHaveAttribute('aria-live','polite');
  expect(live).toHaveTextContent('Templates');
 });
});
