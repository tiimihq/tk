import {afterEach,describe,expect,it,vi} from 'vitest';
import {cleanup,render,screen,within} from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import * as ui from './ui';
import {Gallery,SHOWN} from './Gallery';
import {readFileSync} from 'node:fs';
import {resolve} from 'node:path';

afterEach(()=>cleanup());

describe('the component gallery',()=>{
 it('shows every shared component, so none can be added without a place to look at it',()=>{
  const exported=Object.entries(ui).filter(([,v])=>typeof v==='function').map(([k])=>k).sort();
  expect([...SHOWN].sort()).toEqual(exported);
  const src=readFileSync(resolve(__dirname,'Gallery.tsx'),'utf8');
  for(const name of SHOWN)expect(src,name).toMatch(new RegExp(`<${name}[ >/]`));
 });
 it('shows each button in each state, and a pending one is announced and cannot be sent twice',()=>{
  render(<Gallery/>);
  for(const tone of ['plain','primary','danger']){
   const g=screen.getByRole('group',{name:`${tone} buttons`});
   const [normal,disabled,pending]=within(g).getAllByRole('button');
   expect(normal).toBeEnabled();expect(disabled).toBeDisabled();
   expect(pending).toBeDisabled();expect(pending).toHaveAttribute('aria-busy','true');expect(pending).toHaveClass('pending');
  }
  expect(screen.getByRole('alert')).toHaveTextContent('An error or a refusal');
  expect(screen.getByRole('status')).toHaveTextContent('A status');
  expect(screen.getByRole('button',{name:'Backlog'})).toBeDisabled();
  expect(screen.getByRole('button',{name:'Issues'})).toHaveAttribute('aria-current','page');
  expect(screen.getAllByText('(agent)').length).toBeGreaterThan(0);
  expect(screen.getByText(/· deactivated/)).toBeInTheDocument();
  expect(screen.getByRole('table',{name:'Example meter list'})).toBeInTheDocument();
 });
 it('lets a busy button settle back to an ordinary one',async()=>{
  const u=userEvent.setup();
  const onClick=vi.fn();
  const {rerender}=render(<ui.Button busy onClick={onClick}>SAVE</ui.Button>);
  await u.click(screen.getByRole('button',{name:'SAVE'}));
  expect(onClick).not.toHaveBeenCalled();
  rerender(<ui.Button onClick={onClick}>SAVE</ui.Button>);
  const b=screen.getByRole('button',{name:'SAVE'});
  expect(b).not.toHaveAttribute('aria-busy');expect(b).not.toHaveClass('pending');
  await u.click(b);expect(onClick).toHaveBeenCalledTimes(1);
  rerender(<ui.Button disabled onClick={onClick}>SAVE</ui.Button>);
  expect(screen.getByRole('button',{name:'SAVE'})).not.toHaveAttribute('aria-busy');
 });
});

describe('font licences in the app',()=>{
 it('lists every bundled font with its role, and reads its licence from the app’s own files when opened',async()=>{
  const {FontLicence,BUILTIN_FONTS}=await import('./views/Appearance');
  expect(BUILTIN_FONTS.map(f=>f.name)).toEqual(['Caveat','DM Sans','Space Mono']);
  const fetchMock=vi.fn(async(url:string)=>({ok:true,text:async()=>`licence text for ${url}`}));
  vi.stubGlobal('fetch',fetchMock);
  render(<FontLicence font={BUILTIN_FONTS[1]}/>);
  const d=screen.getByText(/DM Sans/).closest('details')!;
  expect(fetchMock).not.toHaveBeenCalled(); // nothing is read until it is opened
  d.open=true;d.dispatchEvent(new Event('toggle'));
  expect(await screen.findByText('licence text for ./licenses/DM-Sans-OFL.txt')).toBeInTheDocument();
  cleanup();
  vi.stubGlobal('fetch',vi.fn(async()=>({ok:false,text:async()=>''})));
  render(<FontLicence font={BUILTIN_FONTS[0]}/>);
  const d2=screen.getByText(/Caveat/).closest('details')!;
  d2.open=true;d2.dispatchEvent(new Event('toggle'));
  expect(await screen.findByText('The licence file could not be read (Caveat-OFL.txt).')).toBeInTheDocument();
  vi.unstubAllGlobals();
 });
});
