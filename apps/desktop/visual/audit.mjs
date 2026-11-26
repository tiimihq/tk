// Checks run inside the page for each visual fixture (B022). Each function is serialized and evaluated by run.mjs, so
// it must be self-contained. They return plain data; run.mjs decides what fails.

/** Layout, references, headings, contrast and target size for what is on screen now. */
export function auditPage(){
 const out={overflowX:0,clipped:[],duplicateIds:[],brokenRefs:[],h1:0,contrast:[],smallTargets:[],images:[]};
 const visible=el=>{
  if(el.closest('[aria-hidden="true"],[hidden],[inert]'))return false;
  const r=el.getBoundingClientRect();if(r.width<1||r.height<1)return false;
  for(let e=el;e&&e!==document.documentElement;e=e.parentElement){const s=getComputedStyle(e);if(s.visibility==='hidden'||s.display==='none'||Number(s.opacity)===0)return false}
  return true;
 };
 const describe=el=>{
  const bits=[el.tagName.toLowerCase()];
  if(el.id)bits.push('#'+el.id);
  const cls=[...el.classList].slice(0,2).join('.');if(cls)bits.push('.'+cls);
  const name=(el.getAttribute('aria-label')||el.textContent||el.getAttribute('placeholder')||'').trim().replace(/\s+/g,' ').slice(0,50);
  return bits.join('')+(name?` “${name}”`:'');
 };
 // Sideways scrolling of the whole page (WCAG reflow at 320 CSS px; here, 640 px at 200%).
 out.overflowX=Math.max(0,document.documentElement.scrollWidth-document.documentElement.clientWidth);
 // Duplicate ids and ARIA or label references that point nowhere.
 const ids=new Map();for(const el of document.querySelectorAll('[id]'))ids.set(el.id,(ids.get(el.id)||0)+1);
 for(const [id,n] of ids)if(n>1)out.duplicateIds.push(id);
 for(const attr of ['aria-labelledby','aria-describedby','aria-controls','aria-activedescendant','aria-owns','for']){
  for(const el of document.querySelectorAll(`[${attr}]`)){
   for(const ref of el.getAttribute(attr).split(/\s+/).filter(Boolean))if(!document.getElementById(ref))out.brokenRefs.push(`${describe(el)} ${attr}=${ref}`);
  }
 }
 out.h1=[...document.querySelectorAll('h1')].filter(visible).length;
 // With a modal dialog open the page behind is inert; the dialog must be named instead.
 const dlg=document.querySelector('[role=dialog][aria-modal="true"]');
 out.dialog=dlg?(dlg.getAttribute('aria-label')||(dlg.getAttribute('aria-labelledby')&&document.getElementById(dlg.getAttribute('aria-labelledby'))?.textContent)||'').trim():null;
 for(const img of document.querySelectorAll('img'))if(visible(img)&&!img.hasAttribute('alt'))out.images.push(describe(img));
 // Text that is cut off by its own box, rather than wrapped or ellipsized on purpose.
 for(const el of document.querySelectorAll('body *')){
  if(!visible(el))continue;
  const s=getComputedStyle(el);
  if((s.overflowX==='hidden'||s.overflowX==='clip')&&s.textOverflow!=='ellipsis'&&el.scrollWidth>el.clientWidth+2&&el.textContent.trim()&&!el.matches('.sr-only,.route-announcer'))out.clipped.push(describe(el));
 }
 // Catch adjacent controls drawing on top of one another in the issue composer.
 const buttons=[...document.querySelectorAll('.issue-composer button')].filter(visible);
 for(const [i,button] of buttons.entries()){
  const a=button.getBoundingClientRect();
  for(const other of buttons.slice(i+1)){
   const b=other.getBoundingClientRect();
   if(Math.min(a.right,b.right)-Math.max(a.left,b.left)>1 && Math.min(a.bottom,b.bottom)-Math.max(a.top,b.top)>1)
    out.clipped.push(describe(button)+' overlaps '+describe(other));
  }
 }
 // Contrast of every visible run of text against what is actually behind it.
 const parse=c=>{
  let m=c.match(/^rgba?\(([\d.]+),\s*([\d.]+),\s*([\d.]+)(?:,\s*([\d.]+))?\)$/);
  if(m)return [Number(m[1]),Number(m[2]),Number(m[3]),m[4]===undefined?1:Number(m[4])];
  m=c.match(/^color\(srgb ([\d.]+) ([\d.]+) ([\d.]+)(?: \/ ([\d.]+))?\)$/);
  if(m)return [Number(m[1])*255,Number(m[2])*255,Number(m[3])*255,m[4]===undefined?1:Number(m[4])];
  return null;
 };
 const over=(top,under)=>{const a=top[3];return [top[0]*a+under[0]*(1-a),top[1]*a+under[1]*(1-a),top[2]*a+under[2]*(1-a),1]};
 const backdrop=el=>{
  const layers=[];
  for(let e=el;e;e=e.parentElement){
   const s=getComputedStyle(e);
   if(s.backgroundImage&&s.backgroundImage!=='none'&&!s.backgroundImage.startsWith('linear-gradient'))return null; // a texture: not judged
   const c=parse(s.backgroundColor);if(c&&c[3]>0){layers.push(c);if(c[3]>=1)break}
  }
  let base=parse(getComputedStyle(document.documentElement).backgroundColor)||[255,255,255,1];
  if(base[3]<1)base=over(base,[255,255,255,1]);
  for(let i=layers.length-1;i>=0;i--)base=over(layers[i],base);
  return base;
 };
 const lum=([r,g,b])=>{const f=v=>{v/=255;return v<=0.03928?v/12.92:((v+0.055)/1.055)**2.4};return 0.2126*f(r)+0.7152*f(g)+0.0722*f(b)};
 const ratio=(a,b)=>{const x=lum(a),y=lum(b);return (Math.max(x,y)+0.05)/(Math.min(x,y)+0.05)};
 const seen=new Set();
 const judge=el=>{
  if(seen.has(el)||!visible(el)||el.closest('.sr-only,.route-announcer'))return;
  seen.add(el);
  if(el.matches(':disabled')||el.closest('[aria-disabled="true"],fieldset:disabled'))return; // WCAG exempts inactive controls
  const s=getComputedStyle(el),fg=parse(s.color),bg=backdrop(el);
  if(!fg||!bg)return;
  const size=parseFloat(s.fontSize),bold=Number(s.fontWeight)>=700,large=size>=24||(size>=18.66&&bold);
  // Opacity on the element or its ancestors fades text into what is behind it.
  let alpha=fg[3];for(let e=el;e;e=e.parentElement)alpha*=Number(getComputedStyle(e).opacity);
  const r=ratio(over([fg[0],fg[1],fg[2],alpha],bg),bg),need=large?3:4.5;
  if(r<need-0.005)out.contrast.push(`${describe(el)}: ${r.toFixed(2)} < ${need}`);
 };
 const walker=document.createTreeWalker(document.body,NodeFilter.SHOW_TEXT);
 for(let n=walker.nextNode();n;n=walker.nextNode())if(n.nodeValue.trim()&&n.parentElement)judge(n.parentElement);
 for(const el of document.querySelectorAll('input:not([type=checkbox]):not([type=radio]):not([type=file]):not([type=hidden]),textarea,select'))if(el.value)judge(el);
 // Pointer targets under 24 × 24 CSS px (WCAG 2.5.8), except links inside running text.
 for(const el of document.querySelectorAll('button,a[href],input:not([type=hidden]),select,textarea,[role=button],[role=tab],[role=option],[role=checkbox]')){
  if(!visible(el)||el.matches(':disabled'))continue;
  // A checkbox or radio is also pressed through its label, so the label is the target.
  const label=el.matches('input[type=checkbox],input[type=radio]')?el.closest('label'):null;
  const r=(label??el).getBoundingClientRect();
  if(r.width>=24&&r.height>=24)continue;
  if(el.matches('a,.link-button')&&getComputedStyle(el).display==='inline')continue;
  out.smallTargets.push(`${describe(el)} ${Math.round(r.width)}×${Math.round(r.height)}`);
 }
 return out;
}

/** Everything a person can reach with Tab, in DOM order (positive tabindex is reported separately by the run). */
export function tabbables(){
 const sel='a[href],button,input:not([type=hidden]),select,textarea,summary,[tabindex],[contenteditable="true"]';
 const visible=el=>{
  if(el.closest('[hidden],[inert]'))return false;
  // The contents of a closed <details>, other than its summary, are not shown.
  const shut=el.closest('details:not([open])');if(shut&&!el.closest('summary')?.parentElement?.isSameNode(shut))return false;
  const r=el.getBoundingClientRect();if(r.width<1&&r.height<1)return false;
  for(let e=el;e;e=e.parentElement){const s=getComputedStyle(e);if(s.visibility==='hidden'||s.display==='none')return false}
  return true;
 };
 const dialog=document.querySelector('[role=dialog][aria-modal="true"]');
 // Chrome also stops on a box that scrolls and holds nothing focusable itself, so a keyboard can scroll it.
 const focusable=el=>el.matches(sel)&&!el.matches(':disabled')&&el.tabIndex>=0;
 const scroller=el=>{const st=getComputedStyle(el);return /(auto|scroll)/.test(st.overflowX+st.overflowY)&&(el.scrollWidth>el.clientWidth||el.scrollHeight>el.clientHeight)&&![...el.querySelectorAll(sel)].some(focusable)};
 return [...document.querySelectorAll('body *')].filter(el=>(focusable(el)||(!el.matches(sel)&&scroller(el)))&&visible(el)&&(!dialog||dialog.contains(el))).map((el,i)=>{el.dataset.visualTab=String(i);const name=(el.getAttribute('aria-label')||el.textContent||el.getAttribute('placeholder')||el.name||'').trim().replace(/\s+/g,' ').slice(0,50);return `${el.tagName.toLowerCase()}${name?` “${name}”`:''}`});
}

/** What has focus after a Tab press, and whether a person can see it. */
export function focusState(){
 const el=document.activeElement;
 if(!el||el===document.body)return {tab:null};
 const s=getComputedStyle(el),r=el.getBoundingClientRect();
 const ring=(s.outlineStyle!=='none'&&parseFloat(s.outlineWidth)>0)||(s.boxShadow&&s.boxShadow!=='none');
 const cx=Math.min(Math.max(r.left+r.width/2,0),innerWidth-1),cy=Math.min(Math.max(r.top+r.height/2,0),innerHeight-1);
 const top=document.elementFromPoint(cx,cy);
 const inView=r.bottom>0&&r.right>0&&r.top<innerHeight&&r.left<innerWidth;
 const name=(el.getAttribute('aria-label')||el.textContent||el.getAttribute('placeholder')||el.name||'').trim().replace(/\s+/g,' ').slice(0,50);
 return {dateInput:el.matches('input[type=date]'),tab:el.dataset.visualTab??null,what:`${el.tagName.toLowerCase()}${name?` “${name}”`:''}`,ring,inView,covered:!!top&&top!==el&&!el.contains(top)&&!top.contains(el)};
}
