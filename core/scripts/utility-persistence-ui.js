"use strict";
// Isolated utility persistence UI regression. Synthetic fixture URL only.
const {spawn}=require("node:child_process"), fs=require("node:fs"), os=require("node:os"), path=require("node:path");
const base=process.argv[2];if(!/^http:\/\/127\.0\.0\.1:\d+$/.test(base||""))throw Error("isolated fixture required");const root=path.resolve(__dirname,".."), tmp=fs.mkdtempSync(path.join(os.tmpdir(),"yagpt-ui-smoke-"));
const token="weather-test";
const browser=spawn("/usr/bin/google-chrome",["--headless=new","--remote-debugging-port=0","--user-data-dir="+tmp,"--no-first-run","--disable-background-networking","--disable-sync","--disable-extensions","--disable-default-apps","--no-default-browser-check","about:blank"],{stdio:"ignore"});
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
 ws.onmessage=e=>{const m=JSON.parse(e.data);if(m.id){const p=waiting.get(m.id);if(p){waiting.delete(m.id);m.error?p.reject(Error("CDP method failed")):p.resolve(m.result)}}else if(m.method==="Runtime.exceptionThrown")errors.push("uncaught JavaScript exception");else if(m.method==="Network.requestWillBeSent"){const u=m.params.request.url;if(!u.startsWith(base+"/")&&!u.startsWith("data:")&&!u.startsWith("blob:"))external.push(new URL(u).origin)}};
 await call("Runtime.enable");await call("Network.enable");await call("Page.enable");
 const nav=async hash=>{await call("Page.navigate",{url:base+"/ui/#"+hash});await waitFor(()=>evalJS("Boolean(document.getElementById('auth-token'))"));await evalJS("document.getElementById('auth-token').value="+JSON.stringify(token)+";document.getElementById('auth-form').requestSubmit();true");await waitFor(()=>evalJS("!document.getElementById('session').hidden"))};
 const field=(id,v)=>"document.getElementById("+JSON.stringify(id)+").value="+JSON.stringify(v)+";";
 const submitForm=async(id,fields)=>evalJS(Object.entries(fields).map(([id,v])=>field(id,v)).join("")+"document.getElementById("+JSON.stringify(id)+").requestSubmit();true");
 const waitText=(id,text)=>waitFor(()=>evalJS("document.getElementById("+JSON.stringify(id)+").textContent.includes("+JSON.stringify(text)+")"));
 const go=async(hash)=>{await evalJS("location.hash="+JSON.stringify("#"+hash)+";true");await waitFor(()=>evalJS("!document.getElementById("+JSON.stringify(hash)+").hidden"))};
 await nav("weather");await waitText("location","Место не сохранено");
 await submitForm("region-form",{"region-city":"FixtureTown","region-lat":"12.3","region-lon":"45.6","region-zone":"Europe/Moscow"});await waitText("notice","Место сохранено");
 await evalJS("document.getElementById('get-weather').click();true");await waitText("forecast","FixtureTown");
 await go("organizer");await waitText("notes-list","Нет сохранённых");await submitForm("note-form",{"note-text":"fixture note"});await waitText("notes-list","fixture note");
 const dt=await evalJS("new Date(Date.now()+3600e3-new Date().getTimezoneOffset()*60e3).toISOString().slice(0,16)");await submitForm("rem-form",{"rem-text":"fixture reminder","rem-time":dt});await waitText("rem-list","fixture reminder");
 await go("alarms");await waitText("alarm-list","Список пока пуст");await submitForm("alarm-form",{"alarm-label":"fixture alarm","alarm-time":dt});await waitText("alarm-list","fixture alarm");await submitForm("timer-form",{"timer-label":"fixture timer","timer-min":"30"});await waitText("alarm-list","fixture timer");
 await waitFor(()=>evalJS("!document.getElementById('stopwatch-start').disabled"));await evalJS("document.getElementById('stopwatch-start').click();true");await waitText("stopwatch-status","Запущен");await delay(1200);
 check((await fetch(base+"/fixture/restart",{method:"POST"})).status===204,"fixture restart failed");await call("Page.reload",{ignoreCache:true});await waitFor(()=>evalJS("Boolean(document.getElementById('auth-token'))&&!document.getElementById('auth-form').hidden"));await evalJS("document.getElementById('auth-token').value="+JSON.stringify(token)+";document.getElementById('auth-form').requestSubmit();true");await waitText("alarm-list","fixture timer");await waitText("alarm-list","fixture alarm");await waitText("stopwatch-status","Запущен");check(await evalJS("document.getElementById('stopwatch-time').textContent!=='00:00:00'"),"stopwatch elapsed lost");await evalJS("document.getElementById('stopwatch-pause').click();true");await waitText("stopwatch-status","Остановлен");
 await go("organizer");await waitText("notes-list","fixture note");await waitText("rem-list","fixture reminder");await go("weather");await waitText("location","FixtureTown");await waitText("forecast","FixtureTown");check(!errors.length,"JS exceptions: "+errors.length);check(!external.length,"unexpected external browser requests: "+external.length);console.log("REST forms + page hydration + restart persistence PASS");
})().catch(err=>{console.error(err.message);process.exitCode=1}).finally(async()=>{if(ws)ws.close();browser.kill("SIGTERM");await delay(500);fs.rmSync(tmp,{recursive:true,force:true})});
