import {hrefFor,type Route} from '../../../../packages/ui/format';
import {Page} from '../ui';

type Destination={route:'notifications'|'updates'|'fields'|'templates'|'connections'|'import'|'appearance';label:string;detail:string;personOnly?:boolean};
const groups:{title:string;items:Destination[]}[]=[
 {title:'Personal',items:[{route:'notifications',label:'Notification preferences',detail:'Choose which notices appear in your inbox.'}]},
 {title:'Issue workflow',items:[
  {route:'fields',label:'Fields & readiness rules',detail:'Custom fields and requirements for moving work to Ready.'},
  {route:'templates',label:'Templates',detail:'Reusable briefs for new issues.'},
 ]},
 {title:'Workspace',items:[
  {route:'connections',label:'Connections',detail:'Usage collectors, T3 Code and credentials.'},
  {route:'import',label:'Import',detail:'Bring existing issues into this workspace.',personOnly:true},
  {route:'appearance',label:'Appearance',detail:'Preview and manage notebook themes.',personOnly:true},
 ]},
 {title:'This Mac',items:[{route:'updates',label:'Updates',detail:'This version of Tiimi, and checking for a newer one.',personOnly:true}]},
];

export const inSettings=(name:Route['name'])=>name==='settings'||groups.some(group=>group.items.some(item=>item.route===name));

export function Settings({human}:{human:boolean}){
 return <Page eyebrow="WORKSPACE" title="Settings">
  <div className="settings-groups">{groups.map(group=>
   <section key={group.title}><h2>{group.title}</h2><ul>
    {group.items.filter(item=>!item.personOnly||human).map(item=><li key={item.route}>
     <a href={hrefFor({name:item.route})}><strong>{item.label}</strong><small>{item.detail}</small><span aria-hidden="true">›</span></a>
    </li>)}
   </ul></section>
  )}</div>
 </Page>;
}
