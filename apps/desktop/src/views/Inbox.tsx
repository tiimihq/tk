import {useEffect,useState} from 'react';
import type {Hello,InboxItem,InboxKind,TiimiClient} from '../../../../packages/client';
import {ago,errorText,hrefFor,inboxTarget} from '../../../../packages/ui/format';
import {Badge,Button,Empty,Notice,Page} from '../ui';

export const KIND_LABEL:Record<InboxKind,string>={review_requested:'To review',input_requested:'Question',input_answered:'Answer',work_accepted:'Accepted',work_returned:'Returned',work_reopened:'Reopened',assigned:'Assigned',triage_filed:'New in triage',budget_alert:'Budget',project_health:'Project health',milestone_state:'Milestone',sprint_started:'Sprint started',sprint_closed:'Sprint closed',mentioned:'Mention'};

export const when=(stamp:string,now:number)=>{const t=ago(stamp,now);return t==='just now'||t==='unknown'?t:`${t} ago`};

/** The words a person or agent wrote that the notice is about. Always shown as plain text and labelled as theirs. */
export function quoted(n:InboxItem):{label:string;text:string}|null{
 const d=n.detail??{},pick=(k:string)=>typeof d[k]==='string'&&d[k]?String(d[k]):'';
 if(n.kind==='input_requested'&&pick('question'))return {label:'The question',text:pick('question')};
 if(n.kind==='mentioned'&&pick('excerpt'))return {label:'Their comment',text:pick('excerpt')};
 if(n.kind==='input_answered'&&pick('answer'))return {label:'The answer',text:pick('answer')};
 if((n.kind==='work_returned'||n.kind==='work_reopened')&&pick('reason'))return {label:'The reason given',text:pick('reason')};
 if(n.kind==='work_accepted'&&pick('note'))return {label:'Their note',text:pick('note')};
 if((n.kind==='project_health'||n.kind==='milestone_state')&&pick('note'))return {label:'Their note',text:pick('note')};
 return null;
}

/** Where the issue sits now. It is read with the list, so it can differ from when the notice was written. */
export function whereItSits(n:InboxItem):string{
 const c=n.context;if(!c)return '';
 const part=(label:string,r?:{name:string;state?:string},hide:string[]=[])=>r?`${label}: ${r.name}${r.state&&!hide.includes(r.state)?` (${r.state})`:''}`:'';
 return [part('Project',c.project),part('Milestone',c.milestone,['open']),part('Sprint',c.sprint)].filter(Boolean).join(' · ');
}

export function InboxRow({n,now,busy,onRead,onDone,onOpen}:{n:InboxItem;now:number;busy:boolean;onRead:(read:boolean)=>void;onDone:(done:boolean)=>void;onOpen:()=>void}){
 const q=quoted(n),target=inboxTarget(n);
 return <article className={`sheet inbox-item${n.read?'':' unread'}`} aria-label={n.summary}>
  <div className="top">
   <h3>{!n.read&&<span className="dot" aria-hidden="true">● </span>}{n.summary}</h3>
   <span className="actions-inline"><Badge>{KIND_LABEL[n.kind]}</Badge>{!n.read&&<Badge tone="note">Unread</Badge>}{n.done&&<Badge tone="sage">Handled</Badge>}</span>
  </div>
  {n.issueKey&&<p className="muted">{n.issueKey}{n.issueTitle?` · ${n.issueTitle}`:''}</p>}
  {whereItSits(n)&&<p className="muted" aria-label="Where it sits now">{whereItSits(n)}</p>}
  {q&&<blockquote className="quote"><span className="muted">{q.label}</span>{q.text}</blockquote>}
  <p className="muted">{when(n.createdAt,now)}</p>
  <div className="actions">
   {target&&<a className="raised primary" href={hrefFor(target)} onClick={onOpen}>OPEN</a>}
   <Button disabled={busy} onClick={()=>onRead(!n.read)}>{n.read?'MARK UNREAD':'MARK READ'}</Button>
   <Button disabled={busy} onClick={()=>onDone(!n.done)}>{n.done?'REOPEN':'MARK HANDLED'}</Button>
  </div>
 </article>;
}

export function Inbox({client,hello,tick,onChanged,onCounts}:{client:TiimiClient;hello?:Hello;tick:number;onChanged:()=>void;onCounts?:(open:number,unread:number)=>void}){
 const [tab,setTab]=useState<'open'|'done'>('open'),[items,setItems]=useState<InboxItem[]>([]),[more,setMore]=useState<string|null>(null),[counts,setCounts]=useState({open:0,unread:0}),
  [error,setError]=useState(''),[busy,setBusy]=useState(false),[loaded,setLoaded]=useState(false),[now,setNow]=useState(Date.now()),[confirming,setConfirming]=useState(false),[refresh,setRefresh]=useState(0);
 useEffect(()=>{const t=setInterval(()=>setNow(Date.now()),30000);return()=>clearInterval(t)},[]);
 useEffect(()=>{
  if(!hello)return;let alive=true;
  client.inbox({state:tab,limit:50}).then(p=>{if(!alive)return;setItems(p.items);setMore(p.hasMore?p.next:null);setCounts({open:p.open,unread:p.unread});onCounts?.(p.open,p.unread);setError('');setLoaded(true)}).catch(e=>{if(alive){setError(errorText(e));setLoaded(true)}});
  return()=>{alive=false};
 },[client,hello,tab,tick,refresh]);
 async function act(fn:()=>Promise<unknown>){setBusy(true);setError('');try{await fn();setRefresh(n=>n+1);onChanged()}catch(e){setError(errorText(e))}finally{setBusy(false)}}
 async function loadMore(){if(!more)return;setBusy(true);try{const p=await client.inbox({state:tab,limit:50,before:more});setItems(x=>[...x,...p.items]);setMore(p.hasMore?p.next:null)}catch(e){setError(errorText(e))}finally{setBusy(false)}}
 return <Page eyebrow="ENGINEERING / INBOX" title="Inbox">
  {error&&<Notice kind="alert">{error}</Notice>}
  <div className="top">
   <div className="seg" role="group" aria-label="Show">
    <button aria-pressed={tab==='open'} onClick={()=>setTab('open')}>Open ({counts.open})</button>
    <button aria-pressed={tab==='done'} onClick={()=>setTab('done')}>Handled</button>
   </div>
   {tab==='open'&&counts.open>0&&<div className="actions-inline">
    <Button disabled={busy||counts.unread===0} onClick={()=>act(()=>client.inboxMarkRead({all:true}))}>MARK ALL READ</Button>
    {confirming
     ?<><span className="muted">Mark all {counts.open} as handled?</span><Button tone="primary" disabled={busy} onClick={()=>{setConfirming(false);void act(()=>client.inboxMarkDone({all:true}))}}>YES, MARK HANDLED</Button><Button onClick={()=>setConfirming(false)}>CANCEL</Button></>
     :<Button disabled={busy} onClick={()=>setConfirming(true)}>MARK ALL HANDLED…</Button>}
   </div>}
  </div>
  {loaded&&items.length===0&&<Empty title={tab==='open'?'Nothing needs you.':'Nothing handled yet.'}>{tab==='open'?'When an agent submits work, asks a question or files something new, it appears here.':'Notices you mark as handled are kept here.'}</Empty>}
  {items.map(n=><InboxRow key={n.id} n={n} now={now} busy={busy}
   onOpen={()=>{if(!n.read)void client.inboxMarkRead({ids:[n.id]}).then(()=>onChanged()).catch(()=>{})}}
   onRead={read=>act(()=>client.inboxMarkRead({ids:[n.id],value:read}))}
   onDone={done=>act(()=>client.inboxMarkDone({ids:[n.id],value:done}))}/>)}
  {more&&<div className="actions"><Button disabled={busy} onClick={()=>void loadMore()}>SHOW OLDER</Button></div>}

 </Page>;
}
