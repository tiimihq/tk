// Comments and mentions on an issue (B042).
import {afterEach,describe,expect,it,vi} from 'vitest';
import {cleanup,render,screen,waitFor,within} from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import {agent,fakeClient,issue,person} from './testkit';
import {Comments,mentionAt,mentionsIn} from './views/Comments';
import type {Comment} from '../../../packages/client';

afterEach(()=>cleanup());

const team=[person(),agent(),person({id:'p2',name:'Zoë'})];
const comment=(o:Partial<Comment>={}):Comment=>({id:'c1',issueId:'i1',authorId:'p1',body:'First',mentions:[],at:'2027-01-01T00:00:00.000000000Z',origin:'native',...o});

describe('reading mentions in text',()=>{
 it('finds the @word at the caret, in any script, and only at a word start',()=>{
  expect(mentionAt('Thanks @At',10)).toEqual({start:7,query:'At'});
  expect(mentionAt('@',1)).toEqual({start:0,query:''});
  expect(mentionAt('ping @Zo',8)).toEqual({start:5,query:'Zo'});
  expect(mentionAt('mail me@example',15)).toBeNull(); // not an e-mail address
  expect(mentionAt('@Atlas done',11)).toBeNull(); // the caret has moved past it
 });
 it('keeps only the chosen names still in the text, whole',()=>{
  const chosen=new Map([['Atlas','a1'],['Zoë','p2'],['Maya','p1']]);
  expect(mentionsIn('@Atlas and @Zoë, look',chosen)).toEqual(['a1','p2']);
  expect(mentionsIn('@Atlasian is not Atlas',chosen)).toEqual([]);
  expect(mentionsIn('Maya without the at sign',chosen)).toEqual([]);
 });
});

describe('the comments on an issue',()=>{
 it('shows them oldest first, rendered as Markdown, with who they mentioned and what was imported',async()=>{
  const client=fakeClient({comments:vi.fn(async()=>[comment({body:'Is this **urgent**?',mentions:['a1']}),comment({id:'c2',authorId:'a1',body:'No.',origin:'import'})])});
  render(<Comments client={client} issue={issue()} team={team} tick={0} canComment/>);
  const items=await screen.findAllByRole('listitem');
  expect(items[0]).toHaveTextContent(/Maya.*mentioned Atlas/);
  expect(within(items[0]).getByText('urgent').closest('strong')).not.toBeNull();
  expect(within(items[1]).getByText('imported')).toBeInTheDocument();
  expect(screen.getByText('Comments (2)')).toBeInTheDocument();
 });
 it('mentions a teammate chosen from the suggestions, posts with ⌘↩, and keeps one request across a retry',async()=>{
  const u=userEvent.setup();
  let n=0;
  const addComment=vi.fn(async(i:{body:string;mentions:string[]})=>{if(n++===0)throw new Error('unavailable: The service is busy.');return comment({id:'c9',body:i.body,mentions:i.mentions})});
  render(<Comments client={fakeClient({comments:async()=>[],addComment})} issue={issue()} team={team} tick={0} canComment/>);
  const box=await screen.findByLabelText('Add a comment');
  await u.type(box,'Thanks @at');
  const list=screen.getByRole('listbox',{name:'Teammates to mention'});
  expect(within(list).getAllByRole('option')).toHaveLength(1);
  expect(box).toHaveAttribute('aria-activedescendant',within(list).getByRole('option').id);
  await u.keyboard('{Enter}');
  expect(box).toHaveValue('Thanks @Atlas ');
  expect(screen.queryByRole('listbox')).toBeNull();
  await u.type(box,'and @');
  await u.keyboard('{ArrowDown}{ArrowDown}{Enter}'); // the third suggestion: Zoë
  expect(box).toHaveValue('Thanks @Atlas and @Zoë ');
  expect(screen.getByText('Tells Atlas, Zoë in their inbox.')).toBeInTheDocument();
  await u.keyboard('{Meta>}{Enter}{/Meta}');
  expect(await screen.findByText('The service is busy.')).toBeInTheDocument();
  await u.click(screen.getByRole('button',{name:'POST'}));
  await waitFor(()=>expect(addComment).toHaveBeenCalledTimes(2));
  const [a,b]=addComment.mock.calls.map(c=>(c as unknown[])[0] as {operationId:string;body:string;mentions:string[];issueId:string});
  expect(a.operationId).toBe(b.operationId);
  expect(b).toMatchObject({issueId:'i1',body:'Thanks @Atlas and @Zoë',mentions:['a1','p2']});
  expect(await screen.findByText('Thanks @Atlas and @Zoë')).toBeInTheDocument();
  expect(box).toHaveValue('');
 });
 it('drops a mention whose name was deleted before posting, and Escape closes the suggestions',async()=>{
  const u=userEvent.setup();
  const addComment=vi.fn(async(i:{body:string})=>comment({body:i.body}));
  render(<Comments client={fakeClient({comments:async()=>[],addComment})} issue={issue()} team={team} tick={0} canComment/>);
  const box=await screen.findByLabelText('Add a comment');
  await u.type(box,'@Ma');
  await u.click(screen.getByRole('option',{name:/Maya/}));
  expect(box).toHaveValue('@Maya ');
  await u.clear(box);
  await u.type(box,'Never mind @');
  expect(screen.getByRole('listbox')).toBeInTheDocument();
  await u.keyboard('{Escape}');
  expect(screen.queryByRole('listbox')).toBeNull();
  await u.click(screen.getByRole('button',{name:'POST'}));
  await waitFor(()=>expect(addComment).toHaveBeenCalledWith(expect.objectContaining({body:'Never mind @',mentions:[]})));
 });
 it('keeps typing where it is after a mention is chosen, however slow the screen is',async()=>{
  const u=userEvent.setup();
  // A busy machine runs animation frames late; the caret must not depend on one.
  const raf=vi.spyOn(window,'requestAnimationFrame').mockImplementation(cb=>window.setTimeout(()=>cb(0),60));
  try{
   render(<Comments client={fakeClient({comments:async()=>[]})} issue={issue()} team={team} tick={0} canComment/>);
   const box=await screen.findByLabelText('Add a comment');
   await u.type(box,'@At');
   await u.keyboard('{Enter}x');
   await new Promise(r=>setTimeout(r,100));
   await u.keyboard('y');
   expect(box).toHaveValue('@Atlas xy');
  }finally{raf.mockRestore()}
 });
 it('lets someone who cannot edit read, but not write',async()=>{
  render(<Comments client={fakeClient({comments:async()=>[comment()]})} issue={issue()} team={team} tick={0} canComment={false}/>);
  expect(await screen.findByText('First')).toBeInTheDocument();
  expect(screen.queryByLabelText('Add a comment')).toBeNull();
 });
});

describe('a mention in the inbox',()=>{
 it('quotes the comment it came from',async()=>{
  const {InboxRow}=await import('./views/Inbox');
  render(<InboxRow n={{id:'n1',kind:'mentioned',summary:'Maya mentioned you on TI-2',issueId:'i2',issueKey:'TI-2',issueTitle:'Persist drafts',subjectKind:'issue',subjectId:'i2',createdAt:'2027-01-01T00:00:00.000000000Z',read:false,done:false,cursor:'1',detail:{excerpt:'@Atlas can you check the crash case?',commentId:'c1'}}} now={Date.parse('2027-01-01T01:00:00Z')} busy={false} onRead={()=>{}} onDone={()=>{}} onOpen={()=>{}}/>);
  const row=screen.getByRole('article',{name:'Maya mentioned you on TI-2'});
  expect(within(row).getByText('Mention')).toBeInTheDocument();
  expect(within(row).getByText('Their comment')).toBeInTheDocument();
  expect(row.textContent).toContain('@Atlas can you check the crash case?');
 });
});
