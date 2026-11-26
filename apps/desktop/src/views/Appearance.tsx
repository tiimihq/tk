import {useEffect,useRef,useState} from 'react';
import type {Hello,ThemeActive,ThemeItem,ThemeList,ThemeReport,TiimiClient} from '../../../../packages/client';
import {errorText} from '../../../../packages/ui/format';
import {findingLine,MAX_PACKAGE_BYTES,splitFindings,themeKindLabel,toBase64} from '../../../../packages/ui/theme';
import {Badge,Button,Notice,Page,Props,Sheet} from '../ui';
import {useTheme} from '../theme';

const id=()=>crypto.randomUUID();

function readBytes(file:File):Promise<Uint8Array>{
 if(typeof file.arrayBuffer==='function')return file.arrayBuffer().then(b=>new Uint8Array(b));
 return new Promise((resolve,reject)=>{const r=new FileReader();r.onload=()=>resolve(new Uint8Array(r.result as ArrayBuffer));r.onerror=()=>reject(r.error);r.readAsArrayBuffer(file)});
}

export function originLine(t:{origin:string;verified:boolean}):string{
 return t.origin==='builtin'?'Built in':t.verified?'Verified':'Locally supplied · not verified by anyone';
}

export function ReportView({r}:{r:ThemeReport}){
 const {errors,warnings}=splitFindings(r.findings);
 return <div>
  {r.summary&&<Props items={[['NAME',`${r.summary.name} ${r.summary.version}`],['ID',<span className="mono">{r.summary.id}</span>],['LOOKS',themeKindLabel(r.summary.appearance)],['LICENSE',r.summary.license],['AUTHOR',r.summary.author||'not stated'],['SIZE',`${r.summary.bytes.toLocaleString()} bytes`],['SHA-256',<span className="mono">{r.summary.digest.slice(0,16)}…</span>]]}/>}
  {r.ok?<Notice kind="status">Valid. Tiimi would accept this package{warnings.length?` (${warnings.length} ${warnings.length===1?'warning':'warnings'})`:''}.</Notice>
   :r.incompatible?<Notice kind="alert">This version of Tiimi cannot use this package, though nothing else is wrong with it: {errors.map(findingLine).join(' ')}</Notice>
   :<Notice kind="alert">Tiimi would refuse this package.</Notice>}
  {errors.length>0&&!r.incompatible&&<ul className="bullets">{errors.map((f,i)=><li key={i}><strong>Error.</strong> {findingLine(f)}</li>)}</ul>}
  {warnings.length>0&&<ul className="bullets">{warnings.map((f,i)=><li key={i}><strong>Warning.</strong> {findingLine(f)}</li>)}</ul>}
  {r.contrast.length>0&&<details className="sheet"><summary>Readability ({r.contrast.filter(c=>!c.pass).length} below the target)</summary>
   <table className="plain-table"><thead><tr><th>Text</th><th>On</th><th>Ratio</th><th>Needs</th><th>Result</th></tr></thead><tbody>
    {r.contrast.map(c=><tr key={c.text+c.on}><td>{c.text}</td><td>{c.on}</td><td>{c.ratio.toFixed(2)}:1</td><td>{c.min}:1</td><td>{c.pass?'Passes':c.required?'Fails (required)':'Below target (advice)'}</td></tr>)}
   </tbody></table></details>}
 </div>;
}

/** The fonts the app bundles, the role each plays and its licence file (shipped in public/licenses). */
export const BUILTIN_FONTS=[{name:'Caveat',role:'headings and the wordmark',file:'Caveat-OFL.txt'},{name:'DM Sans',role:'body text',file:'DM-Sans-OFL.txt'},{name:'Space Mono',role:'labels, identifiers and numbers',file:'Space-Mono-OFL.txt'}] as const;

/** One bundled font and its licence, read from the app's own files when opened. Nothing leaves the app. */
export function FontLicence({font}:{font:typeof BUILTIN_FONTS[number]}){
 const [text,setText]=useState<string|null>(null),[failed,setFailed]=useState(false);
 return <details className="how" onToggle={e=>{if((e.target as HTMLDetailsElement).open&&text==null)fetch(`./licenses/${font.file}`).then(r=>r.ok?r.text():Promise.reject()).then(setText).catch(()=>setFailed(true))}}>
  <summary><strong>{font.name}</strong> · {font.role} · SIL Open Font License 1.1</summary>
  {failed?<p className="muted">The licence file could not be read ({font.file}).</p>:text==null?<p className="muted">Reading…</p>:<pre className="licence">{text}</pre>}
 </details>;
}

export function Appearance({client,hello,tick,onChanged}:{client:TiimiClient;hello?:Hello;tick:number;onChanged:()=>void}){
 const t=useTheme();
 const [list,setList]=useState<ThemeList|null>(null),[error,setError]=useState(''),[notice,setNotice]=useState(''),[busy,setBusy]=useState(false);
 const [imp,setImp]=useState<{name:string;archive:string;report:ThemeReport}|null>(null),[removing,setRemoving]=useState('');
 const file=useRef<HTMLInputElement>(null);
 const canManage=hello?.actor.kind==='human';
 const load=()=>client.themes().then(l=>{setList(l);return l});
 useEffect(()=>{if(!hello||!canManage)return;let alive=true;client.themes().then(l=>{if(alive){setList(l);setError('')}}).catch(e=>{if(alive)setError(errorText(e))});return()=>{alive=false}},[client,hello,canManage,tick]);
 async function act(fn:()=>Promise<unknown>,done?:string){setBusy(true);setError('');setNotice('');try{await fn();if(done)setNotice(done);await load();onChanged()}catch(e){setError(errorText(e))}finally{setBusy(false)}}

 const label=(i:{name:string;version:string})=>`${i.name} ${i.version}`;
 async function previewInstalled(i:ThemeItem){
  await act(async()=>{
   const c=await client.compiledTheme({id:i.id,version:i.version});
   await t.preview(c,label(i),()=>client.activateTheme({operationId:id(),id:i.id,version:i.version}));
  });
 }
 async function use(i:{id:string;version:string;name:string}){
  await act(async()=>{const a:ThemeActive=await client.activateTheme({operationId:id(),id:i.id,version:i.version});await t.show(a);},`Now using ${label(i)}.`);
 }
 async function chooseFile(f:File|undefined){
  if(!f)return;
  setError('');setNotice('');setImp(null);
  if(f.size>MAX_PACKAGE_BYTES){setError(`That file is ${f.size.toLocaleString()} bytes; a theme package is at most ${MAX_PACKAGE_BYTES.toLocaleString()}.`);return}
  setBusy(true);
  try{const archive=toBase64(await readBytes(f));const report=await client.inspectTheme({archive});setImp({name:f.name,archive,report})}
  catch(e){setError(errorText(e))}finally{setBusy(false)}
 }
 async function install(use?:boolean){
  if(!imp)return;
  const {archive,report}=imp;
  await act(async()=>{
   const it=await client.installTheme({operationId:id(),archive});
   if(use){const a=await client.activateTheme({operationId:id(),id:it.id,version:it.version});await t.show(a)}
   setImp(null);if(file.current)file.current.value='';
  },use?`Installed and now using ${report.summary?.name??'the theme'}.`:`Installed ${report.summary?.name??'the theme'}. It is not in use yet.`);
 }
 async function previewImport(){
  if(!imp?.report.compiled||!imp.report.summary)return;
  const {archive,report}=imp,s=report.summary!;
  await act(async()=>{
   await t.preview(report.compiled!,label(s),async()=>{
    const it=await client.installTheme({operationId:id(),archive});
    const a=await client.activateTheme({operationId:id(),id:it.id,version:it.version});
    setImp(null);return a;
   });
  });
 }
 if(!canManage)return <Page eyebrow="SETTINGS / APPEARANCE" title="How Tiimi looks."><Notice>Only a person can change appearance.</Notice></Page>;
 const current=list?.items.find(i=>i.active),prev=list?.previous?list.items.find(i=>i.id===list.previous!.id&&i.version===list.previous!.version):undefined;
 return <Page eyebrow="SETTINGS / APPEARANCE" title="How Tiimi looks." lede="A theme changes colours and fonts, and nothing else. It cannot run code, reach the network, or change what Tiimi does.">
  {error&&<Notice kind="alert">{error}</Notice>}
  {notice&&<Notice kind="status">{notice}</Notice>}
  {t.error&&<Notice kind="alert">{t.error} <Button disabled={busy} onClick={()=>act(async()=>{await t.show(await client.resetTheme({operationId:id()}))},'Back to the built-in Notebook.')}>USE THE BUILT-IN NOTEBOOK</Button></Notice>}
  <Sheet label="Current theme">
   <div className="top"><h2>{current?label(current):'Notebook 1.0.0'}</h2>{current&&<Badge tone={current.origin==='builtin'?'sage':'note'}>{originLine(current)}</Badge>}</div>
   <p className="muted">{current?.description||'The default look.'}</p>
   <div className="actions">
    {prev&&<Button disabled={busy} onClick={()=>use(prev)}>GO BACK TO {prev.name.toUpperCase()}</Button>}
    {current&&current.origin!=='builtin'&&<Button disabled={busy} onClick={()=>act(async()=>{await t.show(await client.resetTheme({operationId:id()}))},'Back to the built-in Notebook.')}>USE THE BUILT-IN NOTEBOOK</Button>}
   </div>
  </Sheet>
  <div className="section-title">Installed themes</div>
  {!list?<p className="muted">Loading…</p>:<div>{list.items.map(i=><div key={i.id+i.version} className={`theme-row${i.active?' current':''}`} role="group" aria-label={label(i)}>
   <div className="grow">
    <h3>{label(i)}</h3>
    <div className="actions-inline"><Badge>{themeKindLabel(i.appearance)}</Badge><Badge tone={i.origin==='builtin'?'sage':'note'}>{originLine(i)}</Badge>{i.active&&<Badge tone="blue">In use</Badge>}</div>
    {i.description&&<p className="muted">{i.description}</p>}
    <p className="muted">{i.author||'No author stated'} · {i.license}{i.homepage?<> · <span className="mono">{i.homepage}</span></>:null}</p>
   </div>
   <div className="actions-inline">
    {!i.active&&<Button disabled={busy} onClick={()=>previewInstalled(i)}>PREVIEW</Button>}
    {!i.active&&<Button tone="primary" disabled={busy} onClick={()=>use(i)}>USE</Button>}
    {i.origin==='local'&&(removing===i.id
     ?<><span className="muted">{i.active?'In use: Tiimi switches to the built-in Notebook first.':'Removes every installed version.'}</span><Button tone="danger" disabled={busy} onClick={()=>{setRemoving('');void act(async()=>{await t.show(await client.removeTheme({operationId:id(),id:i.id}))},`Removed ${i.name}.`)}}>CONFIRM REMOVE</Button><Button onClick={()=>setRemoving('')}>CANCEL</Button></>
     :<Button disabled={busy} onClick={()=>setRemoving(i.id)}>REMOVE…</Button>)}
   </div>
  </div>)}</div>}
  <div className="section-title">Import a theme</div>
  <Sheet label="Import a theme">
   <p className="muted">Choose a <span className="mono">.tiimi-theme</span> file. Tiimi checks it first and shows what it found; nothing is installed until you say so, and it is never run. A theme you import is locally supplied: nobody has verified it.</p>
   <label>Theme package<input ref={file} type="file" accept=".tiimi-theme,.zip" disabled={busy} onChange={e=>void chooseFile(e.target.files?.[0])}/></label>
   {imp&&<><h3>{imp.name}</h3><ReportView r={imp.report}/>
    <div className="actions">
     <Button disabled={busy||!imp.report.compiled} title={imp.report.compiled?undefined:'Only a valid package can be previewed'} onClick={()=>previewImport()}>PREVIEW</Button>
     <Button tone="primary" disabled={busy||!imp.report.ok} title={imp.report.ok?undefined:'Tiimi would refuse this package'} onClick={()=>install(false)}>INSTALL</Button>
     <Button disabled={busy||!imp.report.ok} onClick={()=>install(true)}>INSTALL AND USE</Button>
     <Button onClick={()=>{setImp(null);if(file.current)file.current.value=''}}>DISCARD</Button>
    </div></>}
  </Sheet>
  <div className="section-title">Fonts and licences</div>
  <Sheet label="Fonts and licences">
   <p className="muted">The built-in fonts are part of the app, so Tiimi never fetches a font. Each is under the SIL Open Font License 1.1.</p>
   {BUILTIN_FONTS.map(f=><FontLicence key={f.name} font={f}/>)}
  </Sheet>
 </Page>;
}
