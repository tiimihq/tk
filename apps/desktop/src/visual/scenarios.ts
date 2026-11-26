// Scenarios for the visual and accessibility fixtures (B022): the sample workspace and the states around it. Each is the
// in-memory fixture client with some answers replaced, so screens are drawn by the real App with no service.
import type {CompiledTheme,Issue,MetricsQuery,Results,TiimiClient} from '../../../../packages/client';
import {emptyMetrics} from '../../../../packages/ui/analytics';
import {fixtureClient,fixtureRows} from '../fixture-client';
import midnight from '../../../../docs/examples/theme-midnight/tokens.json';

export const SCENARIOS=['sample','empty','dense','long','error','offline','firstrun','agent'] as const;
export type Scenario=typeof SCENARIOS[number];
export const THEMES=['notebook','midnight'] as const;
export type ThemeName=typeof THEMES[number];

type Methods=Partial<Record<keyof TiimiClient,(...a:never[])=>unknown>>;
const fail=(code:string,message:string)=>async()=>{throw Object.assign(new Error(`${code}: ${message}`),{code})};

const STATUSES=['draft','triage','ready','in_progress','in_review','done'] as const;
const PRIORITIES=['urgent','high','medium','low','unprioritized'] as const;
const WORDS=['Restore','the','last','workspace','sync','conflict','draft','session','import','review','budget','cache','keyboard','search','index','agent','handoff','export'];

/** Issues for the dense and long scenarios, built from the sample's first issue so every field is filled. */
function many(n:number,long:boolean):Issue[]{
 const base=fixtureRows()[0];
 return Array.from({length:n},(_,i)=>{
  const words=Array.from({length:long?40:4+(i%6)},(_,k)=>WORDS[(i*7+k*3)%WORDS.length]).join(' ');
  const odd=long?[` ${'https://example.invalid/'+'a'.repeat(140)}`,' — مراجعة التغييرات قبل الدمج',' 日本語のタイトルがとても長い場合の表示確認',' 🧪🔁 emoji in a title'][i%4]:'';
  return {...base,id:`v-${i}`,identifier:`TI-${1000+i}`,title:(words.charAt(0).toUpperCase()+words.slice(1)+odd).slice(0,500),
   status:STATUSES[i%STATUSES.length],priority:PRIORITIES[i%PRIORITIES.length],rank:String(1000+i),
   ownerId:i%3===0?null:'fixture-person',executorId:i%4===0?'fixture-atlas':i%4===1?'fixture-person':null,
   description:long?'A description that goes on. '.repeat(120)+'\n\n```\n'+'const veryLongLineWithoutBreaks='+'x'.repeat(300)+';\n```':base.description};
 });
}

function listOf(all:Issue[]):Methods{
 return {
  search:(async(q:{limit:number;offset:number;text:string;status?:string})=>{
   const t=q.text.trim().toLowerCase();
   const hit=all.filter(i=>(!t||i.title.toLowerCase().includes(t)||i.identifier.toLowerCase()===t)&&(!q.status||i.status===q.status));
   const page=hit.slice(q.offset,q.offset+q.limit);
   return {issues:page,hasMore:q.offset+q.limit<hit.length,coverage:'local-workspace',total:hit.length} satisfies Results;
  }) as never,
  get:(async(id:string)=>all.find(i=>i.id===id||i.identifier===id.toUpperCase())??fixtureClient.get(id)) as never,
 };
}

const EMPTY:Methods={
 search:(async()=>({issues:[],hasMore:false,coverage:'local-workspace',total:0})) as never,
 teammates:(async()=>[(await fixtureClient.teammates())[0]]) as never,
 submissions:(async()=>[]) as never,projects:(async()=>[]) as never,sprints:(async()=>[]) as never,templates:(async()=>[]) as never,
 budgets:(async()=>[]) as never,budgetAlerts:(async()=>[]) as never,connections:(async()=>[]) as never,
 inbox:(async()=>({items:[],unread:0,open:0,hasMore:false,next:'0'})) as never,inboxCount:(async()=>({unread:0,open:0})) as never,
};

// Calls that still answer when the workspace cannot be read: the shell's own (workspaces, themes), so the error shows in
// the real frame rather than a blank window.
const SHELL=new Set<string>(['workspaces','workspaceInfo','activeTheme','themes','themeEvents','subscribe','takeLink','captureStatus','copyText','openExternal','waitChanges']);

function overrides(s:Scenario):Methods{
 switch(s){
  case 'sample':return {
   fields:async()=>({schemaRevision:'1',fields:[{id:'cf_risk',label:'Risk',description:'Impact of this change',type:'select',options:[{id:'low',label:'Low',archived:false},{id:'high',label:'High',archived:false}],default:null,issueTypes:[],required:null,agentEditable:true,archived:false,revision:'1',createdAt:'',updatedAt:''}]}),

   metrics:async (query:MetricsQuery)=>{
    const report=emptyMetrics(query);
    return {...report,empty:false,
     delivery:{...report.delivery,accepted:8,stillAccepted:7,reopenedSince:1,canceled:2,byType:{bug:3,task:5},byExecutor:{agent:3,human:5}},
     review:{...report.review,accepted:8,returned:2,returnRate:{num:2,den:10},pending:1},
    };
   },
  };
  case 'empty':return EMPTY;
  case 'dense':return listOf(many(2000,false));
  case 'long':return {...listOf(many(60,true)),teammates:(async()=>(await fixtureClient.teammates()).map((t,i)=>i===1?{...t,name:'Atlas the extremely thorough implementation agent with a very long name',role:'Implementer of everything that was ever filed in this workspace'}:t)) as never,
   workspaceInfo:(async()=>({id:'fixture',name:'A workspace with a name long enough to test the header'})) as never};
  case 'agent':return {hello:(async()=>({protocol:1,workspaceId:'fixture',actor:{id:'fixture-atlas',kind:'agent'}})) as never};
  case 'error':case 'offline':case 'firstrun':return {};
 }
}

function midnightTheme():CompiledTheme{
 const vars:Record<string,string>={};
 for(const [k,v] of Object.entries((midnight as {tokens:Record<string,string>}).tokens))if(/^#[0-9a-fA-F]{6,8}$/.test(v))vars['--'+k.replace('.','-')]=v.toLowerCase();
 return {id:'example.midnight',version:'1.0.0',appearance:'dark',vars,fonts:[]};
}

/** Calls still waiting, so the runner knows when a screen has settled. Long polls do not count. */
export const pending={count:0,settledAt:0};

export function scenarioClient(s:Scenario,theme:ThemeName):TiimiClient{
 const o:Methods={...overrides(s)};
 if(theme==='midnight'){const compiled=midnightTheme();o.activeTheme=(async()=>({theme:{id:compiled.id,version:compiled.version},builtin:false,compiled})) as never}
 return new Proxy(fixtureClient,{get(target,key:string){
  const real=(o as Record<string,unknown>)[key]??(target as unknown as Record<string,unknown>)[key];
  if(typeof real!=='function')return real;
  return (...args:unknown[])=>{
   let f=real as (...a:unknown[])=>unknown;
   if(!SHELL.has(key)){
    if(s==='error'&&key!=='hello')f=fail('internal','Tiimi could not read the workspace database. Nothing was changed; try again, or restore the latest backup.');
    if(s==='offline')f=fail('service_unavailable','The local service is unavailable and could not be restarted. See service.log in the workspace folder.');
    if(s==='firstrun'&&key==='hello')f=fail('no_workspace','No workspace is open.');
   }
   if(s==='firstrun'&&key==='workspaces')f=async()=>({current:null,workspaces:[],root:'~/Library/Application Support/Tiimi/w'});
   const out=f.apply(target,args);
   if(key==='waitChanges'||!(out instanceof Promise))return out;
   pending.count++;
   return out.finally(()=>{pending.count--;pending.settledAt=performance.now()});
  };
 }});
}
