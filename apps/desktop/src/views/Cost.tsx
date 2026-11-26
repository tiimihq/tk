import {useState,type FormEvent} from 'react';
import type {CostSummary,ModelCost,PricingRate,Prices} from '../../../../packages/client';
import {compactTokens,costLine} from '../../../../packages/ui/format';
import {Badge,Button,Notice} from '../ui';

const STATUS_TONE={complete:'sage',partial:'note',unpriced:'rose'} as const;
const STATUS_WORD={complete:'priced',partial:'partly priced',unpriced:'not priced'} as const;

/** Where a rate came from, in one line: never a price without its source and the date it was checked. */
export function rateLine(r:PricingRate):string{
 const from=r.from?` from ${r.from}`:'';
 if(r.origin==='manual')return `your rate${from}${r.note?` (${r.note})`:''}`;
 return `list price${from}, checked ${r.checkedAt??'unknown'}`;
}

export function priceSummary(p:Prices):string{
 const parts:[string,string|undefined][]=[['in',p.input],['out',p.output],['cache read',p.cacheRead],['5m write',p.cacheWrite5m],['1h write',p.cacheWrite1h]];
 return parts.filter(([,v])=>v).map(([k,v])=>`$${v} ${k}`).join(' · ')+' per million tokens';
}

export function RateForm({provider,model,busy,onSave,onCancel}:{provider:string;model:string;busy:boolean;onSave:(v:{provider:string;model:string;from?:string;base:Prices;note:string})=>void;onCancel:()=>void}){
 const [p,setP]=useState(provider),[m,setM]=useState(model),[from,setFrom]=useState(''),[input,setInput]=useState(''),[read,setRead]=useState(''),[w5,setW5]=useState(''),[w1,setW1]=useState(''),[out,setOut]=useState(''),[note,setNote]=useState('');
 function submit(e:FormEvent){e.preventDefault();const base:Prices={};if(input)base.input=input;if(read)base.cacheRead=read;if(w5)base.cacheWrite5m=w5;if(w1)base.cacheWrite1h=w1;if(out)base.output=out;onSave({provider:p.trim().toLowerCase(),model:m.trim().toLowerCase(),from:from||undefined,base,note:note.trim()})}
 const price=(label:string,v:string,set:(s:string)=>void)=><label>{label}<input inputMode="decimal" pattern="\d{1,6}(\.\d{1,8})?" value={v} onChange={e=>set(e.target.value)}/></label>;
 return <form className="sheet work-form" onSubmit={submit} aria-label="Add a rate">
  <h2>State a rate</h2>
  <p className="muted">Your rate is used instead of the list price, from the date you give (or always). It is kept with your note, and changing it later never erases the old one.</p>
  <div className="grid2"><label>Provider<input required value={p} onChange={e=>setP(e.target.value)}/></label><label>Model<input required value={m} onChange={e=>setM(e.target.value)}/></label></div>
  <p className="muted">Dollars per million tokens. Leave a price empty if there is none; tokens in a category with no price are then reported as not priced, not as free.</p>
  <div className="grid2">{price('Input',input,setInput)}{price('Output',out,setOut)}{price('Cache read',read,setRead)}{price('5-minute cache write',w5,setW5)}{price('1-hour cache write',w1,setW1)}<label>Applies from (optional)<input type="date" value={from} onChange={e=>setFrom(e.target.value)}/></label></div>
  <label>Where does this rate come from? (required)<input required maxLength={300} value={note} onChange={e=>setNote(e.target.value)}/></label>
  <div className="actions"><Button tone="primary" type="submit" disabled={busy||!p.trim()||!m.trim()||!note.trim()||(!input&&!out&&!read&&!w5&&!w1)}>SAVE RATE</Button><Button onClick={onCancel}>CANCEL</Button></div>
 </form>;
}

function ModelRow({m,canManage,onAddRate}:{m:ModelCost;canManage:boolean;onAddRate:(m:ModelCost)=>void}){
 const line=costLine({status:m.status,amount:m.amount});
 const input=m.tokens.freshInput+m.tokens.cacheRead+m.tokens.cacheWrite5m+m.tokens.cacheWrite1h;
 return <tr>
  <th scope="row"><span className="mono">{m.provider}</span><br/>{m.model||'unknown model'}</th>
  <td>{m.events}</td>
  <td>{compactTokens(input)}</td>
  <td>{compactTokens(m.tokens.output)}</td>
  <td><Badge tone={STATUS_TONE[m.status]}>{STATUS_WORD[m.status]}</Badge><br/>{m.status==='unpriced'?<span className="muted">{line.text}</span>:line.text}</td>
  <td className="detail">
   {m.rates.map((r,i)=><div key={i}>{rateLine(r)}<br/><span className="muted">{priceSummary(r.base)}</span></div>)}
   {Object.entries(m.reasons).map(([why,n])=><div key={why} className="muted">{n}× {why}</div>)}
   {m.assumedStandard>0&&<div className="muted">{m.assumedStandard}× tier not stated; standard assumed</div>}
   {m.approximate>0&&<div className="muted">{m.approximate}× summed batch priced at the base tier</div>}
   {m.status!=='complete'&&canManage&&m.model&&<Button onClick={()=>onAddRate(m)}>STATE A RATE…</Button>}
  </td>
 </tr>;
}

/**
 * A cost estimate with everything that qualifies it: the figure is worded as an estimate (or a floor),
 * the basis and the rate card's age sit beside it, and every model says which rate priced it or why it
 * could not be.
 */
export function CostBlock({cost,canManage,onAddRate}:{cost:CostSummary;canManage:boolean;onAddRate:(m:ModelCost)=>void}){
 const line=costLine(cost);
 return <div aria-label="Cost estimate">
  <p><strong>{line.text}</strong>{cost.status!=='none'&&<span className="muted"> · {cost.priced} of {cost.events} events fully priced</span>}</p>
  {cost.notes.map((n,i)=><p key={i} className="muted">{n}</p>)}
  {cost.models.length>0&&<div className="tablewrap"><table className="data"><thead><tr><th scope="col">Model</th><th scope="col">Events</th><th scope="col">Input</th><th scope="col">Output</th><th scope="col">Estimate</th><th scope="col">Basis</th></tr></thead>
   <tbody>{cost.models.map(m=><ModelRow key={m.provider+m.model} m={m} canManage={canManage} onAddRate={onAddRate}/>)}</tbody></table></div>}
  <p className="muted">Rate card {cost.card.version}, checked {cost.card.checkedAt} ({cost.card.ageDays} days ago). Not modelled: {cost.card.notModeled.join(', ')}.</p>
  {cost.card.ageDays>30&&<Notice kind="status">This rate card is {cost.card.ageDays} days old; provider prices may have changed.</Notice>}
 </div>;
}
