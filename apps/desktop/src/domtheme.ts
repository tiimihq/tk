import type {CompiledTheme} from '../../../packages/client';
import {fromBase64,planTheme} from '../../../packages/ui/theme';

/**
 * Puts a compiled theme on the page and takes it off again. It sets custom properties on one element and
 * registers fonts; it never adds a stylesheet, a script, a link or an element. Everything is checked first
 * (planTheme) and fonts are loaded before the page is touched, so a theme that cannot be shown leaves the
 * current look exactly as it was.
 */
export class DomTheme {
 private names:string[]=[];
 private faces:FontFace[]=[];
 constructor(private el:HTMLElement=document.documentElement,private fonts:FontFaceSet|undefined=typeof document!=='undefined'?document.fonts:undefined){}

 async apply(c:CompiledTheme):Promise<void>{
  const plan=planTheme(c);
  const faces:FontFace[]=[];
  try{
   for(const f of c.fonts??[]){
    if(typeof FontFace==='undefined'||!this.fonts)throw new Error('This view cannot load fonts.');
    const face=new FontFace(f.family,fromBase64(f.data).buffer as ArrayBuffer);
    await face.load();
    faces.push(face);
   }
  }catch(e){
   throw new Error('A font in the theme could not be loaded'+(e instanceof Error&&e.message?': '+e.message:''));
  }
  // Nothing can fail from here on: swap the look in one step.
  this.release();
  for(const face of faces){this.fonts?.add(face)}
  this.faces=faces;
  for(const [k,v] of plan){this.el.style.setProperty(k,v)}
  this.names=plan.map(([k])=>k);
  this.el.dataset.theme=c.id;
  this.el.dataset.appearance=c.appearance;
 }

 /** Back to the stylesheet's own values: the built-in Notebook. */
 clear():void{
  this.release();
  delete this.el.dataset.theme;
  delete this.el.dataset.appearance;
 }

 private release():void{
  for(const n of this.names)this.el.style.removeProperty(n);
  for(const f of this.faces)this.fonts?.delete(f);
  this.names=[];this.faces=[];
 }
}
