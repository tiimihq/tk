import {useCallback,useEffect,useRef,useState} from 'react';
import type {TiimiClient} from '../../../packages/client';
import {errorText} from '../../../packages/ui/format';

/** What happened to the last attempt to keep a draft. "kept" is said only after the service confirmed it. */
export type Keep={state:'idle'}|{state:'keeping'}|{state:'kept';at:string}|{state:'failed';error:string};
export const KEEP_DELAY_MS=800;

/**
 * Keeps an unsaved edit as a draft in the service while a person types, so a crash or a closed window does not lose it
 * (B019). It is not a save: nothing becomes part of the issue until the person saves. When nothing is unsaved, any kept
 * draft is removed.
 */
export function useKeptDraft(client:TiimiClient,key:string,opts:{enabled:boolean;dirty:boolean;baseRevision:string;data:Record<string,unknown>}){
 const [keep,setKeep]=useState<Keep>({state:'idle'});
 const kept=useRef(false),seq=useRef(0);
 const signature=JSON.stringify(opts.data);
 useEffect(()=>{
  if(!opts.enabled)return;
  const n=++seq.current;
  if(!opts.dirty){
   if(kept.current){kept.current=false;client.discardDraft(key).catch(()=>{})}
   setKeep({state:'idle'});
   return;
  }
  const timer=setTimeout(()=>{
   setKeep({state:'keeping'});
   client.putDraft({key,baseRevision:opts.baseRevision,data:opts.data})
    .then(d=>{if(n===seq.current){kept.current=true;setKeep({state:'kept',at:d.updatedAt})}})
    .catch(e=>{if(n===seq.current)setKeep({state:'failed',error:errorText(e)})});
  },KEEP_DELAY_MS);
  return()=>clearTimeout(timer);
 },[client,key,opts.enabled,opts.dirty,opts.baseRevision,signature]); // eslint-disable-line react-hooks/exhaustive-deps
 /** Removes the kept draft now (after a save, or when the person discards their changes). */
 const discard=useCallback(async()=>{seq.current++;kept.current=false;setKeep({state:'idle'});try{await client.discardDraft(key)}catch{/* a leftover draft is offered again later; nothing is lost */}},[client,key]);
 return {keep,discard};
}

export function keepLine(k:Keep):string{
 switch(k.state){
  case 'keeping':return 'Keeping a draft…';
  case 'kept':return `Draft kept at ${new Date(k.at).toLocaleTimeString([], {hour:'2-digit',minute:'2-digit'})}. Not saved to the issue yet.`;
  case 'failed':return `Could not keep a draft: ${k.error}. Your changes are still here, but not kept or saved.`;
  default:return '';
 }
}
