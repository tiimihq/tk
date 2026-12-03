import {useEffect,useRef,useState} from 'react';
import type {CaptureStatus,Issue,TiimiClient,WorkspaceView} from '../../../packages/client';
import {eventKeys,mayFire,normalizeKeys,SHORTCUTS} from '../../../packages/ui/commands';
import {errorText,hrefFor,parseRoute,type Route} from '../../../packages/ui/format';
import {issueLink,parseLink,SCREENS} from '../../../packages/ui/links';
import {Button,Notice,Tabs,type TabItem} from './ui';
import {useService} from './useService';
import {Issues,type IssuesRequest} from './views/Issues';
import {Backlog} from './views/Backlog';
import {Reviews} from './views/Reviews';
import {Teammates} from './views/Teammates';
import {Connections} from './views/Connections';
import {Fields} from './views/Fields';
import {Inbox} from './views/Inbox';
import {Projects} from './views/Projects';
import {Sprints} from './views/Sprints';
import {Templates} from './views/Templates';
import {Usage} from './views/Usage';
import {NotificationPreferences} from './views/NotificationPreferences';
import {Updates} from './views/Updates';
import {Settings,inSettings} from './views/Settings';
import {Appearance} from './views/Appearance';
import {Import} from './views/Import';
import {Analytics} from './views/Analytics';
import {enterWorkspace,Workspaces} from './views/Workspaces';
import {CaptureDialog,CommandPalette,NotFound,ShortcutsHelp,SwitchForLink,type Command} from './views/Command';
import {PreviewBanner,ThemeProvider} from './theme';

const tabs=(alerts:number,unread:number,triage:number):TabItem[]=>[{id:'issues',label:'Issues'},{id:'inbox',label:unread>0?`Inbox (${unread})`:'Inbox'},{id:'sprints',label:'Sprints'},{id:'reviews',label:'Reviews'},{id:'teammates',label:'Teammates'},{id:'usage',label:alerts>0?`Usage (${alerts})`:'Usage'},
 {id:'analytics',label:'Analytics'},{id:'backlog',label:triage>0?`Backlog (${triage})`:'Backlog'},{id:'projects',label:'Projects'}];

/** The name of each screen, for the window title, the announcement on arrival and the palette's "Go to" commands. */
export const SCREEN_TITLES:Record<Exclude<Route['name'],'notfound'>,string>={backlog:'Backlog',notifications:'Notification preferences',updates:'Updates',settings:'Settings',issues:'Issues',inbox:'Inbox',projects:'Projects',sprints:'Sprints',reviews:'Reviews',teammates:'Teammates',usage:'Usage',connections:'Connections',fields:'Fields',templates:'Templates',analytics:'Analytics',workspaces:'Workspaces',appearance:'Appearance',import:'Import'};
export const routeTitle=(r:Route)=>r.name==='notfound'?'Page not found':SCREEN_TITLES[r.name]+('id' in r&&r.id?` · ${r.id}`:'');

function useRoute():[Route,(r:Route)=>void]{
 const [route,setRoute]=useState(()=>parseRoute(location.hash));
 useEffect(()=>{const on=()=>setRoute(parseRoute(location.hash));addEventListener('hashchange',on);return()=>removeEventListener('hashchange',on)},[]);
 return [route,r=>{location.hash=hrefFor(r)}];
}

type Overlay=null|{kind:'palette'}|{kind:'shortcuts'}|{kind:'capture';initial?:{title:string;description:string}};
const keysOf=(id:string)=>normalizeKeys(SHORTCUTS.find(s=>s.id===id)!.keys);

export function App({client,fixture=false}:{client:TiimiClient;fixture?:boolean}){
 const {hello,error,code,tick,reconnect}=useService(client);
 const [wsName,setWsName]=useState('');
 useEffect(()=>{if(!hello)return;let alive=true;client.workspaceInfo().then(w=>{if(alive)setWsName(w.name)}).catch(()=>{});return()=>{alive=false}},[client,hello,tick]);
 const [alerts,setAlerts]=useState(0),[unread,setUnread]=useState(0);
 useEffect(()=>{if(!hello)return;let alive=true;client.budgetAlerts().then(a=>{if(alive)setAlerts(a.filter(x=>!x.ack).length)}).catch(()=>{});return()=>{alive=false}},[client,hello,tick]);
 // Notices are raised by changes the issue feed does not carry (a budget warning, a mark), so the badge also polls.
 useEffect(()=>{if(!hello)return;let alive=true;const load=()=>client.inboxCount().then(c=>{if(alive)setUnread(c.unread)}).catch(()=>{});load();const t=setInterval(load,15000);return()=>{alive=false;clearInterval(t)}},[client,hello,tick]);
 // How many reports wait in Triage (not deferred): shown on the Backlog tab, like unread notices on the Inbox.
 const [triage,setTriage]=useState(0);
 useEffect(()=>{if(!hello)return;let alive=true;client.search({text:'',status:'triage',deferred:'hide',limit:1,offset:0}).then(r=>{if(alive)setTriage(r.total??r.issues.length)}).catch(()=>{});return()=>{alive=false}},[client,hello,tick]);
 const [route,go]=useRoute();
 const human=hello?.actor.kind==='human';

 // B020: the palette, quick capture, the shortcuts list, deep links and what the app says when a link cannot be followed.
 const [overlay,setOverlay]=useState<Overlay>(null),[request,setRequest]=useState<IssuesRequest|null>(null);
 const [updateOffer,setUpdateOffer]=useState('');
 const [note,setNote]=useState<{kind:'alert'|'status';text:string}|null>(null),[capture,setCapture]=useState<CaptureStatus|null>(null);
 const [switching,setSwitching]=useState<{target:WorkspaceView;hash:string}|null>(null),[switchBusy,setSwitchBusy]=useState(false),[switchError,setSwitchError]=useState('');
 const ask=(what:IssuesRequest['what'])=>{if(route.name!=='issues'||route.id)go({name:'issues'});setRequest(r=>({what,n:(r?.n??0)+1}))};
 const openCapture=(initial?:{title:string;description:string})=>{
  if(!hello){setNote({kind:'alert',text:'Open or create a workspace first; a captured issue needs somewhere to go.'});return}
  if(!human){setNote({kind:'alert',text:'Only a person can capture an issue here.'});return}
  setOverlay({kind:'capture',initial});
 };

 async function follow(raw:string){
  const l=parseLink(raw);
  setNote(null);
  switch(l.kind){
   case 'invalid':setNote({kind:'alert',text:`That link could not be opened. ${l.reason}`});return;
   case 'capture':openCapture({title:l.title,description:l.description});return;
   case 'screen':setOverlay(null);go({name:l.screen});return;
  }
  const hash=l.kind==='issue'?hrefFor({name:'issues',id:l.issue}):'#/issues';
  if(!l.workspaceId||l.workspaceId===hello?.workspaceId){
   if(!hello){setNote({kind:'alert',text:'Open or create a workspace first, then follow the link again.'});return}
   setOverlay(null);location.hash=hash;return;
  }
  try{
   const target=(await client.workspaces()).workspaces.find(w=>w.workspaceId===l.workspaceId);
   if(!target){setNote({kind:'alert',text:'The link is for a workspace this Mac does not know. Open that workspace from Workspaces first, then follow the link again.'});return}
   if(!target.available){setNote({kind:'alert',text:`The link is for ${target.name}, whose folder cannot be found (${target.problem??'it was moved or removed'}).`});return}
   setSwitchError('');setOverlay(null);setSwitching({target,hash});
  }catch(e){setNote({kind:'alert',text:errorText(e)})}
 }
 const followRef=useRef(follow);followRef.current=follow;
 const openCaptureRef=useRef(openCapture);openCaptureRef.current=openCapture;
 async function confirmSwitch(){
  if(!switching)return;
  setSwitchBusy(true);setSwitchError('');
  try{await client.switchWorkspace(switching.target.key);enterWorkspace(switching.hash)}catch(e){setSwitchError(errorText(e));setSwitchBusy(false)}
 }

 // A link that started Tiimi waits in the shell until the window can follow it; links that arrive later come as events.
 // It is taken once per page load: a connection that drops and comes back must not take a link meant for an event.
 const ready=!!hello||code==='no_workspace',tookStart=useRef(false);
 useEffect(()=>{if(!ready||tookStart.current)return;tookStart.current=true;client.takeLink().then(l=>{if(l)void followRef.current(l)}).catch(()=>{})},[client,ready]);
 useEffect(()=>{
  const offs=[
   client.subscribe('link',d=>{if(typeof d==='string'&&d)void followRef.current(d);else client.takeLink().then(l=>{if(l)void followRef.current(l)}).catch(()=>{})}),
   client.subscribe('capture',()=>openCaptureRef.current()),
   client.subscribe('palette',()=>setOverlay({kind:'palette'})),
   client.subscribe('shortcuts',()=>setOverlay({kind:'shortcuts'})),
   client.subscribe('update',d=>{const v=(d as {offer?:{version?:string}}|undefined)?.offer?.version;if(v)setUpdateOffer(v)}),
  ];
  return()=>offs.forEach(f=>f());
 },[client]);
 useEffect(()=>{if(overlay?.kind!=='shortcuts')return;let alive=true;client.captureStatus().then(c=>{if(alive)setCapture(c)}).catch(()=>{});return()=>{alive=false}},[client,overlay]);

 // App-wide shortcuts, from the one table in packages/ui/commands. A key already handled closer to focus (the editor's ⌘K,
 // the issue list's "/") is left alone, a bare key never fires while typing, and nothing fires under an open dialog.
 const keyState=useRef({overlay,route,ready,human});keyState.current={overlay,route,ready,human};
 const askRef=useRef(ask);askRef.current=ask;
 useEffect(()=>{
  const on=(e:KeyboardEvent)=>{
   const s=keyState.current;
   if(e.defaultPrevented||e.repeat||s.overlay||!s.ready||e.isComposing)return;
   const k=eventKeys(e);
   if(k===keysOf('palette.open')){e.preventDefault();setOverlay({kind:'palette'});return}
   if(k===keysOf('help.shortcuts')&&mayFire(k,e.target)){e.preventDefault();setOverlay({kind:'shortcuts'});return}
   if(k===keysOf('issue.new')&&mayFire(k,e.target)&&s.human){e.preventDefault();askRef.current('new');return}
   if(k===keysOf('search.focus')&&mayFire(k,e.target)&&s.route.name!=='issues'){e.preventDefault();askRef.current('search')}
  };
  addEventListener('keydown',on);return()=>removeEventListener('keydown',on);
 },[]);

 // Arriving at a screen sets the window title, moves focus to its heading and says where you are (B020 accessibility).
 // Opening an item within a screen only retitles the window: focus stays where the person is working (the list).
 const announcer=useRef<HTMLDivElement>(null),first=useRef(true),title=routeTitle(route);
 useEffect(()=>{document.title=`${title} · Tiimi`},[title]);
 useEffect(()=>{
  if(first.current){first.current=false;return}
  if(announcer.current)announcer.current.textContent=routeTitle({name:route.name} as Route);
  const t=setTimeout(()=>{const h=document.querySelector<HTMLElement>('main h1');if(h&&!document.querySelector('[role=dialog]')&&!document.querySelector('main')?.contains(document.activeElement)){if(!h.hasAttribute('tabindex'))h.setAttribute('tabindex','-1');h.focus({preventScroll:false})}},60);
  return()=>clearTimeout(t);
 },[route.name]); // eslint-disable-line react-hooks/exhaustive-deps

 const commands:Command[]=[];
 if(human){
  commands.push({id:'issue.new',title:'New issue',group:'Create',keys:'c',run:()=>ask('new')});
  commands.push({id:'capture.open',title:'Capture an issue',group:'Create',keys:'Ctrl+Alt+T',run:()=>{setTimeout(()=>setOverlay({kind:'capture'}))}});
 }
 if(route.name==='issues'&&route.id&&hello){
  const id=route.id,ws=hello.workspaceId;
  commands.push({id:'issue.copy',title:`Copy link to ${id.length===36?'this issue':id}`,group:'This issue',run:async()=>{const i=await client.get(id);await client.copyText(issueLink(ws,i.identifier));setNote({kind:'status',text:`Copied the link to ${i.identifier}.`})}});
 }
 commands.push({id:'search.focus',title:'Search issues',group:'Go to',keys:'/',run:()=>ask('search')});
 for(const s of SCREENS)if(s!=='issues'||route.name!=='issues')commands.push({id:'go.'+s,title:`Go to ${SCREEN_TITLES[s]}`,group:'Go to',run:()=>go({name:s})});
 commands.push({id:'help.shortcuts',title:'Show keyboard shortcuts',group:'Help',keys:'Shift+?',run:()=>{setTimeout(()=>setOverlay({kind:'shortcuts'}))}});
 const closeOverlay=()=>setOverlay(null);
 const created=(i:Issue)=>{setOverlay(null);reconnect();go({name:'issues',id:i.id});setNote({kind:'status',text:`Captured ${i.identifier} as a draft.`})};

 return <ThemeProvider client={client} hello={hello}><div className="app">
  <PreviewBanner/>
  <div ref={announcer} className="route-announcer" role="status" aria-live="polite" aria-atomic="true"/>
  <header className="workspace-bar">
   <span className="logo">tiimi.</span><span className="workspace-switcher">{human&&wsName?<button className="link-button workspace-name" aria-label={`Workspace: ${wsName}. Switch or manage workspaces`} aria-current={route.name==='workspaces'?'page':undefined} onClick={()=>go({name:'workspaces'})}>{wsName}</button>:<span className="workspace-name">{wsName||'Engineering notebook'}</span>}</span>
   <span className="local">● {hello?'Local':error?'Not connected':'Connecting'}</span>
   {ready&&<button className="palette" aria-label="Command palette" title="Command palette (⌘K)" aria-keyshortcuts="Meta+K" onClick={()=>setOverlay({kind:'palette'})}>⌘K</button>}
   {code!=='no_workspace'&&<button className="settings-entry" aria-current={inSettings(route.name)?'page':undefined} onClick={()=>go({name:'settings'})}>Settings</button>}
  </header>
  {code!=='no_workspace'&&<Tabs label="Workspace navigation" items={tabs(alerts,unread,triage)} current={route.name} onSelect={id=>go({name:id as 'issues'|'backlog'|'reviews'|'teammates'|'usage'|'inbox'|'projects'|'sprints'|'analytics'})}/>}
  <main>
   {updateOffer&&route.name!=='updates'&&<div className="dismissable"><Notice kind="info">Tiimi {updateOffer} is available. <a href={hrefFor({name:'updates'})} onClick={()=>setUpdateOffer('')}>Review the update</a> <button className="link-button" onClick={()=>setUpdateOffer('')}>Dismiss</button></Notice></div>}
   {note&&<div className="dismissable"><Notice kind={note.kind}>{note.text} <button className="link-button" onClick={()=>setNote(null)}>Dismiss</button></Notice></div>}
   {code==='no_workspace'?<Workspaces client={client} firstRun/>:<>
   {error&&!hello&&code!=='no_workspace'&&<Notice kind="alert">{error} Tiimi keeps trying. <Button onClick={reconnect}>TRY AGAIN NOW</Button></Notice>}
   {route.name==='settings'&&<Settings human={!!human}/>}
   {route.name!=='settings'&&inSettings(route.name)&&<a className="settings-back" href="#/settings">← Settings</a>}
   {route.name==='notfound'&&<NotFound path={route.path} onHome={()=>go({name:'issues'})}/>}
   {route.name==='backlog'&&<Backlog client={client} hello={hello} tick={tick} id={route.id} onSelect={id=>go(id?{name:'backlog',id}:{name:'backlog'})} onChanged={reconnect}/>}
   {route.name==='issues'&&<Issues client={client} hello={hello} tick={tick} fixture={fixture} id={route.id} onOpen={id=>go(id?{name:'issues',id}:{name:'issues'})} onChanged={reconnect} request={request} onRequestDone={()=>setRequest(null)}/>}
   {route.name==='reviews'&&<Reviews client={client} hello={hello} tick={tick} id={route.id} onOpen={id=>go(id?{name:'reviews',id}:{name:'reviews'})} onChanged={reconnect}/>}
   {route.name==='sprints'&&<Sprints client={client} hello={hello} tick={tick} id={route.id} onChanged={reconnect}/>}
   {route.name==='projects'&&<Projects client={client} hello={hello} tick={tick} id={route.id} tab={route.tab} onChanged={reconnect}/>}
   {route.name==='notifications'&&<NotificationPreferences client={client} hello={hello}/>}
   {route.name==='updates'&&<Updates client={client}/>}
   {route.name==='inbox'&&<Inbox client={client} hello={hello} tick={tick} onChanged={reconnect} onCounts={(_,u)=>setUnread(u)}/>}
   {route.name==='usage'&&<Usage client={client} hello={hello} tick={tick} onChanged={reconnect}/>}
   {route.name==='connections'&&<Connections client={client} hello={hello} tick={tick} onChanged={reconnect}/>}
   {route.name==='templates'&&<Templates client={client} hello={hello} tick={tick} onChanged={reconnect}/>}
   {hello&&route.name==='workspaces'&&<Workspaces client={client}/>}
   {route.name==='analytics'&&<Analytics client={client} hello={hello} tick={tick}/>}
   {route.name==='import'&&<Import client={client} hello={hello} tick={tick} onChanged={reconnect}/>}
   {route.name==='appearance'&&<Appearance client={client} hello={hello} tick={tick} onChanged={reconnect}/>}
   {route.name==='fields'&&<Fields client={client} hello={hello} tick={tick} onChanged={reconnect}/>}
   {route.name==='teammates'&&<Teammates client={client} hello={hello} tick={tick} id={route.id} onOpen={id=>go(id?{name:'teammates',id}:{name:'teammates'})} onChanged={reconnect}/>}
  </>}
  </main>
  {overlay?.kind==='palette'&&<CommandPalette client={client} commands={commands} onClose={closeOverlay} onOpenIssue={i=>go({name:'issues',id:i.id})} onCapture={t=>setTimeout(()=>openCapture({title:t,description:''}))}/>}
  {overlay?.kind==='capture'&&<CaptureDialog client={client} initial={overlay.initial} onClose={closeOverlay} onCreated={created}/>}
  {overlay?.kind==='shortcuts'&&<ShortcutsHelp capture={capture} onClose={closeOverlay}/>}
  {switching&&<SwitchForLink from={wsName} to={switching.target.name} busy={switchBusy} error={switchError} onStay={()=>setSwitching(null)} onSwitch={()=>void confirmSwitch()}/>}
  <footer><span>Private on this Mac · {fixture?'fixture':'scratch workspace'} · ⌘K for commands</span></footer>
 </div></ThemeProvider>;
}
