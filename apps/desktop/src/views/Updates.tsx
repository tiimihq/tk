import {useEffect,useState} from 'react';
import type {TiimiClient,UpdateProgress,UpdateStatus} from '../../../../packages/client';
import {ago,errorText} from '../../../../packages/ui/format';
import {Button,Notice,Page} from '../ui';

/**
 * The app's own updates (B050). A check sends only Tiimi's version, the channel, macOS and the processor type; nothing
 * from any workspace. Downloading verifies the release's signature and that it is this channel's app; nothing on disk
 * changes until the person restarts into it.
 */

// ago() gives "just now" or a bare span ("5m"); a sentence needs "ago" only after the span.
const since=(stamp:string)=>{const a=ago(stamp,Date.now());return a==='just now'||a==='unknown'?a:`${a} ago`};
const mb=(n?:number)=>n?`${(n/1048576).toFixed(n<10485760?1:0)} MB`:'';

export function Updates({client}:{client:TiimiClient}){
 const [st,setSt]=useState<UpdateStatus|null>(null),[error,setError]=useState(''),[busy,setBusy]=useState(''),[progress,setProgress]=useState<UpdateProgress|null>(null);
 useEffect(()=>{let alive=true;client.updateStatus().then(s=>{if(alive)setSt(s)}).catch(e=>{if(alive)setError(errorText(e))});return()=>{alive=false}},[client]);
 useEffect(()=>client.subscribe('update-progress',d=>{const p=d as UpdateProgress|undefined;if(p&&typeof p.written==='number')setProgress(p)}),[client]);
 async function act(name:string,run:()=>Promise<UpdateStatus>){
  setBusy(name);setError('');if(name==='install')setProgress(null);
  try{setSt(await run())}catch(e){setError(errorText(e))}finally{setBusy('')}
 }
 if(!st)return <Page eyebrow="THIS MAC" title="Updates">{error?<Notice kind="alert">{error}</Notice>:<p role="status">Loading…</p>}</Page>;
 const off=st.state==='off',offer=st.offer;
 const channel=st.channel==='stable'?'Stable':'Preview';
 return <Page eyebrow="THIS MAC" title="Updates" lede={`Tiimi ${st.version} · ${channel} channel`}>
  {error&&<Notice kind="alert">{error}</Notice>}
  {off&&<Notice kind="info">{st.problem}</Notice>}
  <section className="sheet updates" aria-label="Software update">
   <div role="status" aria-live="polite" className="update-state">
    {busy==='check'?<p>Checking for updates…</p>
    :busy==='install'?<><p>Downloading and checking Tiimi {offer?.version}…</p>
      {progress&&progress.total>0?<progress max={progress.total} value={progress.written} aria-label="Download progress">{Math.round(progress.written/progress.total*100)}%</progress>:<progress aria-label="Download progress"/>}
      {progress&&progress.total>0&&<small className="muted">{mb(progress.written)} of {mb(progress.total)}</small>}</>
    :st.state==='ready'&&offer?<p><strong>Tiimi {offer.version} is downloaded and its signature checked.</strong> Restart to finish. Your work is saved as you go, so nothing is lost; the workspace services restart with the new version.</p>
    :st.state==='available'&&offer?<p><strong>Tiimi {offer.version} is available.</strong>{offer.publishedAt?` Released ${since(offer.publishedAt)}.`:''}{offer.size?` ${mb(offer.size)}.`:''}</p>
    :st.state==='up-to-date'?<p>Tiimi is up to date.</p>
    :st.state==='error'?null
    :!off?<p>Tiimi has not checked for updates yet.</p>:null}
   </div>
   {st.error&&<Notice kind="alert">{st.error}</Notice>}
   {offer?.notes&&(st.state==='available'||st.state==='ready')&&<><div className="eyebrow">WHAT'S NEW</div><p className="release-notes">{offer.notes}</p></>}
   <div className="actions">
    {st.state==='ready'?<Button tone="primary" busy={busy==='restart'} onClick={()=>void act('restart',()=>client.restartToUpdate())}>RESTART TO UPDATE</Button>
    :st.state==='available'?<Button tone="primary" busy={busy==='install'} disabled={!!busy} onClick={()=>void act('install',()=>client.installUpdate())}>DOWNLOAD AND INSTALL</Button>:null}
    {!off&&st.state!=='ready'&&<Button busy={busy==='check'} disabled={!!busy} onClick={()=>void act('check',()=>client.checkForUpdate())}>{st.state==='error'?'CHECK AGAIN':'CHECK NOW'}</Button>}
   </div>
   {!off&&<p className="muted">{st.checkedAt?`Last checked ${since(st.checkedAt)}.`:'Never checked.'}</p>}
   <label className="check">
    <input type="checkbox" checked={st.autoCheck} disabled={off||!!busy} onChange={e=>void act('auto',()=>client.setUpdateAutoCheck(e.target.checked))}/>
    <span><strong>Check for updates once a day</strong><small>Sends only Tiimi's version, its channel, the macOS name and the processor type to Tiimi's update address. Nothing from your workspaces. A found update is shown here and never installed without you.</small></span>
   </label>
  </section>
 </Page>;
}
