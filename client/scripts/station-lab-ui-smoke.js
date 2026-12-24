"use strict";
// Isolated ARM lab UI smoke only. Writes synthetic settings; no production state.
const {spawn}=require("node:child_process"), fs=require("node:fs"), os=require("node:os"), path=require("node:path");
const root=path.resolve(__dirname,".."), tmp=fs.mkdtempSync(path.join(os.tmpdir(),"yagpt-ui-smoke-"));
const token=fs.readFileSync(path.join(root,"runtime/station-lab/state/api-token"),"utf8").trim();
const browser=spawn("/usr/bin/google-chrome",["--headless=new","--disable-gpu","--remote-debugging-port=0","--user-data-dir="+tmp,"--no-first-run","--disable-background-networking","--disable-sync","--disable-extensions","--disable-default-apps","--no-default-browser-check","about:blank"],{stdio:"ignore"});
const delay=t=>new Promise(r=>setTimeout(r,t));let ws,seq=0,waiting=new Map(),errors=[],external=[];
const check=(x,msg)=>{if(!x)throw Error(msg)};
async function waitFor(fn,timeout=5000){let end=Date.now()+timeout;while(Date.now()<end){const v=await fn();if(v)return v;await delay(60)}throw Error("UI condition timed out")}
function call(method,params={}){return new Promise((resolve,reject)=>{let id=++seq;const t=setTimeout(()=>{waiting.delete(id);reject(Error("CDP timeout "+method))},6000);waiting.set(id,{resolve:v=>{clearTimeout(t);resolve(v)},reject:e=>{clearTimeout(t);reject(e)}});ws.send(JSON.stringify({id,method,params}))})}
async function evalJS(expression){const v=await call("Runtime.evaluate",{expression,returnByValue:true,awaitPromise:true});if(v.exceptionDetails)throw Error("UI script exception");return v.result.value}
(async()=>{
 const portFile=path.join(tmp,"DevToolsActivePort");await waitFor(()=>fs.existsSync(portFile));
 const port=fs.readFileSync(portFile,"utf8").split("\n")[0];
 const pages=await (await fetch("http://127.0.0.1:"+port+"/json/list")).json();
 ws=new WebSocket(pages.find(x=>x.type==="page").webSocketDebuggerUrl);
 await new Promise((resolve,reject)=>{ws.onopen=resolve;ws.onerror=reject});
 ws.onmessage=e=>{const m=JSON.parse(e.data);if(m.id){const p=waiting.get(m.id);if(p){waiting.delete(m.id);m.error?p.reject(Error("CDP method failed")):p.resolve(m.result)}}else if(m.method==="Runtime.exceptionThrown")errors.push("uncaught JavaScript exception");else if(m.method==="Network.requestWillBeSent"){const u=m.params.request.url;if(!u.startsWith("http://127.0.0.1:18790/")&&!u.startsWith("data:")&&!u.startsWith("blob:"))external.push(new URL(u).origin)}};
 await call("Runtime.enable");await call("Network.enable");await call("Page.enable");
 await call("Page.navigate",{url:"http://127.0.0.1:18790/ui/"});
 await waitFor(()=>evalJS("Boolean(document.getElementById('auth-token'))"));
 await evalJS("document.getElementById('auth-token').value="+JSON.stringify(token)+";document.getElementById('auth-form').requestSubmit();true");
 await waitFor(()=>evalJS("!document.getElementById('session').hidden"));
 const version=await evalJS("document.getElementById('version').textContent");check(/^0\.\d+\.\d+$/.test(version),"version not loaded");
 const sections=["overview","device","lighting","chat","voice","providers","home","music","weather","organizer","alarms"];
 for(const width of [1440,390]){
  await call("Emulation.setDeviceMetricsOverride",{width,height:900,deviceScaleFactor:1,mobile:width<500});
  for(const s of sections){
   await evalJS("document.querySelector('nav a[href=\"#"+s+"\"]').click();true");
   await waitFor(()=>evalJS("!document.getElementById("+JSON.stringify(s)+").hidden"));
   check(await evalJS("document.querySelectorAll('.page:not([hidden])').length===1"),"section overlap "+s);
   check(await evalJS("document.documentElement.scrollWidth<=innerWidth+3"),"horizontal overflow "+s+" at "+width);
  }
  console.log("visible sections",sections.length,"viewport",width,"PASS");
 }
 await evalJS("location.hash='#music';true");await waitFor(()=>evalJS("!document.getElementById('music').hidden"));
 await evalJS("document.getElementById('spotify-status').click();true");await waitFor(()=>evalJS("document.getElementById('spotify-mode').textContent.includes('mini2-lab')"));
 await evalJS("document.getElementById('station-spotify-name').value='YaGPT Lab';document.getElementById('station-spotify-volume').value=18;document.getElementById('station-spotify-bitrate').value='96';document.getElementById('station-spotify').requestSubmit();true");
 await delay(350);await evalJS("document.getElementById('spotify-status').click();true");await waitFor(()=>evalJS("document.getElementById('station-spotify-name').value==='YaGPT Lab'&&document.getElementById('station-spotify-volume').value==='18'"));
 await evalJS("location.hash='#weather';true");await waitFor(()=>evalJS("!document.getElementById('weather').hidden"));
 await evalJS("for(const [k,v] of Object.entries({city:'Москва',country:'Россия',region:'Москва',zone:'Europe/Moscow',locale:'ru-RU',lat:55.75,lon:37.62})){document.getElementById('region-'+k).value=v}document.getElementById('region-form').requestSubmit();true");
 await waitFor(()=>evalJS("document.getElementById('location').textContent.includes('Europe/Moscow')&&document.getElementById('location').textContent.includes('Россия')"));
 await evalJS("location.hash='#device';true");await waitFor(()=>evalJS("!document.getElementById('device').hidden&&!document.getElementById('dev-fields').disabled"));
 await evalJS("document.getElementById('dev-timezone').value='Asia/Yekaterinburg';document.getElementById('device-form').requestSubmit();true");
 await waitFor(()=>evalJS("document.getElementById('dev-zone').textContent.includes('Asia/Yekaterinburg')"));
 await evalJS("location.hash='#music';true");await waitFor(()=>evalJS("!document.getElementById('music').hidden"));
 await evalJS("document.getElementById('spotify-query').value='fixture jazz';document.getElementById('spotify-search').requestSubmit();true");
 await waitFor(()=>evalJS("Boolean(document.querySelector('#spotify-result a[href^=\"https://open.spotify.com/search/\"]'))"));
 await evalJS("document.getElementById('spotify-control').requestSubmit();true");await waitFor(()=>evalJS("document.getElementById('spotify-preview').textContent.includes('Не выполнено')"));
 await evalJS("location.hash='#voice';true");await waitFor(()=>evalJS("!document.getElementById('voice').hidden"));
 await evalJS("document.getElementById('voice-integration-form').requestSubmit();true");await waitFor(()=>evalJS("document.getElementById('voice-integration-status').textContent.includes('аудиомост')"));
 await evalJS("location.hash='#lighting';true");await waitFor(()=>evalJS("!document.getElementById('lighting').hidden"));
 await evalJS("document.getElementById('lighting-read').click();true");await waitFor(()=>evalJS("document.getElementById('lighting-status').textContent.includes('Загружен')"));
 await evalJS("document.getElementById('led-brightness').value=73;document.getElementById('led-brightness').dispatchEvent(new Event('input',{bubbles:true}));true");
 await waitFor(()=>evalJS("document.getElementById('led-brightness-out').textContent==='73'"));
 console.log("Spotify profile + region + device timezone + command preview + Voice + LED PASS");
 await evalJS("document.getElementById('theme').click();true");await delay(150);
 check(!errors.length,"JS exceptions: "+errors.length);
 check(!external.length,"unexpected external requests: "+external.length);
 console.log("local UI",version,"auth + page loads + theme + no page external requests PASS");
})().catch(err=>{console.error(err.message);process.exitCode=1}).finally(async()=>{if(ws)ws.close();browser.kill("SIGTERM");await delay(500);fs.rmSync(tmp,{recursive:true,force:true})});
