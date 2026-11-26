import {useEffect,useState} from 'react';
import type {Connection,ConnectionKind,Hello,TiimiClient} from '../../../../packages/client';
import {ago,connectionLook,errorText} from '../../../../packages/ui/format';
import {Badge,Button,Notice,Page,Props,SectionPicker,Sheet} from '../ui';
import {Credentials} from './Credentials';
import {T3Link} from './T3Link';

interface Support {kind:ConnectionKind;name:string;reads:string;folder:string}
const SUPPORTED:Support[]=[
 {kind:'claude-code-logs',name:'Claude Code',folder:'~/.claude/projects',reads:'For each reply: its message id, time, model and token counts (fresh input, cache reads, cache writes by lifetime, output).'},
 {kind:'codex-logs',name:'Codex',folder:'~/.codex/sessions',reads:'For each response: its response id, time, model and token counts (fresh input, cached input, output, reasoning).'},
];
const PLANNED=['Cursor','Gemini CLI'];

export function scanLine(c:Connection):string{
 if(!c.lastScanAt)return 'Not scanned yet.';
 const s=c.lastScan;
 const parts=[`${s.found} of ${s.sessions} linked ${s.sessions===1?'session':'sessions'} had a log`,`${s.created} new usage ${s.created===1?'event':'events'}`];
 if(s.deduplicated)parts.push(`${s.deduplicated} already known from another source`);
 if(s.unattributed)parts.push(`${s.unattributed} could not be placed on an attempt`);
 if(s.rejected)parts.push(`${s.rejected} refused`);
 if(!s.caughtUp)parts.push('still catching up');
 return parts.join(' · ');
}

export function ConnectionCard({s,c,now,canManage,busy,onAdd,onCheck,onEnable,onDisable,onScan,onRemove}:{s:Support;c:Connection|null;now:number;canManage:boolean;busy:boolean;onAdd:()=>void;onCheck:()=>void;onEnable:()=>void;onDisable:()=>void;onScan:()=>void;onRemove:()=>void}){
 const look=connectionLook(c),[confirming,setConfirming]=useState(false);
 return <Sheet label={s.name}>
  <div className="top"><h2>{s.name}</h2><Badge tone={look.tone}>{look.label}</Badge></div>
  <p>{look.summary}</p>
  {c&&<Props items={[['FOLDER',<span className="mono">{c.root}</span>],['LAST CHECKED',c.checkedAt?`${ago(c.checkedAt,now)} ago`:'never'],['LINKED SESSIONS READ',c.tracked],['LAST SCAN',scanLine(c)]]}/>}
  {c?.lastScan.problems.length?<ul className="bullets">{c.lastScan.problems.map((p,i)=><li key={i}>{p}</li>)}</ul>:null}
  <details className="form-options"><summary>Collection details</summary><Props items={[['READS',s.reads],['NEVER READS','What was said: prompts, replies, tool output or files. Logs are only read, never changed.'],['ONLY FOR','Sessions you or an agent have linked to an attempt.'],['DOES NOT','Launch, resume or control the tool.']]}/></details>
  {canManage&&<div className="actions">
   {!c?<Button tone="primary" disabled={busy} onClick={onAdd}>CONNECT</Button>:<>
    {c.enabled?<Button disabled={busy} onClick={onDisable}>STOP COLLECTING</Button>
     :<Button tone="primary" disabled={busy||c.status!=='available'} title={c.status!=='available'?`Not confirmed: ${c.detail}`:undefined} onClick={onEnable}>START COLLECTING</Button>}
    <Button disabled={busy} onClick={onCheck}>CHECK AGAIN</Button>
    <Button disabled={busy||!c.enabled} onClick={onScan}>SCAN NOW</Button>
    {confirming?<><span className="muted">Usage already collected is kept.</span><Button tone="danger" disabled={busy} onClick={()=>{setConfirming(false);onRemove()}}>CONFIRM REMOVE</Button><Button onClick={()=>setConfirming(false)}>CANCEL</Button></>
     :<Button onClick={()=>setConfirming(true)}>REMOVE…</Button>}</>}
  </div>}
 </Sheet>;
}

export function Connections({client,hello,tick,onChanged}:{client:TiimiClient;hello?:Hello;tick:number;onChanged:()=>void}){
 const [list,setList]=useState<Connection[]>([]),[error,setError]=useState(''),[busy,setBusy]=useState(false),[notice,setNotice]=useState(''),[now,setNow]=useState(Date.now());
 const canManage=hello?.actor.kind==='human';
 useEffect(()=>{const t=setInterval(()=>setNow(Date.now()),30000);return()=>clearInterval(t)},[]);
 useEffect(()=>{if(!hello)return;let alive=true;client.connections().then(l=>{if(alive){setList(l);setError('')}}).catch(e=>{if(alive)setError(errorText(e))});return()=>{alive=false}},[client,hello,tick]);
 async function act(fn:()=>Promise<unknown>,done?:string){setBusy(true);setError('');setNotice('');try{await fn();if(done)setNotice(done);onChanged()}catch(e){setError(errorText(e));onChanged()}finally{setBusy(false)}}
 const id=()=>crypto.randomUUID();
 const [section,setSection]=useState<'Collectors'|'T3 Code'|'Credentials'>('Collectors');
 return <Page eyebrow="ENGINEERING / CONNECTIONS" title="Connections">
  {error&&<Notice kind="alert">{error}</Notice>}
  {notice&&<Notice kind="status">{notice}</Notice>}
  <SectionPicker label="Connection sections" sections={canManage?['Collectors','T3 Code','Credentials']:['Collectors','T3 Code']} current={section} onSelect={setSection}/>
  {section==='Collectors'&&<>
  <div className="collector-grid">
  {SUPPORTED.map(s=>{const c=list.find(x=>x.kind===s.kind)??null;return <ConnectionCard key={s.kind} s={s} c={c} now={now} canManage={!!canManage} busy={busy}
   onAdd={()=>act(()=>client.addConnection({operationId:id(),kind:s.kind}))}
   onCheck={()=>act(()=>client.checkConnection({operationId:id(),id:c!.id}),'Checked.')}
   onEnable={()=>act(()=>client.enableConnection({operationId:id(),id:c!.id}),'Collecting started.')}
   onDisable={()=>act(()=>client.disableConnection({operationId:id(),id:c!.id}),'Collection stopped. Nothing already collected was removed.')}
   onScan={()=>act(()=>client.scanConnections({operationId:id(),id:c!.id}),'Scanned.')}
   onRemove={()=>act(()=>client.removeConnection({operationId:id(),id:c!.id}),'Removed. Usage already collected was kept.')}/>})}
  </div>
  <div className="section-title">Planned</div>
  <p className="muted">{PLANNED.join(', ')}: not implemented. Nothing here is shown as working until a real log from it has been read.</p>
  <div className="section-title">Linking a session</div>
  <p className="muted">Usage is only collected for a session that has been linked to an attempt. An agent or a person links it with <span className="mono">attempts.attach_session</span> (harness and the tool’s own session id). How a tool reveals its session id is up to the tool; Tiimi does not guess it.</p>
  </>}
  {section==='T3 Code'&&<T3Link client={client} hello={hello} tick={tick} onChanged={onChanged}/>}
  {section==='Credentials'&&<Credentials client={client} hello={hello} tick={tick} onChanged={onChanged}/>}
 </Page>;
}
