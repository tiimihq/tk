import {afterEach,beforeEach,describe,expect,it,vi} from 'vitest';
import {render,screen,waitFor,within,cleanup} from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import {Appearance} from './views/Appearance';
import {PreviewBanner,ThemeProvider} from './theme';
import {DomTheme} from './domtheme';
import {App} from './App';
import {agentHello,fakeClient,human} from './testkit';
import {fromBase64,planTheme,THEME_VARS,toBase64,validThemeValue} from '../../../packages/ui/theme';
import {parseRoute,hrefFor} from '../../../packages/ui/format';
import type {CompiledTheme,ThemeActive,ThemeItem,ThemeList,ThemeReport} from '../../../packages/client';

const compiled=(o:Partial<CompiledTheme>={}):CompiledTheme=>({id:'acme.sunny',version:'1.0.0',appearance:'light',vars:{'--surface-paper':'#ffffff','--text-primary':'#000000'},fonts:[],...o});
const notebook:CompiledTheme={id:'tiimi.notebook',version:'1.0.0',appearance:'light',vars:{},fonts:[]};
const builtinActive:ThemeActive={theme:{id:'tiimi.notebook',version:'1.0.0'},builtin:true,compiled:notebook};
const item=(o:Partial<ThemeItem>={}):ThemeItem=>({id:'acme.sunny',publisher:'acme',name:'Sunny',version:'1.0.0',appearance:'light',description:'A bright look.',author:'Acme',license:'MIT',homepage:'',source:'',digest:'a'.repeat(64),bytes:1200,origin:'local',verified:false,installedAt:'2027-01-01T00:00:00.000000000Z',active:false,previous:false,...o});
const nb=(o:Partial<ThemeItem>={}):ThemeItem=>item({id:'tiimi.notebook',publisher:'tiimi',name:'Notebook',origin:'builtin',verified:true,description:'The default look.',active:true,installedAt:'',...o});
const list=(items:ThemeItem[],o:Partial<ThemeList>={}):ThemeList=>({items,active:{id:'tiimi.notebook',version:'1.0.0'},previous:null,...o});
const report=(o:Partial<ThemeReport>={}):ThemeReport=>({ok:true,summary:{id:'acme.sunny',publisher:'acme',name:'Sunny',version:'1.0.0',appearance:'light',description:'',author:'Acme',license:'MIT',homepage:'',source:'',digest:'b'.repeat(64),bytes:900},findings:[],contrast:[],compiled:compiled(),incompatible:false,...o});

function mount(c:Record<string,unknown>={},hello=human){
 const client=fakeClient({themes:async()=>list([nb()]),...c});
 render(<ThemeProvider client={client} hello={hello}><PreviewBanner/><Appearance client={client} hello={hello} tick={0} onChanged={()=>{}}/></ThemeProvider>);
 return client;
}
const root=()=>document.documentElement;
const prop=(n:string)=>root().style.getPropertyValue(n);

beforeEach(()=>{root().removeAttribute('style');root().removeAttribute('data-theme')});
afterEach(()=>{cleanup()});

describe('what may be put on the page',()=>{
 it('knows exactly the properties a theme may set, and the shape of each value',()=>{
  expect(THEME_VARS).toContain('--surface-paper');
  expect(validThemeValue('--surface-paper','#fff8e8')).toBe(true);
  expect(validThemeValue('--elevation-shadow','#49342624')).toBe(true);
  expect(validThemeValue('--font-body',"'DM Sans', sans-serif")).toBe(true);
  expect(validThemeValue('--font-body','"tiimi-theme-0123456789", sans-serif')).toBe(true);
  expect(validThemeValue('--decoration-paper-texture','url("data:image/png;base64,iVBORw0KGgo=")')).toBe(true);
  expect(validThemeValue('--decoration-paper-texture-size','128px')).toBe(true);
 });
 it('refuses anything else: other properties, other value shapes, anything that could carry a rule',()=>{
  for(const [n,v] of [['--surface-paper','red'],['--surface-paper','#fff;}body{display:none}'],['--surface-paper','url(https://e.example/x)'],['--surface-paper','var(--x)'],['--surface-paper','#FFF8E8'],
   ['--font-body','Arial'],['--font-body','"x"; background:url(//e.example)'],['--font-body',"'DM Sans'"],['--decoration-paper-texture','url(https://e.example/x.png)'],['--decoration-paper-texture','url("data:text/html;base64,PHNjcmlwdD4=")'],
   ['--decoration-paper-texture-size','100%'],['--decoration-paper-texture-size','1px;color:red'],['display','none'],['--evil','#ffffff'],['display','#ffffff'],['background','#ffffff'],['--surface-paper2','#ffffff'],['--surface-paper ','#ffffff']] as [string,string][])
   expect(validThemeValue(n,v),`${n}: ${v}`).toBe(false);
  expect(()=>planTheme(compiled({vars:{'--surface-paper':'#ffffff','position':'fixed'}}))).toThrow(/not allowed/);
  expect(()=>planTheme(compiled({fonts:[{role:'font.body',family:'Arial',format:'woff2',data:'AAAA'}]}))).toThrow(/font/);
  expect(()=>planTheme(compiled({fonts:[{role:'font.body',family:'tiimi-theme-0123456789',format:'ttf',data:'AAAA'}]}))).toThrow(/font/);
  expect(()=>planTheme(compiled({fonts:[{role:'font.body',family:'tiimi-theme-0123456789',format:'woff2',data:'AA AA'}]}))).toThrow(/font/);
  expect(()=>planTheme({} as CompiledTheme)).toThrow();
 });
 it('round-trips bytes through base64, including a few megabytes',()=>{
  const b=new Uint8Array(3<<20);for(let i=0;i<b.length;i++)b[i]=i*7;
  expect(fromBase64(toBase64(b))).toEqual(b);
 });
 it('keeps the route for appearance out of the tab strip and round-trips its address',()=>{
  expect(parseRoute('#/appearance')).toEqual({name:'appearance'});
  expect(hrefFor({name:'appearance'})).toBe('#/appearance');
 });
});

describe('putting a theme on the page',()=>{
 it('sets properties on one element and removes exactly those on clear',async()=>{
  const el=document.createElement('div');el.style.setProperty('--surface-paper','#111111');el.style.color='red';
  const t=new DomTheme(el,undefined);
  await t.apply(compiled());
  expect(el.style.getPropertyValue('--surface-paper')).toBe('#ffffff');
  expect(el.dataset.theme).toBe('acme.sunny');
  t.clear();
  expect(el.style.getPropertyValue('--surface-paper')).toBe('');
  expect(el.style.color).toBe('red');
  expect(el.dataset.theme).toBeUndefined();
 });
 it('replaces one theme with another without leaving the first one behind',async()=>{
  const el=document.createElement('div'),t=new DomTheme(el,undefined);
  await t.apply(compiled({vars:{'--surface-paper':'#ffffff','--text-muted':'#222222'}}));
  await t.apply(compiled({id:'acme.night',vars:{'--surface-paper':'#101010'}}));
  expect(el.style.getPropertyValue('--surface-paper')).toBe('#101010');
  expect(el.style.getPropertyValue('--text-muted')).toBe('');
 });
 it('leaves the current look untouched when a theme is not allowed or a font will not load',async()=>{
  const el=document.createElement('div'),t=new DomTheme(el,undefined);
  await t.apply(compiled());
  await expect(t.apply(compiled({vars:{'--surface-paper':'#ffffff','--x':'1'}}))).rejects.toThrow();
  expect(el.style.getPropertyValue('--surface-paper')).toBe('#ffffff');
  class Broken{constructor(){} load(){return Promise.reject(new Error('bad font data'))}}
  vi.stubGlobal('FontFace',Broken);
  const fonts={add:vi.fn(),delete:vi.fn()} as unknown as FontFaceSet;
  const t2=new DomTheme(el,fonts);
  await expect(t2.apply(compiled({vars:{'--surface-paper':'#abcdef'},fonts:[{role:'font.body',family:'tiimi-theme-0123456789',format:'woff2',data:'AAAA'}]}))).rejects.toThrow(/font/);
  expect(el.style.getPropertyValue('--surface-paper')).toBe('#ffffff');
  expect(fonts.add).not.toHaveBeenCalled();
  vi.unstubAllGlobals();
 });
 it('registers a bundled font under its own generated name and removes it again',async()=>{
  const made:string[]=[];
  class Ok{family:string;constructor(f:string){this.family=f;made.push(f)} load(){return Promise.resolve(this)}}
  vi.stubGlobal('FontFace',Ok);
  const added:unknown[]=[],removed:unknown[]=[];
  const fonts={add:(f:unknown)=>added.push(f),delete:(f:unknown)=>removed.push(f)} as unknown as FontFaceSet;
  const el=document.createElement('div'),t=new DomTheme(el,fonts);
  await t.apply(compiled({vars:{'--font-body':'"tiimi-theme-0123456789", sans-serif'},fonts:[{role:'font.body',family:'tiimi-theme-0123456789',format:'woff2',data:'AAAA'}]}));
  expect(made).toEqual(['tiimi-theme-0123456789']);expect(added).toHaveLength(1);
  t.clear();expect(removed).toHaveLength(1);
  vi.unstubAllGlobals();
 });
});

describe('the appearance screen',()=>{
 it('lists the built-in theme as in use, and an imported one as locally supplied and unverified',async()=>{
  mount({themes:async()=>list([nb(),item()])});
  const b=await screen.findByRole('group',{name:'Notebook 1.0.0'});
  expect(within(b).getByText('In use')).toBeInTheDocument();
  expect(within(b).queryByRole('button',{name:'REMOVE…'})).toBeNull();
  const s=screen.getByRole('group',{name:'Sunny 1.0.0'});
  expect(within(s).getByText(/Locally supplied · not verified by anyone/)).toBeInTheDocument();
  expect(within(s).queryByText(/Verified$/)).toBeNull();
  expect(screen.getByText(/cannot run code, reach the network, or change what Tiimi does/)).toBeInTheDocument();
 });
 it('uses a theme: asks the service, shows what it returns, and says so',async()=>{
  const u=userEvent.setup();
  const activateTheme=vi.fn(async()=>({theme:{id:'acme.sunny',version:'1.0.0'},builtin:false,compiled:compiled()}));
  mount({themes:async()=>list([nb(),item()]),activateTheme});
  await u.click(within(await screen.findByRole('group',{name:'Sunny 1.0.0'})).getByRole('button',{name:'USE'}));
  await waitFor(()=>expect(activateTheme).toHaveBeenCalledWith(expect.objectContaining({id:'acme.sunny',version:'1.0.0'})));
  expect(await screen.findByText('Now using Sunny 1.0.0.')).toBeInTheDocument();
  await waitFor(()=>expect(prop('--surface-paper')).toBe('#ffffff'));
 });
 it('previews without saving, offers keep and revert, and revert restores the exact prior look',async()=>{
  const u=userEvent.setup();
  const activateTheme=vi.fn();
  mount({themes:async()=>list([nb(),item()]),compiledTheme:async()=>compiled(),activateTheme});
  await u.click(within(await screen.findByRole('group',{name:'Sunny 1.0.0'})).getByRole('button',{name:'PREVIEW'}));
  expect(await screen.findByText('Previewing Sunny 1.0.0.')).toBeInTheDocument();
  expect(screen.getByRole('status')).toHaveTextContent('Nothing is saved');
  expect(prop('--surface-paper')).toBe('#ffffff');
  await u.click(screen.getByRole('button',{name:'REVERT'}));
  await waitFor(()=>expect(screen.queryByText(/Previewing/)).toBeNull());
  expect(prop('--surface-paper')).toBe('');
  expect(activateTheme).not.toHaveBeenCalled();
 });
 it('reverting a preview restores the theme the person had saved, not the default',async()=>{
  const u=userEvent.setup();
  const night=compiled({id:'acme.night',vars:{'--surface-paper':'#101010'}});
  mount({themes:async()=>list([nb({active:false}),item({active:true}),item({id:'acme.night',name:'Night'})],{active:{id:'acme.sunny',version:'1.0.0'}}),
   activeTheme:async()=>({theme:{id:'acme.sunny',version:'1.0.0'},builtin:false,compiled:compiled()}),compiledTheme:async()=>night});
  await waitFor(()=>expect(prop('--surface-paper')).toBe('#ffffff'));
  await u.click(within(await screen.findByRole('group',{name:'Night 1.0.0'})).getByRole('button',{name:'PREVIEW'}));
  await waitFor(()=>expect(prop('--surface-paper')).toBe('#101010'));
  await u.click(screen.getByRole('button',{name:'REVERT'}));
  await waitFor(()=>expect(prop('--surface-paper')).toBe('#ffffff'));
 });
 it('goes back with Escape, from anywhere',async()=>{
  const u=userEvent.setup();
  mount({themes:async()=>list([nb(),item()]),compiledTheme:async()=>compiled()});
  await u.click(within(await screen.findByRole('group',{name:'Sunny 1.0.0'})).getByRole('button',{name:'PREVIEW'}));
  await screen.findByText('Previewing Sunny 1.0.0.');
  await u.keyboard('{Escape}');
  await waitFor(()=>expect(screen.queryByText(/Previewing/)).toBeNull());
  expect(prop('--surface-paper')).toBe('');
 });
 it('keeps a previewed theme by choosing it',async()=>{
  const u=userEvent.setup();
  const activateTheme=vi.fn(async()=>({theme:{id:'acme.sunny',version:'1.0.0'},builtin:false,compiled:compiled()}));
  mount({themes:async()=>list([nb(),item()]),compiledTheme:async()=>compiled(),activateTheme});
  await u.click(within(await screen.findByRole('group',{name:'Sunny 1.0.0'})).getByRole('button',{name:'PREVIEW'}));
  await u.click(await screen.findByRole('button',{name:'KEEP THEME'}));
  await waitFor(()=>expect(activateTheme).toHaveBeenCalledTimes(1));
  await waitFor(()=>expect(screen.queryByText(/Previewing/)).toBeNull());
  expect(prop('--surface-paper')).toBe('#ffffff');
 });
 it('says plainly when a preview cannot be shown, and changes nothing',async()=>{
  const u=userEvent.setup();
  mount({themes:async()=>list([nb(),item()]),compiledTheme:async()=>compiled({vars:{'--surface-paper':'url(https://e.example)'}})});
  await u.click(within(await screen.findByRole('group',{name:'Sunny 1.0.0'})).getByRole('button',{name:'PREVIEW'}));
  expect(await screen.findByRole('alert')).toHaveTextContent(/not allowed/);
  expect(screen.queryByText(/Previewing/)).toBeNull();
  expect(prop('--surface-paper')).toBe('');
 });
 it('goes back to the theme before, and offers it by name',async()=>{
  const u=userEvent.setup();
  const activateTheme=vi.fn(async()=>builtinActive);
  const sunny=item({active:true});
  mount({themes:async()=>list([nb({active:false,previous:true}),sunny],{active:{id:'acme.sunny',version:'1.0.0'},previous:{id:'tiimi.notebook',version:'1.0.0'}}),activateTheme});
  await u.click(await screen.findByRole('button',{name:'GO BACK TO NOTEBOOK'}));
  await waitFor(()=>expect(activateTheme).toHaveBeenCalledWith(expect.objectContaining({id:'tiimi.notebook'})));
 });
 it('removes only after confirmation, and warns when the theme is in use',async()=>{
  const u=userEvent.setup();
  const removeTheme=vi.fn(async()=>builtinActive);
  mount({themes:async()=>list([nb({active:false}),item({active:true})],{active:{id:'acme.sunny',version:'1.0.0'}}),removeTheme});
  await u.click(await screen.findByRole('button',{name:'REMOVE…'}));
  expect(removeTheme).not.toHaveBeenCalled();
  expect(screen.getByText(/switches to the built-in Notebook first/)).toBeInTheDocument();
  await u.click(screen.getByRole('button',{name:'CANCEL'}));
  expect(removeTheme).not.toHaveBeenCalled();
  await u.click(screen.getByRole('button',{name:'REMOVE…'}));
  await u.click(screen.getByRole('button',{name:'CONFIRM REMOVE'}));
  await waitFor(()=>expect(removeTheme).toHaveBeenCalledWith(expect.objectContaining({id:'acme.sunny'})));
  expect(await screen.findByText('Removed Sunny.')).toBeInTheDocument();
 });
 it('shows a service refusal as it is',async()=>{
  const u=userEvent.setup();
  mount({themes:async()=>list([nb(),item()]),activateTheme:vi.fn(async()=>{throw Object.assign(new Error('theme_invalid: surface.paper: not a colour'),{code:'theme_invalid'})})});
  await u.click(within(await screen.findByRole('group',{name:'Sunny 1.0.0'})).getByRole('button',{name:'USE'}));
  expect(await screen.findByRole('alert')).toHaveTextContent('not a colour');
 });
 it('shows an agent nothing and asks for nothing',async()=>{
  const themes=vi.fn(async()=>list([nb()]));
  mount({themes},agentHello);
  expect(await screen.findByText('Only a person can change appearance.')).toBeInTheDocument();
  expect(themes).not.toHaveBeenCalled();
 });
 it('falls back to the built-in look and says why when the chosen theme cannot be shown',async()=>{
  const u=userEvent.setup();
  const resetTheme=vi.fn(async()=>builtinActive);
  mount({themes:async()=>list([nb(),item({active:true})]),activeTheme:async()=>({...builtinActive,fallback:'The chosen theme could not be used: the package is not valid'}),resetTheme});
  expect(await screen.findByText(/could not be used: the package is not valid/)).toBeInTheDocument();
  expect(prop('--surface-paper')).toBe('');
  await u.click(screen.getByRole('button',{name:'USE THE BUILT-IN NOTEBOOK',description:undefined}).closest('div')!.querySelector('button')!);
  await waitFor(()=>expect(resetTheme).toHaveBeenCalled());
 });
 it('switching to a theme that falls back leaves the built-in look, not the one before',async()=>{
  const u=userEvent.setup();
  const second={...builtinActive,fallback:'The chosen theme could not be used: the package is not valid'};
  let n=0;
  mount({themes:async()=>list([nb(),item(),item({id:'acme.other',name:'Other'})]),activateTheme:vi.fn(async()=>++n===1?{theme:{id:'acme.sunny',version:'1.0.0'},builtin:false,compiled:compiled()}:second)});
  await u.click(within(await screen.findByRole('group',{name:'Sunny 1.0.0'})).getByRole('button',{name:'USE'}));
  await waitFor(()=>expect(prop('--surface-paper')).toBe('#ffffff'));
  await u.click(within(screen.getByRole('group',{name:'Other 1.0.0'})).getByRole('button',{name:'USE'}));
  await waitFor(()=>expect(prop('--surface-paper')).toBe(''));
  expect(await screen.findByText(/could not be used/)).toBeInTheDocument();
 });
 it('a theme that cannot be put on the page takes the earlier look off too: the built-in one is what is shown',async()=>{
  const u=userEvent.setup();
  let n=0;
  mount({themes:async()=>list([nb(),item(),item({id:'acme.other',name:'Other'})]),activateTheme:vi.fn(async()=>++n===1?{theme:{id:'acme.sunny',version:'1.0.0'},builtin:false,compiled:compiled()}:{theme:{id:'acme.other',version:'1.0.0'},builtin:false,compiled:compiled({id:'acme.other',vars:{'--surface-paper':'red'}})})});
  await u.click(within(await screen.findByRole('group',{name:'Sunny 1.0.0'})).getByRole('button',{name:'USE'}));
  await waitFor(()=>expect(prop('--surface-paper')).toBe('#ffffff'));
  await u.click(within(screen.getByRole('group',{name:'Other 1.0.0'})).getByRole('button',{name:'USE'}));
  expect(await screen.findByText(/so the built-in Notebook is in use/)).toBeInTheDocument();
  expect(prop('--surface-paper')).toBe('');
 });
 it('applies the chosen theme when the app starts',async()=>{
  mount({themes:async()=>list([nb({active:false}),item({active:true})],{active:{id:'acme.sunny',version:'1.0.0'}}),activeTheme:async()=>({theme:{id:'acme.sunny',version:'1.0.0'},builtin:false,compiled:compiled()})});
  await waitFor(()=>expect(prop('--surface-paper')).toBe('#ffffff'));
 });
 it('drops back to the built-in look at once if the chosen theme cannot be put on the page',async()=>{
  mount({themes:async()=>list([nb(),item({active:true})]),activeTheme:async()=>({theme:{id:'acme.sunny',version:'1.0.0'},builtin:false,compiled:compiled({vars:{'--surface-paper':'red'}})})});
  expect(await screen.findByText(/could not be shown, so the built-in Notebook is in use/)).toBeInTheDocument();
  expect(prop('--surface-paper')).toBe('');
 });
});

describe('importing a package',()=>{
 const pick=async(u:ReturnType<typeof userEvent.setup>,bytes:BlobPart='PK',name='sunny.tiimi-theme')=>{
  const input=document.querySelector('input[type=file]') as HTMLInputElement;
  await u.upload(input,new File([bytes],name));
 };
 it('sends the file for checking first, shows what was found, and installs nothing yet',async()=>{
  const u=userEvent.setup();
  const inspectTheme=vi.fn(async()=>report()),installTheme=vi.fn();
  mount({inspectTheme,installTheme});
  await screen.findByRole('group',{name:'Notebook 1.0.0'});
  await pick(u,'hello');
  await waitFor(()=>expect(inspectTheme).toHaveBeenCalledWith({archive:btoa('hello')}));
  expect(await screen.findByText(/Valid. Tiimi would accept this package/)).toBeInTheDocument();
  expect(screen.getByText('Sunny 1.0.0')).toBeInTheDocument();
  expect(installTheme).not.toHaveBeenCalled();
 });
 it('refuses an invalid package: says why, and offers no install',async()=>{
  const u=userEvent.setup();
  mount({inspectTheme:async()=>report({ok:false,compiled:null,findings:[{severity:'error',code:'bad_value',path:'surface.paper',message:'surface.paper: a colour is written #rgb, #rrggbb or #rrggbbaa.'}]})});
  await screen.findByRole('group',{name:'Notebook 1.0.0'});
  await pick(u);
  expect(await screen.findByText('Tiimi would refuse this package.')).toBeInTheDocument();
  expect(screen.getByText(/a colour is written #rgb/)).toBeInTheDocument();
  expect(screen.getByRole('button',{name:'INSTALL'})).toBeDisabled();
  expect(screen.getByRole('button',{name:'INSTALL AND USE'})).toBeDisabled();
  expect(screen.getByRole('button',{name:'PREVIEW'})).toBeDisabled();
 });
 it('says a package is incompatible rather than broken',async()=>{
  const u=userEvent.setup();
  mount({inspectTheme:async()=>report({ok:false,compiled:null,incompatible:true,findings:[{severity:'error',code:'incompatible_theme_api',message:'This package needs theme API ^2.0.0; this app implements 1.0.0.'}]})});
  await screen.findByRole('group',{name:'Notebook 1.0.0'});
  await pick(u);
  expect(await screen.findByText(/cannot use this package, though nothing else is wrong/)).toBeInTheDocument();
  expect(screen.queryByText('Tiimi would refuse this package.')).toBeNull();
 });
 it('shows warnings and the readability table, marking required and advisory pairs apart',async()=>{
  const u=userEvent.setup();
  mount({inspectTheme:async()=>report({findings:[{severity:'warning',code:'low_contrast_advisory',path:'text.muted on surface.cover',message:'text.muted on surface.cover is 3.81:1; at least 4.5:1 is needed to read it.'}],
   contrast:[{text:'text.primary',on:'surface.paper',ratio:11.01,min:4.5,required:true,pass:true},{text:'text.muted',on:'surface.cover',ratio:3.81,min:4.5,required:false,pass:false},{text:'text.muted',on:'surface.card',ratio:3,min:4.5,required:true,pass:false}]})});
  await screen.findByRole('group',{name:'Notebook 1.0.0'});
  await pick(u);
  expect(await screen.findByText(/1 warning\)/)).toBeInTheDocument();
  expect(screen.getByText(/3.81:1; at least 4.5:1/)).toBeInTheDocument();
  await u.click(screen.getByText(/Readability \(2 below the target\)/));
  expect(screen.getByText('Passes')).toBeInTheDocument();
  expect(screen.getByText('Below target (advice)')).toBeInTheDocument();
  expect(screen.getByText('Fails (required)')).toBeInTheDocument();
 });
 it('installs a valid package without switching to it',async()=>{
  const u=userEvent.setup();
  const installTheme=vi.fn(async()=>item()),activateTheme=vi.fn();
  mount({inspectTheme:async()=>report(),installTheme,activateTheme});
  await screen.findByRole('group',{name:'Notebook 1.0.0'});
  await pick(u,'xyz');
  await u.click(await screen.findByRole('button',{name:'INSTALL'}));
  await waitFor(()=>expect(installTheme).toHaveBeenCalledWith(expect.objectContaining({archive:btoa('xyz')})));
  expect(await screen.findByText('Installed Sunny. It is not in use yet.')).toBeInTheDocument();
  expect(activateTheme).not.toHaveBeenCalled();
 });
 it('installs and uses in one step when asked',async()=>{
  const u=userEvent.setup();
  const installTheme=vi.fn(async()=>item()),activateTheme=vi.fn(async()=>({theme:{id:'acme.sunny',version:'1.0.0'},builtin:false,compiled:compiled()}));
  mount({inspectTheme:async()=>report(),installTheme,activateTheme});
  await screen.findByRole('group',{name:'Notebook 1.0.0'});
  await pick(u);
  await u.click(await screen.findByRole('button',{name:'INSTALL AND USE'}));
  await waitFor(()=>expect(activateTheme).toHaveBeenCalledTimes(1));
  expect(await screen.findByText('Installed and now using Sunny.')).toBeInTheDocument();
  await waitFor(()=>expect(prop('--surface-paper')).toBe('#ffffff'));
 });
 it('previews an imported package before anything is installed, and keeping it installs then uses it',async()=>{
  const u=userEvent.setup();
  const installTheme=vi.fn(async()=>item()),activateTheme=vi.fn(async()=>({theme:{id:'acme.sunny',version:'1.0.0'},builtin:false,compiled:compiled()}));
  mount({inspectTheme:async()=>report(),installTheme,activateTheme});
  await screen.findByRole('group',{name:'Notebook 1.0.0'});
  await pick(u);
  await u.click(await screen.findByRole('button',{name:'PREVIEW'}));
  await screen.findByText('Previewing Sunny 1.0.0.');
  expect(prop('--surface-paper')).toBe('#ffffff');
  expect(installTheme).not.toHaveBeenCalled();
  await u.click(screen.getByRole('button',{name:'KEEP THEME'}));
  await waitFor(()=>expect(installTheme).toHaveBeenCalledTimes(1));
  expect(activateTheme).toHaveBeenCalledTimes(1);
 });
 it('reverting a preview of an imported package installs nothing',async()=>{
  const u=userEvent.setup();
  const installTheme=vi.fn();
  mount({inspectTheme:async()=>report(),installTheme});
  await screen.findByRole('group',{name:'Notebook 1.0.0'});
  await pick(u);
  await u.click(await screen.findByRole('button',{name:'PREVIEW'}));
  await u.click(await screen.findByRole('button',{name:'REVERT'}));
  expect(installTheme).not.toHaveBeenCalled();
  expect(prop('--surface-paper')).toBe('');
 });
 it('does not send a file that is too big, and says so',async()=>{
  const u=userEvent.setup();
  const inspectTheme=vi.fn();
  mount({inspectTheme});
  await screen.findByRole('group',{name:'Notebook 1.0.0'});
  const input=document.querySelector('input[type=file]') as HTMLInputElement;
  const big=new File(['x'],'big.tiimi-theme');Object.defineProperty(big,'size',{value:5<<20});
  await u.upload(input,big);
  expect(await screen.findByRole('alert')).toHaveTextContent(/at most 4,194,304/);
  expect(inspectTheme).not.toHaveBeenCalled();
 });
 it('can discard a checked package',async()=>{
  const u=userEvent.setup();
  mount({inspectTheme:async()=>report()});
  await screen.findByRole('group',{name:'Notebook 1.0.0'});
  await pick(u);
  await u.click(await screen.findByRole('button',{name:'DISCARD'}));
  expect(screen.queryByRole('button',{name:'INSTALL'})).toBeNull();
 });
});

describe('where appearance lives in the app',()=>{
 it('opens from Settings for a person',async()=>{
  const u=userEvent.setup();
  const client=fakeClient({themes:async()=>list([nb()])});
  location.hash='';
  render(<App client={client}/>);
  await u.click(await screen.findByRole('button',{name:'Settings'}));
  const b=await screen.findByRole('link',{name:/^Appearance/});
  expect(within(screen.getByRole('navigation',{name:'Workspace navigation'})).queryByText(/Appearance/)).toBeNull();
  await u.click(b);
  expect(location.hash).toBe('#/appearance');
  expect(await screen.findByText('How Tiimi looks.')).toBeInTheDocument();
  location.hash='';
  cleanup();
  render(<App client={fakeClient({hello:async()=>agentHello})}/>);
  await screen.findByText('● Local');
  await u.click(screen.getByRole('button',{name:'Settings'}));
  expect(screen.queryByRole('link',{name:/^Appearance/})).toBeNull();
 });
});
