import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync, readdirSync } from 'node:fs';
import { inflateSync } from 'node:zlib';

// Decode our non-interlaced 8-bit PNG assets without adding a runtime dependency.
// Checking pixels catches square/flattened artwork and the unrelated Tauri logo.
function png(bytes) {
  const chunks=[];
  for (let offset=8; offset<bytes.length;) {
    const size=bytes.readUInt32BE(offset);
    chunks.push([bytes.toString('ascii',offset+4,offset+8),bytes.subarray(offset+8,offset+8+size)]);
    offset+=size+12;
  }
  const header=chunks.find(([type])=>type==='IHDR')[1];
  const width=header.readUInt32BE(0), height=header.readUInt32BE(4);
  const channels={0:1,2:3,4:2,6:4}[header[9]];
  assert.equal(header[8],8); assert.equal(header[12],0); assert.ok(channels);
  const packed=inflateSync(Buffer.concat(chunks.filter(([type])=>type==='IDAT').map(([,data])=>data)));
  const stride=width*channels, pixels=Buffer.alloc(height*stride);
  for (let y=0;y<height;y++) {
    const filter=packed[y*(stride+1)];
    for (let x=0;x<stride;x++) {
      const index=y*stride+x;
      const left=x>=channels?pixels[index-channels]:0, up=y?pixels[index-stride]:0;
      const corner=y&&x>=channels?pixels[index-stride-channels]:0;
      const p=left+up-corner;
      const distances=[Math.abs(p-left),Math.abs(p-up),Math.abs(p-corner)];
      const paeth=distances[0]<=distances[1]&&distances[0]<=distances[2]?left:distances[1]<=distances[2]?up:corner;
      assert.ok(filter<=4);
      pixels[index]=(packed[y*(stride+1)+1+x]+[0,left,up,Math.floor((left+up)/2),paeth][filter])&255;
    }
  }
  return {width,height,pixel(x,y) {
    const i=(y*width+x)*channels;
    return channels<=2?[pixels[i],pixels[i],pixels[i],channels===2?pixels[i+1]:255]
      :[pixels[i],pixels[i+1],pixels[i+2],channels===4?pixels[i+3]:255];
  }};
}
const root=new URL('../src-tauri/',import.meta.url);
const favicon=png(readFileSync(new URL('../../web/src/assets/favicon.png',import.meta.url)));

function roundedSnail(bytes) {
  const image=png(bytes);
  assert.equal(image.width,image.height);
  // Adaptive foregrounds include transparent space for the launcher's mask.
  let min=image.width, max=-1;
  for(let y=0;y<image.height;y++) for(let x=0;x<image.width;x++) {
    if(image.pixel(x,y)[3]>240) {min=Math.min(min,x,y);max=Math.max(max,x,y);}
  }
  assert.ok(max>min,'icon must contain opaque artwork');
  const pixel=(x,y)=>image.pixel(min+Math.floor((x+0.5)*(max-min+1)/64),min+Math.floor((y+0.5)*(max-min+1)/64));
  for(const [x,y] of [[0,0],[63,0],[0,63],[63,63],[2,2],[61,2],[2,61],[61,61]]) {
    assert.ok(pixel(x,y)[3]<32,`rounded corners must stay transparent (${image.width}px at ${x},${y}: alpha ${pixel(x,y)[3]})`);
  }
  let difference=0, samples=0;
  // Compare tile averages: individual sketch lines alias differently in 16px
  // ICO frames and large ICNS representations, even from identical artwork.
  for(let row=0;row<8;row++) for(let column=0;column<8;column++) {
    const actualSum=[0,0,0], expectedSum=[0,0,0];
    let count=0;
    for(let y=row*8;y<(row+1)*8;y++) for(let x=column*8;x<(column+1)*8;x++) {
      const actual=pixel(x,y), expected=favicon.pixel(x,y);
      if(actual[3]>240&&expected[3]>240) {
        for(let c=0;c<3;c++) {actualSum[c]+=actual[c];expectedSum[c]+=expected[c];}
        count++;
      }
    }
    for(let c=0;c<3;c++) difference+=Math.abs(actualSum[c]-expectedSum[c]);
    samples+=count*3;
  }
  assert.ok(samples>6000,'snail must fill the rounded tile');
  assert.ok(difference/samples<14,`icon must match the browser snail (mean error ${difference/samples})`);
}

for(const directory of ['icons/','gen/android/app/src/main/res/']) {
  for(const entry of readdirSync(new URL(directory,root),{recursive:true}).filter(name=>name.endsWith('.png'))) {
    test(`${directory}${entry} uses the rounded browser snail`,()=>roundedSnail(readFileSync(new URL(directory+entry,root))));
  }
}
test('adaptive foreground keeps the snail inside Android’s 66dp safe zone',()=>{
  // https://developer.android.com/develop/ui/compose/system/icon_design_adaptive
  for(const density of ['mdpi','hdpi','xhdpi','xxhdpi','xxxhdpi']) {
    const image=png(readFileSync(new URL(`icons/android/mipmap-${density}/ic_launcher_foreground.png`,root)));
    const center=image.width/2, radius=image.width*33/108;
    for(let y=0;y<image.height;y++) for(let x=0;x<image.width;x++) {
      const pixel=image.pixel(x,y);
      if(pixel[3]>128&&Math.max(...pixel.slice(0,3))>180) {
        assert.ok(Math.hypot(x+0.5-center,y+0.5-center)<=radius,`${density}: snail is clipped by the launcher mask`);
      }
    }
  }
});
test('Windows ICO embeds rounded snail artwork',()=>{
  const ico=readFileSync(new URL('icons/icon.ico',root));
  const count=ico.readUInt16LE(4);
  let checked=0;
  for(let i=0;i<count;i++) {
    const offset=ico.readUInt32LE(6+i*16+12), size=ico.readUInt32LE(6+i*16+8);
    if(ico[offset]===137) {roundedSnail(ico.subarray(offset,offset+size));checked++;}
  }
  assert.ok(checked>0,'ICO needs PNG artwork');
});
test('macOS ICNS embeds rounded snail artwork',()=>{
  const icns=readFileSync(new URL('icons/icon.icns',root));
  let checked=0;
  for(let offset=8;offset<icns.length;) {
    const size=icns.readUInt32BE(offset+4);
    if(icns[offset+8]===137) {roundedSnail(icns.subarray(offset+8,offset+size));checked++;}
    offset+=size;
  }
  assert.ok(checked>0,'ICNS needs PNG artwork');
});
test('Android selects snail resources for legacy, round and adaptive launchers',()=>{
  const res=new URL('gen/android/app/src/main/res/',root);
  const manifest=readFileSync(new URL('../AndroidManifest.xml',res),'utf8');
  assert.match(manifest,/android:icon="@mipmap\/ic_launcher"/);
  assert.match(manifest,/android:roundIcon="@mipmap\/ic_launcher_round"/);
  for(const name of ['ic_launcher','ic_launcher_round']) {
    const adaptive=readFileSync(new URL(`mipmap-anydpi-v26/${name}.xml`,res),'utf8');
    assert.match(adaptive,/<foreground android:drawable="@mipmap\/ic_launcher_foreground"/);
    assert.match(adaptive,/<background android:drawable="@color\/ic_launcher_background"/);
  }
  // Higher-priority template vectors would override PNGs on some Android versions.
  for(const entry of readdirSync(res,{recursive:true})) {
    assert.ok(!/drawable[^/]*[\\/]ic_launcher.*\.xml$/.test(entry),`stale template icon: ${entry}`);
  }
});
