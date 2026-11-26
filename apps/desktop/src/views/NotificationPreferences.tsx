import {useEffect,useState} from 'react';
import type {Hello,InboxKind,InboxPreference,TiimiClient} from '../../../../packages/client';
import {errorText} from '../../../../packages/ui/format';
import {Notice,Page} from '../ui';

export function NotificationPreferences({client,hello}:{client:TiimiClient;hello?:Hello}){
 const [prefs,setPrefs]=useState<InboxPreference[]|null>(null);
 const [busy,setBusy]=useState(false),[error,setError]=useState('');
 useEffect(()=>{
  if(!hello)return;
  let active=true;
  client.inboxPreferences().then(items=>{if(active){setPrefs(items);setError('')}})
   .catch(e=>{if(active)setError(errorText(e))});
  return ()=>{active=false};
 },[client,hello]);
 async function setPreference(kind:InboxKind,enabled:boolean){
  setBusy(true);setError('');
  try{setPrefs(await client.setInboxPreference({kind,enabled}))}
  catch(e){setError(errorText(e))}
  finally{setBusy(false)}
 }
 return <Page eyebrow="PERSONAL SETTINGS" title="Notification preferences" lede="Choose which new notices reach your inbox.">
  {error&&<Notice kind="alert">{error}</Notice>}
  {prefs===null?!error&&<p role="status">Loading preferences…</p>:prefs.length===0?<p>No notification types are available.</p>:
   <section className="sheet notification-settings" aria-label="Inbox notification types">
    <div className="preference-grid">{prefs.map(p=><label key={p.kind} className="check">
     <input type="checkbox" checked={p.enabled} disabled={busy} onChange={e=>void setPreference(p.kind,e.target.checked)}/>
     <span><strong>{p.label}</strong><small>{p.description}</small></span>
    </label>)}</div>
   </section>}
 </Page>;
}
