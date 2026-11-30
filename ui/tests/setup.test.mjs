import { readFileSync } from 'node:fs';
import vm from 'node:vm';
import { test } from 'node:test';
import assert from 'node:assert/strict';
const source = readFileSync(new URL('../setup/app.js',import.meta.url),'utf8');
// Run the real setup against a form adapter and resolve on action()'s completed
// render, rather than waiting a guessed number of event-loop turns.
async function setup(state, replies = {}) {
  const elements = new Map(); const fields = new Map(); const calls=[]; let submit; let finish; let update; let actionStarted=false;
  const loaded = new Promise(resolve => { finish=resolve; });
  const button={set disabled(value){if(value)actionStarted=true;else finish();}};
  const local={remove(){this.removed=true}};
  const field=name=>{if(!fields.has(name))fields.set(name,{value:'',checked:false,querySelector(){return local}});return fields.get(name)};
  const listeners = new Map();
  const make = tag => ({tag,hidden:false,value:'',children:[],textContent:'',
    addEventListener(name,fn){this.listeners ??= new Map();this.listeners.set(name,fn)},
    replaceChildren(){this.children=[];this.value=''},
    append(...children){this.children.push(...children);if(this.tag==='select' && !this.value)this.value=children[0]?.value || ''},
    querySelectorAll(){return [button]},
    showModal(){this.open=true},close(){this.open=false}
  });
  const element=id=>{if(!elements.has(id)){const node=make(id==='forward-app'?'select':'div');node.addEventListener=(name,fn)=>listeners.set(id+':'+name,fn);elements.set(id,node)}return elements.get(id)};
  const form={elements:{namedItem:field},querySelectorAll(){return [button]},addEventListener(name,fn){if(name==='submit')submit=fn}};
  const document={querySelector(){return form},getElementById:element,createElement:make};
  const handlers=new Map();
  const window={__TAURI__:{event:{listen(name,fn){handlers.set(name,fn);if(name==='relay-state')update=fn}},core:{async invoke(name,args){calls.push([name,args]);const reply=Object.hasOwn(replies,name)?replies[name]:(name==='relay_discover'?{mode:'client-id',providers:[],host_id:null}:state);if(reply?.reject)throw reply.reject;return typeof reply==='function' ? await reply(args) : reply}}},addEventListener(){}};
  vm.runInNewContext(source,{document,window});
  await loaded;
  return {field,element,local,calls,update(state){update({payload:state})},emit(name,payload){handlers.get(name)({payload})},press(id){listeners.get(id+':click')()},fire(id,name){listeners.get(id+':'+name)()},async click(id){
    const completed = new Promise(resolve => { finish=resolve; });
    actionStarted=false;listeners.get(id+':click')();if(!actionStarted)finish();await completed;
  },async clickNode(node){
    const completed = new Promise(resolve => { finish=resolve; });
    node.listeners.get('click')();await completed;
  },async submit(){
    const submitted = new Promise(resolve => { finish=resolve; });
    submit({preventDefault(){}});
    await submitted;
  }};
}

const visibleSteps=(ui)=>['choose','server','secret','device','host-begin','accept','options'].filter(name=>!ui.element('step-'+name).hidden);
const base={android:false,connected:false,polling:false,error:'',device_name:'build-host'};
test('the first step lists the options and the wizard goes forward only with a choice', async () => {
  const ui=await setup(base);
  assert.deepEqual(visibleSteps(ui),['choose']);
  const html=readFileSync(new URL('../setup/index.html',import.meta.url),'utf8');
  for (const value of ['local','direct','relay']) assert.match(html,new RegExp(`name="mode" value="${value}"[\\s\\S]*?class="hint"`));
  assert.match(html,/Use this when/g);
  ui.press('next');
  assert.deepEqual(visibleSteps(ui),['choose']);
  assert.match(ui.element('problem').textContent,/Pick/);
});
test('direct access asks only for address, credentials and options, and shows the token command', async () => {
  const ui=await setup(base);
  ui.field('mode').value='direct';
  ui.press('next');
  assert.deepEqual(visibleSteps(ui),['server']);
  assert.equal(ui.element('server-direct').hidden,false);
  assert.equal(ui.element('server-relay').hidden,true);
  ui.press('next');
  assert.match(ui.element('problem').textContent,/address/);
  ui.field('origin').value='https://board.example';
  ui.field('auth').value='token';
  ui.press('next');
  assert.deepEqual(visibleSteps(ui),['secret']);
  assert.equal(ui.element('token-help').hidden,false);
  assert.equal(ui.element('secret-relay').hidden,true);
  const html=readFileSync(new URL('../setup/index.html',import.meta.url),'utf8');
  assert.match(html,/id="token-command">cat "\$\{OMO_HOME:-\$HOME\/\.local\/omo\}\/token"</);
  ui.field('auth').value='basic';
  ui.press('next');
  assert.match(ui.element('problem').textContent,/username/);
  ui.field('username').value='me';ui.field('secret').value='pw';
  ui.press('next');
  assert.deepEqual(visibleSteps(ui),['options']);
  assert.equal(ui.element('next').textContent,'Connect');
  await ui.click('next');
  const [command,{settings}]=ui.calls.at(-1);
  assert.equal(command,'connect');
  assert.equal(settings.origin,'https://board.example');
  assert.equal(settings.auth,'basic');
  assert.equal(settings.secret,'pw');
  assert.equal(ui.field('secret').value,'');
  assert.equal('device_name' in settings,false);
});
test('Back returns to the earlier step and keeps what was typed', async () => {
  const ui=await setup(base);
  ui.field('mode').value='direct';ui.press('next');
  ui.field('origin').value='https://board.example';ui.press('next');
  ui.press('back');
  assert.deepEqual(visibleSteps(ui),['server']);
  assert.equal(ui.field('origin').value,'https://board.example');
});
test('local omo asks nothing but the options and uses the local command', async () => {
  const ui=await setup({...base,config:{mode:'local',origin:'http://localhost:8090',auth:'token',username:'',notifications:true,remember:true,notification_mode:'background',stop_with_window:true,auto_connect:false}});
  assert.deepEqual(visibleSteps(ui),['choose']);
  assert.equal(ui.element('option-local').hidden,false);
  ui.press('next');
  assert.deepEqual(visibleSteps(ui),['options']);
  assert.equal(ui.element('notification-mode-label').hidden,true);
  assert.equal(ui.element('stop-with-window-label').hidden,false);
  assert.equal(ui.field('stop_with_window').checked,true);
  await ui.click('next');
  const [command,{settings}]=ui.calls.at(-1);
  assert.equal(command,'local_connect');
  assert.deepEqual(plain(settings),{notifications:true,remember:true,stop_with_window:true,auto_connect:false});
});
test('Android has no local option, no close-to-tray choice and defaults to the foreground mode', async () => {
  const ui=await setup({...base,android:true,device_name:'Joschuas Pixel 9 Pro'});
  assert.equal(ui.element('option-local').hidden,true);
  assert.equal(ui.element('stop-with-window-label').hidden,true);
  assert.equal(ui.element('notification-mode-label').hidden,false);
  assert.equal(ui.field('notification_mode').value,'foreground');
  ui.field('mode').value='direct';ui.press('next');
  ui.field('origin').value='https://board.example';ui.press('next');ui.field('auth').value='none';ui.press('next');
  await ui.click('next');
  assert.equal(ui.calls.at(-1)[1].settings.notification_mode,'foreground');
  assert.equal(ui.calls.at(-1)[1].settings.stop_with_window,false);
  const saved=await setup({...base,android:true,config:{mode:'direct',origin:'https://board.example',auth:'none',username:'',notifications:true,remember:false,notification_mode:'background'}});
  assert.equal(saved.field('notification_mode').value,'background');
});
test('relay goes through server, password, device name and options, then stops for the host command', async () => {
  const ui=await setup({...base,device_name:'Joschuas Pixel 9 Pro'});
  ui.field('mode').value='relay';ui.press('next');
  assert.equal(ui.element('server-relay').hidden,false);
  ui.press('next');
  assert.match(ui.element('problem').textContent,/relay address/);
  ui.field('relay_origin').value='https://relay.example/';ui.field('host_id').value='office';await ui.click('next');
  assert.deepEqual(visibleSteps(ui),['secret']);
  assert.equal(ui.element('secret-relay').hidden,false);
  assert.equal(ui.element('secret-direct').hidden,true);
  ui.field('admission').value='relay-password';ui.press('next');
  assert.deepEqual(visibleSteps(ui),['device']);
  assert.equal(ui.field('device_name').value,'Joschuas Pixel 9 Pro');
  ui.field('device_name').value='  ';ui.press('next');
  assert.match(ui.element('problem').textContent,/name/);
  ui.field('device_name').value=' Office phone ';ui.press('next');
  assert.deepEqual(visibleSteps(ui),['options']);
  ui.press('next');
  assert.deepEqual(visibleSteps(ui),['host-begin']);
  assert.equal(ui.element('next').textContent,'Start pairing');
  assert.match(readFileSync(new URL('../setup/index.html',import.meta.url),'utf8'),/id="begin-command">omo relay pair begin</);
  assert.equal(ui.element('reconnect').hidden,true);
  assert.equal(ui.calls.some(([name])=>name==='relay_connect'),false);
  await ui.click('next');
  const [command,{settings}]=ui.calls.at(-1);
  assert.equal(command,'relay_connect');
  assert.equal(settings.new_pair,true);
  assert.equal(settings.origin,'https://relay.example');
  assert.equal(settings.host_id,'office');
  assert.equal(settings.admission,'relay-password');
  assert.equal(settings.device_name,'Office phone');
  assert.equal(ui.field('admission').value,'');
});
test('only proved pairing exposes PIN and full key is inside Advanced', async () => {
  const info={aid:'abcdefghijklmnopqrstuv',pin:'007026',public_key:'FULL_RAW_MLKEM_KEY'};
  const ui=await setup({...base,config:{mode:'relay',origin:'https://relay.example',host_id:'office',auth:'none',remember:true},relay:{phase:'awaiting_accept',pairing:info}});
  assert.deepEqual(visibleSteps(ui),['accept']);
  assert.equal(ui.element('pair-info').hidden,false);
  assert.equal(ui.element('pair-pin').textContent,'007026');
  assert.equal(ui.element('pair-command').textContent,'omo relay pair accept 007026');
  assert.equal(ui.element('pair-key-command').textContent,'omo relay pair accept --public-key FULL_RAW_MLKEM_KEY -- abcdefghijklmnopqrstuv');
  assert.equal(ui.element('next').hidden,true);
  const html=readFileSync(new URL('../setup/index.html',import.meta.url),'utf8');
  assert.match(html,/<details[^>]*>[\s\S]*?<summary>Advanced<\/summary>[\s\S]*?id="pair-public-key"[\s\S]*?id="pair-key-command"[\s\S]*?<\/details>/);
  const failed=await setup({...base,config:{mode:'relay',origin:'https://relay.example',host_id:'office',auth:'none',remember:true},relay:{phase:'failed',pairing:null}});
  assert.equal(failed.element('pair-info').hidden,true);
  assert.match(failed.element('relay-status').textContent,/explicit|new pairing/i);
});

test('pairing commands protect leading-hyphen attempt ids and keys and preserve leading-zero PINs', async (t) => {
  // Canonical unpadded base64url for 16/1184 bytes starting with 0xf8.
  const aid='-AAAAAAAAAAAAAAAAAAAAA';
  const public_key='-'+ 'A'.repeat(1578);
  const ui=await setup({...base,config:{mode:'relay',origin:'https://relay.example',host_id:'office',auth:'none',remember:true},relay:{phase:'awaiting_accept',pairing:{aid,pin:'007026',public_key}}});
  assert.equal(ui.element('pair-pin').textContent,'007026');
  await t.test('PIN command', () => {
    assert.equal(ui.element('pair-command').textContent,'omo relay pair accept 007026');
  });
  await t.test('full-key command', () => {
    assert.equal(ui.element('pair-key-command').textContent,`omo relay pair accept --public-key ${public_key} -- -AAAAAAAAAAAAAAAAAAAAA`);
  });
});

test('failure events never retry pairing; a new ceremony and saved trust each need their own click',async()=>{
  const state={...base,config:{mode:'relay',origin:'https://relay.example',host_id:'office',auth:'none',remember:true},relay:{phase:'failed'}};
  const ui=await setup(state);
  const count=ui.calls.length;
  ui.update({...state,relay:{phase:'failed'}});
  assert.equal(ui.calls.length,count);
  assert.deepEqual(visibleSteps(ui),['choose']);
  ui.press('next');await ui.click('next');ui.press('next');
  assert.deepEqual(visibleSteps(ui),['device']);
  ui.press('next');ui.press('next');
  assert.deepEqual(visibleSteps(ui),['host-begin']);
  assert.equal(ui.element('reconnect').hidden,false);
  await ui.click('reconnect');
  assert.equal(ui.calls.at(-1)[1].settings.new_pair,false);
  await ui.click('next');
  assert.equal(ui.calls.at(-1)[1].settings.new_pair,true);
});
test('a failed pairing offers a new pairing from the accept step',async()=>{
  const state={...base,config:{mode:'relay',origin:'https://relay.example',host_id:'office',auth:'none',remember:true},relay:{phase:'awaiting_accept',pairing:{aid:'a',pin:'123456',public_key:'k'}}};
  const ui=await setup(state);
  ui.update({...state,relay:{phase:'failed'}});
  assert.equal(ui.element('next').hidden,false);
  assert.equal(ui.element('next').textContent,'Start a new pairing');
  ui.press('next');
  assert.deepEqual(visibleSteps(ui),['host-begin']);
});
test('desktop relay connect carries the do-not-close-to-the-tray checkbox',async()=>{
  const state={...base,config:{mode:'relay',origin:'https://relay.example',host_id:'office',auth:'none',remember:true,stop_with_window:true},relay:{phase:'failed'}};
  const ui=await setup(state);
  assert.equal(ui.field('stop_with_window').checked,true);
  ui.press('next');await ui.click('next');for (let i=0;i<3;i++) ui.press('next');
  await ui.click('reconnect');
  assert.equal(ui.calls.at(-1)[0],'relay_connect');
  assert.equal(ui.calls.at(-1)[1].settings.stop_with_window,true);
  ui.field('stop_with_window').checked=false;
  await ui.click('reconnect');
  assert.equal(ui.calls.at(-1)[1].settings.stop_with_window,false);
});
test('desktop forward controls require a connected server with negotiated tunnel support', async () => {
  for (const [android,connected,forward_tunnel,visible] of [[true,true,true,false],[false,false,true,false],[false,true,false,false],[false,true,true,true]]) {
    const {element}=await setup({android,connected,forward_tunnel,polling:false,error:''});
    assert.equal(element('forwards').hidden,!visible);
  }
});

test('registered apps open previews and expose chosen ports with visible status and Stop', async () => {
  const id='0123456789abcdef0123456789abcdef';
  const exposure={id:'local',name:'Editor',address:'http://127.0.0.1:8099/',preview:false,error:''};
  const state={android:false,connected:true,forward_tunnel:true,polling:false,error:''};
  const {element,calls,click,clickNode}=await setup(state, {
    get_forwards:{forwards:[{id,name:'Editor',ticket:7}],exposures:[]},
    preview_forward:[{...exposure,id:'preview',address:'http://editor.omo/',preview:true}],
    expose_forward:[exposure],stop_forward:[],
  });
  await click('refresh-forwards');
  assert.equal(element('forward-app').value,id);
  assert.match(element('forward-app').children[0].textContent,/Editor.*Ticket 7/);
  assert.equal(element('preview-forward').disabled,false);
  await click('preview-forward');
  assert.equal(calls.at(-1)[0],'preview_forward');
  assert.equal(calls.at(-1)[1].id,id);
  assert.match(element('forward-exposures').children[0].children[0].textContent,/http:\/\/editor.omo\//);
  element('forward-port').value='8099';await click('expose-forward');
  assert.equal(calls.at(-1)[0],'expose_forward');assert.equal(calls.at(-1)[1].port,'8099');
  const row=element('forward-exposures').children[0];
  assert.match(row.children[0].textContent,/127.0.0.1:8099.*Listening/);
  await clickNode(row.children[1]);assert.equal(calls.at(-1)[0],'stop_forward');
  assert.equal(element('forward-exposures').children.length,0);
});
test('registry outage retains local exposure status and End while reporting the registry error', async () => {
  const {element,click,clickNode,calls}=await setup({android:false,connected:true,forward_tunnel:true,error:''},{
    get_forwards:{forwards:[],error:'Cannot reach the board.',exposures:[{id:'local',name:'App',address:'http://127.0.0.1:8099/',preview:false,error:'Tunnel failed (HTTP 401).'}]},stop_forward:[],
  });
  await click('refresh-forwards');
  assert.equal(element('forward-problem').textContent,'Cannot reach the board.');
  assert.equal(element('forward-problem').hidden,false);
  const row=element('forward-exposures').children[0];
  assert.match(row.children[0].textContent,/401/);
  await clickNode(row.children[1]);
  assert.equal(calls.at(-1)[0],'stop_forward');
});
test('a new connection clears stale app choices and requires a fresh status read', async () => {
  const state={android:false,connected:true,forward_tunnel:true,forward_generation:'first',error:'',config:{mode:'direct',origin:'https://board.example',auth:'none',username:'',notifications:true,remember:false,notification_mode:'background'}};
  const {element,click,press}=await setup(state,{
    connect:{...state,forward_generation:'second'},
    get_forwards:{forwards:[{id:'old',name:'Old app'}],exposures:[{id:'old-exposure',name:'Old app',address:'http://127.0.0.1:8099/',preview:false,error:''}]},
  });
  await click('refresh-forwards');assert.equal(element('forward-app').value,'old');
  press('back');press('back');press('back');press('next');press('next');press('next');
  await click('next');
  assert.equal(element('forward-app').value,'');
  assert.equal(element('forward-exposures').children.length,0);
  assert.equal(element('preview-forward').disabled,true);
  assert.match(element('forward-exposure-status').textContent,/Refresh/);
});

const plain = value => JSON.parse(JSON.stringify(value));
test('link hosts are listed, added and removed through the native settings command', async () => {
  const state={android:false,connected:false,polling:false,error:'',link_hosts:['docs.example.com'],config:null};
  const after={...state,link_hosts:['docs.example.com','*.corp.example']};
  const ui=await setup(state,{set_link_hosts:after});
  assert.equal(ui.element('link-hosts').children.length,1);
  assert.equal(ui.element('link-hosts').children[0].children[0].textContent,'docs.example.com');
  assert.equal(ui.element('link-hosts-empty').hidden,true);
  ui.element('link-host').value='  *.corp.example ';
  await ui.click('add-link-host');
  assert.deepEqual(plain(ui.calls.at(-1)),['set_link_hosts',{hosts:['docs.example.com','*.corp.example']}]);
  assert.equal(ui.element('link-hosts').children.length,2);
  assert.equal(ui.element('link-host').value,'');
  await ui.clickNode(ui.element('link-hosts').children[0].children[1]);
  assert.deepEqual(plain(ui.calls.at(-1)),['set_link_hosts',{hosts:['*.corp.example']}]);
});
test('an empty link host entry is never sent and an empty list says so', async () => {
  const state={android:false,connected:false,polling:false,error:'',link_hosts:[],config:null};
  const ui=await setup(state);
  assert.equal(ui.element('link-hosts-empty').hidden,false);
  ui.element('link-host').value='   ';
  await ui.click('add-link-host');
  assert.equal(ui.calls.some(([name])=>name==='set_link_hosts'),false);
});

test('the connect-automatically choice is on for a fresh form and a config saved before it existed, and travels with every connect', async () => {
  const old={...base,config:{mode:'direct',origin:'https://board.example',auth:'none',username:'',notifications:true,remember:false,notification_mode:'background'}};
  const toConnect=async(ui)=>{ui.press('next');ui.press('next');ui.press('next');};
  const direct=await setup(old);
  assert.equal(direct.field('auto_connect').checked,true);
  await toConnect(direct);
  await direct.click('next');
  assert.equal(direct.calls.at(-1)[1].settings.auto_connect,true);
  direct.field('auto_connect').checked=false;
  await direct.click('next');
  assert.equal(direct.calls.at(-1)[1].settings.auto_connect,false);
  const saved=await setup({...old,config:{...old.config,auto_connect:false}});
  assert.equal(saved.field('auto_connect').checked,false);
  const local=await setup({...old,config:{...old.config,mode:'local',auto_connect:false}});
  local.press('next');
  await local.click('next');
  assert.equal(local.calls.at(-1)[0],'local_connect');
  assert.equal(local.calls.at(-1)[1].settings.auto_connect,false);
  const relay=await setup({...old,config:{mode:'relay',origin:'https://relay.example',host_id:'office',auth:'none',remember:true,auto_connect:false},relay:{phase:'failed'}});
  relay.press('next');await relay.click('next');for (let i=0;i<3;i++) relay.press('next');
  await relay.click('reconnect');
  assert.equal(relay.calls.at(-1)[0],'relay_connect');
  assert.equal(relay.calls.at(-1)[1].settings.auto_connect,false);
});

test('OIDC discovery offers configured names without client id or password; sign-in still stops at PIN acceptance',async()=>{
  const ui=await setup(base,{
    relay_discover:{mode:'oidc',providers:[{id:'company',name:'Company sign-in'}],host_id:null},
    relay_sign_in:{mode:'oidc',providers:[{id:'company',name:'Company sign-in'}],host_id:'account'},
    relay_connect:{...base,config:{mode:'relay',origin:'https://relay.example',host_id:'account',auth:'none',remember:true},relay:{phase:'awaiting_accept',pairing:{pin:'123456',aid:'attempt',public_key:'raw-key'}}},
  });
  ui.field('mode').value='relay';ui.press('next');
  ui.field('relay_origin').value='https://relay.example';
  await ui.click('next');
  assert.deepEqual(visibleSteps(ui),['secret']);
  assert.equal(ui.element('relay-manual').hidden,true);
  assert.equal(ui.element('secret-relay').hidden,true);
  assert.equal(ui.element('relay-oidc').hidden,false);
  const button=ui.element('relay-providers').children[0];
  assert.equal(button.textContent,'Company sign-in');
  await ui.clickNode(button);
  assert.equal(ui.calls.at(-1)[0],'relay_sign_in');
  assert.equal(ui.calls.at(-1)[1].provider,'company');
  assert.equal(ui.field('host_id').value,'account');
  assert.deepEqual(visibleSteps(ui),['device']);
  ui.press('next');ui.press('next');
  assert.deepEqual(visibleSteps(ui),['host-begin']);
  assert.equal(ui.calls.some(([name])=>name==='relay_connect'),false);
  await ui.click('next');
  assert.deepEqual(visibleSteps(ui),['accept']);
  assert.equal(ui.element('pair-pin').textContent,'123456');
  assert.equal(ui.element('pair-command').textContent,'omo relay pair accept 123456');
  assert.equal(ui.calls.at(-1)[1].settings.admission,null);
});

test('failed discovery stays on relay origin and never reveals manual admission',async()=>{
  const ui=await setup(base,{relay_discover:()=>{throw 'Relay provider discovery failed.'}});
  ui.field('mode').value='relay';ui.press('next');ui.field('relay_origin').value='https://relay.example';
  await ui.click('next');
  assert.deepEqual(visibleSteps(ui),['server']);
  assert.equal(ui.element('relay-manual').hidden,true);
  assert.match(ui.element('problem').textContent,/discovery failed/);
  assert.equal(ui.calls.some(([name])=>name==='relay_connect'),false);
});

test('cancelled native sign-in stays on provider choices and cannot pair or reconnect',async()=>{
  let started, rejectLogin;
  const pending=new Promise(resolve=>{started=resolve});
  const ui=await setup(base,{
    relay_discover:{mode:'oidc',providers:[{id:'company',name:'Company sign-in'}],host_id:null},
    relay_sign_in:()=>new Promise((_,reject)=>{rejectLogin=reject;started()}),
    relay_sign_in_cancel:()=>{rejectLogin('Relay sign-in cancelled.');return null},
  });
  ui.field('mode').value='relay';ui.press('next');ui.field('relay_origin').value='https://relay.example';await ui.click('next');
  const signing=ui.clickNode(ui.element('relay-providers').children[0]);await pending;
  assert.equal(ui.element('relay-sign-in-cancel').hidden,false);
  assert.equal(ui.element('relay-sign-in-cancel').disabled,false);
  ui.press('relay-sign-in-cancel');await signing;
  assert.deepEqual(visibleSteps(ui),['secret']);assert.equal(ui.field('host_id').value,'');
  assert.match(ui.element('problem').textContent,/cancelled/);
  assert.match(ui.element('relay-sign-in-status').textContent,/Choose a provider/);
  assert.equal(ui.calls.some(([name])=>name==='relay_connect'),false);
});

test('native canonical relay origin preserves saved-trust reconnect after alternate spelling',async()=>{
  const state={...base,config:{mode:'relay',origin:'https://relay.example',host_id:'account',auth:'none',remember:true},relay:{phase:'failed'}};
  const ui=await setup(state,{relay_discover:{origin:'https://relay.example',mode:'oidc',providers:[{id:'company',name:'Company sign-in'}],host_id:'account'}});
  ui.press('next');ui.field('relay_origin').value='https://RELAY.EXAMPLE:443/';await ui.click('next');
  assert.equal(ui.field('relay_origin').value,'https://relay.example');
  ui.press('next');ui.press('next');ui.press('next');
  assert.equal(ui.element('reconnect').hidden,false);
  await ui.click('reconnect');
  assert.equal(ui.calls.at(-1)[1].settings.new_pair,false);
  assert.equal(ui.calls.at(-1)[1].settings.origin,'https://relay.example');
});

test('proxy browser is offered on every connected native platform with browser tunnel support', async () => {
  for (const [android,connected,browser_tunnel,visible] of [[true,true,true,true],[true,true,false,false],[false,false,true,false],[false,true,false,false],[false,true,true,true]]) {
    const ui=await setup({...base,android,connected,browser_tunnel,forward_tunnel:true});
    assert.equal(ui.element('proxy-browser').hidden,!visible);
  }
});

test('proxy browser opens an arbitrary address through the native command', async () => {
  const ui=await setup({...base,connected:true,forward_tunnel:true,browser_tunnel:true},{open_proxy_browser:[]});
  ui.element('browser-address').value='http://localhost:3000';
  await ui.click('open-proxy-browser');
  assert.deepEqual(plain(ui.calls.at(-1)),['open_proxy_browser',{address:'http://localhost:3000'}]);
});

const external={mode:'direct',id:'c1',origin:'https://board.example',auth:'none',username:'',notifications:false,remember:false,notification_mode:'background',auto_connect:true};
const sharing={android:false,connected:true,device_ports:true,error:'',config:{...external,ports:{mode:'off',targets:[]}}};
test('the ports of this computer are offered only for a connected external host on desktop', async () => {
  for (const state of [
    {...sharing,connected:false},
    {...sharing,config:{...external,mode:'local',ports:{mode:'off',targets:[]}}},
    {...sharing,android:true},
    {...sharing,config:null},
  ]) assert.equal((await setup(state)).element('ports').hidden,true,JSON.stringify(state).slice(0,80));
  for (const mode of ['direct','relay']) {
    const ui=await setup({...sharing,config:{...sharing.config,mode}});
    assert.equal(ui.element('ports').hidden,false);
    assert.equal(ui.element('ports-mode').value,'off');
    assert.match(ui.element('ports-status').textContent,/Off: nothing/);
  }
  const old=await setup({...sharing,device_ports:false});
  assert.match(old.element('ports-status').textContent,/does not offer/);
  assert.equal(old.element('save-ports').disabled,true);
});
test('saving the ports sends the mode and one target per line, and shows the saved state', async () => {
  const saved={...sharing,config:{...sharing.config,ports:{mode:'manual',targets:[{host:'127.0.0.1',port:3000},{host:'nas.local',port:8080},{host:'::1',port:9}]}},device_status:{connected:true,error:''}};
  const ui=await setup(sharing,{set_ports:saved});
  ui.element('ports-mode').value='manual';
  ui.element('ports-targets').value='3000\n\n nas.local:8080 \r\n[::1]:9';
  await ui.click('save-ports');
  const [command,{settings}]=ui.calls.at(-1);
  assert.equal(command,'set_ports');
  assert.equal(ui.calls.at(-1)[1].connection,'c1');
  assert.equal(JSON.stringify(settings),JSON.stringify({mode:'manual',targets:['3000','nas.local:8080','[::1]:9']}));
  assert.equal(ui.element('ports-targets').value,'3000\nnas.local:8080\n[::1]:9');
  assert.match(ui.element('ports-status').textContent,/reaches the listed targets/);
});
test('a refused port setting shows its reason and keeps what the user typed', async () => {
  const ui=await setup(sharing,{set_ports:{reject:'Enter a port, or host and port such as nas.local:8080.'}});
  ui.element('ports-targets').value='nonsense:::';
  await ui.click('save-ports');
  assert.match(ui.element('ports-problem').textContent,/Enter a port/);
  assert.equal(ui.element('ports-problem').hidden,false);
  assert.equal(ui.element('ports-targets').value,'nonsense:::');
});
test('a refresh of the same saved setting never overwrites unsaved edits, a new one does', async () => {
  const ui=await setup(sharing);
  ui.element('ports-targets').value='typing';
  ui.update({...sharing,device_status:{connected:false,error:'name is already connected'}});
  assert.equal(ui.element('ports-targets').value,'typing');
  assert.match(ui.element('ports-status').textContent,/Off: nothing/);
  const agents={...sharing,config:{...sharing.config,ports:{mode:'agents',targets:[]}}};
  ui.update({...agents,device_status:{connected:false,error:'name is already connected'}});
  assert.equal(ui.element('ports-mode').value,'agents');
  assert.match(ui.element('ports-status').textContent,/Not available: name is already connected/);
  ui.update({...agents,device_status:{connected:true,error:''}});
  assert.match(ui.element('ports-status').textContent,/agents can reach ports/);
});
test('the host\'s questions name host, asker and target, and Allow or Deny answers exactly that one', async () => {
  const prompts=[{id:'1:a',host:'https://board.example',owner:'developer-luna',target:'nas.local:22'},{id:'2:b',host:'https://board.example',owner:'user',target:'10.0.0.5:80'}];
  const ui=await setup({...sharing,device_approvals:[]},{answer_device_approval:{...sharing,device_approvals:[prompts[1]]}});
  assert.equal(ui.element('device-approvals').hidden,true);
  ui.emit('omo-device-approvals',prompts);
  assert.equal(ui.element('device-approvals').hidden,false);
  const items=ui.element('device-approval-list').children;
  assert.equal(items.length,2);
  assert.match(items[0].children[0].textContent,/developer-luna on https:\/\/board.example asks to reach nas.local:22/);
  const settle=()=>new Promise(resolve=>setImmediate(resolve));
  items[0].children[2].listeners.get('click')();await settle();
  assert.equal(JSON.stringify(ui.calls.at(-1)),JSON.stringify(['answer_device_approval',{id:'1:a',allow:false}]));
  assert.equal(ui.element('device-approval-list').children.length,1);
  ui.element('device-approval-list').children[0].children[1].listeners.get('click')();await settle();
  assert.equal(JSON.stringify(ui.calls.at(-1)),JSON.stringify(['answer_device_approval',{id:'2:b',allow:true}]));
  ui.emit('omo-device-approvals',[]);
  assert.equal(ui.element('device-approvals').hidden,true);
});
test('the ports and approvals are reachable from the setup window only', () => {
  const capability=JSON.parse(readFileSync(new URL('../src-tauri/capabilities/setup.json',import.meta.url),'utf8'));
  assert.deepEqual(capability.windows,['setup']);
  for (const permission of ['allow-set-ports','allow-answer-device-approval']) assert.ok(capability.permissions.includes(permission),permission);
});

test('terminal access is off by default and offered only for external desktop connections', async () => {
  for (const state of [{...sharing,android:true},{...sharing,config:{...external,mode:'local'}},{...sharing,connected:false},base]) {
    assert.equal((await setup(state)).element('terminal').hidden,true);
  }
  for (const mode of ['direct','relay']) {
    const ui=await setup({...sharing,config:{...sharing.config,mode}});
    assert.equal(ui.element('terminal').hidden,false);
    assert.match(ui.element('terminal-status').textContent,/Off/);
    assert.equal(ui.element('terminal-toggle').textContent,'Turn on');
  }
});
test('terminal enabling requires warning confirmation; cancellation and disabling need no grant', async () => {
  const enabled={...sharing,config:{...sharing.config,terminal:true},device_status:{connected:true,error:''}};
  const ui=await setup(sharing,{set_terminal:enabled});
  ui.press('terminal-toggle');
  assert.equal(ui.element('terminal-confirm').hidden,false);
  assert.match(ui.element('terminal-host').textContent,/https:\/\/board.example/);
  assert.equal(ui.calls.some(([name])=>name==='set_terminal'),false);
  ui.press('terminal-cancel');
  assert.equal(ui.element('terminal-confirm').hidden,true);
  assert.equal(ui.calls.some(([name])=>name==='set_terminal'),false);
  ui.press('terminal-toggle');
  await ui.click('terminal-allow');
  assert.deepEqual(plain(ui.calls.at(-1)),['set_terminal',{connection:'c1',enabled:true}]);
  assert.equal(ui.element('terminal-confirm').hidden,true);
  assert.equal(ui.element('terminal-toggle').textContent,'Turn off');
  await ui.click('terminal-toggle');
  assert.deepEqual(plain(ui.calls.at(-1)),['set_terminal',{connection:'c1',enabled:false}]);
  const html=readFileSync(new URL('../setup/index.html',import.meta.url),'utf8');
  assert.match(html,/role="alertdialog"/);
  for (const text of ['run any command','read and change','network','as you']) assert.ok(html.includes(text),text);
  const capability=JSON.parse(readFileSync(new URL('../src-tauri/capabilities/setup.json',import.meta.url),'utf8'));
  assert.ok(capability.permissions.includes('allow-set-terminal'));
});
test('host changes withdraw pending terminal confirmation', async () => {
  const ui=await setup(sharing);
  ui.press('terminal-toggle');
  ui.update({...sharing,config:{...sharing.config,id:'another'}});
  assert.equal(ui.element('terminal-confirm').hidden,true);
  ui.press('terminal-allow');
  assert.equal(ui.calls.some(([name])=>name==='set_terminal'),false);
});

test('terminal confirmation is modal and Escape never grants access', async () => {
  const ui=await setup(sharing);
  ui.press('terminal-toggle');
  assert.equal(ui.element('terminal-confirm').open,true);
  ui.fire('terminal-confirm','cancel');
  assert.equal(ui.element('terminal-confirm').hidden,true);
  ui.press('terminal-allow');
  assert.equal(ui.calls.some(([name])=>name==='set_terminal'),false);
});

test('pending connection operations withdraw terminal confirmation and prevent new grants', async () => {
  let finishDisconnect;
  const disconnected=new Promise(resolve=>{finishDisconnect=resolve});
  const ui=await setup(sharing,{disconnect:()=>disconnected});
  ui.press('terminal-toggle');
  const pending=ui.click('disconnect');
  assert.equal(ui.element('terminal-confirm').hidden,true);
  assert.equal(ui.element('terminal-toggle').disabled,true);
  ui.press('terminal-toggle');
  ui.press('terminal-allow');
  assert.equal(ui.calls.some(([name])=>name==='set_terminal'),false);
  finishDisconnect({...base,connected:false});
  await pending;
  assert.equal(ui.element('terminal').hidden,true);
});
