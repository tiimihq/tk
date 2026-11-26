import {useEffect,useState} from 'react';
import type {TiimiClient,WorkspaceStatus,WorkspaceView} from '../../../../packages/client';
import {errorText} from '../../../../packages/ui/format';
import {Badge,Button,Notice,Page,Sheet} from '../ui';

/** Entering a workspace reloads the window, so nothing a screen held for the previous one (a selected issue, a draft,
 * cached lists, an address) can carry over. */
export const enterWorkspace=(hash='#/issues')=>{location.hash=hash;location.reload()};

/**
 * The first-run screen and the workspace list (B015). A workspace is a private folder on this Mac; there is no
 * account. Creating, opening and starting from a backup are local; forgetting never deletes a folder.
 */
export function Workspaces({client,firstRun=false,onEntered=enterWorkspace}:{client:TiimiClient;firstRun?:boolean;onEntered?:()=>void}){
 const [st,setSt]=useState<WorkspaceStatus|null>(null),[error,setError]=useState(''),[busy,setBusy]=useState(''),[note,setNote]=useState('');
 const [name,setName]=useState(''),[restoreName,setRestoreName]=useState(''),[rename,setRename]=useState<string|null>(null),[forgetting,setForgetting]=useState<WorkspaceView|null>(null);
 useEffect(()=>{let alive=true;client.workspaces().then(s=>{if(alive)setSt(s)}).catch(e=>{if(alive)setError(errorText(e))});return()=>{alive=false}},[client]);
 async function act(label:string,f:()=>Promise<WorkspaceStatus>,enters:boolean){
  setBusy(label);setError('');setNote('');
  const before=st?.current?.key;
  try{
   const next=await f();setSt(next);
   if(next.canceled){setNote('Nothing was chosen, so nothing changed.');return}
   if(enters&&next.current&&next.current.key!==before){onEntered();return}
  }catch(e){setError(errorText(e))}finally{setBusy('')}
 }
 const current=st?.current??null,others=(st?.workspaces??[]).filter(w=>!w.current);
 return <Page eyebrow={firstRun?'WELCOME':'WORKSPACES'} title={firstRun?'Start a workspace.':'Your workspaces.'}
  lede="A workspace is a private folder on this Mac with its own issues, teammates and history. No account is needed, and nothing leaves this Mac. Switching opens the other workspace in this window, starting fresh.">
  {st?.notice&&<Notice kind="alert">{st.notice}</Notice>}
  {error&&<Notice kind="alert">{error}</Notice>}
  {note&&<Notice kind="status">{note}</Notice>}
  {current&&<Sheet label="This workspace">
   <div className="top"><h2>{current.name}</h2><Badge tone="sage">open now</Badge></div>
   <p className="muted">Folder: <span className="mono">{current.dir}</span></p>
   {rename==null?<Button onClick={()=>setRename(current.name)}>RENAME</Button>
    :<form className="actions" onSubmit={e=>{e.preventDefault();void act('rename',()=>client.renameWorkspace(rename),false).then(()=>setRename(null))}}>
     <label>New name<input value={rename} maxLength={80} onChange={e=>setRename(e.target.value)} required/></label>
     <Button type="submit" tone="primary" busy={busy==='rename'}>SAVE NAME</Button><Button onClick={()=>setRename(null)}>CANCEL</Button>
    </form>}
  </Sheet>}
  {others.length>0&&<><div className="section-title">{current?'Other workspaces on this Mac':'Workspaces on this Mac'}</div>
   <div className="list">{others.map(w=><div key={w.key} className="row" role="group" aria-label={w.name}>
    <div className="grow"><strong>{w.name}</strong><div className="muted mono">{w.dir}</div>{!w.available&&<div className="muted">{w.problem}</div>}</div>
    {w.available?<Button tone="primary" busy={busy===w.key} disabled={!!busy} onClick={()=>void act(w.key,()=>client.switchWorkspace(w.key),true)}>OPEN</Button>:<Badge tone="rose">not found</Badge>}
    <Button disabled={!!busy} onClick={()=>setForgetting(w)}>FORGET</Button>
   </div>)}</div></>}
  {forgetting&&<Notice kind="status">Forget {forgetting.name}? It leaves this list only: its folder and everything in it stay where they are, and you can open it again later.
   <div className="actions"><Button tone="danger" busy={busy==='forget'} onClick={()=>void act('forget',()=>client.forgetWorkspace(forgetting.key),false).then(()=>setForgetting(null))}>FORGET IT</Button><Button onClick={()=>setForgetting(null)}>KEEP IT</Button></div></Notice>}
  <div className="section-title">{current?'Start another':'Start'}</div>
  <div className="cards">
   <Sheet label="New workspace">
    <h3>New workspace</h3>
    <form onSubmit={e=>{e.preventDefault();void act('create',()=>client.createWorkspace(name),true)}}>
     <label>Name<input value={name} maxLength={80} placeholder="Engineering" onChange={e=>setName(e.target.value)} required/></label>
     <Button type="submit" tone="primary" busy={busy==='create'} disabled={!!busy&&busy!=='create'}>CREATE</Button>
    </form>
    {st&&<p className="muted small">Its folder is made inside <span className="mono">{st.root}</span>.</p>}
   </Sheet>
   <Sheet label="Open a folder">
    <h3>Open a folder</h3>
    <p className="muted">A workspace folder from this Mac, a drive or another account’s backup copy, or an empty folder to start a new workspace in. A folder of other files is never taken over.</p>
    <Button busy={busy==='open'} disabled={!!busy&&busy!=='open'} onClick={()=>void act('open',()=>client.openWorkspace(),true)}>OPEN A FOLDER…</Button>
   </Sheet>
   <Sheet label="From a backup">
    <h3>From a backup</h3>
    <p className="muted">A new workspace made from a Tiimi backup file. The backup itself is only read.</p>
    <label>Name (optional; the backup’s own name otherwise)<input value={restoreName} maxLength={80} onChange={e=>setRestoreName(e.target.value)}/></label>
    <Button busy={busy==='restore'} disabled={!!busy&&busy!=='restore'} onClick={()=>void act('restore',()=>client.restoreWorkspace(restoreName),true)}>CHOOSE A BACKUP…</Button>
   </Sheet>
  </div>
  {firstRun&&<p className="muted">Once a workspace is open, the Import button brings in issues from GitHub or Linear.</p>}
 </Page>;
}
