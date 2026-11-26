import {useCallback,useEffect,useState} from 'react';
import type {Hello,TiimiClient} from '../../../packages/client';
import {errorText} from '../../../packages/ui/format';

const sleep=(ms:number)=>new Promise<void>(r=>setTimeout(r,ms));
const codeOf=(e:unknown)=>(e as {code?:string})?.code;

/**
 * The connection to the local service shared by every screen: who we are, whether the service is
 * reachable, and a counter that advances whenever committed data changed (so screens refetch).
 */
export function useService(client:TiimiClient){
 const [hello,setHello]=useState<Hello>();
 const [error,setError]=useState(''),[code,setCode]=useState('');
 const [tick,setTick]=useState(0);
 const reconnect=useCallback(()=>setTick(n=>n+1),[]);
 // A service that cannot be reached is tried again, backing off to 15 s, so a helper that was restarting is found without
 // a person reloading the window. No workspace is a state, not a failure: it is not retried.
 useEffect(()=>{
  let alive=true,n=0,timer:ReturnType<typeof setTimeout>|undefined;
  const attempt=()=>client.hello().then(h=>{if(alive){setHello(h);setError('');setCode('')}}).catch(e=>{
   if(!alive)return;
   setError(errorText(e));setCode(codeOf(e)??'');
   if(codeOf(e)!=='no_workspace')timer=setTimeout(attempt,Math.min(1000*2**n++,15000));
  });
  void attempt();
  return()=>{alive=false;clearTimeout(timer)};
 },[client,tick]);
 useEffect(()=>{
  if(!hello)return;
  let alive=true;
  (async()=>{
   let cursor='0',epoch='',failures=0;
   // Start from the current head: screens fetch their own data, so replaying history would only cause redundant refreshes.
   const resync=async()=>{const b=await client.waitChanges({after:'0',timeoutMs:0});cursor=b.head;epoch=b.epoch};
   while(alive){
    try{
     if(!epoch){await resync();if(failures)setTick(n=>n+1)}
     const started=Date.now(),b=await client.waitChanges({after:cursor,epoch,timeoutMs:20000});
     if(!alive)return;
     if(failures){failures=0;setError('');setTick(n=>n+1)}
     if(b.changes.length){cursor=b.changes.at(-1)!.cursor;setTick(n=>n+1)}else if(Date.now()-started<250)await sleep(1000);
    }catch(e){
     if(!alive)return;
     if(codeOf(e)==='cursor_reset'){epoch='';cursor='0';failures=1;continue} // database replaced or restored: reload and resume from the new head
     failures++;setError('The local service is not responding. Reconnecting…');await sleep(Math.min(500*2**failures,10000));
    }
   }
  })();
  return()=>{alive=false};
 },[client,hello?.workspaceId]);
 return {hello,error,code,setError,tick,reconnect};
}
