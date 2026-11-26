// Tiimi Markdown, version 1 (B019): the bounded subset an issue's description is written in. This parser turns text
// into a small tree that the window draws with React elements, never with HTML strings, so nothing in a description can
// run, load or restyle anything. What the subset covers:
//
//   # / ## / ### headings · paragraphs (a line break is kept) · **bold** · *italic* or _italic_ · `code`
//   ``` fenced code blocks ``` · - / * / + bullet lists · 1. numbered lists · - [ ] / - [x] checklists
//   (nested up to three deep) · > quotes (up to three deep) · --- rules
//   [text](https://…) and [text](mailto:…) links · [name](attachment:<id>) files · ![alt](attachment:<id>) images
//   TI-123 issue references and bare https:// addresses become links
//
// Anything else is text: raw HTML, a link to javascript: or http:, and an image from the web (shown as its address,
// never loaded). Limits keep a pathological description from slowing the window: at most 100,000 characters,
// 5,000 blocks, and inline nesting four deep; past a limit the rest is shown as plain text.

export const MARKDOWN_VERSION=1;
export const MAX_SOURCE=100_000;
export const MAX_BLOCKS=5000;
const MAX_DEPTH=3,MAX_INLINE_DEPTH=4;

export type Inline=
 {t:'text';v:string}|{t:'code';v:string}|{t:'strong';c:Inline[]}|{t:'em';c:Inline[]}|{t:'br'}|
 {t:'link';kind:'external'|'issue'|'attachment';href:string;c:Inline[]}|
 {t:'image';kind:'attachment'|'remote';src:string;alt:string};
export interface ListItem {checked:boolean|null;c:Inline[];sub:Block[]}
export type Block=
 {t:'p';c:Inline[]}|{t:'h';level:1|2|3;c:Inline[]}|{t:'code';lang:string;v:string}|{t:'quote';c:Block[]}|
 {t:'list';ordered:boolean;start:number;items:ListItem[]}|{t:'hr'}|{t:'raw';v:string};

const ISSUE_REF=/\b([A-Z][A-Z0-9]{1,9}-\d{1,7})\b/;
const ATTACHMENT=/^attachment:([A-Za-z0-9-]{1,64})$/;

/** What a link target is allowed to be, or null when it must stay text. */
export function linkKind(href:string):{kind:'external'|'issue'|'attachment';href:string}|null{
 const h=href.trim();
 const a=ATTACHMENT.exec(h);if(a)return {kind:'attachment',href:a[1]};
 if(/^#\/issues\/[A-Za-z0-9-]{1,64}$/.test(h))return {kind:'issue',href:h.slice('#/issues/'.length)};
 if(ISSUE_REF.test(h)&&new RegExp('^'+ISSUE_REF.source+'$').test(h))return {kind:'issue',href:h};
 try{
  const u=new URL(h);
  if(u.protocol==='https:'&&u.hostname&&!u.username&&!u.password)return {kind:'external',href:u.toString()};
  if(u.protocol==='mailto:'&&u.pathname)return {kind:'external',href:h};
 }catch{/* not a URL */}
 return null;
}

// ---- inline ----
// Matching is done in place (sticky regular expressions at a position, and precomputed positions of closing marks),
// never by copying the rest of the text at each character, so a long paragraph costs about its length, not its square.

const IMG=/!\[([^\]\n]{0,300})\]\(([^)\s]{1,2000})\)/y;
const LNK=/\[([^\]\n]{1,500})\]\(([^)\s]{1,2000})\)/y;
const URL_AT=/https:\/\/[^\s<>()]+[^\s<>().,;:!?'"]/y;
const REF_AT=/[A-Z][A-Z0-9]{1,9}-\d{1,7}(?![\w-])/y;

function at(re:RegExp,src:string,i:number):RegExpExecArray|null{re.lastIndex=i;return re.exec(src)}

/** Positions of a mark in the text, and the first one after a position (binary search). */
function marks(src:string,mark:string):number[]{const out:number[]=[];for(let i=src.indexOf(mark);i>=0;i=src.indexOf(mark,i+1))out.push(i);return out}
function after(list:number[],from:number):number{
 let lo=0,hi=list.length;
 while(lo<hi){const mid=(lo+hi)>>1;if(list[mid]<from)lo=mid+1;else hi=mid}
 return lo<list.length?list[lo]:-1;
}

function inline(src:string,depth=0):Inline[]{
 const out:Inline[]=[];
 let text='';
 const flush=()=>{if(text){out.push({t:'text',v:text});text=''}};
 if(depth>MAX_INLINE_DEPTH)return [{t:'text',v:src}];
 const pos={'`':marks(src,'`'),'*':marks(src,'*'),'_':marks(src,'_'),'**':marks(src,'**'),'__':marks(src,'__')};
 let i=0;
 while(i<src.length){
  const ch=src[i];
  if(ch==='\n'){flush();out.push({t:'br'});i++;continue}
  if(ch==='\\'&&i+1<src.length&&/[\\`*_[\]()#!>+\-.]/.test(src[i+1])){text+=src[i+1];i+=2;continue}
  if(ch==='`'){
   const end=after(pos['`'],i+1);
   if(end>i+1){flush();out.push({t:'code',v:src.slice(i+1,end)});i=end+1;continue}
  }
  if(ch==='!'&&src[i+1]==='['){
   const m=at(IMG,src,i);
   if(m){
    flush();
    const a=ATTACHMENT.exec(m[2]);
    out.push(a?{t:'image',kind:'attachment',src:a[1],alt:m[1]}:{t:'image',kind:'remote',src:m[2],alt:m[1]});
    i+=m[0].length;continue;
   }
  }
  if(ch==='['){
   const m=at(LNK,src,i);
   if(m){
    const k=linkKind(m[2]);
    flush();
    if(k)out.push({t:'link',kind:k.kind,href:k.href,c:inline(m[1],depth+1)});
    else out.push({t:'text',v:m[0]}); // a link Tiimi will not follow is shown as written
    i+=m[0].length;continue;
   }
  }
  if((ch==='*'||ch==='_')&&src[i+1]===ch){
   const end=after(pos[ch==='*'?'**':'__'],i+2);
   if(end>i+2&&src[i+2]!==' '){flush();out.push({t:'strong',c:inline(src.slice(i+2,end),depth+1)});i=end+2;continue}
  }
  if(ch==='*'||ch==='_'){
   const prev=i>0?src[i-1]:' ';
   const end=after(pos[ch],i+1);
   // _ inside a word (snake_case) is not emphasis
   if(end>i+1&&src[i+1]!==' '&&(ch==='*'||!/\w/.test(prev))&&(ch==='*'||!/\w/.test(src[end+1]??' '))){flush();out.push({t:'em',c:inline(src.slice(i+1,end),depth+1)});i=end+1;continue}
  }
  if(ch==='h'&&src.startsWith('https://',i)&&(i===0||/[\s(]/.test(src[i-1]))){
   const m=at(URL_AT,src,i);
   const k=m&&linkKind(m[0]);
   if(m&&k){flush();out.push({t:'link',kind:'external',href:k.href,c:[{t:'text',v:m[0]}]});i+=m[0].length;continue}
  }
  if(ch>='A'&&ch<='Z'&&(i===0||!/[\w-]/.test(src[i-1]))){
   const m=at(REF_AT,src,i);
   if(m){flush();out.push({t:'link',kind:'issue',href:m[0],c:[{t:'text',v:m[0]}]});i+=m[0].length;continue}
  }
  text+=ch;i++;
 }
 flush();
 return out;
}

// ---- blocks ----

const LIST=/^(\s*)([-*+]|\d{1,9}[.)])\s+(\[( |x|X)\]\s+)?(.*)$/;
const FENCE=/^\s{0,3}(```+|~~~+)\s*([\w+-]{0,30})\s*$/;
const HEADING=/^\s{0,3}(#{1,3})\s+(.*?)\s*#*\s*$/;
const RULE=/^\s{0,3}([-*_])(\s*\1){2,}\s*$/;
const QUOTE=/^\s{0,3}>\s?(.*)$/;

function blocks(lines:string[],depth:number,budget:{n:number}):Block[]{
 const out:Block[]=[];
 let i=0;
 const push=(b:Block)=>{budget.n++;out.push(b)};
 while(i<lines.length){
  if(budget.n>=MAX_BLOCKS){push({t:'raw',v:lines.slice(i).join('\n')});break}
  const line=lines[i];
  if(!line.trim()){i++;continue}
  const fence=FENCE.exec(line);
  if(fence){
   const body:string[]=[];let j=i+1;
   while(j<lines.length&&!new RegExp('^\\s{0,3}'+fence[1][0]+'{'+fence[1].length+',}\\s*$').test(lines[j]))body.push(lines[j++]);
   push({t:'code',lang:fence[2],v:body.join('\n')});i=j+1;continue;
  }
  const h=HEADING.exec(line);
  if(h){push({t:'h',level:h[1].length as 1|2|3,c:inline(h[2])});i++;continue}
  if(RULE.test(line)){push({t:'hr'});i++;continue}
  if(QUOTE.test(line)){
   const inner:string[]=[];
   while(i<lines.length&&QUOTE.test(lines[i]))inner.push(QUOTE.exec(lines[i++])![1]);
   if(depth>=MAX_DEPTH)push({t:'p',c:inline(inner.join('\n'))});
   else push({t:'quote',c:blocks(inner,depth+1,budget)});
   continue;
  }
  const li=LIST.exec(line);
  if(li){
   const baseIndent=li[1].length,ordered=/\d/.test(li[2]);
   const list:{t:'list';ordered:boolean;start:number;items:ListItem[]}={t:'list',ordered,start:ordered?parseInt(li[2],10):1,items:[]};
   while(i<lines.length){
    const m=LIST.exec(lines[i]);
    if(!m||m[1].length!==baseIndent||/\d/.test(m[2])!==ordered)break;
    const item:ListItem={checked:m[3]?m[4]!==' ':null,c:inline(m[5]),sub:[]};
    i++;
    // continuation: deeper-indented lines belong to this item (a nested list, or more text)
    const nested:string[]=[];
    const lead=(l:string)=>l.length-l.trimStart().length;
    while(i<lines.length&&lines[i].trim()&&lead(lines[i])>baseIndent){nested.push(lines[i].slice(Math.min(lead(lines[i]),baseIndent+2)));i++}
    if(nested.length){
     if(depth>=MAX_DEPTH)item.c.push({t:'br'},...inline(nested.map(s=>s.trim()).join('\n')));
     else item.sub=blocks(nested,depth+1,budget);
    }
    list.items.push(item);
   }
   push(list);continue;
  }
  const para:string[]=[];
  while(i<lines.length&&lines[i].trim()&&!FENCE.test(lines[i])&&!HEADING.test(lines[i])&&!RULE.test(lines[i])&&!QUOTE.test(lines[i])&&!LIST.exec(lines[i]))para.push(lines[i++].trim());
  push({t:'p',c:inline(para.join('\n'))});
 }
 return out;
}

/** Parses a description. Text past the size bound is shown as written, after the parsed part. */
export function parse(src:string):Block[]{
 const text=src.replace(/\r\n?/g,'\n');
 const head=text.slice(0,MAX_SOURCE);
 const out=blocks(head.split('\n'),0,{n:0});
 if(text.length>MAX_SOURCE)out.push({t:'raw',v:text.slice(MAX_SOURCE)});
 return out;
}

/** The description as plain text: what it says without the marks. */
export function plainText(src:string):string{
 const inl=(c:Inline[]):string=>c.map(x=>x.t==='text'||x.t==='code'?x.v:x.t==='br'?'\n':x.t==='image'?(x.alt||'image'):'c' in x?inl(x.c):'').join('');
 const blk=(b:Block[],indent=''):string[]=>b.flatMap(x=>{
  switch(x.t){
   case 'p':case 'h':return [indent+inl(x.c)];
   case 'code':case 'raw':return [x.v];
   case 'hr':return [];
   case 'quote':return blk(x.c,indent);
   case 'list':return x.items.flatMap((it,n)=>[indent+(x.ordered?`${x.start+n}. `:'- ')+(it.checked===null?'':it.checked?'[x] ':'[ ] ')+inl(it.c),...blk(it.sub,indent+'  ')]);
  }
 });
 return blk(parse(src)).join('\n');
}

/** Attachment IDs a description refers to, in order, once each. */
export function attachmentRefs(src:string):string[]{
 const seen=new Set<string>();
 for(const m of src.matchAll(/\(attachment:([A-Za-z0-9-]{1,64})\)/g))seen.add(m[1]);
 return [...seen];
}

// ---- editing ----

export interface Edit {value:string;start:number;end:number}

/** Wraps the selection in marks (or inserts the marks with the cursor between them). */
export function wrap(e:Edit,before:string,after=before,placeholder=''):Edit{
 const sel=e.value.slice(e.start,e.end)||placeholder;
 const value=e.value.slice(0,e.start)+before+sel+after+e.value.slice(e.end);
 return {value,start:e.start+before.length,end:e.start+before.length+sel.length};
}

/** Puts a prefix at the start of every selected line (a list, a checklist, a quote, a heading). */
export function prefixLines(e:Edit,prefix:string|((n:number)=>string)):Edit{
 const lineStart=e.value.lastIndexOf('\n',e.start-1)+1;
 const lineEnd=e.value.indexOf('\n',e.end);const stop=lineEnd<0?e.value.length:lineEnd;
 const lines=e.value.slice(lineStart,stop).split('\n').map((l,n)=>(typeof prefix==='string'?prefix:prefix(n))+l);
 const replaced=lines.join('\n');
 const value=e.value.slice(0,lineStart)+replaced+e.value.slice(stop);
 return {value,start:lineStart,end:lineStart+replaced.length};
}

/** Inserts text at the cursor, on its own line when it is a block. */
export function insertAt(e:Edit,text:string):Edit{
 const value=e.value.slice(0,e.start)+text+e.value.slice(e.end);
 const at=e.start+text.length;
 return {value,start:at,end:at};
}

/** The Markdown reference to an attached file: an image is shown, anything else is a link. */
export const attachmentMarkdown=(a:{id:string;name:string;mime:string})=>a.mime.startsWith('image/')?`![${a.name.replace(/[[\]]/g,'')}](attachment:${a.id})`:`[${a.name.replace(/[[\]]/g,'')}](attachment:${a.id})`;
