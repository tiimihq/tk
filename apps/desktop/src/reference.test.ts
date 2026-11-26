import {describe,expect,it} from 'vitest';
import {createHash} from 'node:crypto';
import {existsSync,readFileSync} from 'node:fs';
import {resolve} from 'node:path';
import {componentRules,declarations,ENTRIES,norm,PALETTE,REFERENCE,translate} from '../../../packages/ui/reference';
import {THEME_VARS} from '../../../packages/ui/theme';

const css=readFileSync(resolve(__dirname,'../../../packages/ui/notebook.css'),'utf8');
const ours=declarations(css);
// The tracked copy inside the repository, so the check runs in any checkout.
const designFile=resolve(__dirname,'../../..',REFERENCE.file);

describe('the Notebook reference (B014)',()=>{
 it('keeps every reference colour, under its role name',()=>{
  const root=ours.get(':root')!;
  for(const p of PALETTE)expect(root.get(p.token),`${p.ref} → ${p.token}`).toBe(p.value);
 });
 it('reproduces each pinned reference declaration, or records why it differs',()=>{
  const drift:string[]=[];
  for(const e of ENTRIES){
   const sel=e.ours??e.ref.selector,got=ours.get(sel)?.get(e.ref.prop);
   const want=e.adjusted?norm(e.adjusted.value):norm(translate(e.ref.value));
   if(got!==want)drift.push(`${e.component}: ${sel} { ${e.ref.prop} } is ${got??'missing'}, expected ${want}${e.adjusted?' (adjusted)':''}`);
  }
  expect(drift).toEqual([]);
 });
 it('sets column titles in the small body face, as the reference does, even though the board renders them as headings',()=>{
  expect(ours.get('.colhead')?.get('font-family')).toBe('var(--font-body)');
  expect(ours.get('button')?.get('color')).toBe('inherit'); // controls take the theme's text colour
  expect(ours.get('a.raised')?.get('color')).toBe('var(--text-primary)'); // a link drawn as a button reads as one
  // Links take the theme's text colour (readable on every surface by the theme rules) and are underlined, not just coloured.
  expect(ours.get('a')?.get('color')).toBe('var(--text-primary)');
  expect(ours.get('a')?.get('text-decoration')).toBe('underline');
  expect(ours.get('a.raised')?.get('text-decoration')).toBe('none');
  expect(ours.get('a.project-card')?.get('text-decoration')).toBe('none');
  // B022: checkboxes sit beside their words (not the text-field block), and a dark theme draws native controls dark.
  expect(ours.get('input[type=checkbox]')?.get('display')).toBe('inline-block');
  expect(ours.get('label.check')?.get('display')).toBe('flex');
  expect(ours.get(':root[data-appearance=dark]')?.get('color-scheme')).toBe('dark');
  expect(ours.get(':root')?.get('color-scheme')).toBe('light'); // Notebook's controls stay light when macOS is dark
  expect(ours.get('[hidden]')?.get('display')).toBe('none'); // a hidden file picker stays hidden whatever display inputs get
 });
 it('records every adjustment with a reason, and adjusts only what differs',()=>{
  for(const e of ENTRIES.filter(x=>x.adjusted)){
   expect(e.adjusted!.why.length).toBeGreaterThan(20);
   expect(norm(e.adjusted!.value)).not.toBe(norm(translate(e.ref.value)));
  }
 });
 it.skipIf(!existsSync(designFile))('was copied from the approved file, unchanged',()=>{
  const raw=readFileSync(designFile);
  expect(createHash('sha256').update(raw).digest('hex')).toBe(REFERENCE.sha256);
  const refDecls=declarations([...raw.toString('utf8').matchAll(/<style[^>]*>([\s\S]*?)<\/style>/g)].map(m=>m[1]).join('').replace(/#eng /g,'').replace(/#eng\{/g,'#eng{'));
  for(const e of ENTRIES)expect(refDecls.get(e.ref.selector)?.get(e.ref.prop),`${e.ref.selector} ${e.ref.prop}`).toBe(norm(e.ref.value));
  const root=refDecls.get(':root')!;
  for(const p of PALETTE)expect(root.get(p.ref)).toBe(p.value);
 });
});

describe('theme-ready components',()=>{
 it('gives muted text the primary colour on every coloured surface, where muted is too faint (B022)',()=>{
  const plain=css.replace(/\/\*[\s\S]*?\*\//g,'');
  const coloured=new Set<string>(),muted=new Set<string>();
  let override='';
  for(const m of plain.matchAll(/([^{}]+)\{([^{}]*)\}/g)){
   const sel=m[1].trim(),body=m[2],parts=sel.startsWith(':is(')?[]:sel.split(',').map(x=>x.trim());
   if(/background(-color)?:\s*var\(--(state-[a-z]+|surface-cover|action-primary|decoration-cover-[a-z]+)\)/.test(body))parts.forEach(x=>coloured.add(x));
   if(/(^|;)\s*color:\s*var\(--text-muted\)/.test(body))parts.filter(x=>!x.includes('planned')).forEach(x=>muted.add(x));
   if(sel.startsWith(':is(')&&body.trim()==='color:var(--text-primary)')override=sel;
  }
  const lists=[...override.matchAll(/:is\(([^)]*(?:\([^)]*\)[^)]*)*)\)/g)].map(m=>new Set(m[1].split(',')));
  expect(lists.length).toBe(6); // C M, C M (on itself), M C (a coloured surface inside muted text)
  for(const c of coloured)for(const i of [0,2,5])expect(lists[i].has(c),c).toBe(true);
  for(const t of muted)for(const i of [1,3,4])expect(lists[i].has(t),t).toBe(true);
  expect(coloured.size).toBeGreaterThan(20);expect(muted.size).toBeGreaterThan(10);
 });
 it('never writes a colour in a component rule: every colour comes from a token a theme can set',()=>{
  const literal=/#[0-9a-fA-F]{3,8}\b|rgba?\(|hsla?\(|(?<![-\w])(white|black|red|blue|green|gray|grey)(?![-\w])/;
  const bad=componentRules(css).filter(r=>literal.test(r.body.replace(/var\([^)]*\)/g,''))).map(r=>`${r.selector}{${r.body}}`);
  expect(bad).toEqual([]);
 });
 it('uses only custom properties that exist, and every themeable one has a default',()=>{
  const defined=new Set<string>();
  for(const [sel,m] of ours)if(sel===':root')for(const k of m.keys())if(k.startsWith('--'))defined.add(k);
  const used=new Set([...css.matchAll(/var\((--[a-z0-9-]+)\)/g)].map(m=>m[1])); // a var() with its own fallback needs no default
  for(const v of used)expect(defined.has(v),`${v} is used but has no default`).toBe(true);
  for(const v of THEME_VARS.filter(v=>!v.startsWith('--decoration-paper-texture')))expect(defined.has(v),`${v} has no default`).toBe(true);
 });
});

describe('offline fonts and their licences',()=>{
 const pkg=JSON.parse(readFileSync(resolve(__dirname,'../package.json'),'utf8'));
 const fonts=Object.keys(pkg.dependencies).filter(n=>n.startsWith('@fontsource/'));
 it('loads nothing from the network',()=>{
  for(const f of ['../../../packages/ui/notebook.css','./fonts.css','../index.html','../fixture.html']){
   const s=readFileSync(resolve(__dirname,f),'utf8');
   expect(s,f).not.toMatch(/https?:\/\/|\/\/fonts\.|@import url\(/);
  }
 });
 it('bundles each font family it uses and ships its licence with the app',()=>{
  expect(fonts.sort()).toEqual(['@fontsource/caveat','@fontsource/dm-sans','@fontsource/space-mono']);
  const fontsCss=readFileSync(resolve(__dirname,'fonts.css'),'utf8');
  for(const f of fonts)expect(fontsCss).toContain(`@import '${f}/`);
  for(const [file,name] of [['Caveat-OFL.txt','Caveat'],['DM-Sans-OFL.txt','DM Sans'],['Space-Mono-OFL.txt','Space Mono']]){
   const lic=readFileSync(resolve(__dirname,'../public/licenses',file),'utf8');
   expect(lic,file).toContain('SIL Open Font License, Version 1.1');
   expect(lic.length).toBeGreaterThan(3000);
   void name;
  }
 });
});
