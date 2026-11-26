// Appearance themes, front-end half (B033). Pure checks and helpers; nothing here touches the page.
//
// The service already validates and compiles a package; these checks run again on what it hands over,
// so a bug or a tampered response still cannot put anything but a known property with a known shape of
// value on the page. They mirror internal/theme (a Go test keeps the two lists equal).
import type {CompiledTheme,ThemeFinding} from '../client';

/** Every custom property a theme may set. Anything else is refused. */
export const THEME_VARS:readonly string[]=[
 '--surface-paper','--surface-cover','--surface-card','--text-primary','--text-muted','--border-default','--action-primary',
 '--state-notice','--state-alert','--state-ok','--state-info','--elevation-shadow','--chart-ok','--chart-warn','--chart-over','--chart-series',
 '--decoration-cover-sage','--decoration-cover-rose','--font-body','--font-heading','--font-mono',
 '--decoration-paper-texture','--decoration-paper-texture-size',
];

const HEX=/^#[0-9a-f]{6}([0-9a-f]{2})?$/;
const FONT=/^(('[A-Za-z ]+', (sans-serif|cursive|monospace))|(system-ui, sans-serif)|(serif)|(ui-monospace, monospace)|(cursive)|("tiimi-theme-[0-9a-f]{10}", (sans-serif|serif|monospace|cursive)))$/;
const URL_=/^url\("data:image\/(png|jpeg|webp);base64,[A-Za-z0-9+/=]+"\)$/;
const SIZE=/^[0-9]{2,4}px$/;
const FAMILY=/^tiimi-theme-[0-9a-f]{10}$/;
const B64=/^[A-Za-z0-9+/]+={0,2}$/;
export const MAX_FONT_BYTES=1<<20;

/** Whether a value is exactly the shape the compiler builds for that property. */
export function validThemeValue(name:string,value:string):boolean{
 if(!THEME_VARS.includes(name))return false;
 if(name==='--decoration-paper-texture')return URL_.test(value);
 if(name==='--decoration-paper-texture-size')return SIZE.test(value);
 if(name.startsWith('--font-'))return FONT.test(value);
 return HEX.test(value);
}

/** Throws a plain message if anything in a compiled theme is not allowed; returns the property list to set. */
export function planTheme(c:CompiledTheme):[string,string][]{
 if(!c||typeof c.vars!=='object'||c.vars===null)throw new Error('The theme has no values to show.');
 const out:[string,string][]=[];
 for(const [k,v] of Object.entries(c.vars)){
  if(typeof v!=='string'||!validThemeValue(k,v))throw new Error(`The theme sets ${JSON.stringify(k)} to something that is not allowed.`);
  out.push([k,v]);
 }
 for(const f of c.fonts??[]){
  if(f.format!=='woff2'||!FAMILY.test(f.family)||!B64.test(f.data)||f.data.length>Math.ceil(MAX_FONT_BYTES*4/3)+8)throw new Error('The theme carries a font that is not allowed.');
 }
 return out;
}

/** base64 of a file's bytes, in chunks so a few MiB do not overflow the argument limit. */
export function toBase64(bytes:Uint8Array):string{
 let s='';
 for(let i=0;i<bytes.length;i+=0x8000)s+=String.fromCharCode(...bytes.subarray(i,i+0x8000));
 return btoa(s);
}

export function fromBase64(b64:string):Uint8Array{
 const bin=atob(b64),out=new Uint8Array(bin.length);
 for(let i=0;i<bin.length;i++)out[i]=bin.charCodeAt(i);
 return out;
}

export const MAX_PACKAGE_BYTES=4<<20;

/** What the person should be told about findings: errors first, each with where it is. */
export function findingLine(f:ThemeFinding):string{return f.path?`${f.path}: ${f.message}`:f.message}
export function splitFindings(fs:ThemeFinding[]):{errors:ThemeFinding[];warnings:ThemeFinding[]}{
 return {errors:fs.filter(f=>f.severity==='error'),warnings:fs.filter(f=>f.severity==='warning')};
}

export function themeKindLabel(a:string):string{return a==='dark'?'Dark':a==='high-contrast'?'High contrast':'Light'}
