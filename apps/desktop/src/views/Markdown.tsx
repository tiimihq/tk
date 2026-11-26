import {useEffect,useRef,useState,type ClipboardEvent,type DragEvent,type KeyboardEvent,type ReactNode} from 'react';
import type {Attachment,TiimiClient} from '../../../../packages/client';
import {hrefFor} from '../../../../packages/ui/format';
import {attachmentMarkdown,insertAt,parse,prefixLines,wrap,type Block,type Edit,type Inline} from '../../../../packages/ui/markdown';
import {errorText} from '../../../../packages/ui/format';

/** Reads a file as base64 for attachments.add. */
export function fileBase64(f:File):Promise<string>{
 return new Promise((resolve,reject)=>{const r=new FileReader();r.onload=()=>{const s=String(r.result);resolve(s.slice(s.indexOf(',')+1))};r.onerror=()=>reject(r.error);r.readAsDataURL(f)});
}

/** An attached image, fetched from the workspace (never from the web) and shown only if it is a raster image. */
export function AttachmentImage({client,id,alt,known}:{client:TiimiClient;id:string;alt:string;known?:Attachment}){
 const [src,setSrc]=useState(''),[problem,setProblem]=useState('');
 useEffect(()=>{let alive=true;setSrc('');setProblem('');
  client.attachment(id).then(a=>{if(!alive)return;if(!/^image\/(png|jpeg|gif|webp)$/.test(a.mime)){setProblem(`${a.name} is not an image`);return}setSrc(`data:${a.mime};base64,${a.data}`)}).catch(e=>{if(alive)setProblem(errorText(e))});
  return()=>{alive=false}},[client,id]);
 if(problem)return <span className="attachment-missing" role="note">[{alt||known?.name||'image'}: {problem}]</span>;
 if(!src)return <span className="muted">[loading {alt||known?.name||'image'}…]</span>;
 return <img className="md-image" src={src} alt={alt||known?.name||'Attached image'}/>;
}

/** Saves an attached file through a download link built from its bytes; nothing leaves the app. */
export async function downloadAttachment(client:TiimiClient,id:string){
 const a=await client.attachment(id);
 const link=document.createElement('a');
 link.href=`data:${a.mime};base64,${a.data}`;link.download=a.name;link.rel='noopener';
 document.body.appendChild(link);link.click();link.remove();
}

function Inlines({c,client,attachments}:{c:Inline[];client:TiimiClient;attachments:Attachment[]}):ReactNode{
 return c.map((x,i)=>{
  switch(x.t){
   case 'text':return <span key={i}>{x.v}</span>;
   case 'code':return <code key={i}>{x.v}</code>;
   case 'br':return <br key={i}/>;
   case 'strong':return <strong key={i}><Inlines c={x.c} client={client} attachments={attachments}/></strong>;
   case 'em':return <em key={i}><Inlines c={x.c} client={client} attachments={attachments}/></em>;
   case 'image':
    if(x.kind==='remote')return <span key={i} className="remote-image" role="note" title="Images from the web are not loaded">[image not loaded: {x.alt?`${x.alt}, `:''}{x.src}]</span>;
    return <AttachmentImage key={i} client={client} id={x.src} alt={x.alt} known={attachments.find(a=>a.id===x.src)}/>;
   case 'link':{
    const inner=<Inlines c={x.c} client={client} attachments={attachments}/>;
    if(x.kind==='issue')return <a key={i} href={hrefFor({name:'issues',id:x.href})}>{inner}</a>;
    if(x.kind==='attachment'){
     const known=attachments.find(a=>a.id===x.href);
     return <button key={i} type="button" className="link-button" title={known?`Download ${known.name}`:'Download the attached file'} onClick={()=>void downloadAttachment(client,x.href)}>{inner}{known?'':' (not on this issue)'}</button>;
    }
    // A web or mail link opens outside the app, never inside the window.
    return <a key={i} href={x.href} title={x.href} onClick={e=>{e.preventDefault();void client.openExternal(x.href)}}>{inner}</a>;
   }
  }
 });
}

function Blocks({b,client,attachments}:{b:Block[];client:TiimiClient;attachments:Attachment[]}):ReactNode{
 return b.map((x,i)=>{
  switch(x.t){
   case 'p':return <p key={i}><Inlines c={x.c} client={client} attachments={attachments}/></p>;
   case 'h':{const H=(['h3','h4','h5'] as const)[x.level-1];return <H key={i}><Inlines c={x.c} client={client} attachments={attachments}/></H>}
   case 'code':return <pre key={i} className="md-code"><code data-lang={x.lang||undefined}>{x.v}</code></pre>;
   case 'raw':return <pre key={i} className="md-raw">{x.v}</pre>;
   case 'hr':return <hr key={i}/>;
   case 'quote':return <blockquote key={i}><Blocks b={x.c} client={client} attachments={attachments}/></blockquote>;
   case 'list':{
    const items=x.items.map((it,n)=><li key={n} className={it.checked===null?undefined:'task'}>
     {it.checked!==null&&<input type="checkbox" checked={it.checked} disabled aria-label={it.checked?'Done':'Not done'}/>}
     <Inlines c={it.c} client={client} attachments={attachments}/>{it.sub.length>0&&<Blocks b={it.sub} client={client} attachments={attachments}/>}</li>);
    return x.ordered?<ol key={i} start={x.start}>{items}</ol>:<ul key={i}>{items}</ul>;
   }
  }
 });
}

/** A description as written: Tiimi Markdown drawn as elements, nothing loaded from the web, nothing run. */
export function MarkdownView({source,client,attachments=[],empty='Nothing written yet.'}:{source:string;client:TiimiClient;attachments?:Attachment[];empty?:string}){
 if(!source.trim())return <p className="muted">{empty}</p>;
 return <div className="markdown"><Blocks b={parse(source)} client={client} attachments={attachments}/></div>;
}

const TOOLS:{label:string;key?:string;title:string;apply:(e:Edit)=>Edit}[]=[
 {label:'B',key:'b',title:'Bold (⌘B)',apply:e=>wrap(e,'**','**','bold')},
 {label:'I',key:'i',title:'Italic (⌘I)',apply:e=>wrap(e,'*','*','italic')},
 {label:'Code',key:'e',title:'Code (⌘E)',apply:e=>wrap(e,'`','`','code')},
 {label:'Link',key:'k',title:'Link (⌘K)',apply:e=>wrap(e,'[','](https://)','link text')},
 {label:'Heading',title:'Heading',apply:e=>prefixLines(e,'## ')},
 {label:'• List',title:'Bulleted list',apply:e=>prefixLines(e,'- ')},
 {label:'1. List',title:'Numbered list',apply:e=>prefixLines(e,n=>`${n+1}. `)},
 {label:'☐ Checklist',title:'Checklist',apply:e=>prefixLines(e,'- [ ] ')},
 {label:'Quote',title:'Quote',apply:e=>prefixLines(e,'> ')},
 {label:'Code block',title:'Code block',apply:e=>wrap(e,'\n```\n','\n```\n','code')},
];

/**
 * The description editor: Markdown in a plain text box (what is stored is what is typed), with a toolbar and shortcuts
 * that write the marks, a preview drawn exactly as the issue will show it, and files attached by button, paste or drop.
 */
export function MarkdownEditor({value,onChange,client,issueId,attachments,onAttached,label='Description',disabled=false,rows=8,compactToolbar=false}:{value:string;onChange:(v:string)=>void;client:TiimiClient;issueId?:string;attachments:Attachment[];onAttached?:(a:Attachment)=>void;label?:string;disabled?:boolean;rows?:number;compactToolbar?:boolean}){
 const [showTools,setShowTools]=useState(false);
 const [mode,setMode]=useState<'write'|'preview'>('write'),[busy,setBusy]=useState(''),[problem,setProblem]=useState('');
 const box=useRef<HTMLTextAreaElement>(null),file=useRef<HTMLInputElement>(null),pending=useRef<{start:number;end:number}|null>(null);
 useEffect(()=>{const p=pending.current,b=box.current;if(p&&b){b.focus();b.setSelectionRange(p.start,p.end);pending.current=null}});
 const edit=():Edit=>({value,start:box.current?.selectionStart??value.length,end:box.current?.selectionEnd??value.length});
 const apply=(f:(e:Edit)=>Edit)=>{const r=f(edit());onChange(r.value);pending.current={start:r.start,end:r.end}};
 async function attach(files:File[]){
  if(!issueId||!files.length)return;
  setProblem('');
  for(const f of files){
   setBusy(f.name);
   try{
    const a=await client.addAttachment({operationId:crypto.randomUUID(),issueId,name:f.name,data:await fileBase64(f)});
    onAttached?.(a);
    const at=edit(),before=at.value.slice(0,at.start),sep=before&&!before.endsWith('\n')?'\n':'';
    apply(e=>insertAt(e,sep+attachmentMarkdown(a)+'\n'));
   }catch(e){setProblem(`${f.name}: ${errorText(e)}`)}
  }
  setBusy('');if(file.current)file.current.value='';
 }
 function keys(e:KeyboardEvent<HTMLTextAreaElement>){
  if(!(e.metaKey||e.ctrlKey)||e.altKey)return;
  const t=TOOLS.find(x=>x.key===e.key.toLowerCase());
  if(t){e.preventDefault();apply(t.apply)}
 }
 const paste=(e:ClipboardEvent<HTMLTextAreaElement>)=>{const fs=[...e.clipboardData.files];if(fs.length&&issueId){e.preventDefault();void attach(fs)}};
 const drop=(e:DragEvent<HTMLTextAreaElement>)=>{const fs=[...e.dataTransfer.files];if(fs.length&&issueId){e.preventDefault();void attach(fs)}};
 return <div className="md-editor">
  <div className="md-bar" role="toolbar" aria-label={`${label} formatting`}>
   <div className="seg" role="group" aria-label={`${label} view`}><button type="button" aria-pressed={mode==='write'} onClick={()=>setMode('write')}>Write</button><button type="button" aria-pressed={mode==='preview'} onClick={()=>setMode('preview')}>Preview</button></div>
   {compactToolbar&&mode==='write'&&!disabled&&<button type="button" className="md-tool" aria-expanded={showTools} onClick={()=>setShowTools(v=>!v)}>Formatting</button>}
   {mode==='write'&&!disabled&&(!compactToolbar||showTools)&&<div className="md-tools">{TOOLS.map(t=><button key={t.label} type="button" className="md-tool" title={t.title} aria-label={t.title} onClick={()=>apply(t.apply)}>{t.label}</button>)}</div>}
   {mode==='write'&&!disabled&&issueId&&<><button type="button" className="md-tool" aria-busy={!!busy||undefined} disabled={!!busy} onClick={()=>file.current?.click()}>{busy?`Attaching ${busy}…`:'Attach file'}</button>
    <input ref={file} type="file" hidden multiple aria-label="Choose files to attach" onChange={e=>void attach([...(e.target.files??[])])}/></>}
  </div>
  {problem&&<p className="field-problem" role="alert">{problem}</p>}
  {mode==='write'
   ?<textarea ref={box} aria-label={label} rows={rows} maxLength={100000} value={value} disabled={disabled} onChange={e=>onChange(e.target.value)} onKeyDown={keys} onPaste={paste} onDrop={drop}
     placeholder={issueId?"Write in Markdown. Paste or drop a file to attach it.":"Describe the work in Markdown…"}/>
   :<div className="md-preview" aria-label={`${label} preview`}><MarkdownView source={value} client={client} attachments={attachments}/></div>}
 </div>;
}
