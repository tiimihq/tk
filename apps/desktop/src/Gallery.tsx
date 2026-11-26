// The Notebook component gallery (B014): every shared component in every state it has, on one page. It is a development
// page (gallery.html), never part of the production bundle, and the base for visual and accessibility fixtures (B022).
// A test keeps it complete: a component added to ui/ without a place here fails.
import {ActorName,Badge,Button,Empty,Notice,Page,Props,SectionPicker,Sheet,Stat,Tabs} from './ui';
import {MeterList,SpreadFigure} from './views/Analytics';

/** Every export of ui/ shown below. */
export const SHOWN=['ActorName','Badge','Button','Empty','Notice','Page','Props','SectionPicker','Sheet','Stat','Tabs'] as const;

const noop=()=>{};

export function Gallery(){
 return <Page eyebrow="DEVELOPMENT / COMPONENTS" title="The Notebook components." lede="Every shared component in every state. Colours and fonts come from the active theme's tokens.">
  <div className="section-title">Buttons</div>
  <Sheet label="Buttons">
   {(['plain','primary','danger'] as const).map(tone=><div className="actions" key={tone} role="group" aria-label={`${tone} buttons`}>
    <Button tone={tone}>{tone.toUpperCase()}</Button>
    <Button tone={tone} disabled>DISABLED</Button>
    <Button tone={tone} busy>SAVING…</Button>
   </div>)}
   <div className="actions"><a className="raised" href="#gallery">A LINK THAT LOOKS LIKE A BUTTON</a><button className="link-button" type="button">A quiet text button</button></div>
   <p className="muted">Pressed lowers the button onto its shadow; the focus ring appears on keyboard focus.</p>
  </Sheet>

  <div className="section-title">Labels and notices</div>
  <Sheet label="Labels and notices">
   <div className="actions" aria-label="Badges" role="group">{(['neutral','note','blue','rose','sage'] as const).map(t=><Badge key={t} tone={t}>{t}</Badge>)}</div>
   <Notice>Information, not announced.</Notice>
   <Notice kind="status">A status, announced politely.</Notice>
   <Notice kind="alert">An error or a refusal, announced at once.</Notice>
  </Sheet>

  <div className="section-title">Navigation</div>
  <SectionPicker label="Example sections" sections={['Overview','Rates']} current="Overview" onSelect={noop}/>
  <Tabs label="Example tabs" current="issues" onSelect={noop} items={[{id:'issues',label:'Issues'},{id:'reviews',label:'Reviews'},{id:'backlog',label:'Backlog',planned:true}]}/>
  <div className="seg" role="group" aria-label="Example segmented control" style={{marginTop:16,marginLeft:0}}><button type="button" aria-pressed="true">Board</button><button type="button" aria-pressed="false">List</button></div>

  <div className="section-title">Forms</div>
  <Sheet label="Forms">
   <div className="grid2">
    <label>Title<input defaultValue="Restore the last workspace"/></label>
    <label>Search<input type="search" placeholder="Search issues"/></label>
    <div className="field"><label>Priority<select defaultValue="high"><option value="high">High</option><option value="low">Low</option></select></label></div>
    <div className="field conflict"><label>Changed by someone else<input defaultValue="Their value"/></label></div>
   </div>
   <label>Description<textarea defaultValue={'What should be true when this is done.'}/></label>
   <label><input type="checkbox" defaultChecked style={{display:'inline',width:'auto',margin:'0 8px 0 0'}}/>A checkbox</label>
  </Sheet>

  <div className="section-title">Content</div>
  <div className="board" aria-label="Example board">
   {['Ready','In progress'].map((col,i)=><div key={col} className="column"><div className="colhead"><span>{col}</span><span className="mono">{i+1}</span></div>
    <div className="card"><span className="mono">TI-{12+i}</span><strong>Handle expired OAuth sessions without losing the draft</strong><span className="meta"><ActorName name="Atlas" kind="agent"/><Badge tone={i?'note':'neutral'}>{i?'running':'ready'}</Badge></span></div></div>)}
  </div>
  <div className="summary">4 issues · 2 ready · 1 in review</div>
  <div className="list" aria-label="Example list">
   <div className="row"><span className="mono">TI-3</span><strong>Import GitHub issues</strong><span className="muted">triage</span><Badge tone="rose">blocked</Badge></div>
   <div className="row" aria-current="true"><span className="mono">TI-4</span><strong>Persist drafts between launches (selected)</strong><span className="muted">ready</span></div>
  </div>
  <Sheet label="Sheet with properties">
   <h2>A sheet</h2>
   <Props items={[['OWNER',<ActorName name="Maya" kind="human"/>],['EXECUTOR',<ActorName name="Atlas" kind="agent"/>],['FORMER',<ActorName name="Old bot" kind="agent" inactive/>],['POINTS','3']]}/>
   <div className="grid2 stats"><Stat label="ACCEPTED" value={12} note="issues a person accepted"/><Stat label="WAITING NOW" value={2} note="for review"/></div>
  </Sheet>
  <Empty title="Nothing here yet.">An empty state says what would be here and how to start.</Empty>

  <div className="section-title">Measures</div>
  <Sheet label="Measures">
   {(['ok','approaching','exceeded'] as const).map((k,i)=><div key={k}><span className="muted">{k}</span><div className={`bar ${k}`} role="img" aria-label={`${k}: ${[40,85,100][i]}%`}><span style={{width:`${[40,85,100][i]}%`}}/></div></div>)}
   <MeterList caption="Example meter list" unit="Issues" rows={[{key:'a',label:'An agent',value:3,of:4},{key:'b',label:'A person',value:1,of:4}]}/>
   <SpreadFigure label="Example spread" s={{n:9,enough:true,min:300000,max:108000000,p25:3600000,median:7200000,p75:18000000,p90:72000000}}/>
  </Sheet>
 </Page>;
}
