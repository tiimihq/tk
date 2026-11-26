import {useEffect,useState} from 'react';
import type {CostSummary,Hello,ModelCost,RatesView,Teammate,TiimiClient} from '../../../../packages/client';
import {errorText} from '../../../../packages/ui/format';
import {Button,Notice,Page,SectionPicker,Sheet} from '../ui';
import {CostBlock,RateForm,priceSummary,rateLine} from './Cost';
import {Budgets} from './Budgets';

export function Usage({client,hello,tick,onChanged}:{client:TiimiClient;hello?:Hello;tick:number;onChanged:()=>void}){
 const [cost,setCost]=useState<CostSummary|null>(null),[rates,setRates]=useState<RatesView|null>(null),[error,setError]=useState(''),[busy,setBusy]=useState(false),[adding,setAdding]=useState<{provider:string;model:string}|null>(null),[showCard,setShowCard]=useState(false),[notice,setNotice]=useState(''),[team,setTeam]=useState<Teammate[]>([]);
 const [section,setSection]=useState<'Overview'|'Budgets'|'Rates'>('Overview');
 const canManage=hello?.actor.kind==='human';
 useEffect(()=>{if(!hello)return;let alive=true;
  client.usageCost({}).then(c=>{if(alive){setCost(c);setError('')}}).catch(e=>{if(alive)setError(errorText(e))});
  client.pricingRates().then(r=>{if(alive)setRates(r)}).catch(()=>{});
  client.teammates({includeInactive:false}).then(t=>{if(alive)setTeam(t)}).catch(()=>{});
  return()=>{alive=false}},[client,hello,tick]);
 async function act(fn:()=>Promise<unknown>,done:string){setBusy(true);setError('');setNotice('');try{await fn();setNotice(done);onChanged()}catch(e){setError(errorText(e))}finally{setBusy(false)}}
 return <Page eyebrow="ENGINEERING / USAGE" title="Usage">
  <SectionPicker label="Usage sections" sections={['Overview','Budgets','Rates']} current={section} onSelect={setSection}/>
  {error&&<Notice kind="alert">{error}</Notice>}
  {notice&&<Notice kind="status">{notice}</Notice>}
  <div hidden={section!=='Overview'}><Sheet label="Workspace usage">
   <h2>Everything in this workspace</h2>
   {!cost?<p className="muted" aria-live="polite">Loading…</p>:<CostBlock cost={cost} canManage={!!canManage} onAddRate={(m:ModelCost)=>{setAdding({provider:m.provider,model:m.model});setSection('Rates')}}/>}
  </Sheet></div>
  <div hidden={section!=='Budgets'}><Budgets client={client} hello={hello} team={team} tick={tick} onChanged={onChanged}/></div>
  <div hidden={section!=='Rates'}>
  {adding&&canManage&&<RateForm provider={adding.provider} model={adding.model} busy={busy} onCancel={()=>setAdding(null)}
   onSave={v=>act(async()=>{await client.setRate({operationId:crypto.randomUUID(),...v});setAdding(null)},'Rate saved. Every estimate that uses it has been recalculated.')}/>}
  <div hidden={!!adding} className="sheet settings-panel"><h2>Model rates</h2>
  {rates&&<>
   <p className="muted">{rates.card.basis}</p>
   <p className="muted">Card {rates.card.version}, checked {rates.card.checkedAt}. Sources: {rates.card.sources.map(s=>`${s.provider} (checked ${s.checkedAt})`).join(', ')}.</p>
   {rates.manual.length>0?<ul className="bullets">{rates.manual.map((m,i)=><li key={i}><strong>{m.rate.provider} / {m.rate.model}</strong> — {priceSummary(m.rate.base)} — {rateLine(m.rate)}
    {canManage&&<> <Button disabled={busy} onClick={()=>act(()=>client.clearRate({operationId:crypto.randomUUID(),provider:m.rate.provider,model:m.rate.model,from:m.rate.from||undefined}),'Rate cleared; the list price applies again.')}>CLEAR</Button></>}</li>)}</ul>:<p className="muted">You have not stated any rates of your own.</p>}
   {canManage&&<div className="actions"><Button onClick={()=>setAdding({provider:'anthropic',model:''})}>STATE A RATE…</Button><Button aria-expanded={showCard} onClick={()=>setShowCard(v=>!v)}>{showCard?'HIDE':'SHOW'} THE RATE CARD</Button></div>}
   {showCard&&<div className="tablewrap"><table className="data"><thead><tr><th scope="col">Provider</th><th scope="col">Model</th><th scope="col">From</th><th scope="col">Prices</th><th scope="col">Checked</th></tr></thead>
    <tbody>{rates.rates.map((r,i)=><tr key={i}><td>{r.provider}</td><th scope="row">{r.model}</th><td>{r.from||'—'}</td><td>{priceSummary(r.base)}{r.high?` · over ${r.overTokens} prompt tokens: ${priceSummary(r.high)}`:''}{r.note?<span className="muted"> · {r.note}</span>:null}</td><td>{r.checkedAt}</td></tr>)}</tbody></table></div>}</>}
  </div></div>
 </Page>;
}
