// Synthetic Pi process, real Agenux server/private readiness path. No provider.
import {createServer} from 'node:net';
import {mkdirSync,writeFileSync} from 'node:fs';
import {join} from 'node:path';
const [source,home]=process.argv.slice(2);
if(!home?.startsWith('/private/tmp/'))throw Error('isolated directory required');
mkdirSync(home,{recursive:true,mode:0o700});
writeFileSync(join(home,'skills.json'),'[]',{mode:0o600});
const entry=join(home,'pi.mjs');
writeFileSync(entry,`import bridge from ${JSON.stringify(join(source,'bridge.ts'))};let start;bridge({on(n,f){if(n==='session_start')start=f},registerTool(){}});await start();setInterval(()=>{},1000);`);
process.env.AGENUX_PI_ENTRY=entry;
const {serveConnection}=await import(join(source,'server.mjs'));
const server=createServer(peer=>serveConnection(peer,home,null,null));
server.listen(join(home,'ready.sock'),()=>console.log('READY'));
