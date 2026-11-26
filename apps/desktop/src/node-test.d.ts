// The few Node APIs that file-reading tests use (they run under Vitest in Node). Declared here instead of adding
// @types/node, which the app itself must never depend on: the app runs in a web view with no file system.
declare const __dirname:string;
declare module 'node:fs' {
 export function readFileSync(path:string):{toString(enc:'utf8'):string;length:number};
 export function readFileSync(path:string,enc:'utf8'):string;
 export function existsSync(path:string):boolean;
 export function writeFileSync(path:string,data:string):void;
}
declare module 'node:path' {export function resolve(...parts:string[]):string}
declare module 'node:crypto' {export function createHash(alg:'sha256'):{update(data:unknown):{digest(enc:'hex'):string}}}
