// External imports, front-end half (B049). Pure helpers: wording and the mapping a person builds. Nothing here
// decides what an import does; the service does, and the preview says.
import type {ImportMapping,ImportPreview,ImportRun} from '../client';

/** Where a source state can be sent. An import never produces Ready, In progress or In review. */
export const IMPORT_STATUS_CHOICES=[['','Use the default'],['draft','Draft'],['triage','Triage'],['done','Done'],['canceled','Canceled']] as const;

export const ACTION_LABEL:Record<string,string>={create:'Will create',update:'Will update',unchanged:'Already there',conflict:'Tiimi’s copy kept',skip:'Skipped'};

/** A one-line account of a preview, in the order a person decides: what changes, then what does not. */
export function previewLine(p:Pick<ImportPreview,'total'|'create'|'update'|'unchanged'|'conflict'|'skipped'>):string{
 const parts:string[]=[];
 if(p.create)parts.push(`${p.create} to create`);
 if(p.update)parts.push(`${p.update} to update`);
 if(p.conflict)parts.push(`${p.conflict} where Tiimi’s copy is kept`);
 if(p.unchanged)parts.push(`${p.unchanged} already imported`);
 if(p.skipped)parts.push(`${p.skipped} skipped`);
 return `${p.total} ${p.total===1?'record':'records'}: ${parts.length?parts.join(', '):'nothing to do'}.`;
}

/** Whether applying would write anything. */
export const hasWork=(p:Pick<ImportPreview,'create'|'update'|'conflict'>)=>p.create+p.update+p.conflict>0;

export function runLine(r:Pick<ImportRun,'created'|'updated'|'unchanged'|'conflicts'|'skipped'>):string{
 return `${r.created} created, ${r.updated} updated, ${r.unchanged} left alone, ${r.conflicts} kept as Tiimi’s copy, ${r.skipped} skipped.`;
}

/** Sets or clears one entry of a mapping, dropping an empty group so an untouched mapping stays empty. */
export function setEntry(m:ImportMapping,group:'statuses'|'identities'|'types'|'priorities',key:string,value:string):ImportMapping{
 const next={...(m[group]??{})};
 if(value)next[key]=value;else delete next[key];
 const out={...m};
 if(Object.keys(next).length)out[group]=next;else delete out[group];
 return out;
}

export const stateName:Record<string,string>={github:'GitHub',linear:'Linear',jira:'Jira',paperclip:'Paperclip'};
