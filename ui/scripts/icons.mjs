import { cp, mkdir, mkdtemp, readFile, readdir, rm, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join, resolve, sep } from 'node:path';
import { fileURLToPath } from 'node:url';
import { execFileSync } from 'node:child_process';

// Generate once, then update both the bundled icon tree and the checked-in
// Android project, which builds from gen/android/app/src/main/res.
const ui=fileURLToPath(new URL('../',import.meta.url));
const temporary=await mkdtemp(join(tmpdir(),'omo-ui-icons-'));
try {
  const source=join(ui,'src-tauri/icons/icon.png');
  const foreground=join(temporary,'foreground.svg');
  // Adaptive layers are 108dp; keep the snail within the central 66dp safe
  // zone. Tauri's android_fg_scale does not scale the adaptive foreground.
  await writeFile(foreground,`<svg xmlns="http://www.w3.org/2000/svg" width="512" height="512" viewBox="0 0 512 512"><image href="data:image/png;base64,${(await readFile(source)).toString('base64')}" x="102.4" y="102.4" width="307.2" height="307.2"/></svg>`);
  const manifest=join(temporary,'source.json');
  await writeFile(manifest,JSON.stringify({default:source,bg_color:'#1B1B1B',android_fg:foreground}));
  const output=join(temporary,'icons');
  execFileSync(process.execPath,[join(ui,'node_modules/@tauri-apps/cli/tauri.js'),
    'icon',manifest,'--output',output],{cwd:ui,stdio:'inherit'});
  const icons=join(ui,'src-tauri/icons');
  for(const name of ['32x32.png','64x64.png','128x128.png','128x128@2x.png','icon.ico','icon.icns']) {
    await cp(join(output,name),join(icons,name));
  }
  const android=join(output,'android');
  await cp(join(android,'mipmap-anydpi-v26/ic_launcher.xml'),join(android,'mipmap-anydpi-v26/ic_launcher_round.xml'));
  for(const entry of await readdir(android)) {
    await mkdir(join(icons,'android',entry),{recursive:true});
    await cp(join(android,entry),join(icons,'android',entry),{recursive:true});
    await cp(join(android,entry),join(ui,'src-tauri/gen/android/app/src/main/res',entry),{recursive:true});
  }
} finally {
  // Computed deletion is confined to the unique temporary child we created.
  const parent=resolve(tmpdir());
  if(!temporary || !temporary.startsWith(parent+sep+'omo-ui-icons-') || resolve(temporary)!==temporary) {
    throw new Error('Refusing to remove an unexpected icon output directory.');
  }
  await rm(temporary,{recursive:true,force:true});
}
