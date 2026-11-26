import {createContext,useCallback,useContext,useEffect,useMemo,useRef,useState,type ReactNode} from 'react';
import type {CompiledTheme,Hello,ThemeActive,TiimiClient} from '../../../packages/client';
import {errorText} from '../../../packages/ui/format';
import {Button} from './ui';
import {DomTheme} from './domtheme';

export interface ThemeApi {
 /** The theme the person chose, as the service last said. */
 active:ThemeActive|null;
 /** Set while a theme is being previewed: nothing is saved until it is kept. */
 previewing:{label:string}|null;
 /** Why the chosen theme is not on screen, if it is not. */
 error:string;
 /** Shows a theme without saving it. keep is what "Keep theme" does. */
 preview(c:CompiledTheme,label:string,keep:()=>Promise<ThemeActive|void>):Promise<void>;
 keep():Promise<void>;
 revert():Promise<void>;
 /** Shows what the service says is the person's theme now (after activating, resetting or removing). */
 show(a:ThemeActive):Promise<void>;
 reload():Promise<void>;
 dismissError():void;
}

const Ctx=createContext<ThemeApi|null>(null);

export function useTheme():ThemeApi{
 const t=useContext(Ctx);
 if(!t)throw new Error('useTheme needs a ThemeProvider');
 return t;
}

/** Keeps the page's look in step with the person's chosen theme, and runs previews. */
export function ThemeProvider({client,hello,children}:{client:TiimiClient;hello?:Hello;children:ReactNode}){
 const dom=useRef<DomTheme|null>(null);
 if(!dom.current&&typeof document!=='undefined')dom.current=new DomTheme();
 const [active,setActive]=useState<ThemeActive|null>(null),[error,setError]=useState('');
 const [previewing,setPreviewing]=useState<{label:string;keep:()=>Promise<ThemeActive|void>}|null>(null);
 const activeRef=useRef<ThemeActive|null>(null);
 activeRef.current=active;
 const human=hello?.actor.kind==='human';

 /** Shows a chosen theme. If it cannot be shown, the built-in look is restored at once and the reason is kept. */
 const show=useCallback(async(a:ThemeActive)=>{
  setActive(a);activeRef.current=a;
  if(a.fallback){dom.current?.clear();setError(a.fallback);return}
  if(a.builtin){dom.current?.clear();setError('');return}
  try{await dom.current?.apply(a.compiled);setError('')}
  catch(e){dom.current?.clear();setError(`The theme ${a.compiled.id} could not be shown, so the built-in Notebook is in use: ${errorText(e)}`)}
 },[]);

 const reload=useCallback(async()=>{
  try{await show(await client.activeTheme())}catch(e){/* an unreachable service leaves the look as it is */}
 },[client,show]);

 useEffect(()=>{if(hello&&human)void reload()},[hello,human,reload]);

 const revert=useCallback(async()=>{
  setPreviewing(null);
  const a=activeRef.current;
  if(a)await show(a);else dom.current?.clear();
 },[show]);

 const preview=useCallback(async(c:CompiledTheme,label:string,keep:()=>Promise<ThemeActive|void>)=>{
  await dom.current?.apply(c); // throws if it cannot be shown: nothing has changed then
  setPreviewing({label,keep});
 },[]);

 const keep=useCallback(async()=>{
  const p=previewing;if(!p)return;
  const a=await p.keep();
  setPreviewing(null);
  if(a)await show(a);else await reload();
 },[previewing,show,reload]);

 useEffect(()=>{
  if(!previewing)return;
  const on=(e:KeyboardEvent)=>{if(e.key==='Escape')void revert()};
  addEventListener('keydown',on);
  return()=>removeEventListener('keydown',on);
 },[previewing,revert]);

 const api=useMemo<ThemeApi>(()=>({active,previewing:previewing?{label:previewing.label}:null,error,preview,keep,revert,show,reload,dismissError:()=>setError('')}),[active,previewing,error,preview,keep,revert,show,reload]);
 return <Ctx.Provider value={api}>{children}</Ctx.Provider>;
}

/** The bar shown for as long as a theme is only being previewed. */
export function PreviewBanner(){
 const t=useTheme();
 const [err,setErr]=useState('');
 if(!t.previewing)return null;
 return <div className="preview-banner" role="status" aria-live="polite">
  <span><strong>Previewing {t.previewing.label}.</strong> Nothing is saved. Press Esc to go back.</span>
  <Button tone="primary" onClick={()=>{setErr('');t.keep().catch(e=>setErr(errorText(e)))}}>KEEP THEME</Button>
  <Button onClick={()=>{void t.revert()}}>REVERT</Button>
  {err&&<span role="alert">{err}</span>}
 </div>;
}
