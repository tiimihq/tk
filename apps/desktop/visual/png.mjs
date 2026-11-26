// Just enough PNG for screenshot comparison: decode 8-bit RGB/RGBA (what Chrome writes) and encode RGBA. No dependency.
import zlib from 'node:zlib';

const SIG=Buffer.from([137,80,78,71,13,10,26,10]);

export function decode(buf){
 if(!buf.subarray(0,8).equals(SIG))throw new Error('not a PNG');
 let w=0,h=0,depth=0,type=0,inter=0;const idat=[];
 for(let p=8;p<buf.length;){
  const len=buf.readUInt32BE(p),kind=buf.toString('latin1',p+4,p+8),data=buf.subarray(p+8,p+8+len);
  if(kind==='IHDR'){w=data.readUInt32BE(0);h=data.readUInt32BE(4);depth=data[8];type=data[9];inter=data[12]}
  else if(kind==='IDAT')idat.push(data);
  else if(kind==='IEND')break;
  p+=12+len;
 }
 if(depth!==8||(type!==2&&type!==6)||inter!==0)throw new Error(`unsupported PNG (depth ${depth}, colour type ${type}, interlace ${inter})`);
 const bpp=type===6?4:3,stride=w*bpp,raw=zlib.inflateSync(Buffer.concat(idat)),out=Buffer.alloc(w*h*4);
 let prev=Buffer.alloc(stride),cur=Buffer.alloc(stride);
 for(let y=0;y<h;y++){
  const f=raw[y*(stride+1)],line=raw.subarray(y*(stride+1)+1,(y+1)*(stride+1));
  for(let x=0;x<stride;x++){
   const a=x>=bpp?cur[x-bpp]:0,b=prev[x],c=x>=bpp?prev[x-bpp]:0;let v=line[x];
   if(f===1)v+=a;else if(f===2)v+=b;else if(f===3)v+=(a+b)>>1;
   else if(f===4){const pa=Math.abs(b-c),pb=Math.abs(a-c),pc=Math.abs(a+b-2*c);v+=pa<=pb&&pa<=pc?a:pb<=pc?b:c}
   cur[x]=v&255;
  }
  for(let x=0;x<w;x++){const o=(y*w+x)*4;out[o]=cur[x*bpp];out[o+1]=cur[x*bpp+1];out[o+2]=cur[x*bpp+2];out[o+3]=bpp===4?cur[x*bpp+3]:255}
  [prev,cur]=[cur,prev];
 }
 return {width:w,height:h,data:out};
}

function chunk(kind,data){
 const len=Buffer.alloc(4);len.writeUInt32BE(data.length);
 const body=Buffer.concat([Buffer.from(kind,'latin1'),data]),crc=Buffer.alloc(4);crc.writeUInt32BE(zlib.crc32(body)>>>0);
 return Buffer.concat([len,body,crc]);
}

export function encode({width,height,data}){
 const ihdr=Buffer.alloc(13);ihdr.writeUInt32BE(width,0);ihdr.writeUInt32BE(height,4);ihdr[8]=8;ihdr[9]=6;
 const raw=Buffer.alloc((width*4+1)*height);
 for(let y=0;y<height;y++)data.copy(raw,y*(width*4+1)+1,y*width*4,(y+1)*width*4);
 return Buffer.concat([SIG,chunk('IHDR',ihdr),chunk('IDAT',zlib.deflateSync(raw,{level:9})),chunk('IEND',Buffer.alloc(0))]);
}

/** Pixels whose colour moved by more than `tolerance` in any channel, and an image marking them in red over a faded copy. */
export function diff(a,b,tolerance=8){
 if(a.width!==b.width||a.height!==b.height)return {pixels:-1,image:null};
 const img=Buffer.alloc(a.data.length);let pixels=0;
 for(let i=0;i<a.data.length;i+=4){
  const d=Math.max(Math.abs(a.data[i]-b.data[i]),Math.abs(a.data[i+1]-b.data[i+1]),Math.abs(a.data[i+2]-b.data[i+2]));
  if(d>tolerance){pixels++;img[i]=255;img[i+1]=0;img[i+2]=0;img[i+3]=255}
  else{const g=(b.data[i]+b.data[i+1]+b.data[i+2])/3;img[i]=img[i+1]=img[i+2]=Math.round(200+g*55/255);img[i+3]=255}
 }
 return {pixels,image:{width:a.width,height:a.height,data:img}};
}
