import { build } from 'vite'
import { writeFile } from 'node:fs/promises'
import { fileURLToPath } from 'node:url'
const root=fileURLToPath(new URL('.',import.meta.url))
for (const [entry, page, id, title] of [
  ['main.jsx', 'index.html', 'root', 'Sign in'],
  ['home.jsx', 'home.html', 'home', 'Accounts'],
]) {
const [bundle]=await build({root,configFile:false,define:{'process.env.NODE_ENV':'"production"'},build:{write:false,lib:{entry:root+entry,name:'EconumoSignIn',formats:['iife']}}})
const script=bundle.output.find(x=>x.type==='chunk').code
const css=bundle.output.find(x=>x.fileName.endsWith('.css')).source
await writeFile(root+page,'<!doctype html><html lang="en"><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1,viewport-fit=cover"><title>Econumo · '+title+'</title><style>'+css+'</style><div id="'+id+'"></div><script>'+script.replaceAll('</script','<\\/script')+'</script></html>')
}
