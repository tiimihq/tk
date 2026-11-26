#!/usr/bin/env node
// Visual and accessibility regression fixtures (B022).
//
//   node visual/run.mjs              build the fixtures, run every case, compare with visual/baseline
//   node visual/run.mjs --update     the same, then write the screenshots as the new baselines (after looking at them)
//   node visual/run.mjs --only 200   run the cases whose name contains "200"
//
// It drives this Mac's Google Chrome through the DevTools protocol with no extra packages: the real App over scripted
// workspaces (visual.html), at 1280 × 800 and at 200% (640 × 400 CSS px at 2×), in Notebook and in a dark theme. For each
// case it checks the accessibility tree for unnamed controls, presses Tab through the page (every control reached, focus
// visible, not covered), measures text contrast, sideways overflow, clipped text, duplicate ids, broken ARIA references
// and target sizes, fails on any console error or any request that leaves the fixture server, and compares a screenshot
// with the approved baseline. Results go to dist/visual (report.json, and each mismatch's screenshot and diff).
import {spawn,execFileSync} from 'node:child_process';
import fs from 'node:fs';
import http from 'node:http';
import os from 'node:os';
import path from 'node:path';
import {fileURLToPath} from 'node:url';
import {CASES} from './cases.mjs';
import {auditPage,focusState,tabbables} from './audit.mjs';
import {decode,diff,encode} from './png.mjs';

const here=path.dirname(fileURLToPath(import.meta.url)),app=path.resolve(here,'..'),repo=path.resolve(app,'../..');
const args=process.argv.slice(2),update=args.includes('--update'),only=args.includes('--only')?args[args.indexOf('--only')+1]:'';
const baselineDir=path.join(here,'baseline'),outDir=path.join(repo,'dist/visual');
const CHROME=process.env.CHROME??'/Applications/Google Chrome.app/Contents/MacOS/Google Chrome';
// Pixels may differ by antialiasing noise only: measured at up to 14 isolated pixels on rounded edges at 2×. A shift of
// more than 2 in any channel counts, and more than 24 such pixels per CSS pixel area (24 × scale², so 96 at 2×) is a
// change a person must look at. A real change moves thousands.
const PIXEL_TOLERANCE=2,MAX_CHANGED_PIXELS=24;
// At 2× Chrome alternates between two antialiasings of rounded corners, shifting up to 16 points (measured over repeat
// runs). There only shifts above 16 count; colour changes are caught by the same screen's 1× case, which stays at 2.
const ZOOM_PIXEL_TOLERANCE=16;

const work=fs.mkdtempSync(path.join(os.tmpdir(),'tiimi-visual-'));
const site=path.join(work,'site');
fs.rmSync(outDir,{recursive:true,force:true});fs.mkdirSync(outDir,{recursive:true});

console.log('Building the fixtures…');
execFileSync(path.join(app,'node_modules/.bin/vite'),['build','--config','vite.visual.config.ts','--outDir',site,'--logLevel','warn'],{cwd:app,stdio:'inherit',env:{...process.env,NODE_ENV:'development'}});

// A static server on loopback; nothing else may be fetched.
const TYPES={'.html':'text/html','.js':'text/javascript','.css':'text/css','.woff2':'font/woff2','.woff':'font/woff','.png':'image/png','.svg':'image/svg+xml','.json':'application/json'};
const server=http.createServer((req,res)=>{
 const file=path.join(site,decodeURIComponent(new URL(req.url,'http://x').pathname));
 if(!file.startsWith(site)||!fs.existsSync(file)||fs.statSync(file).isDirectory()){res.writeHead(404).end();return}
 res.writeHead(200,{'content-type':TYPES[path.extname(file)]??'application/octet-stream'});fs.createReadStream(file).pipe(res);
});
await new Promise(r=>server.listen(0,'127.0.0.1',r));
const origin=`http://127.0.0.1:${server.address().port}`;

// Chrome with a throwaway profile and its background services off, so a run never calls out.
const profile=path.join(work,'profile');
const chrome=spawn(CHROME,['--headless=new','--remote-debugging-port=0',`--user-data-dir=${profile}`,'--no-first-run','--no-default-browser-check',
 '--disable-background-networking','--disable-component-update','--disable-sync','--disable-default-apps','--disable-extensions','--disable-domain-reliability',
 '--disable-client-side-phishing-detection','--no-pings','--hide-scrollbars','--force-color-profile=srgb','--font-render-hinting=none','--mute-audio','about:blank'],{stdio:'ignore'});
let port='',wsPath='';
for(let i=0;i<200&&!port;i++){
 const f=path.join(profile,'DevToolsActivePort');
 if(fs.existsSync(f)){const [p,w]=fs.readFileSync(f,'utf8').split('\n');if(w){port=p;wsPath=w}}
 if(!port)await new Promise(r=>setTimeout(r,50));
}
if(!port)throw new Error('Chrome did not start');

class CDP{
 constructor(url){this.ws=new WebSocket(url);this.id=0;this.calls=new Map();this.handlers=[];
  this.ws.onmessage=m=>{const msg=JSON.parse(m.data);
   if(msg.id){const c=this.calls.get(msg.id);if(!c)return;this.calls.delete(msg.id);msg.error?c.reject(new Error(`${c.method}: ${msg.error.message}`)):c.resolve(msg.result)}
   else for(const h of this.handlers)h(msg)}}
 open(){return new Promise((r,j)=>{this.ws.onopen=r;this.ws.onerror=j})}
 // Every call has a time limit, so a page that stops answering fails its case by name instead of hanging the run.
 send(method,params={},sessionId,ms=30000){const id=++this.id;this.ws.send(JSON.stringify({id,method,params,sessionId}));return new Promise((resolve,reject)=>{
  const t=setTimeout(()=>{this.calls.delete(id);reject(new Error(`${method} did not answer within ${ms/1000} s`))},ms);
  this.calls.set(id,{resolve:v=>{clearTimeout(t);resolve(v)},reject:e=>{clearTimeout(t);reject(e)},method});
 })}
 on(h){this.handlers.push(h)}
}
const cdp=new CDP(`ws://127.0.0.1:${port}${wsPath}`);await cdp.open();
const version=(await cdp.send('Browser.getVersion')).product;
let s='',targetId='',events=[];
const send=(m,p)=>cdp.send(m,p,s);
cdp.on(msg=>{
 if(msg.sessionId!==s)return;
 events.push(msg);
 // Every request is held and only the fixture server's are let through; anything else is failed before it leaves.
 if(msg.method!=='Fetch.requestPaused')return;
 const u=msg.params.request.url;
 if(u.startsWith(origin+'/'))send('Fetch.continueRequest',{requestId:msg.params.requestId}).catch(()=>{});
 else send('Fetch.failRequest',{requestId:msg.params.requestId,errorReason:'BlockedByClient'}).catch(()=>{});
});
/** A fresh tab: at the start, and after a page stops answering. */
async function openTab(){
 if(targetId)await cdp.send('Target.closeTarget',{targetId}).catch(()=>{});
 ({targetId}=await cdp.send('Target.createTarget',{url:'about:blank'}));
 ({sessionId:s}=await cdp.send('Target.attachToTarget',{targetId,flatten:true}));
 for(const d of ['Page','Runtime','Network','Accessibility','DOM'])await send(`${d}.enable`);
 await send('Fetch.enable',{patterns:[{urlPattern:'*'}]});
 // The page always behaves as focused: headless window focus varies, and it changes how native controls are drawn
 // and whether key presses reach the page.
 await send('Emulation.setFocusEmulationEnabled',{enabled:true});
 await send('Emulation.setTimezoneOverride',{timezoneId:'UTC'});
 await send('Emulation.setLocaleOverride',{locale:'en-US'});
 await send('Emulation.setEmulatedMedia',{features:[{name:'prefers-reduced-motion',value:'reduce'},{name:'prefers-color-scheme',value:'light'}]}); // never the Mac's appearance at the time
}
await openTab();

const evaluate=async(expr)=>{const r=await send('Runtime.evaluate',{expression:expr,returnByValue:true,awaitPromise:true});if(r.exceptionDetails)throw new Error(r.exceptionDetails.exception?.description??r.exceptionDetails.text);return r.result.value};
const call=(fn,...a)=>evaluate(`(${fn.toString()})(${a.map(x=>JSON.stringify(x)).join(',')})`);
const sleep=ms=>new Promise(r=>setTimeout(r,ms));
async function settle(){for(let i=0;i<300;i++){if(await evaluate('!!(window.__visual&&window.__visual.settled(300))'))return;await sleep(50)}throw new Error('the screen did not settle within 15 s')}
const KEYS={Tab:{code:'Tab',vk:9},Enter:{code:'Enter',vk:13,text:'\r'},Escape:{code:'Escape',vk:27},'?':{code:'Slash',vk:191,text:'?'},k:{code:'KeyK',vk:75,text:'k'}};
async function press(key,{meta=false,shift=false}={}){
 const k=KEYS[key],modifiers=(meta?4:0)|(shift?8:0),text=meta?undefined:k.text;
 await send('Input.dispatchKeyEvent',{type:'keyDown',key,code:k.code,windowsVirtualKeyCode:k.vk,modifiers,text,unmodifiedText:text});
 await send('Input.dispatchKeyEvent',{type:'keyUp',key,code:k.code,windowsVirtualKeyCode:k.vk,modifiers});
}
const NAMED=new Set(['button','link','textbox','searchbox','combobox','checkbox','radio','tab','menuitem','option','slider','spinbutton','switch','listbox','image','img']);

const results=[];
const cases=CASES.filter(c=>!only||c.name.includes(only));
for(const c of cases){
 const r={name:c.name,errors:[],warnings:[]};results.push(r);
 events=[];
 try{
  await send('Emulation.setDeviceMetricsOverride',{width:c.width,height:c.height,deviceScaleFactor:c.scale,mobile:false});
  const url=`${origin}/visual.html?scenario=${c.scenario}&theme=${c.theme}${c.view?`&view=${c.view}`:''}${c.hash}`;
  await send('Page.navigate',{url:'about:blank'});
  await send('Page.navigate',{url});
  await settle();
  await evaluate(`(()=>{const st=document.createElement('style');st.textContent='*,*::before,*::after{transition:none!important;animation:none!important;caret-color:transparent!important}';document.head.append(st)})()`);
  for(const step of c.steps??[]){
   if(step.click){
    const clickVisible=`(()=>{const b=[...document.querySelectorAll('button,a,summary,input')].find(e=>e.getClientRects().length && !e.disabled && (e.textContent.trim()===${JSON.stringify(step.click)}||e.getAttribute('aria-label')===${JSON.stringify(step.click)}));if(!b)return null;b.scrollIntoView({block:'nearest',behavior:'instant'});const r=b.getBoundingClientRect(),x=r.x+r.width/2,y=r.y+r.height/2;return b.contains(document.elementFromPoint(x,y))?{x,y}:null})()`;
    let point=null;
    for(let attempt=0;attempt<30&&!point;attempt++){
     point=await evaluate(clickVisible);
     if(!point)await sleep(100);
    }
    if(!point)throw new Error(`no “${step.click}” to click`);
    for(const type of ['mousePressed','mouseReleased'])
     await send('Input.dispatchMouseEvent',{type,...point,button:'left',clickCount:1});

   }
   else if(step.type)await send('Input.insertText',{text:step.type});
   else await press(step.key,step);
   await sleep(120);await settle();
  }
  await sleep(150);

  // What the steps should have opened must be on screen; it may take a moment on a busy machine, never a second try.
  if(c.expectVisible){
   let seen=false;
   for(let n=0;n<30&&!seen;n++){seen=await evaluate(`[...document.querySelectorAll(${JSON.stringify(c.expectVisible)})].some(e=>e.getClientRects().length)`);if(!seen)await sleep(100)}
   if(!seen)throw new Error(`expected visible ${c.expectVisible}`);
  }

  // The pointer leaves the page, so no hover from a clicked step is in the picture.
  await send('Input.dispatchMouseEvent',{type:'mouseMoved',x:0,y:0});
  // Screenshots first, before Tab moves focus around: the top of the page, and the region the screen is about.
  const compare=async(file)=>{
   const shot=Buffer.from((await send('Page.captureScreenshot',{format:'png',fromSurface:true})).data,'base64');
   const base=path.join(baselineDir,file+'.png');
   if(update){fs.mkdirSync(baselineDir,{recursive:true});fs.writeFileSync(base,shot);return}
   if(!fs.existsSync(base)){r.errors.push(`no baseline for ${file} (run with --update and look at the result)`);return}
   const d=diff(decode(shot),decode(fs.readFileSync(base)),c.scale>1?ZOOM_PIXEL_TOLERANCE:PIXEL_TOLERANCE);
   if(d.pixels!==0&&d.pixels>MAX_CHANGED_PIXELS*c.scale*c.scale){
    r.errors.push(d.pixels<0?`${file}: the screenshot changed size`:`${file}: ${d.pixels} pixels differ from the baseline`);
    fs.writeFileSync(path.join(outDir,file+'.png'),shot);
    if(d.image)fs.writeFileSync(path.join(outDir,file+'.diff.png'),encode(d.image));
   }
  };
  await compare(c.name);
  if(c.shot){
   const found=await evaluate(`(()=>{const e=document.querySelector(${JSON.stringify(c.shot)});if(!e)return false;e.scrollIntoView({block:'start'});scrollBy(0,-12);return true})()`);
   // Some states have no such region (a failed load, first run); a region that had a baseline must still be there.
   if(!found){if(!update&&fs.existsSync(path.join(baselineDir,c.name+'@region.png')))r.errors.push(`nothing matches ${c.shot} any more`)}
   else{await sleep(100);await compare(c.name+'@region')}
   await evaluate('scrollTo(0,0)');
  }

  const a=await call(auditPage);
  if(a.overflowX>1)r.errors.push(`the page scrolls sideways by ${a.overflowX}px`);
  for(const x of a.clipped)r.errors.push(`text cut off: ${x}`);
  for(const x of a.duplicateIds)r.errors.push(`duplicate id: ${x}`);
  for(const x of a.brokenRefs)r.errors.push(`reference to nothing: ${x}`);
  if(a.dialog!==null){if(!a.dialog)r.errors.push('an open dialog has no name')}
  else if(a.h1!==1)r.errors.push(`${a.h1} visible top-level headings (expected one)`);
  for(const x of a.contrast)r.errors.push(`low contrast: ${x}`);
  for(const x of a.images)r.errors.push(`image without alt: ${x}`);
  for(const x of a.smallTargets)r.errors.push(`pointer target under 24 × 24: ${x}`);

  // What assistive technology is given: every control and image has a name.
  const {nodes}=await send('Accessibility.getFullAXTree');
  for(const n of nodes){
   if(n.ignored||!NAMED.has(n.role?.value)||(n.name?.value??'').trim())continue;
   let what=n.role.value;
   if(n.backendDOMNodeId){try{const d=await send('DOM.describeNode',{backendNodeId:n.backendDOMNodeId});what+=` <${d.node.localName}${(d.node.attributes??[]).reduce((s,v,i,arr)=>i%2?s:`${s} ${v}="${String(arr[i+1]).slice(0,40)}"`,'')}>`}catch{}}
   r.errors.push(`no accessible name: ${what}`);
  }

  // The keyboard: Tab from the top reaches every control once, in order, with focus visible and not covered.
  const all=await call(tabbables),expected=all.length;
  // Start from the top of the page: blur() alone leaves Chrome's Tab starting point where focus was.
  await evaluate(`(()=>{document.activeElement&&document.activeElement.blur&&document.activeElement.blur();const t=document.createElement('div');t.tabIndex=-1;document.body.prepend(t);t.focus();t.remove()})()`);
  const reached=[],seen=new Set();
  // Date inputs take several Tab presses through native date segments.
  const dateStops=await evaluate('document.querySelectorAll("input[type=date]").length');
  for(let i=0;i<expected+4*dateStops+3;i++){
   await press('Tab');
   const f=await call(focusState);
   if(f.tab===null)break;
   if(f.dateInput && reached.at(-1)===Number(f.tab))continue;
   if(seen.has(f.tab))break; // wrapped around (a dialog keeps focus inside)
   seen.add(f.tab);reached.push(Number(f.tab));
   if(!f.ring)r.errors.push(`focus not visible on ${f.what}`);
   if(!f.inView)r.errors.push(`focus off screen on ${f.what}`);
   if(f.covered)r.errors.push(`focused control covered by something else: ${f.what}`);
  }
  if(seen.size<expected)r.errors.push(`Tab reached ${seen.size} of ${expected} controls; missed ${all.filter((_,i)=>!seen.has(String(i))).slice(0,6).join(', ')}`);
  for(let i=1;i<reached.length;i++)if(reached[i]<reached[i-1]){r.errors.push(`Tab order does not follow the page: ${all[reached[i-1]]} then ${all[reached[i]]}`);break}

  for(const e of events){
   if(e.method==='Runtime.exceptionThrown')r.errors.push(`exception: ${e.params.exceptionDetails.exception?.description?.split('\n')[0]??e.params.exceptionDetails.text}`);
   if(e.method==='Runtime.consoleAPICalled'&&(e.params.type==='error'||e.params.type==='assert'))r.errors.push(`console error: ${e.params.args.map(x=>x.value??x.description??'').join(' ').slice(0,300)}`);
   if(e.method==='Network.requestWillBeSent'){const u=e.params.request.url;if(!u.startsWith(origin)&&!u.startsWith('data:')&&!u.startsWith('blob:')&&u!=='about:blank')r.errors.push(`request left the fixture: ${u}`)}
  }
 }catch(e){r.errors.push(`could not run: ${e.message}`);if(/did not answer/.test(e.message))await openTab()}
 r.errors=[...new Set(r.errors)];r.warnings=[...new Set(r.warnings)];
 console.log(`${r.errors.length?'FAIL':'ok  '} ${c.name}${r.errors.length?`\n      ${r.errors.slice(0,12).join('\n      ')}${r.errors.length>12?`\n      … ${r.errors.length-12} more`:''}`:''}`);
}

if(update)fs.writeFileSync(path.join(baselineDir,'manifest.json'),JSON.stringify({chrome:version,platform:`${os.platform()} ${os.release()} ${os.arch()}`,viewport:"1280×800 at 1×; 200% is 640×400 at 2×",cases:CASES.length},null,1)+'\n');
fs.writeFileSync(path.join(outDir,'report.json'),JSON.stringify({chrome:version,results},null,1)+'\n');
const failed=results.filter(r=>r.errors.length).length,warned=results.reduce((n,r)=>n+r.warnings.length,0);
console.log(`\n${results.length-failed} of ${results.length} cases passed. Chrome: ${version}. Report: ${path.relative(repo,path.join(outDir,'report.json'))}`);
await cdp.send('Browser.close').catch(()=>{});
await new Promise(r=>{chrome.once('exit',r);setTimeout(r,3000)});
server.close();fs.rmSync(work,{recursive:true,force:true,maxRetries:5,retryDelay:200});
process.exit(failed?1:0);
