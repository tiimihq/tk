// Notebook components (B014). Presentation only: no data fetching, no client calls. Every state a
// screen can be in (empty, error, partial, disabled) has a component here so screens do not invent their own.
import type {ButtonHTMLAttributes,ReactNode} from 'react';

type Tone='neutral'|'note'|'blue'|'rose'|'sage';
const cx=(...parts:(string|false|undefined)[])=>parts.filter(Boolean).join(' ');

/**
 * The raised Notebook button. States: pressed (:active), focus (:focus-visible), disabled, and pending: `busy` means the
 * action is under way, so it cannot be sent twice; it is announced as busy and looks working, not unavailable.
 */
export function Button({tone='plain',className,type='button',busy=false,disabled,...rest}:ButtonHTMLAttributes<HTMLButtonElement>&{tone?:'plain'|'primary'|'danger';busy?:boolean}){
 return <button type={type} className={cx('raised',tone==='primary'&&'primary',tone==='danger'&&'danger',busy&&'pending',className)} disabled={disabled||busy} aria-busy={busy||undefined} {...rest}/>;
}

/** A small label. Meaning is never carried by colour alone: the text says it. */
export function Badge({tone='neutral',children,title}:{tone?:Tone;children:ReactNode;title?:string}){
 return <span className={cx('badge',tone!=='neutral'&&`tone-${tone}`)} title={title}>{children}</span>;
}

/** alert is announced immediately (errors); status is announced politely; info is not announced. */
export function Notice({kind='info',children}:{kind?:'info'|'status'|'alert';children:ReactNode}){
 return <div className={cx('notice',kind==='alert'&&'alert')} role={kind==='alert'?'alert':kind==='status'?'status':undefined}>{children}</div>;
}

export function Empty({title,children}:{title:string;children?:ReactNode}){
 return <section className="empty"><h2>{title}</h2>{children&&<p>{children}</p>}</section>;
}

export function Sheet({children,label}:{children:ReactNode;label?:string}){
 return <section className="sheet" aria-label={label}>{children}</section>;
}

export interface TabItem {id:string;label:string;/** Not built yet: shown, never clickable, and says so. */planned?:boolean}
export function Tabs({items,current,onSelect,label}:{items:TabItem[];current:string;onSelect:(id:string)=>void;label:string}){
 return <nav aria-label={label}>{items.map(t=>t.planned
  ?<button key={t.id} className="planned" disabled title="Planned; not implemented in this build">{t.label}</button>
  :<button key={t.id} aria-current={t.id===current?'page':undefined} onClick={()=>onSelect(t.id)}>{t.label}</button>)}</nav>;
}

export function Stat({label,value,note}:{label:string;value:ReactNode;note?:ReactNode}){
 return <div className="stat"><span className="stat-label">{label}</span><span className="stat-value">{value}</span>{note&&<span className="muted">{note}</span>}</div>;
}

/** Definition list for properties (owner, executor, ...). */
export function Props({items}:{items:[string,ReactNode][]}){
 return <dl className="props">{items.map(([k,v])=><div key={k}><dt>{k}</dt><dd>{v}</dd></div>)}</dl>;
}

/** A person or an agent. Agents carry a mark so the difference is visible without colour. */
export function ActorName({name,kind,inactive}:{name:string;kind:'human'|'agent'|'system';inactive?:boolean}){
 return <span className={cx('actor',inactive&&'inactive')}>{kind==='agent'&&<span aria-hidden="true">✳ </span>}{name}{kind==='agent'&&<span className="sr-only"> (agent)</span>}{inactive&&<span className="muted"> · deactivated</span>}</span>;
}

export function Page({eyebrow,title,lede,actions,children}:{eyebrow:string;title:string;lede?:string;actions?:ReactNode;children:ReactNode}){
 return <><div className="eyebrow">{eyebrow}</div><div className="top"><div><h1>{title}</h1>{lede&&<p className="muted">{lede}</p>}</div>{actions}</div>{children}</>;
}

export function SectionPicker<T extends string>({label,sections,current,onSelect}:{label:string;sections:readonly T[];current:T;onSelect:(section:T)=>void}){
 return <div className="section-picker" role="group" aria-label={label}>
  {sections.map(section=><button type="button" key={section} aria-pressed={section===current} onClick={()=>onSelect(section)}>{section}</button>)}
 </div>;
}
