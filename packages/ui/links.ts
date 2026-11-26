// Deep links (B020): tiimi:// addresses that open Tiimi at a place, from a browser, a chat or another app.
//
//   tiimi://issue/TI-12                      an issue in whichever workspace is open
//   tiimi://w/<workspace id>/issue/TI-12     an issue in a particular workspace
//   tiimi://w/<workspace id>                 a workspace
//   tiimi://capture?title=…&description=…    the capture box, filled in (nothing is created until a person saves)
//   tiimi://<screen>                         a screen: issues, inbox, projects, sprints, reviews, teammates, usage,
//                                            analytics, connections, fields, templates, workspaces, appearance, import
//
// A link is data from outside: it is parsed strictly, it can only open a place or fill a box, and anything it does
// not understand is said, never guessed. A link for another workspace never switches without asking.

export const SCREENS=['issues','backlog','inbox','projects','sprints','reviews','teammates','usage','analytics','connections','fields','templates','workspaces','appearance','import','settings','notifications'] as const;
export type Screen=typeof SCREENS[number];

export type Link=
 {kind:'issue';workspaceId?:string;issue:string}|
 {kind:'workspace';workspaceId:string}|
 {kind:'capture';title:string;description:string}|
 {kind:'screen';screen:Screen}|
 {kind:'invalid';reason:string};

const MAX_LINK=4096;
const ISSUE=/^[A-Za-z][A-Za-z0-9]{0,9}-\d{1,7}$|^[0-9a-f-]{36}$/;
const WORKSPACE=/^[0-9a-f-]{36}$/;

/** Reads a tiimi:// link. */
export function parseLink(raw:string):Link{
 if(raw.length>MAX_LINK)return {kind:'invalid',reason:'The link is too long.'};
 let u:URL;
 try{u=new URL(raw.trim())}catch{return {kind:'invalid',reason:'That is not a link.'}}
 if(u.protocol!=='tiimi:')return {kind:'invalid',reason:'Only tiimi:// links open Tiimi.'};
 if(u.username||u.password)return {kind:'invalid',reason:'The link carries a login, which Tiimi links never do.'};
 // tiimi://issue/TI-12 parses with "issue" as the host; join host and path into one list of parts.
 let parts:string[];
 try{parts=[u.hostname,...u.pathname.split('/')].filter(Boolean).map(decodeURIComponent)}catch{return {kind:'invalid',reason:'The link is not written correctly.'}}
 let workspaceId:string|undefined;
 if(parts[0]==='w'){
  if(!parts[1]||!WORKSPACE.test(parts[1]))return {kind:'invalid',reason:'The workspace in the link is not one Tiimi can read.'};
  workspaceId=parts[1];parts=parts.slice(2);
  if(!parts.length)return {kind:'workspace',workspaceId};
 }
 const [what,arg,...rest]=parts;
 if(rest.length)return {kind:'invalid',reason:'The link has more in it than Tiimi understands.'};
 if(what==='issue'){
  if(!arg||!ISSUE.test(arg))return {kind:'invalid',reason:'The issue in the link is not an issue number such as TI-12.'};
  const issue=arg.length===36?arg.toLowerCase():arg.toUpperCase();
  return workspaceId?{kind:'issue',workspaceId,issue}:{kind:'issue',issue};
 }
 if(what==='capture'&&!arg&&!workspaceId){
  const title=(u.searchParams.get('title')??'').slice(0,500),description=(u.searchParams.get('description')??'').slice(0,100000);
  return {kind:'capture',title,description};
 }
 if((SCREENS as readonly string[]).includes(what)&&!arg&&!workspaceId)return {kind:'screen',screen:what as Screen};
 return {kind:'invalid',reason:`Tiimi does not know how to open “${what??''}”.`};
}

/** The link to an issue, naming its workspace so it opens the right one. */
export const issueLink=(workspaceId:string,identifier:string)=>`tiimi://w/${encodeURIComponent(workspaceId)}/issue/${encodeURIComponent(identifier)}`;
