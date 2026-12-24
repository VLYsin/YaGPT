"use strict";
// Real UI script in disposable local Chrome; HTTP is strictly synthetic localhost.
const {spawn}=require("node:child_process"),fs=require("node:fs"),os=require("node:os"),path=require("node:path"),http=require("node:http");
const root=path.resolve(__dirname,".."),tmp=fs.mkdtempSync(path.join(os.tmpdir(),"yagpt-chat-ui-"));
const token="a".repeat(64),received=[],external=[],exceptions=[];let mode="success",catalogCalls=0,ws,seq=0,browser,base;
const waiters=new Map(),sleep=t=>new Promise(r=>setTimeout(r,t));
const check=(x,m)=>{if(!x)throw Error(m)};
function json(res,value,status=200){res.writeHead(status,{"content-type":"application/json"});res.end(JSON.stringify(value))}
const fixture=http.createServer(async(req,res)=>{
 const p=new URL(req.url,"http://localhost").pathname;
 if(p.startsWith("/ui/")){let f=p==="/ui/"?"index.html":p.slice(4);if(!["index.html","app.js","style.css","styles.css"].includes(f)||!fs.existsSync(path.join(root,"assets/ui",f))){res.writeHead(404);res.end();return}res.writeHead(200,{"content-type":f.endsWith(".js")?"text/javascript":f.endsWith(".css")?"text/css":"text/html"});fs.createReadStream(path.join(root,"assets/ui",f)).pipe(res);return}
 if(p==="/healthz")return json(res,{version:"0.12.3-fixture"});
 if(req.headers.authorization!=="Bearer "+token)return json(res,{error:{code:"unauthorized"}},401);
 if(p==="/v1/status")return json(res,{version:"0.12.3-fixture",busy:false,asr:"fixture",tts:"fixture"});
 if(p==="/v1/time")return json(res,{utc:new Date().toISOString()});
 if(p==="/v1/devices")return json(res,{configured:false,online:false});
 if(p==="/v1/providers")return json(res,[{id:"mock",available:true,models:["mock"]},{id:"chatgpt",available:true,models:[]}]);
 if(p==="/v1/models"){catalogCalls++;return json(res,["visible-fixture","alternate-fixture"])}
 if(p==="/v1/chat/stream"){
   let body="";for await(const chunk of req)body+=chunk;const v=JSON.parse(body);received.push(v);
   if(mode==="rejected")return json(res,{error:{code:"provider_permission_denied",message:"Каталог моделей: доступ отклонён (HTTP провайдера 403)."}},403);
   res.writeHead(200,{"content-type":"text/event-stream; charset=utf-8"});
   if(mode==="partial"){res.end('event: delta\ndata: {"text":"Часть ответа"}\n\nevent: error\ndata: {"code":"subscription_sharing_usage_limit_exceeded","message":"Лимит подписки исчерпан."}\n\n');return}
   res.end('event: delta\ndata: {"text":"Ответ синтетики"}\n\nevent: completed\ndata: '+JSON.stringify({provider:v.provider,model:v.model})+'\n\n');return;
 }
 // Future page-load read-only endpoints may be added by other features.
 res.writeHead(404,{"content-type":"application/json"});res.end('{"error":{"code":"not_configured"}}');
});
async function waitFor(fn,timeout=5000){const end=Date.now()+timeout;while(Date.now()<end){const v=await fn();if(v)return v;await sleep(50)}throw Error("UI condition timed out")}
function call(method,params={}){return new Promise((resolve,reject)=>{let id=++seq,t=setTimeout(()=>{waiters.delete(id);reject(Error("CDP timeout "+method))},6000);waiters.set(id,{resolve:v=>{clearTimeout(t);resolve(v)},reject:e=>{clearTimeout(t);reject(e)}});ws.send(JSON.stringify({id,method,params}))})}
async function evalJS(expression){const v=await call("Runtime.evaluate",{expression,returnByValue:true,awaitPromise:true});if(v.exceptionDetails)throw Error("UI fixture script exception");return v.result.value}
(async()=>{
 await new Promise(resolve=>fixture.listen(0,"127.0.0.1",resolve));base="http://127.0.0.1:"+fixture.address().port;
 browser=spawn("/usr/bin/google-chrome",["--headless=new","--remote-debugging-port=0","--user-data-dir="+tmp,"--no-first-run","--disable-background-networking","--disable-sync","--disable-extensions","--disable-default-apps","--no-default-browser-check","about:blank"],{stdio:"ignore"});
 const portFile=path.join(tmp,"DevToolsActivePort");await waitFor(()=>fs.existsSync(portFile));const port=fs.readFileSync(portFile,"utf8").split("\n")[0];const pages=await(await fetch("http://127.0.0.1:"+port+"/json/list")).json();ws=new WebSocket(pages.find(x=>x.type==="page").webSocketDebuggerUrl);await new Promise((resolve,reject)=>{ws.onopen=resolve;ws.onerror=reject});
 ws.onmessage=e=>{const m=JSON.parse(e.data);if(m.id){const p=waiters.get(m.id);if(p){waiters.delete(m.id);m.error?p.reject(Error("CDP method failed")):p.resolve(m.result)}}else if(m.method==="Runtime.exceptionThrown")exceptions.push("uncaught");else if(m.method==="Network.requestWillBeSent"){const u=m.params.request.url;if(!u.startsWith(base+"/")&&!u.startsWith("data:")&&!u.startsWith("blob:"))external.push(new URL(u).origin)}else if(m.method==="Page.javascriptDialogOpening")void call("Page.handleJavaScriptDialog",{accept:true})};
 await call("Runtime.enable");await call("Network.enable");await call("Page.enable");await call("Page.navigate",{url:base+"/ui/#chat"});
 await waitFor(()=>evalJS("Boolean(document.getElementById('auth-token'))"));await evalJS("document.getElementById('auth-token').value="+JSON.stringify(token)+";document.getElementById('auth-form').requestSubmit();true");await waitFor(()=>evalJS("!document.getElementById('session').hidden"));
 const submit="document.getElementById('question').value='fixture question';document.getElementById('chat-form').requestSubmit();true";
 await evalJS("document.getElementById('chat-model').value='';true");await evalJS(submit);await waitFor(()=>evalJS("document.getElementById('stream-state').textContent.includes('Ответ получен')"));check(received.at(-1).model==="mock","missing mock default");
 await evalJS("const p=document.getElementById('chat-provider');p.value='chatgpt';p.dispatchEvent(new Event('change'));true");await evalJS(submit);await waitFor(()=>evalJS("document.getElementById('stream-state').textContent.includes('Ответ получен')"));check(received.at(-1).model==="visible-fixture"&&catalogCalls>=1,"missing visible catalog default");
 await evalJS("document.getElementById('chat-model').value='alternate-fixture';document.getElementById('chat-catalog').click();true");await waitFor(()=>evalJS("!document.getElementById('chat-catalog').disabled"));check(await evalJS("document.getElementById('chat-model').value==='alternate-fixture'"),"catalog overwrote selection");
 mode="rejected";await evalJS(submit);await waitFor(()=>evalJS("document.getElementById('notice').textContent.includes('HTTP провайдера 403')"));check(received.at(-1).model==="alternate-fixture","explicit model changed");
 mode="partial";await evalJS(submit);await waitFor(()=>evalJS("document.getElementById('notice').textContent.includes('Лимит подписки исчерпан')"));check(await evalJS("document.getElementById('chat-reply').textContent.includes('Часть ответа') && document.getElementById('stream-state').textContent.includes('Ответ не завершён')"),"partial stream displayed as success");
 check(!external.length,"external page requests");check(!exceptions.length,"uncaught exception");console.log("Chat UI default/selected model, real DOM, safe HTTP/SSE errors, partial text PASS (synthetic only)");
})().catch(err=>{console.error(err.message);process.exitCode=1}).finally(async()=>{if(ws)ws.close();if(browser)browser.kill("SIGTERM");fixture.close();await sleep(500);fs.rmSync(tmp,{recursive:true,force:true})});
