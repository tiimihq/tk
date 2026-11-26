import {useEffect,useState} from 'react';
import type {Hello,T3Link as Link,T3Run,TiimiClient} from '../../../../packages/client';
import {ago,errorText,runLook,t3Expiry,t3Look} from '../../../../packages/ui/format';
import {Badge,Button,Notice,Props,Sheet} from '../ui';

/** What the connected server's launch interface offers, in words that never imply Tiimi uses it. */
export function launchLine(l:Link):string{
 if(!l.serverName)return 'Not known yet: no check has succeeded.';
 if(!l.launch.offered)return 'This server does not offer launch, wait and cancel together.';
 if(!l.launch.retryKey)return 'Launch is offered, but without a retry key it could not be made safe, so Tiimi would not use it.';
 return 'Launch, wait and cancel are offered, with retry keys. Tiimi does not start anything in T3 yet.';
}

/** Whether launching is on, and if it is off, what is needed. */
export function launchingLine(l:Link):string{
 if(l.launchEnabled)return 'On. Tiimi starts a run only when you choose one; it never starts one on its own.';
 if(!l.grantsOperate)return 'Off. This sign-in cannot start runs. To allow it: tk tiimi t3-connect --allow-launch';
 return 'Off. Turn it on to let Tiimi start a run when you choose one.';
}
export function canEnableLaunch(l:Link):{ok:boolean;why:string}{
 if(l.status!=='connected')return {ok:false,why:'T3 is not connected right now.'};
 if(!l.grantsOperate)return {ok:false,why:'This sign-in cannot start runs.'};
 if(!l.launch.offered||!l.launch.retryKey)return {ok:false,why:'This server does not offer launch and cancel with retry keys, so a run could not be started or stopped safely.'};
 return {ok:true,why:''};
}

export function T3Card({link,now,canManage,busy,onCheck,onDisconnect,onLaunching}:{link:Link|null;now:number;canManage:boolean;busy:boolean;onCheck:()=>void;onDisconnect:()=>void;onLaunching:(on:boolean)=>void}){
 const look=t3Look(link),[confirming,setConfirming]=useState(false),[arming,setArming]=useState(false);
 const enable=link?canEnableLaunch(link):{ok:false,why:''};
 const on=link?Object.entries(link.features).filter(([,v])=>v).length:0;
 return <Sheet label="T3 Code">
  <div className="top"><h2>T3 Code</h2><Badge tone={look.tone}>{look.label}</Badge></div>
  <p>{look.summary}</p>
  {link&&(link.status==='sign_in_ended'||link.status==='credential_missing'||link.expiresSoon)&&<Notice kind="alert">{t3Expiry(link,now)} Run <span className="mono">tk tiimi t3-connect</span> again.</Notice>}
  {link?<Props items={[
   ['SERVER',link.serverName?`${link.serverName} ${link.serverVersion}`.trim():'not known yet'],
   ['ADDRESS',<span className="mono">{link.address}</span>],
   ['SIGN-IN',link.grantedScope?'Read only (orchestration:read)':'Read only was asked for; the server did not state the grant'],
   ['ENDS',t3Expiry(link,now)],
   ['LAST CHECKED',link.checkedAt?`${ago(link.checkedAt,now)} ago`:'never'],
   ['IT REPORTS',link.serverName?`${link.providers} ${link.providers===1?'provider':'providers'}, ${link.models} ${link.models===1?'model':'models'}, ${on} capabilities on`:'nothing yet'],
   ['LAUNCH INTERFACE',launchLine(link)],
   ['LAUNCHING',launchingLine(link)],
  ]}/>:<div>
   <p className="muted">Connect from Terminal. You approve the sign-in in your browser, and Tiimi asks T3 for read-only access only:</p>
   <p className="mono">tk tiimi t3-connect &lt;your Tiimi data folder&gt; http://127.0.0.1:&lt;T3 port&gt;</p>
  </div>}
  <details className="form-options"><summary>Access and permissions</summary><Props items={[['READS','What the server says about itself: its version, providers, models and capabilities.'],['NEVER READS','Your threads, prompts or replies. Starting a run lists your T3 projects’ titles once, to choose from, and keeps none.'],['DOES NOT',link?.launchEnabled?'Start anything by itself: no queue, no “next issue”. A run starts only when you choose it, and finishing is never acceptance.':'Start, message or stop anything in T3. Usage from T3-hosted Claude and Codex sessions is collected from their connected session logs, linked to work like any other.'],['SIGN-IN','Kept in your Mac’s Keychain. T3 sign-ins last about 30 days and cannot be renewed.']]}/></details>
  {canManage&&link&&<div className="actions">
   <Button disabled={busy} onClick={onCheck}>CHECK NOW</Button>
   {link.launchEnabled?<Button disabled={busy} onClick={()=>onLaunching(false)}>TURN OFF LAUNCHING</Button>
    :arming?<><span className="muted">Tiimi will then be able to start a run in T3 when you choose one, using this sign-in. It spends tokens. It never starts one by itself.</span><Button tone="primary" disabled={busy} onClick={()=>{setArming(false);onLaunching(true)}}>CONFIRM: TURN ON LAUNCHING</Button><Button onClick={()=>setArming(false)}>CANCEL</Button></>
    :<Button disabled={busy||!enable.ok} title={enable.ok?undefined:enable.why} onClick={()=>setArming(true)}>TURN ON LAUNCHING…</Button>}
   {confirming?<><span className="muted">Removes the sign-in from your Keychain. Tiimi cannot revoke it in T3: do that in T3, Settings, Sharing &amp; access.</span><Button tone="danger" disabled={busy} onClick={()=>{setConfirming(false);onDisconnect()}}>CONFIRM DISCONNECT</Button><Button onClick={()=>setConfirming(false)}>CANCEL</Button></>
    :<Button onClick={()=>setConfirming(true)}>DISCONNECT…</Button>}
  </div>}
 </Sheet>;
}

export function RunRow({r,now,canManage,busy,onCancel}:{r:T3Run;now:number;canManage:boolean;busy:boolean;onCancel:()=>void}){
 const look=runLook(r),[confirming,setConfirming]=useState(false);
 const where=r.scratch?'a scratch folder':'a T3 project';
 return <li aria-label={r.title} className="run-row">
  <div className="top"><strong>{r.title}</strong><Badge tone={look.tone}>{look.label}</Badge></div>
  <p className="muted">{look.summary}</p>
  <Props items={[['MODEL',`${r.model} on ${r.instance}`],['RUNTIME MODE',r.runtimeMode],['WHERE',where],['STARTED',r.launchedAt?`${ago(r.launchedAt,now)} ago`:`not confirmed (created ${ago(r.createdAt,now)} ago)`],...(r.endedAt?[['ENDED',`${ago(r.endedAt,now)} ago`] as [string,string]]:[]),['USAGE',r.logSessionBound?'Linked: collected from its session log.':'Not linked to a session log yet (found by its title marker, Claude threads only).']]}/>
  {r.lastError&&<Notice kind="alert">{r.lastError}</Notice>}
  <details><summary>What was sent to T3</summary><pre className="mono">{r.prompt}</pre></details>
  {canManage&&r.phase!=='ended'&&!r.cancelRequestedAt&&<div className="actions">
   {confirming?<><span className="muted">Asks T3 to stop the run. It is stopped only when T3 says so.</span><Button tone="danger" disabled={busy} onClick={()=>{setConfirming(false);onCancel()}}>CONFIRM STOP</Button><Button onClick={()=>setConfirming(false)}>CANCEL</Button></>
    :<Button disabled={busy} onClick={()=>setConfirming(true)}>STOP RUN…</Button>}
  </div>}
 </li>;
}

export function T3Link({client,hello,tick,onChanged}:{client:TiimiClient;hello?:Hello;tick:number;onChanged:()=>void}){
 const [link,setLink]=useState<Link|null>(null),[runs,setRuns]=useState<T3Run[]>([]),[beat,setBeat]=useState(0),[error,setError]=useState(''),[busy,setBusy]=useState(false),[notice,setNotice]=useState(''),[now,setNow]=useState(Date.now());
 const canManage=hello?.actor.kind==='human';
 useEffect(()=>{const t=setInterval(()=>setNow(Date.now()),30000);return()=>clearInterval(t)},[]);
 useEffect(()=>{if(!hello||!canManage)return;let alive=true;client.t3Status().then(s=>{if(alive){setLink(s.link);setError('')}}).catch(e=>{if(alive)setError(errorText(e))});return()=>{alive=false}},[client,hello,canManage,tick]);
 useEffect(()=>{if(!hello||!canManage)return;let alive=true;client.t3Runs({limit:10}).then(r=>{if(alive)setRuns(r)}).catch(e=>{if(alive)setError(errorText(e))});return()=>{alive=false}},[client,hello,canManage,tick,beat]);
 const anyOpen=runs.some(r=>r.phase!=='ended');
 useEffect(()=>{if(!anyOpen)return;const t=setInterval(()=>setBeat(b=>b+1),10000);return()=>clearInterval(t)},[anyOpen]);
 async function act(fn:()=>Promise<{link:Link|null}>,done:string){setBusy(true);setError('');setNotice('');try{const r=await fn();setLink(r.link);setNotice(done);onChanged()}catch(e){setError(errorText(e));onChanged()}finally{setBusy(false)}}
 const id=()=>crypto.randomUUID();
 if(!canManage)return <Sheet label="T3 Code"><div className="top"><h2>T3 Code</h2><Badge tone="neutral">Person only</Badge></div><p className="muted">Only a person can see or change the link to T3. An agent’s credential never reaches it.</p></Sheet>;
 return <>
  {error&&<Notice kind="alert">{error}</Notice>}
  {notice&&<Notice kind="status">{notice}</Notice>}
  <T3Card link={link} now={now} canManage busy={busy}
   onCheck={()=>act(()=>client.t3Check({operationId:id()}),'Checked.')}
   onLaunching={on=>act(()=>client.t3SetLaunch({operationId:id(),enabled:on}),on?'Launching is on. Nothing starts until you choose a run.':'Launching is off. Runs already going are not touched.')}
   onDisconnect={()=>act(()=>client.t3Disconnect({operationId:id()}),'Disconnected. The sign-in was removed from your Keychain; revoke it in T3 as well.')}/>
  {runs.length>0&&<><div className="section-title">Runs started from Tiimi</div>
   <ul className="runs">{runs.map(r=><RunRow key={r.id} r={r} now={now} canManage busy={busy}
    onCancel={()=>act(async()=>{await client.t3CancelRun({operationId:id(),id:r.id});setBeat(b=>b+1);return {link}},'Stop requested. The run is stopped when T3 says so.')}/>)}</ul></>}
 </>;
}
