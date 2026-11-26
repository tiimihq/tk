import {afterEach,describe,expect,it,vi} from 'vitest';
import {cleanup,fireEvent,render,screen,waitFor,within} from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import {useState} from 'react';
import {MarkdownEditor,MarkdownView} from './views/Markdown';
import {Inspector} from './views/Inspector';
import {Issues} from './views/Issues';
import {fakeClient,human,issue,person} from './testkit';
import {attachmentMarkdown,attachmentRefs,insertAt,linkKind,MAX_BLOCKS,MAX_SOURCE,parse,plainText,prefixLines,wrap,type Block} from '../../../packages/ui/markdown';
import type {Attachment,Draft,Issue} from '../../../packages/client';

afterEach(()=>cleanup());

const file=(o:Partial<Attachment>={}):Attachment=>({id:'att-1',issueId:'i1',name:'shot.png',mime:'image/png',size:2048,sha256:'ab'.repeat(32),addedBy:'p1',addedAt:'2027-01-15T08:00:00.000000000Z',detachedAt:null,detachedBy:null,...o});
const PNG='iVBORw0KGgo=';

describe('Tiimi Markdown',()=>{
 it('reads the blocks it knows',()=>{
  const b=parse('# Title\n\nSome **bold** and *it* and `code`.\nNext line\n\n- one\n  - nested\n- two\n\n3. third\n4. fourth\n\n- [ ] todo\n- [x] done\n\n> quoted\n> > deeper\n\n---\n\n```ts\nconst x=1;\n```');
  expect(b.map(x=>x.t)).toEqual(['h','p','list','list','list','quote','hr','code']);
  const p=b[1] as Extract<Block,{t:'p'}>;
  expect(p.c.map(x=>x.t)).toEqual(['text','strong','text','em','text','code','text','br','text']);
  const list=b[2] as Extract<Block,{t:'list'}>;
  expect(list.items.length).toBe(2);expect(list.items[0].sub[0].t).toBe('list');
  const ordered=b[3] as Extract<Block,{t:'list'}>;expect(ordered.ordered).toBe(true);expect(ordered.start).toBe(3);
  const tasks=b[4] as Extract<Block,{t:'list'}>;expect(tasks.items.map(i=>i.checked)).toEqual([false,true]);
  const quote=b[5] as Extract<Block,{t:'quote'}>;expect(quote.c[1].t).toBe('quote');
  expect(b[7]).toEqual({t:'code',lang:'ts',v:'const x=1;'});
 });
 it('keeps snake_case, escapes and an unclosed fence as text',()=>{
  const p=parse('call do_this_now and \\*not bold\\*')[0] as Extract<Block,{t:'p'}>;
  expect(p.c).toEqual([{t:'text',v:'call do_this_now and *not bold*'}]);
  expect(parse('```\nnever closed\nstill code')[0]).toEqual({t:'code',lang:'',v:'never closed\nstill code'});
  expect((parse('a_b c_ d')[0] as Extract<Block,{t:'p'}>).c).toEqual([{t:'text',v:'a_b c_ d'}]); // _ inside a word is never emphasis
  const q=parse('> > > > > five deep')[0];
  const depth=(b:Block):number=>b.t==='quote'?1+depth(b.c[0]):0;
  expect(depth(q)).toBe(3); // quotes nest three deep; deeper is text
 });
 it('follows only links it trusts, and shows any other as written',()=>{
  expect(linkKind('https://example.com/a')).toEqual({kind:'external',href:'https://example.com/a'});
  expect(linkKind('mailto:a@example.com')?.kind).toBe('external');
  expect(linkKind('attachment:att-1')).toEqual({kind:'attachment',href:'att-1'});
  expect(linkKind('TI-12')).toEqual({kind:'issue',href:'TI-12'});
  expect(linkKind('#/issues/TI-12')).toEqual({kind:'issue',href:'TI-12'});
  for(const bad of ['javascript:alert(1)','http://example.com','file:///etc/passwd','https://user:pw@example.com','data:text/html,x','//example.com','attachment:../x'])expect(linkKind(bad)).toBeNull();
  const p=parse('[bad](javascript:alert(1)) [ok](https://example.com) see TI-12, not aTI-12 or TI-12a, and https://example.com/path.')[0] as Extract<Block,{t:'p'}>;
  const links=p.c.filter(x=>x.t==='link');
  expect(links.map(l=>l.t==='link'&&l.href)).toEqual(['https://example.com/','TI-12','https://example.com/path']);
  expect(p.c.map(x=>x.t==='text'?x.v:'').join('')).toContain('[bad](javascript:alert(1))');
 });
 it('tells an attached image from one on the web',()=>{
  const p=parse('![shot](attachment:att-1) ![tracker](https://evil.example/pixel.png)')[0] as Extract<Block,{t:'p'}>;
  expect(p.c.filter(x=>x.t==='image')).toEqual([{t:'image',kind:'attachment',src:'att-1',alt:'shot'},{t:'image',kind:'remote',src:'https://evil.example/pixel.png',alt:'tracker'}]);
 });
 it('stays bounded on hostile input',()=>{
  const huge='a'.repeat(MAX_SOURCE)+'TAIL';
  const b=parse(huge);
  expect(b.at(-1)).toEqual({t:'raw',v:'TAIL'});
  const many=Array.from({length:MAX_BLOCKS+10},(_,n)=>`p${n}`).join('\n\n');
  const mb=parse(many);
  expect(mb.length).toBe(MAX_BLOCKS+1);expect(mb.at(-1)!.t).toBe('raw');
  const deep='**'.repeat(50)+'x'+'**'.repeat(50);
  expect(()=>parse(deep)).not.toThrow();
  const nest=Array.from({length:10},(_,n)=>' '.repeat(n*2)+'- level '+n).join('\n');
  expect(()=>parse(nest)).not.toThrow();
  const quotes='>'.repeat(20)+' deep';
  expect(()=>parse(quotes)).not.toThrow();
 });
 it('gives agents the text without the marks, and the files it refers to',()=>{
  expect(plainText('# Title\n\n**Bold** and [a link](https://x.example).\n\n- [x] done\n- [ ] todo\n\n![shot](attachment:a1)')).toBe('Title\nBold and a link.\n- [x] done\n- [ ] todo\nshot');
  expect(attachmentRefs('![a](attachment:a1) and [b](attachment:b2) and again (attachment:a1)')).toEqual(['a1','b2']);
  expect(attachmentRefs('the word attachment:zz in a sentence')).toEqual([]);
 });
 it('writes the marks around a selection, at line starts, and at the cursor',()=>{
  expect(wrap({value:'make this bold',start:5,end:9},'**')).toEqual({value:'make **this** bold',start:7,end:11});
  expect(wrap({value:'',start:0,end:0},'*','*','italic')).toEqual({value:'*italic*',start:1,end:7});
  expect(prefixLines({value:'a\nb\nc',start:2,end:5},'- ').value).toBe('a\n- b\n- c');
  expect(prefixLines({value:'x\ny',start:0,end:3},n=>`${n+1}. `).value).toBe('1. x\n2. y');
  expect(insertAt({value:'ab',start:1,end:1},'X')).toEqual({value:'aXb',start:2,end:2});
  expect(attachmentMarkdown(file())).toBe('![shot.png](attachment:att-1)');
  expect(attachmentMarkdown(file({name:'log [1].txt',mime:'text/plain'}))).toBe('[log 1.txt](attachment:att-1)');
 });
});

describe('a description on screen',()=>{
 it('never turns written HTML into elements, and never loads an image from the web',()=>{
  const {container}=render(<MarkdownView client={fakeClient()} source={'<img src=x onerror="alert(1)"> <script>alert(2)</script>\n\n![tracker](https://evil.example/pixel.png)\n\n<b>bold?</b>'}/>);
  expect(container.querySelector('img')).toBeNull();
  expect(container.querySelector('script')).toBeNull();
  expect(container.querySelector('b')).toBeNull();
  expect(container).toHaveTextContent('<img src=x onerror="alert(1)">');
  expect(screen.getByRole('note')).toHaveTextContent('image not loaded: tracker, https://evil.example/pixel.png');
 });
 it('shows an attached image from the workspace, and says when a file is not an image',async()=>{
  const attachment=vi.fn(async(id:string)=>id==='att-1'?{...file(),data:PNG}:{...file({id,name:'notes.txt',mime:'text/plain'}),data:'aGk='});
  const {container}=render(<MarkdownView client={fakeClient({attachment})} source={'![shot](attachment:att-1)\n\n![x](attachment:att-2)'} attachments={[file()]}/>);
  await waitFor(()=>expect(container.querySelector('img')).not.toBeNull());
  expect(container.querySelector('img')).toHaveAttribute('src',`data:image/png;base64,${PNG}`);
  expect(container.querySelector('img')).toHaveAttribute('alt','shot');
  expect(await screen.findByText(/notes.txt is not an image/)).toBeInTheDocument();
 });
 it('opens web links outside the app, links issues inside it, and downloads attached files',async()=>{
  const u=userEvent.setup();
  const openExternal=vi.fn(async()=>({}));
  const attachment=vi.fn(async()=>({...file({mime:'text/plain',name:'run.log'}),data:'aGk='}));
  render(<MarkdownView client={fakeClient({openExternal,attachment})} source={'[docs](https://example.com/docs) TI-12 [the log](attachment:att-1)'} attachments={[file({name:'run.log',mime:'text/plain'})]}/>);
  const docs=screen.getByRole('link',{name:'docs'});
  const clicked=fireEvent.click(docs);
  expect(clicked).toBe(false); // the window does not navigate
  expect(openExternal).toHaveBeenCalledWith('https://example.com/docs');
  expect(screen.getByRole('link',{name:'TI-12'})).toHaveAttribute('href','#/issues/TI-12');
  await u.click(screen.getByRole('button',{name:'the log'}));
  await waitFor(()=>expect(attachment).toHaveBeenCalledWith('att-1'));
 });
 it('draws a checklist that cannot be ticked from the reading view',()=>{
  render(<MarkdownView client={fakeClient()} source={'- [x] done\n- [ ] todo'}/>);
  const boxes=screen.getAllByRole('checkbox');
  expect(boxes.map(b=>(b as HTMLInputElement).checked)).toEqual([true,false]);
  expect(boxes.every(b=>(b as HTMLInputElement).disabled)).toBe(true);
 });
});

function Editor(p:{client:ReturnType<typeof fakeClient>;issueId?:string;onAttached?:(a:Attachment)=>void}){
 const [v,setV]=useState('make this bold');
 return <><MarkdownEditor value={v} onChange={setV} client={p.client} issueId={p.issueId} attachments={[]} onAttached={p.onAttached}/><output data-testid="value">{v}</output></>;
}

describe('the editor',()=>{
 it('writes marks from the toolbar and from shortcuts, and previews exactly what is stored',async()=>{
  const u=userEvent.setup();
  render(<Editor client={fakeClient()}/>);
  const box=screen.getByRole('textbox',{name:'Description'}) as HTMLTextAreaElement;
  box.setSelectionRange(5,9);
  await u.click(screen.getByRole('button',{name:'Bold (⌘B)'}));
  expect(screen.getByTestId('value')).toHaveTextContent('make **this** bold');
  box.setSelectionRange(0,4);
  expect(fireEvent.keyDown(box,{key:'i',metaKey:true})).toBe(false); // the shortcut is the editor's, not the window's
  expect(screen.getByTestId('value')).toHaveTextContent('*make* **this** bold');
  await u.click(screen.getByRole('button',{name:'Checklist'}));
  expect(screen.getByTestId('value')).toHaveTextContent('- [ ] *make* **this** bold');
  await u.click(screen.getByRole('button',{name:'Preview'}));
  const preview=screen.getByLabelText('Description preview');
  expect(within(preview).getByRole('checkbox')).toBeInTheDocument();
  expect(within(preview).getByText('this').closest('strong')).not.toBeNull();
  expect(screen.queryByRole('button',{name:'Bold (⌘B)'})).toBeNull();
 });
 it('attaches a chosen file and writes its reference; a refused file says why and adds nothing',async()=>{
  const u=userEvent.setup();
  const onAttached=vi.fn();
  const addAttachment=vi.fn(async(i:{name:string;data:string})=>{if(i.name==='page.html')throw Object.assign(new Error('unsupported_attachment: HTML, XML and SVG files are not accepted'),{code:'unsupported_attachment'});return file({name:i.name})});
  render(<Editor client={fakeClient({addAttachment})} issueId="i1" onAttached={onAttached}/>);
  const input=screen.getByLabelText('Choose files to attach') as HTMLInputElement;
  await u.upload(input,new File([new Uint8Array([137,80,78,71])],'shot.png',{type:'image/png'}));
  await waitFor(()=>expect(onAttached).toHaveBeenCalled());
  expect(addAttachment.mock.calls[0][0]).toMatchObject({issueId:'i1',name:'shot.png',data:'iVBORw=='});
  expect(screen.getByTestId('value').textContent).toContain('![shot.png](attachment:att-1)');
  await u.upload(input,new File(['<html></html>'],'page.html',{type:'text/html'}));
  expect(await screen.findByRole('alert')).toHaveTextContent('page.html: HTML, XML and SVG files are not accepted');
  expect(screen.getByTestId('value').textContent).not.toContain('page.html');
 });
 it('attaches a pasted file, and offers no attaching before an issue exists',async()=>{
  const addAttachment=vi.fn(async()=>file());
  const {unmount}=render(<Editor client={fakeClient({addAttachment})} issueId="i1"/>);
  const box=screen.getByRole('textbox',{name:'Description'});
  fireEvent.paste(box,{clipboardData:{files:[new File([new Uint8Array([1])],'shot.png',{type:'image/png'})]}});
  await waitFor(()=>expect(addAttachment).toHaveBeenCalled());
  unmount();
  render(<Editor client={fakeClient({addAttachment})}/>);
  expect(screen.queryByRole('button',{name:'Attach file'})).toBeNull();
 });
});

const team=[person()];
function openIssue(o:{issue?:Issue;client?:Record<string,unknown>}={}){
 const base=o.issue??issue({status:'draft',executorId:null,ownerId:'p1',acceptance:[],revision:'3',description:'Old words'});
 const update=vi.fn(async(i:{description?:string})=>({...base,...i,revision:'4'}) as Issue);
 const client=fakeClient({get:async()=>base,claims:async()=>[],attempts:async()=>[],update,...o.client});
 render(<Inspector client={client} issue={base} team={team} tick={0} canEdit onSaved={()=>{}} onClose={()=>{}}/>);
 return {client,update,base};
}

describe('autosave and recovery',()=>{
 it('keeps an edit as a draft while typing, says it is kept, and removes it once saved',async()=>{
  const u=userEvent.setup();
  const putDraft=vi.fn(async(i:{key:string;baseRevision:string;data:Record<string,unknown>})=>({...i,updatedAt:'2027-01-15T08:00:00.000Z'}));
  const discardDraft=vi.fn(async()=>({discarded:true}));
  const {update}=openIssue({client:{putDraft,discardDraft}});
  await u.type(screen.getByRole('textbox',{name:'Description'}),' and new ones');
  await waitFor(()=>expect(putDraft).toHaveBeenCalled(),{timeout:3000});
  const sent=putDraft.mock.calls.at(-1)![0] as {key:string;baseRevision:string;data:{base:{description:string};draft:{description:string}}};
  expect(sent.key).toBe('i1');expect(sent.baseRevision).toBe('3');
  expect(sent.data.base.description).toBe('Old words');expect(sent.data.draft.description).toBe('Old words and new ones');
  expect(await screen.findByTestId('keep')).toHaveTextContent('Draft kept at');
  expect(screen.getByTestId('keep')).toHaveTextContent('Not saved to the issue yet');
  await u.click(screen.getByRole('button',{name:'SAVE CHANGES'}));
  await waitFor(()=>expect(update).toHaveBeenCalled());
  await waitFor(()=>expect(discardDraft).toHaveBeenCalledWith('i1'));
 });
 it('never says a draft was kept when it was not, and a failed save is not reported as saved',async()=>{
  const u=userEvent.setup();
  const putDraft=vi.fn(async()=>{throw Object.assign(new Error('service_unavailable: The local service is unavailable'),{code:'service_unavailable'})});
  const update=vi.fn(async()=>{throw Object.assign(new Error('service_unavailable: The local service is unavailable'),{code:'service_unavailable'})});
  openIssue({client:{putDraft,update}});
  await u.type(screen.getByRole('textbox',{name:'Description'}),'!');
  expect(await screen.findByTestId('keep',{},{timeout:3000})).toHaveTextContent('Could not keep a draft: The local service is unavailable. Your changes are still here, but not kept or saved.');
  await u.click(screen.getByRole('button',{name:'SAVE CHANGES'}));
  expect(await screen.findByRole('alert')).toHaveTextContent('Not saved: The local service is unavailable Your changes are still here.');
  expect(screen.queryByText('Saved.')).toBeNull();
  expect(screen.getByRole('textbox',{name:'Description'})).toHaveValue('Old words!');
 });
 it('offers back a kept edit, never applying it unasked',async()=>{
  const u=userEvent.setup();
  const kept:Draft={key:'i1',baseRevision:'3',updatedAt:'2027-01-15T07:00:00.000Z',data:{base:{description:'Old words'},draft:{description:'Words from before the crash'}}};
  openIssue({client:{draft:async()=>kept}});
  const offer=await screen.findByText(/You have unsaved changes to this issue from/);
  expect(screen.getByRole('textbox',{name:'Description'})).toHaveValue('Old words');
  await u.click(within(offer).getByRole('button',{name:'RESTORE THEM'}));
  expect(screen.getByRole('textbox',{name:'Description'})).toHaveValue('Words from before the crash');
  expect(screen.getByText('Your kept changes are back. Review them, then save.')).toBeInTheDocument();
  expect(screen.getByRole('button',{name:'SAVE CHANGES'})).toBeEnabled();
 });
 it('merges a kept edit onto a newer revision, keeping what the person typed and flagging what both changed',async()=>{
  const u=userEvent.setup();
  const now=issue({status:'draft',executorId:null,ownerId:'p1',acceptance:[],revision:'5',description:'Someone else rewrote it',title:'Renamed elsewhere'});
  const kept:Draft={key:'i1',baseRevision:'3',updatedAt:'2027-01-15T07:00:00.000Z',data:{base:{description:'Old words',title:'Persist drafts'},draft:{description:'My rewrite',title:'Persist drafts'}}};
  openIssue({issue:now,client:{draft:async()=>kept}});
  const offer=await screen.findByText(/the issue has changed since: revision 3 then, 5 now/);
  await u.click(within(offer).getByRole('button',{name:'RESTORE THEM'}));
  expect(screen.getByRole('textbox',{name:'Description'})).toHaveValue('My rewrite');
  expect(screen.getByLabelText(/^Title/)).toHaveValue('Renamed elsewhere'); // untouched by the person: the newer value
  expect(screen.getByText(/Description was also changed/)).toBeInTheDocument();
  expect(screen.getByText(/Changed elsewhere to “Someone else rewrote it”/)).toBeInTheDocument();
 });
 it('drops a kept edit when asked, and quietly when it matches the issue already',async()=>{
  const u=userEvent.setup();
  const discardDraft=vi.fn(async()=>({discarded:true}));
  openIssue({client:{draft:async()=>({key:'i1',baseRevision:'3',updatedAt:'2027-01-15T07:00:00.000Z',data:{base:{},draft:{description:'Something'}}}),discardDraft}});
  await u.click(await screen.findByRole('button',{name:'DISCARD THEM'}));
  await waitFor(()=>expect(discardDraft).toHaveBeenCalledWith('i1'));
  expect(screen.queryByText(/You have unsaved changes/)).toBeNull();
  cleanup();
  const discard2=vi.fn(async()=>({discarded:true}));
  openIssue({client:{draft:async()=>({key:'i1',baseRevision:'3',updatedAt:'',data:{base:{},draft:{description:'Old words'}}}),discardDraft:discard2}});
  await waitFor(()=>expect(discard2).toHaveBeenCalledWith('i1'));
  expect(screen.queryByText(/You have unsaved changes/)).toBeNull();
 });
});

describe('autosave timing',()=>{
 it('keeps once after typing pauses, removes the kept draft when the edit is undone, and keeps nothing while an old draft is offered',async()=>{
  const u=userEvent.setup();
  const putDraft=vi.fn(async(i:{key:string;baseRevision:string;data:Record<string,unknown>})=>({...i,updatedAt:'2027-01-15T08:00:00.000Z'}));
  const discardDraft=vi.fn(async()=>({discarded:true}));
  openIssue({client:{putDraft,discardDraft}});
  const box=screen.getByRole('textbox',{name:'Description'});
  await u.type(box,' typed quickly');
  await waitFor(()=>expect(putDraft).toHaveBeenCalled(),{timeout:3000});
  expect(putDraft.mock.calls.length).toBeLessThanOrEqual(2); // not once per key
  await u.clear(box);await u.type(box,'Old words');
  await waitFor(()=>expect(discardDraft).toHaveBeenCalledWith('i1'),{timeout:3000});
  cleanup();
  const put2=vi.fn(async(i:{key:string;baseRevision:string;data:Record<string,unknown>})=>({...i,updatedAt:''}));
  openIssue({client:{putDraft:put2,draft:async()=>({key:'i1',baseRevision:'3',updatedAt:'2027-01-15T07:00:00.000Z',data:{base:{},draft:{description:'Kept earlier'}}})}});
  await screen.findByRole('button',{name:'RESTORE THEM'});
  await u.type(screen.getByRole('textbox',{name:'Description'}),' x');
  await new Promise(r=>setTimeout(r,1300));
  expect(put2).not.toHaveBeenCalled(); // the earlier draft is not overwritten before the person decides
 });
});

describe('files on an issue',()=>{
 it('lists files with their checksum, inserts a reference, and detaches only after saying the file is kept',async()=>{
  const u=userEvent.setup();
  const detachAttachment=vi.fn(async()=>file({detachedAt:'x'}));
  openIssue({client:{attachments:async()=>[file(),file({id:'att-2',name:'run.log',mime:'text/plain',size:200})],detachAttachment}});
  const row=await screen.findByRole('group',{name:'run.log'});
  expect(row).toHaveTextContent('text/plain · 200 B · added by Maya');
  expect(within(row).getByTitle(`SHA-256 ${'ab'.repeat(32)}`)).toHaveTextContent('abababab');
  await u.click(within(screen.getByRole('group',{name:'shot.png'})).getByRole('button',{name:'INSERT'}));
  expect((screen.getByRole('textbox',{name:'Description'}) as HTMLTextAreaElement).value).toBe('Old words\n![shot.png](attachment:att-1)\n');
  await u.click(within(row).getByRole('button',{name:'DETACH…'}));
  expect(screen.getByText(/It leaves this issue but is kept/)).toBeInTheDocument();
  expect(detachAttachment).not.toHaveBeenCalled();
  await u.type(screen.getByLabelText('Why (optional)'),'wrong file');
  await u.click(screen.getByRole('button',{name:'DETACH'}));
  await waitFor(()=>expect(detachAttachment).toHaveBeenCalledWith(expect.objectContaining({id:'att-2',reason:'wrong file'})));
 });
});

describe('a new issue',()=>{
 it('is kept as it is typed, and offered back the next time',async()=>{
  const u=userEvent.setup();
  const putDraft=vi.fn(async(i:{key:string;baseRevision:string;data:Record<string,unknown>})=>({...i,updatedAt:'2027-01-15T08:00:00.000Z'}));
  const client=fakeClient({search:async()=>({issues:[],hasMore:false,coverage:'local-workspace'}),putDraft,draft:async()=>null});
  const {unmount}=render(<Issues client={client} hello={human} tick={0} onOpen={()=>{}} onChanged={()=>{}}/>);
  await u.click(await screen.findByRole('button',{name:'+ NEW ISSUE'}));
  await u.type(screen.getByLabelText('Title'),'Half a thought');
  await waitFor(()=>expect(putDraft).toHaveBeenCalledWith(expect.objectContaining({key:'new',data:expect.objectContaining({title:'Half a thought'})})),{timeout:3000});
  unmount();
  const kept:Draft={key:'new',baseRevision:'0',updatedAt:'2027-01-15T08:00:00.000Z',data:{title:'Half a thought',description:'More',templateId:''}};
  render(<Issues client={fakeClient({search:async()=>({issues:[],hasMore:false,coverage:'local-workspace'}),draft:async()=>kept})} hello={human} tick={0} onOpen={()=>{}} onChanged={()=>{}}/>);
  await u.click(await screen.findByRole('button',{name:'+ NEW ISSUE'}));
  await u.click(await screen.findByRole('button',{name:'RESTORE IT'}));
  expect(screen.getByLabelText('Title')).toHaveValue('Half a thought');
  expect(screen.getByRole('textbox',{name:'Context'})).toHaveValue('More');
 });
});
