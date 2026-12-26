"use strict";
// Invoked by TestVoiceSettingsBrowser. Disposable Core, local mock Google and a
// new Chrome profile. The helper is deliberately unusable with a remote URL.
const {spawn}=require("node:child_process");
const fs=require("node:fs"),path=require("node:path");
const [base,profile]=process.argv.slice(2);
if(!/^http:\/\/127\.0\.0\.1:\d+$/.test(base)||!profile||fs.readdirSync(profile).length) throw Error("isolated fixture required");
const chrome=spawn("/usr/bin/google-chrome",["--headless=new","--remote-debugging-port=0","--user-data-dir="+profile,
 "--disable-background-networking","--disable-sync","--disable-extensions","--no-first-run","--no-default-browser-check","about:blank"],{stdio:"ignore"});
const requests=[],errors=[],pending=new Map();
let ws,seq=0;
const delay=ms=>new Promise(resolve=>setTimeout(resolve,ms));
async function waitFor(fn,step){
 const end=Date.now()+5000;
 while(Date.now()<end){if(await fn())return;await delay(40)}
 throw Error("timeout: "+step);
}
function cdp(method,params={}){
 return new Promise((resolve,reject)=>{
  const id=++seq,timer=setTimeout(()=>{pending.delete(id);reject(Error(method+" timeout"))},6000);
  pending.set(id,m=>{clearTimeout(timer);m.error?reject(Error(method+" failed")):resolve(m.result)});
  ws.send(JSON.stringify({id,method,params}));
 });
}
async function run(expression){
 const v=await cdp("Runtime.evaluate",{expression,returnByValue:true,awaitPromise:true});
 if(v.exceptionDetails)throw Error("UI evaluation failed");
 return v.result.value;
}
const expect=(expr,step)=>waitFor(()=>run(expr),step);
const check=(ok,message)=>{if(!ok)throw Error(message)};
(async()=>{
 const file=path.join(profile,"DevToolsActivePort");
 await waitFor(()=>fs.existsSync(file),"Chrome");
 const port=fs.readFileSync(file,"utf8").split("\n")[0];
 const pages=await (await fetch("http://127.0.0.1:"+port+"/json/list")).json();
 ws=new WebSocket(pages.find(x=>x.type==="page").webSocketDebuggerUrl);
 await new Promise((resolve,reject)=>{ws.onopen=resolve;ws.onerror=reject});
 ws.onmessage=e=>{
  const m=JSON.parse(e.data);
  if(m.id){pending.get(m.id)?.(m);pending.delete(m.id);return}
  if(m.method==="Runtime.exceptionThrown")errors.push("script error");
  if(m.method==="Network.requestWillBeSent"){
   const u=new URL(m.params.request.url);
   if(u.origin===base)requests.push(u.pathname);
   else if(u.protocol==="http:"||u.protocol==="https:")errors.push("external HTTP");
  }
 };
 for(const name of ["Runtime","Network","Page"])await cdp(name+".enable");
 await cdp("Emulation.setDeviceMetricsOverride",{width:360,height:800,mobile:true,deviceScaleFactor:1});
 // Exercise the previous once-a-minute background poll without a real minute's delay.
 await cdp("Page.addScriptToEvaluateOnNewDocument",{source:`
  const nativeInterval=window.setInterval.bind(window);
  window.setInterval=(fn,ms,...a)=>nativeInterval(fn,ms>=60000?100:ms,...a);
  window.el=id=>document.getElementById(id);
 `});
 await cdp("Page.navigate",{url:base+"/ui/#voice"});
 await expect("!!el('auth-token')","login form");
 await run("el('auth-token').value='a'.repeat(64);el('auth-form').requestSubmit()");
 await expect("!el('session').hidden && el('gemini-live-model').value && el('gemini-text-model').value","local settings");
 await run("location.hash='overview'");
 await expect("!el('overview').hidden","overview");
 await run("location.hash='voice'");
 await expect("!el('voice').hidden","voice settings");
 await delay(350);
 check(!requests.some(p=>["/v1/voice/quota","/v1/voice/models","/v1/models"].includes(p)),"automatic provider call");
 check(await run("document.documentElement.scrollWidth<=innerWidth"),"mobile overflow");
 await run("el('gemini-text-model').value='unsaved';el('gemini-catalog').click()");
 await expect("el('gemini-text-models').options[0]?.value==='fixture-text'","catalog");
 check(await run("el('gemini-text-model').value==='unsaved'"),"catalog overwrote draft");
 await run("el('quota-check').click();el('quota-check').click()");
 await expect("el('quota-status').textContent.includes('Подключение установлено')","explicit probe");
 await run("el('gemini-model-form').requestSubmit()");
 await expect("el('notice').textContent.includes('Модели сохранены')","save");
 check(await run("!el('quota-status').textContent.includes('Подключение установлено')"),"stale probe result");
 check(requests.filter(p=>p==="/v1/voice/quota").length===1,"repeated probe");
 // While an explicit microphone job is being submitted, rendering fresh
 // telemetry must not unlock that button or the other start action.
 await run(`
  window.micTest={posts:[],allow:true,muted:false};
  const realFetch=window.fetch.bind(window);
  window.confirm=()=>micTest.allow;
  window.fetch=async (url,opt)=>{
   if(url==="/v1/devices")return Response.json({configured:true,online:true,telemetry:{
    wake_listener:"disabled",explicit_listen_ready:true,dialog_ready:true,jobs_ready:true,mic_muted:micTest.muted}});
   if(url==="/v1/device/settings")return Response.json({configured:true,provider:"mock"});
   if(url==="/v1/device/jobs"){
    if(opt.method==="POST"){
     micTest.posts.push(JSON.parse(opt.body).operation);
     await new Promise(resolve=>{micTest.finish=resolve});
    }
    return Response.json({jobs:[]});
   }
   return realFetch(url,opt);
  };
  location.hash="device";
 `);
 await expect("!el('device').hidden && !el('listen-on').disabled && !el('dialog-on').disabled","microphone settings");
 check(await run("el('dev-telemetry').textContent.includes('Отключена в настройках клиента')"),"wake switch confused with mute");
 await run("el('listen-on').click()");
 await expect("micTest.posts.length===1","listen job");
 check(await run("el('listen-on').disabled && el('dialog-on').disabled && !el('listen-off').disabled"),"microphone controls unlocked during POST");
 await run("el('listen-on').click(); el('dialog-on').click(); micTest.finish()");
 await expect("!el('listen-on').disabled && !el('dialog-on').disabled","listen completed");
 await run("micTest.allow=false; el('dialog-on').click()");
 await expect("!el('dialog-on').hasAttribute('aria-busy')","dialog cancelled");
 await run("micTest.allow=true; micTest.muted=true; el('dialog-on').click()");
 await expect("!el('dialog-on').hasAttribute('aria-busy') && el('dialog-on').disabled && el('listen-on').disabled","hardware mute");
 await run("el('listen-off').click()");
 await expect("micTest.posts.length===2","cancel job");
 check(await run("el('listen-off').disabled && micTest.posts.join(',')==='listen,listen_cancel'"),"duplicate or unauthorized mic action");
 await run("el('listen-off').click(); micTest.finish()");
 await expect("!el('listen-off').disabled && el('listen-on').disabled && micTest.posts.length===2","cancel completed");
 // The local address is only an example. It must not grant an HTTP exception,
 // replace connection settings or send a draft token anywhere.
 await run("location.hash='home'");
 await expect("!el('home').hidden","HA panel");
 await run("el('ha-load').closest('details').open=true; el('ha-local').click()");
 check(await run("el('ha-fields').disabled && !el('ha-url').value && !el('ha-http').checked"),"HA settings not yet loaded");
 await run("el('ha-load').click()");
 await expect("!el('ha-fields').disabled","HA settings loaded");
 check(await run("el('ha-local').click(); el('ha-url').value==='http://192.168.1.1:8123' && !el('ha-http').checked"),"HA example changed HTTP permission");
 check(await run("el('ha-url').value='https://ha.example.invalid'; el('ha-local').click(); el('ha-url').value==='https://ha.example.invalid' && !el('ha-http').checked"),"HA example replaced address");
 check(await run("el('ha-url').value=''; el('ha-secret').value='fixture'; el('ha-local').click(); !el('ha-url').value && el('ha-secret').value==='fixture' && !el('ha-http').checked"),"HA example paired with draft token");
 check(!requests.includes("/v1/ha/check") && requests.filter(p=>p==="/v1/ha/settings").length===1,"unexpected HA request");
 check(!errors.length,errors.join(", "));
})().catch(err=>{console.error(err.message);process.exitCode=1}).finally(async()=>{
 ws?.close();
 chrome.kill("SIGTERM");
 if(chrome.exitCode===null&&chrome.signalCode===null)await Promise.race([new Promise(resolve=>chrome.once("exit",resolve)),delay(700)]);
});
