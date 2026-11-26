import type {FieldDef,IssueType} from '../../../../packages/client';
import {customSame} from '../../../../packages/ui/draft';
import {Badge} from '../ui';

const applies=(d:FieldDef,t:IssueType)=>d.issueTypes.length===0||d.issueTypes.includes(t);
export const optionLabel=(d:FieldDef,id:string)=>d.options.find(o=>o.id===id)?.label??id;

/** A value as a person reads it. */
export function showValue(d:FieldDef,v:unknown):string{
 if(v===undefined||v===null||v==='')return 'not set';
 if(d.type==='select')return optionLabel(d,String(v))+(d.options.find(o=>o.id===v)?.archived?' (option retired)':'');
 if(d.type==='multi_select')return (Array.isArray(v)?v:[]).map(x=>optionLabel(d,String(x))).join(', ')||'not set';
 if(d.type==='boolean')return v?'Yes':'No';
 return String(v);
}

function Control({d,value,onChange}:{d:FieldDef;value:unknown;onChange:(v:unknown)=>void}){
 const id=`cf-${d.id}`;
 switch(d.type){
  case 'text':return <input id={id} maxLength={2000} value={typeof value==='string'?value:''} onChange={e=>onChange(e.target.value===''?undefined:e.target.value)}/>;
  case 'number':return <input id={id} type="number" step="any" value={typeof value==='number'?value:''} onChange={e=>{const n=Number(e.target.value);onChange(e.target.value===''||!Number.isFinite(n)?undefined:n)}}/>;
  case 'boolean':return <select id={id} value={value===true?'yes':value===false?'no':''} onChange={e=>onChange(e.target.value===''?undefined:e.target.value==='yes')}><option value="">Not set</option><option value="yes">Yes</option><option value="no">No</option></select>;
  case 'date':return <input id={id} type="date" value={typeof value==='string'?value:''} onChange={e=>onChange(e.target.value===''?undefined:e.target.value)}/>;
  case 'url':return <input id={id} type="url" maxLength={2000} placeholder="https://" value={typeof value==='string'?value:''} onChange={e=>onChange(e.target.value===''?undefined:e.target.value)}/>;
  case 'select':{
   const cur=typeof value==='string'?value:'';
   const opts=d.options.filter(o=>!o.archived||o.id===cur);
   return <select id={id} value={cur} onChange={e=>onChange(e.target.value===''?undefined:e.target.value)}><option value="">Not set</option>{opts.map(o=><option key={o.id} value={o.id}>{o.label}{o.archived?' (retired)':''}</option>)}</select>;
  }
  case 'multi_select':{
   const cur=Array.isArray(value)?(value as string[]):[];
   const opts=d.options.filter(o=>!o.archived||cur.includes(o.id));
   return <div role="group" aria-label={d.label} className="checks">{opts.map(o=><label key={o.id}><input type="checkbox" checked={cur.includes(o.id)} onChange={e=>{const next=e.target.checked?[...cur,o.id]:cur.filter(x=>x!==o.id);onChange(next.length?next:undefined)}}/> {o.label}{o.archived?' (retired)':''}</label>)}</div>;
  }
 }
}

/**
 * Inputs for the custom fields that apply to this issue. A field whose definition was archived keeps its value and
 * shows it read-only, so nothing a person entered disappears from view.
 */
export function CustomFieldInputs({defs,issueType,values,latest,conflict,needed,onChange}:{defs:FieldDef[];issueType:IssueType;values:Record<string,unknown>;latest:Record<string,unknown>|null;conflict:boolean;needed:Set<string>;onChange:(id:string,v:unknown)=>void}){
 const live=defs.filter(d=>!d.archived&&applies(d,issueType));
 const kept=defs.filter(d=>d.archived&&values[d.id]!==undefined);
 if(!live.length&&!kept.length)return null;
 return <section aria-label="Custom fields">
  <div className="section-title">Custom fields</div>
  <div className="grid2">
   {live.map(d=>{
    const behind=conflict&&latest&&!customSame(latest[d.id],values[d.id]);
    return <div className="field" key={d.id}>
     <label htmlFor={`cf-${d.id}`}>{d.label}{needed.has(`customFields.${d.id}`)&&<Badge tone="note" title="Ready needs this">needed for Ready</Badge>}</label>
     <Control d={d} value={values[d.id]} onChange={v=>onChange(d.id,v)}/>
     {d.description&&<p className="muted">{d.description}</p>}
     {behind&&<p className="muted" role="status">Now elsewhere: {showValue(d,latest![d.id])}. Yours is kept until you choose.</p>}
    </div>;
   })}
   {kept.map(d=><div className="field" key={d.id}><label>{d.label} <Badge>archived</Badge></label><p>{showValue(d,values[d.id])}</p><p className="muted">This field is archived. Its value is kept but cannot be changed here.</p></div>)}
  </div>
 </section>;
}
