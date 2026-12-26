"use strict";
(() => {
 const $=id=>document.getElementById(id);
 const node=(tag,text,cls)=>{const el=document.createElement(tag);if(text!=null)el.textContent=String(text);if(cls)el.className=cls;return el};
 const show=(id,text)=>{const e=$(id);e.hidden=false;e.textContent=text};
 const fmtTime=t=>new Date(t).toLocaleString("ru-RU",{dateStyle:"short",timeStyle:"short"});
 const zone=()=>Intl.DateTimeFormat().resolvedOptions().timeZone||"UTC";
 const TOKEN_KEY="yagpt-token";
 const readToken=()=>{try{return localStorage.getItem(TOKEN_KEY)||""}catch{return ""}};
 const writeToken=v=>{try{if(v)localStorage.setItem(TOKEN_KEY,v);else localStorage.removeItem(TOKEN_KEY);return true}catch{return false}};
 let token=readToken(),generation=0,controller=null,audioURL=null,ringContext=null,ringTimer=null,lastRows=[],clockOffset=0;
 let notified=new Set(),pending=new Set(),currentPage="overview";
 const sections=[...document.querySelectorAll(".page")].map(e=>e.id);
 const notify=(text,bad=false)=>{const e=$("notice");if(e){e.hidden=!text;e.textContent=text;e.className=bad?"error":"";e.setAttribute("role",bad?"alert":"status")}const le=$("login-error");if(le){le.hidden=!text||!bad;le.textContent=text||""}};
 const errors={unauthorized:"Неверный ключ доступа. Проверь файл state/api-token.",busy:"Сервер уже обрабатывает запрос. Попробуй чуть позже.",auth_required:"Подключи аккаунт провайдера на сервере.",invalid_audio:"Нужен PCM WAV: моно, 16 бит, 16 кГц, не дольше 20 секунд.",no_speech:"Речь в записи не распознана.",provider_failed:"Провайдер недоступен или модель не разрешена.",not_configured:"Интеграция ещё не настроена.",location_not_configured:"Сначала выбери и сохрани место.",ha_not_configured:"Укажи подключение Home Assistant в настройках сервера."};
 async function api(path,{method="GET",body=null,type,blob=false,signal,publicRoute=false}={}){
  if(!path.startsWith("/v1/")&&path!=="/healthz")throw Error("Некорректный адрес запроса.");
  if(!publicRoute&&!token)throw Error("Сначала войди в панель по ключу доступа.");
  const gen=generation,abort=new AbortController();pending.add(abort);
  const cancel=()=>abort.abort();signal?.addEventListener("abort",cancel,{once:true});if(signal?.aborted)cancel();
  const headers={};if(!publicRoute)headers.Authorization="Bearer "+token;
  if(body!==null){headers["Content-Type"]=type||"application/json";if(!type)body=JSON.stringify(body)}
  try{
   const r=await fetch(path,{method,headers,body,signal:abort.signal,cache:"no-store",credentials:"omit",redirect:"error",referrerPolicy:"no-referrer"});
   if(gen!==generation)throw new DOMException("Aborted","AbortError");
   if(!r.ok){const v=await r.json().catch(()=>({}));throw Object.assign(Error(errors[v.error?.code]||v.error?.message||("Ошибка HTTP "+r.status)),{status:r.status})}
   const v=r.status===204?null:blob?await r.blob():await r.json();if(gen!==generation)throw new DOMException("Aborted","AbortError");return v;
  }finally{pending.delete(abort);signal?.removeEventListener("abort",cancel)}
 }
 const msg=e=>e.name==="AbortError"?"Запрос остановлен.":e instanceof TypeError?"Не удалось связаться с сервером.":e.message||"Не удалось выполнить запрос.";
 async function run(btn,fn){if(!btn||btn.disabled||btn.hasAttribute("aria-busy"))return;const gen=generation;btn.disabled=true;btn.setAttribute("aria-busy","true");notify("Выполняется…");try{await fn();if(gen===generation&&$("notice").textContent==="Выполняется…")notify("")}catch(e){if(gen===generation)notify(msg(e),e.name!=="AbortError")}finally{btn.removeAttribute("aria-busy");btn.disabled=false;if(btn.id==="feed-save"||btn.id==="feed-fetch")feedState();if(btn.id==="listen-on"||btn.id==="listen-off"||btn.id==="dialog-on")syncMic();if(btn.id==="job-send")syncAnnouncement();if(btn.id.startsWith("stopwatch-"))syncStopwatchControls();if(btn.form?.id==="lighting-form")syncLighting()}}
 const click=(id,fn)=>$(id).addEventListener("click",e=>run(e.currentTarget,fn));
 const submit=(id,fn)=>$(id).addEventListener("submit",e=>{e.preventDefault();const b=e.submitter||e.target.querySelector("button");run(b,()=>fn(b.value))});
 function button(text,fn){const b=node("button",text,"quiet");b.type="button";b.onclick=()=>run(b,fn);return b}
 function link(text,url){const a=node("a",text,"button quiet");const u=new URL(url);if(u.protocol!=="https:"||!["music.youtube.com","www.youtube.com","youtube.com","open.spotify.com","soundcloud.com","www.soundcloud.com","m.soundcloud.com"].includes(u.hostname)||u.username||u.password||u.port)throw Error("Ссылка не ведёт на разрешённый музыкальный сервис.");a.href=u.href;a.target="_blank";a.rel="noopener noreferrer";return a}
 function record(name,note,actions=[]){const row=node("div",null,"record"),left=node("div");left.append(node("b",name),node("small",note));row.append(left);if(actions.length){const right=node("div",null,"tools");right.append(...actions);row.append(right)}return row}
 const pageGroups={overview:["overview","logging"],device:["device","lighting"],voice:["voice","chat","providers"],integrations:["home","music","weather","components"],planner:["organizer","alarms"]};
const pageTitles={overview:"Обзор",logging:"Логирование",device:"Станция",lighting:"Подсветка",voice:"Голос",chat:"Чат",providers:"Провайдеры",home:"Умный дом",music:"Музыка и Spotify",weather:"Погода и место",components:"Компоненты",organizer:"Органайзер",alarms:"Будильники и таймеры"};
const pageGroup=id=>Object.keys(pageGroups).find(g=>pageGroups[g].includes(id))||"overview";
function renderPage(){const selected=location.hash.slice(1),id=sections.includes(selected)?selected:"overview";currentPage=id;const group=pageGroup(id);sections.forEach(k=>$(k).hidden=k!==id);document.querySelectorAll("aside nav a").forEach(a=>{if(a.dataset.group===group)a.setAttribute("aria-current","page");else a.removeAttribute("aria-current")});const sub=$("subnav"),ps=pageGroups[group]||[];if(ps.length>1){sub.hidden=false;sub.replaceChildren(...ps.map(p=>{const a=node("a",pageTitles[p]||p);a.href="#"+p;if(p===id)a.setAttribute("aria-current","page");return a}))}else{sub.hidden=true;sub.replaceChildren()}notify("");document.title=$("main").querySelector("#"+id+" h1").textContent+" • YaGPT Core"}
 window.addEventListener("hashchange",renderPage);renderPage();
 try{document.documentElement.dataset.theme=localStorage.getItem("yagpt-theme")||"dark"}catch{}
 const toggleTheme=()=>{const t=document.documentElement.dataset.theme==="light"?"dark":"light";document.documentElement.dataset.theme=t;try{localStorage.setItem("yagpt-theme",t)}catch{}};$("theme").onclick=toggleTheme;const tl=$("theme-login");if(tl)tl.onclick=toggleTheme;
 async function health(){const set=(ok,v)=>{for(const id of ["health","login-health"]){const e=$(id);if(e){e.textContent=ok?"● Сервер доступен":"○ Нет связи";e.className=ok?"chip ok":"chip"}}if(ok&&v&&$("version"))$("version").textContent=v};try{const d=await api("/healthz",{publicRoute:true});set(true,d.version)}catch{set(false)}} health();
 async function status(){const [d,t,station]=await Promise.all([api("/v1/status"),api("/v1/time"),api("/v1/devices")]);announcementTTS=d.tts;syncAnnouncement();$("version").textContent=d.version;$("busy").textContent=d.busy?"В работе":"Свободна";$("voice-mode").textContent=d.voice||"chatgpt_voice_app";$("voice-bridge").textContent=d.voice==="gemini_live"?(d.voice_available?"Gemini Live настроен":"Gemini Live не настроен"):d.voice==="realtime_api"?(d.voice_available?"Realtime API настроен":"Realtime API не настроен"):(d.voice_available?"аудиомост настроен":"аудиомост не настроен");$("clock").textContent=fmtTime(t.utc);clockOffset=Date.parse(t.utc)-Date.now();renderDotClock();$("station-status").textContent=station.online?"Станция подключена":station.configured?"Станция не в сети":"Станция не настроена";$("station-dot").className=station.online?"dot":"dot muted-dot";$("station-detail").textContent=station.configured?(station.id+" · "+(station.online?"в сети":"не в сети")+" · "+station.provider):"Не настроена"}

 let deviceSettings=null, deviceProviders=[], monitor=0, deviceSeq=0;
 let latestMicState=null,announcementTTS=null;
 function syncMic(){
  syncAnnouncement();
  const d=latestMicState,on=$("listen-on"),dialog=$("dialog-on"),off=$("listen-off");
  const blocked=!d?.online||d.telemetry?.mic_muted===true||[on,dialog,off].some(b=>b.hasAttribute("aria-busy"));
  on.disabled=blocked||d.telemetry?.explicit_listen_ready!==true;
  dialog.disabled=blocked||d.telemetry?.dialog_ready!==true;
  off.disabled=!d?.online||off.hasAttribute("aria-busy");
 }
 const wakeLabels={
  server:"Захват для проверки на Core",local_go:"Детектор на станции",disabled:"Отключена в настройках клиента",
  native_owner:"Микрофон занят штатной Алисой",
  mic_unavailable:"Микрофон выключен или недоступен",audio_busy:"Воспроизводится звук",model_error:"Не загружена локальная модель",
  capture_error:"Ошибка захвата или обработки",listening:"Ожидается вопрос",processing:"Обработка вопроса или ответа",
  no_question:"После имени нет речи",filtered:"Вопрос отброшен фильтром",recognizer_failed:"Сбой проверки на Core",
  command:"Команда передана планировщику",played:"Ответ воспроизведён",turn_failed:"Ответ не воспроизведён"
 };
 function renderDevice(d){latestMicState=d;
  const tm={...d.telemetry};
  for(const k of ["wake_listener","wake_event"])if(tm[k])tm[k]=wakeLabels[tm[k]]||"Нет данных";
  const tel={wake_listener:"Активация голосом",wake_event:"Последнее событие за 5 минут",client_version:"Версия клиента",uptime_s:"Время работы, с",rss_kib:"Память клиента, КиБ",mem_available_kib:"Свободная память, КиБ",mic_muted:"Микрофон выключен",capture_running:"Захват запущен",audio_busy:"Аудиовыход занят",jobs_ready:"Очередь готова",dialog_ready:"Диалог готов",explicit_listen_ready:"Явная активация доступна",last_checked:"Время снимка"};$("dev-telemetry").replaceChildren(...Object.entries(tel).map(([k,label])=>{const v=tm[k]??(k==="jobs_ready"?(tm.jobsReady??d.jobs_ready??d.jobsReady):undefined);return record(label,v==null?"Нет данных":v===true?"Да":v===false?"Нет":String(v))}));syncMic();
  $("dev-online").textContent=d.online?"В сети":d.configured?"Не в сети":"Не настроена";
  $("dev-id").textContent=d.id||"—";$("dev-active").textContent=d.provider||deviceSettings?.provider||"—";$("dev-zone").textContent=d.timezone||deviceSettings?.timezone||"—";
  $("dev-seen").textContent=d.last_seen&&Number.isFinite(Date.parse(d.last_seen))?fmtTime(d.last_seen):"Нет данных";
  const cap=d.capabilities,features=[];if(Array.isArray(cap))features.push(...cap);else if(cap){if(cap.protocol)features.push("Протокол: "+cap.protocol);if(cap.turn)features.push("Голосовой диалог");if(cap.input?.format)features.push("Вход: "+[cap.input.format,cap.input.sample_rate?cap.input.sample_rate+" Гц":"",cap.input.max_seconds?"до "+cap.input.max_seconds+" с":""].filter(Boolean).join(" · "));if(cap.output?.format)features.push("Ответ: "+cap.output.format)}$("dev-caps").textContent=features.join("; ")||"Нет данных о протоколе";
  const duration=d.last_request_ms??d.last_turn_ms;$("dev-timing").textContent=Number.isFinite(duration)&&(duration>0||d.turns_completed>0)?duration+" мс":"Нет данных";
 }
 function deviceModels(){const v=deviceProviders.find(x=>x.id===$("dev-provider").value);$("dev-models").replaceChildren(...(v?.models||[]).map(k=>{const o=node("option");o.value=k;return o}))}
 async function readDevice(){const seq=++deviceSeq;const [d,c,p]=await Promise.all([api("/v1/devices"),api("/v1/device/settings"),api("/v1/providers")]);if(seq!==deviceSeq)return;deviceSettings=c;deviceProviders=p;renderDevice(d);
  const sel=$("dev-provider");sel.replaceChildren();for(const v of p){const o=node("option",v.id+(v.available?"":" (недоступен)"));o.value=v.id;o.disabled=!v.available&&v.id!==c.provider;sel.append(o)}if(c.provider&&!p.some(v=>v.id===c.provider)){const o=node("option",c.provider);o.value=c.provider;sel.append(o)}sel.value=c.provider||"mock";deviceModels();$("dev-model").value=c.model||"";$("dev-timezone").value=c.timezone||"UTC";$("dev-alarm-tone").value=c.alarm_tone||"default";$("dev-fields").disabled=!c.configured;
 }
 function deviceMonitor(){clearTimeout(monitor);if(!token||currentPage!=="device"||document.hidden)return; monitor=setTimeout(async()=>{try{renderDevice(await api("/v1/devices"));await jobs()}catch(e){if(e.name!=="AbortError"){$("dev-online").textContent="Не удалось обновить состояние";latestMicState=null;syncMic()}}finally{deviceMonitor()}},30000)}
 function openDevice(){deviceMonitor();if(currentPage==="device"&&token)readDevice().catch(e=>{if(e.name!=="AbortError"&&currentPage==="device")notify(msg(e),true)})}
 window.addEventListener("hashchange",openDevice);document.addEventListener("visibilitychange",deviceMonitor);window.addEventListener("pagehide",()=>clearTimeout(monitor));
 click("device-read",async()=>{await Promise.all([readDevice(),status()])});$("dev-provider").onchange=()=>{$("dev-model").value="";deviceModels()};
 submit("device-form",async()=>{if(!deviceSettings?.configured)return;const provider=$("dev-provider").value,model=$("dev-model").value.trim(),timezone=$("dev-timezone").value.trim();
  if(provider!=="mock"&&provider!==deviceSettings.provider&&!confirm("Передавать следующие голосовые запросы станции провайдеру "+provider+"?"))return;
  await api("/v1/device/settings",{method:"PUT",body:{provider,model,timezone,alarm_tone:$("dev-alarm-tone").value}});await readDevice();notify("Настройки станции сохранены.")});
 async function providers(){const p=await api("/v1/providers");const list=$("provider-list"),sel=$("chat-provider"),old=sel.value;list.replaceChildren();sel.replaceChildren();for(const v of p){const option=node("option",v.id);option.value=v.id;option.disabled=!v.available;sel.append(option);list.append(record(v.id,(v.available?"Доступен":"Не подключён")+" · "+(v.authorization||"Локальный")+" · Модели: "+(v.models||[]).join(", ")))}sel.value=[...sel.options].some(o=>o.value===old&&!o.disabled)?old:"mock"}
 async function openSession(){
  const remember=$("auth-remember").checked;
  $("auth-token").disabled=$("auth-remember").disabled=true;
  try{await status();await providers()}catch(e){if(e.status===401){token="";writeToken("")}throw e}
  finally{$("auth-token").disabled=$("auth-remember").disabled=false}
  const saved=writeToken(remember?token:"");
  $("auth-token").value="";$("login-screen").hidden=true;$("app").hidden=false;$("session").hidden=false;
  notify(remember&&saved?"Локальная сессия открыта.":remember?"Браузер запретил сохранение ключа. Вход действует до перезагрузки страницы.":"Ключ не сохранён. Вход действует до перезагрузки страницы.");
  openDevice();hydrateUtilityPage();
 }
 // Mount the login form only when we can handle it. A native submission
 // while the deferred script is downloading would just reload the page.
 const loginTemplate=$("login-template");
 loginTemplate.replaceWith(loginTemplate.content);
 submit("auth-form",async()=>{if(!$("app").hidden)return;token=$("auth-token").value.trim();await openSession()});
 $("logout").onclick=()=>{generation++;token="";writeToken("");for(const a of pending)a.abort();disableRing();if(audioURL)URL.revokeObjectURL(audioURL);location.reload()};
 click("refresh-status",status);click("refresh-providers",providers);
 $("chat-provider").onchange=()=>{$("chat-model").value="";$("chat-models").replaceChildren()};
 function renderChatModels(p,d){if($("chat-provider").value!==p)return;$("chat-models").replaceChildren(...d.map(k=>{const o=node("option");o.value=k;return o}));const old=$("chat-model").value.trim();if(d.length&&!d.includes(old))$("chat-model").value=d[0]}
 click("chat-catalog",async()=>{const p=$("chat-provider").value;const d=await api("/v1/models?provider="+encodeURIComponent(p));renderChatModels(p,d);notify(d.length?"Моделей в каталоге: "+d.length:"Доступных моделей нет.")});
 let chatRaw="",paint=0;
 function drawChat(){cancelAnimationFrame(paint);paint=0;const out=$("chat-reply"),frag=document.createDocumentFragment();let lines=null,list=null;for(const line of chatRaw.split("\n")){if(/^\s*`{3}/.test(line)){if(lines){const pre=node("pre");pre.append(node("code",lines.join("\n")));frag.append(pre);lines=null}else lines=[];list=null;continue}if(lines){lines.push(line);continue}if(/^[-*] /.test(line)){if(!list){list=node("ul");frag.append(list)}list.append(node("li",line.slice(2)));continue}list=null;const h=/^(#{1,4}) (.+)/.exec(line);if(line)frag.append(node(h?"h"+Math.min(h[1].length+1,5):"p",h?h[2]:line))}if(lines){const pre=node("pre");pre.append(node("code",lines.join("\n")));frag.append(pre)}out.replaceChildren(frag);out.hidden=!chatRaw;$("chat-copy").disabled=!chatRaw}
 async function receiveChat(body,signal){const res=await fetch("/v1/chat/stream",{method:"POST",headers:{Authorization:"Bearer "+token,"Content-Type":"application/json",Accept:"text/event-stream"},body:JSON.stringify(body),signal,credentials:"omit",redirect:"error",cache:"no-store",referrerPolicy:"no-referrer"});if(!res.ok){const e=await res.json().catch(()=>({}));throw Error(errors[e.error?.code]||e.error?.message||"Не удалось начать запрос (HTTP "+res.status+").")}if(!/^text\/event-stream(?:;|$)/i.test(res.headers.get("Content-Type")||"")||!res.body)throw Error("Сервер не открыл поток ответа.");
 const reader=res.body.getReader(),dec=new TextDecoder();let buf="",kind="",data=[];try{for(;;){const r=await reader.read();if(r.done)throw Error("Соединение закрыто до завершения ответа.");buf+=dec.decode(r.value,{stream:true});let n;while((n=buf.indexOf("\n"))!==-1){const line=buf.slice(0,n).replace(/\r$/,"");buf=buf.slice(n+1);if(line.startsWith("event:"))kind=line.slice(6).trim();else if(line.startsWith("data:"))data.push(line.slice(5).replace(/^ /,""));else if(!line){if(data.length){const v=JSON.parse(data.join("\n"));if(kind==="completed")return v;if(kind==="error")throw Error(errors[v.code]||v.message||"Провайдер прервал ответ.");if(kind==="delta"&&typeof v.text==="string"){if(chatRaw.length+v.text.length>65536)throw Error("Ответ слишком длинный.");chatRaw+=v.text;if(!paint)paint=requestAnimationFrame(drawChat)}}data=[];kind=""}}if(buf.length>131072)throw Error("Неверный формат потока.")}}finally{await reader.cancel().catch(()=>{});reader.releaseLock()}}
 submit("chat-form",async()=>{if(!token)throw Error("Сначала введи ключ доступа.");if(controller)return;const provider=$("chat-provider").value,model=$("chat-model").value.trim(),body={provider,model,text:$("question").value,...chatBinding(provider,model)};if(provider!=="mock"&&!confirm("Отправить текст"+(body.session_id?" и историю выбранной сессии":"")+" провайдеру "+provider+"?"))return;controller=new AbortController();pending.add(controller);chatRaw="";drawChat();$("chat-stop").disabled=false;$("stream-state").textContent="Получаю ответ от "+provider+"…";try{if(!body.model){if(provider==="mock")body.model="mock";else{const d=await api("/v1/models?provider="+encodeURIComponent(provider),{signal:controller.signal});if(!Array.isArray(d)||!d.length)throw Error("В каталоге выбранного аккаунта нет доступных моделей.");body.model=d[0];renderChatModels(provider,d)}}const v=await receiveChat(body,controller.signal);$("stream-state").textContent="Ответ получен · "+[v.provider,v.model].filter(Boolean).join(" / ")}catch(e){$("stream-state").textContent=(e.name==="AbortError"?"Остановлено":"Ответ не завершён")+(chatRaw?" · показана полученная часть.":".");throw e}finally{drawChat();pending.delete(controller);controller=null;$("chat-stop").disabled=true}});
 click("chat-copy",async()=>{if(!navigator.clipboard)throw Error("Копирование недоступно в этом браузере.");await navigator.clipboard.writeText(chatRaw);notify("Ответ скопирован.")});
 let eventCursor=0,eventRows=[];async function eventsRead(reset){const v=await api("/v1/events?since="+(reset?0:eventCursor)+"&limit=40");if(reset||v.gap){eventRows=[];eventCursor=0}for(const e of v.events||[]){eventCursor=e.id;eventRows.push(record(e.type+" · "+e.status,[fmtTime(e.at),e.duration_ms+" мс",e.device,e.provider,e.model].filter(Boolean).join(" · ")))}eventRows=eventRows.slice(-80);$("ev-rows").replaceChildren(...eventRows.slice().reverse());$("ev-status").textContent=(v.gap?"Часть истории утрачена. ":"")+"Показано: "+eventRows.length}
 click("ev-read",()=>eventsRead(false));click("ev-reset",()=>eventsRead(true));
 $("chat-stop").onclick=()=>controller?.abort();
 submit("command-form",async mode=>{const execute=mode==="execute";if(execute&&!confirm("Выполнить эту локальную команду?"))return;const r=await api("/v1/commands",{method:"POST",body:{text:$("command-text").value,timezone:zone(),execute}});show("command-result",(r.executed?"Выполнено":"Результат")+" · "+r.intent+"\n"+r.text);if(r.intent==="music"&&r.action?.url)$("command-result").append(node("br"),link("Открыть поиск ↗",r.action.url))});
 function player(blob,label){if(audioURL)URL.revokeObjectURL(audioURL);audioURL=URL.createObjectURL(blob);$("audio").src=audioURL;$("voice-player").hidden=false;$("voice-caption").textContent=label}
 submit("voice-form",async()=>{const f=$("wave").files[0];if(!f||f.size>700000)throw Error("Файл отсутствует или больше 700 КБ.");const r=await api("/v1/voice?execute=false",{method:"POST",body:f,type:"audio/wav",blob:true});player(r,"Ответ голосового движка")});
 click("ha-status",async()=>{const v=await api("/v1/ha/status");show("ha-result",v.configured?"Настроено. Разрешено устройств: "+v.entity_count :v.status==="invalid_config"?"Конфигурация Home Assistant неверна. Проверь state/homeassistant.json.":"Home Assistant не настроен. См. docs/homeassistant.md в проекте.")});
 click("ha-check",async()=>{await api("/v1/ha/check",{method:"POST"});show("ha-result","Соединение с Home Assistant установлено.")});
 async function entities(){const list=await api("/v1/ha/entities");const out=$("ha-devices");out.replaceChildren();for(const v of list){const actions=(v.actions||[]).map(action=>button(action,async()=>{if(!confirm("Отправить команду "+action+" устройству "+(v.name||v.entity_id)+"?"))return;await api("/v1/ha/action",{method:"POST",body:{entity_id:v.entity_id,action}});notify("Команда отправлена.");await entities()}));out.append(record(v.name||v.entity_id,v.entity_id+" · "+v.state,actions))}if(!list.length)out.append(node("p","Нет разрешённых устройств.","hint"))}
 click("ha-list",entities);
const initialQuotaHint=$("quota-status").textContent;
let voiceRevision=0;
function resetVoiceCheck(){
 ++voiceRevision;
 $("quota-status").textContent=initialQuotaHint;
 $("gemini-text-models").replaceChildren();
}
function renderGeminiStatus(s){
 $("gemini-live-status").textContent=(s.ready?"Gemini Live настроен":"Gemini Live не настроен")+" · активный движок: "+s.active+" · модель "+s.model+", голос "+s.voice+".";
 for(const [id,value] of [["gemini-live-model",s.model],["gemini-text-model",s.text_model]]){
  const field=$(id);
  if(field.value===field.defaultValue)field.value=value||"";
  field.defaultValue=value||"";
 }
}
async function geminiLiveStatus(){
 const rev=voiceRevision,s=await api("/v1/voice/gemini/status");
 if(rev===voiceRevision)renderGeminiStatus(s);
}
click("gemini-status",geminiLiveStatus);
click("gemini-catalog",async()=>{
 const rev=voiceRevision,models=await api("/v1/models?provider=gemini");
 if(rev!==voiceRevision)return;
 $("gemini-text-models").replaceChildren(...models.map(name=>new Option(name,name)));
 notify("Текстовых моделей в каталоге: "+models.length);
});
submit("gemini-model-form",async()=>{
 const live=$("gemini-live-model"),text=$("gemini-text-model");
 const body={live_model:live.value.trim(),text_model:text.value.trim()};
 if(!body.live_model&&!body.text_model)throw Error("Укажи название модели.");
 const s=await api("/v1/voice/models",{method:"PUT",body});
 resetVoiceCheck();
 for(const [field,key] of [[live,"live_model"],[text,"text_model"]]){
  if(field.value.trim()===body[key])field.value=s[key];
  field.defaultValue=s[key];
 }
 const overridden=(body.live_model&&body.live_model!==s.live_model)||(body.text_model&&body.text_model!==s.text_model);
 $("gemini-live-status").textContent="Действующие модели: "+s.live_model+" / "+s.text_model+".";
 notify(overridden?"Модели сохранены, но приоритет имеют переменные окружения Core.":"Модели сохранены: "+s.live_model+" / "+s.text_model);
});
async function refreshQuotas(){
 const rev=voiceRevision,out=$("quota-status");out.textContent="Проверяю подключение без отправки аудио…";
 try{
  const s=await api("/v1/voice/quota"),g=s.gemini||{},c=s.chatgpt_voice||{};
  if(rev!==voiceRevision)return;
  out.textContent="Gemini Live ("+(g.model||"—")+"): "+(g.message||"Нет данных.")+" ChatGPT Voice: "+(c.message||"Нет данных.")+" Проверено: "+fmtTime(s.checked_at);
 }catch(e){if(rev!==voiceRevision)return;out.textContent="Проверка не завершена.";throw e}
}
click("quota-check",refreshQuotas);
async function meteoStatus(){const s=await api("/v1/weather/provider");$("meteo-status").textContent=(s.meteosource_configured?"Meteosource подключён — прогноз идёт через Meteosource.":"Ключ Meteosource не задан — используется Open-Meteo.")+" Ключ хранится на сервере (0600)."}
submit("meteo-form",async()=>{const k=$("meteo-key").value.trim();if(k.length<10)throw Error("Вставь API-ключ Meteosource");await api("/v1/weather/meteosource/key",{method:"PUT",body:{api_key:k}});$("meteo-key").value="";await meteoStatus();notify("Ключ Meteosource сохранён на сервере.")});
click("meteo-remove",async()=>{if(!confirm("Удалить ключ Meteosource с сервера?"))return;await api("/v1/weather/meteosource/key",{method:"DELETE"});await meteoStatus();notify("Ключ Meteosource удалён.")});
submit("gemini-key-form",async()=>{
 const k=$("gemini-key").value.trim();
 if(k.length<10)throw Error("Вставь API-ключ Gemini");
 const s=await api("/v1/voice/gemini/key",{method:"PUT",body:{api_key:k}});
 $("gemini-key").value="";resetVoiceCheck();renderGeminiStatus(s);
 notify("Ключ Gemini сохранён на сервере.");
});
click("gemini-remove",async()=>{
 if(!confirm("Удалить ключ Gemini с сервера?"))return;
 const s=await api("/v1/voice/gemini/key",{method:"DELETE"});
 $("gemini-key").value="";resetVoiceCheck();renderGeminiStatus(s);
 notify("Ключ Gemini удалён.");
});
function bridgeSummary(b){
  if(b.mode!=="chatgpt_voice_app")return "Проверка GPT отдельно недоступна на этой версии Core.";
  if(!b.enabled)return "Мост GPT выключен. Для включения задайте YAGPT_VOICE_BRIDGE=1.";
  if(!b.ready)return "Мост GPT: проверьте виртуальные устройства PulseAudio и сокет Core.";
  if(b.browser_error)return "Мост GPT: "+b.browser_error;
  if(!b.browser_running)return "Мост GPT: выделенный браузер не обнаружен. Запустите browser-voice-open.sh и откройте голосовой режим.";
  if(!b.browser_capture)return "Мост GPT: нет активного захвата. Выберите YaGPT_Browser_Microphone вместо устройства по умолчанию и проверьте разрешение на микрофон.";
  return "Мост GPT: захват виртуального микрофона активен. Ответ ChatGPT не проверялся.";
 }
 click("voice-integrations-read",async()=>{const [v,a,b]=await Promise.all([api("/v1/voice/integrations"),api("/v1/auth/chatgpt/status"),api("/v1/voice/bridge/status?engine=gpt")]);$("voice-integration-status").textContent="Основной движок: "+(v.active||"—")+". "+(a.connected?"Текстовый ChatGPT: подключён. ":"Текстовый ChatGPT: не подключён. ")+bridgeSummary(b)});
 click("bridge-read",async()=>{const b=await api("/v1/voice/bridge/status?engine=gpt");$("voice-integration-status").textContent=bridgeSummary(b)});
 submit("voice-integration-form",async()=>{const p=$("voice-integration-profile").value;const v=await api("/v1/voice/realtime/preview",{method:"POST",body:{profile:p}});$("voice-integration-status").textContent=v.profile==="chatgpt_voice_app"?"Нужен официальный голосовой режим и отдельный аудиомост; вход в аккаунт не переносится.":"Нужны отдельная оплата API и явное согласие; сейчас ничего не запущено."});
 async function readStationSpotify(){const v=await api("/v1/spotify/station-profile");$("station-spotify-name").value=v.settings.name;$("station-spotify-volume").value=v.settings.volume;$("station-spotify-bitrate").value=String(v.settings.bitrate);$("spotify-mode").textContent="Станция: "+v.device_id+" · Spotifyd не запущен этим профилем. Сопряжение не проверялось."}
 click("spotify-status",readStationSpotify);
 submit("station-spotify",async()=>{await api("/v1/spotify/station-profile",{method:"PUT",body:{name:$("station-spotify-name").value,volume:Number($("station-spotify-volume").value),bitrate:Number($("station-spotify-bitrate").value)}});await readStationSpotify()});
 submit("spotify-search",async()=>{const v=await api("/v1/spotify/search-link",{method:"POST",body:{query:$("spotify-query").value}});$("spotify-result").replaceChildren(link("Открыть поиск Spotify ↗",v.url))});
 submit("spotify-control",async()=>{const op=$("spotify-operation").value;const b={operation:op,execute:false};if($("spotify-uri").value.trim())b.uri=$("spotify-uri").value.trim();if($("spotify-value").value!=="")b.value=Number($("spotify-value").value);const v=await api("/v1/spotify/control",{method:"POST",body:b});$("spotify-preview").textContent="Предпросмотр: "+v.operation+". Не выполнено."});
 let lightingProfile=null,lightingPending=false;
 function clockPreview(){
  for(const id of ["clock-brightness","night-clock-brightness"])$(id+"-out").value=$(id).value;
 }
 for(const id of ["clock-brightness","night-clock-brightness"])$(id).addEventListener("input",clockPreview);
 function lightingRuntime(v){
  const states={offline:"Станция недоступна.",unconfirmed:"Клиент ещё не подтвердил получение профиля.",pending:"Новый профиль ожидает синхронизации.",staged:"Станция получила профиль. В штатном режиме яркость не меняется.",blocked:"Управление часами сейчас недоступно: проверьте штатный режим, микрофон и активную индикацию.",standalone_applied:"Станция подтвердила настройку яркости часов."};
  return states[v.runtime]||"Пока нет подтверждения применения на колонке.";
 }
 function syncLighting(){
  $("lighting-read").disabled=lightingPending;
  for(const el of $("lighting-form").querySelectorAll('input,button[type="submit"]'))el.disabled=lightingPending||!lightingProfile;
 }
 async function loadLighting(){
  if(lightingPending)return;
  lightingPending=true;lightingProfile=null;syncLighting();
  $("lighting-status").textContent="Загружаю профиль часов…";
  try{
   const v=await api("/v1/lighting"),p=v.profile;
   $("clock-brightness").value=p.clock_brightness;$("night-enabled").checked=p.night_enabled!==false;
   $("night-start").value=p.night_start||"22:00";$("night-end").value=p.night_end||"07:00";
   $("night-clock-brightness").value=p.night_clock_brightness??25;clockPreview();
   lightingProfile=p;$("lighting-status").textContent="Загружен сохранённый профиль. "+lightingRuntime(v);
  }catch(e){$("lighting-status").textContent="Профиль часов недоступен. Повторите загрузку.";throw e}
  finally{lightingPending=false;syncLighting()}
 }
 click("lighting-read",loadLighting);
 submit("lighting-form",async()=>{
  if(!lightingProfile||lightingPending)return;
  const body={...lightingProfile,clock_brightness:Number($("clock-brightness").value),night_enabled:$("night-enabled").checked,night_start:$("night-start").value,night_end:$("night-end").value,night_clock_brightness:Number($("night-clock-brightness").value)};
  lightingPending=true;syncLighting();
  try{
   const v=await api("/v1/lighting",{method:"PUT",body});lightingProfile=v.profile;
   $("lighting-status").textContent="Профиль сохранён. "+lightingRuntime(v);
  }finally{lightingPending=false;syncLighting()}
 });
 click("music-status",async()=>{const v=await api("/v1/music/status");show("music-mode",v.search_available?"YouTube Data API настроен; подлинность ключа проверяется при поиске.":"Режим ссылок: API-ключ не нужен.")});
 submit("music-form",async()=>{const v=await api("/v1/music/search",{method:"POST",body:{query:$("music-query").value}});const out=$("music-result");out.replaceChildren(record(v.query,v.mode==="links"?"Поиск откроется на YouTube Music.":"Результаты музыкальной категории YouTube.",[link("Открыть поиск ↗",v.search_url)]));for(const item of v.items||[])out.append(record(item.title,item.artist?"Канал: "+item.artist:"Канал не указан",[link("Открыть трек ↗",item.url)]))});
 click("soundcloud-status",async()=>{const v=await api("/v1/soundcloud/status");show("soundcloud-mode",v.configured?"SoundCloud API настроен: станция получает прямой поток с CDN.":"SoundCloud API не настроен: сохрани client_id в state/secrets/soundcloud.json (0600).")});
 submit("soundcloud-form",async()=>{const v=await api("/v1/soundcloud/search",{method:"POST",body:{query:$("soundcloud-query").value}});const out=$("soundcloud-result");out.replaceChildren(record(v.query,"Официальный API SoundCloud. Запуск воспроизведения из панели не выполняется.",[]));for(const item of v.items||[])out.append(record(item.title,item.artist||"Исполнитель не указан",[link("Открыть на SoundCloud ↗",item.url)]))});
 let locationReadSeq=0;
 $("region-form").addEventListener("input",()=>{locationReadSeq++});
 function renderLocation(v){const l=v.location;for(const [id,key] of Object.entries({city:"name",country:"country",region:"region",zone:"timezone",locale:"locale",lat:"latitude",lon:"longitude"}))$("region-"+id).value=l?.[key]??"";const fmt=x=>new Intl.NumberFormat(l?.locale||"ru-RU",{minimumFractionDigits:1,maximumFractionDigits:1}).format(x);show("location",l?[l.name,l.region,l.country,l.timezone,fmt(l.latitude)+"°, "+fmt(l.longitude)+"°"].filter(Boolean).join(" · "):"Место не сохранено.")}
 async function saveLocation(v){locationReadSeq++;const d=await api("/v1/location",{method:"PUT",body:{name:v.name,country:v.country||"",region:v.region||v.admin1||"",timezone:v.timezone||"",locale:v.locale||"",latitude:Math.round(v.latitude*10)/10,longitude:Math.round(v.longitude*10)/10}});renderLocation(d);const cache=await api("/v1/weather/cache");if(cache.available)renderWeather(cache.forecast);else $("forecast").replaceChildren(node("p","Прогноз не загружен. Нажми «Получить погоду».","hint"));notify("Место сохранено на сервере.")}
 submit("region-form",()=>saveLocation({name:$("region-city").value.trim(),country:$("region-country").value.trim(),region:$("region-region").value.trim(),timezone:$("region-zone").value.trim(),locale:$("region-locale").value,latitude:Number($("region-lat").value),longitude:Number($("region-lon").value)}));
 submit("city-form",async()=>{const v=await api("/v1/location/search?q="+encodeURIComponent($("city-query").value));const out=$("city-list");out.replaceChildren();for(const city of v.results||[])out.append(record(city.name,[city.admin1,city.country].filter(Boolean).join(" · "),[button("Выбрать",()=>saveLocation(city))]));if(!v.results?.length)out.append(node("p","Город не найден.","hint"))});
 let geoSeq=0,geoDraft=null;
 function clearGeo(){geoSeq++;geoDraft=null;$("geo-preview").hidden=true;$("geo-save").disabled=true;$("geo-status").textContent="";$("geo-coords").textContent="";$("geo-zone").textContent="";$("geo-name").value="Моё место";$("geo-grid").value="1"}
 function previewGeo(){if(!geoDraft)return;const d=Number($("geo-grid").value)===0?0:1;const coords=geoDraft.map(x=>Number(x.toFixed(d)));$("geo-coords").textContent="Для сохранения: "+coords.map(x=>x.toFixed(d)+"°").join(", ");return coords}
 $("geo-grid").onchange=previewGeo;
 $("geo-cancel").onclick=()=>{clearGeo();notify("Определение места отменено. Ничего не сохранено.")};window.addEventListener("hashchange",()=>{if(currentPage!=="weather")clearGeo()});
 click("geolocate",async()=>{if(!token)throw Error("Сначала введи ключ доступа.");if(!navigator.geolocation)throw Error("Геолокация недоступна на этом устройстве.");clearGeo();const gen=generation,id=geoSeq;$("geo-preview").hidden=false;$("geo-status").textContent="Ожидаем разрешения браузера. Координаты не сохранены.";try{const l=await new Promise((ok,no)=>navigator.geolocation.getCurrentPosition(ok,e=>no(Error(e.code===1?"Доступ к геолокации не разрешён. Можно выбрать город вручную.":"Не удалось определить место.")),{enableHighAccuracy:false,timeout:12000,maximumAge:600000}));if(gen!==generation||id!==geoSeq||currentPage!=="weather")return;const c=l.coords;if(!Number.isFinite(c.latitude)||!Number.isFinite(c.longitude)||Math.abs(c.latitude)>90||Math.abs(c.longitude)>180)throw Error("Браузер вернул недопустимые координаты.");geoDraft=[Number(c.latitude.toFixed(1)),Number(c.longitude.toFixed(1))];$("geo-status").textContent="Место определено. Данные не отправлены.";$("geo-zone").textContent="Часовой пояс браузера: "+zone();$("geo-save").disabled=false;previewGeo()}catch(e){if(gen!==generation||id!==geoSeq)return;clearGeo();throw e}});
 submit("geo-preview",async()=>{const coords=previewGeo(),name=$("geo-name").value.trim();if(!coords||!name)throw Error("Укажи название и определи место.");await saveLocation({name,timezone:zone(),latitude:coords[0],longitude:coords[1]});clearGeo()});
 click("get-location",loadLocationPage);
 click("clear-location",async()=>{if(!confirm("Удалить сохранённое место?"))return;locationReadSeq++;await api("/v1/location",{method:"DELETE"});renderLocation({location:null});$("forecast").replaceChildren()});
 const conditions=k=>k==null?"Состояние не указано":({0:"Ясно",1:"Преимущественно ясно",2:"Переменная облачность",3:"Пасмурно",45:"Туман",48:"Изморозь",51:"Лёгкая морось",53:"Морось",55:"Сильная морось",56:"Ледяная морось",57:"Ледяная морось",61:"Небольшой дождь",63:"Дождь",65:"Ливень",66:"Ледяной дождь",67:"Ледяной дождь",71:"Небольшой снег",73:"Снег",75:"Сильный снег",77:"Снежные зёрна",80:"Кратковременный дождь",81:"Ливень",82:"Сильный ливень",85:"Снегопад",86:"Сильный снегопад",95:"Гроза",96:"Гроза с градом",99:"Гроза с градом"}[k]||"Код погоды: "+k);
 function renderWeather(v){const now=v.current||{},out=$("forecast");out.replaceChildren(record((v.location?.name||"Прогноз")+": "+(now.temperature_c??"—")+" °C",conditions(now.weather_code)+" · Ощущается как "+(now.feels_like_c??"—")+" °C · Влажность "+(now.humidity_pct??"—")+"% · Ветер "+(now.wind_kph??"—")+" км/ч"+(v.timezone?" · "+v.timezone:"")+(v.freshness==="stale"?" · УСТАРЕВШИЙ прогноз от "+fmtTime(v.fetched_at):v.cached?" · Из кеша":"")));for(const day of v.daily||[])out.append(record(day.date,conditions(day.weather_code)+" · "+(day.min_c??"—")+"…"+(day.max_c??"—")+" °C"))}
 async function loadLocationPage(){const seq=++locationReadSeq,gen=generation;const [loc,cache]=await Promise.all([api("/v1/location"),api("/v1/weather/cache")]);if(seq!==locationReadSeq||gen!==generation||currentPage!=="weather")return;renderLocation(loc);if(cache.available)renderWeather(cache.forecast);else $("forecast").replaceChildren(node("p",loc.configured?"Сохранённого прогноза нет. Нажми «Получить погоду».":"Сначала выбери и сохрани место.","hint"))}
 click("get-weather",async()=>renderWeather(await api("/v1/weather")));
 $("alarm-repeat").onchange=()=>{$("alarm-days").hidden=$("alarm-repeat").value!=="weekly"};
 const repeatLabel=v=>({daily:"Ежедневно",weekdays:"По будням",weekends:"По выходным"}[v]||(v?.startsWith("weekly:")?v.slice(7).split(",").map(x=>({mon:"Пн",tue:"Вт",wed:"Ср",thu:"Чт",fri:"Пт",sat:"Сб",sun:"Вс"}[x]||"")).join(", "):""));
 submit("alarm-form",async()=>{const dt=new Date($("alarm-time").value);if(!Number.isFinite(dt.valueOf())||dt<=new Date())throw Error("Укажи будущее время.");const d={label:$("alarm-label").value,due_at:dt.toISOString()};const mode=$("alarm-repeat").value;if(mode){const day=["sun","mon","tue","wed","thu","fri","sat"][dt.getDay()],picked=[...$("alarm-days").querySelectorAll("input:checked")].map(x=>x.value);if(mode==="weekly"&&!picked.length)throw Error("Выбери хотя бы один день.");if(mode==="weekly"&&!picked.includes(day)||mode==="weekdays"&&["sat","sun"].includes(day)||mode==="weekends"&&!["sat","sun"].includes(day))throw Error("Первая дата должна приходиться на выбранный день недели.");d.repeat=mode==="weekly"?"weekly:"+picked.join(","):mode;d.timezone=zone()}await api("/v1/alarms",{method:"POST",body:d});await alarms();notify("Будильник сохранён.")});
 submit("timer-form",async()=>{const duration=Number($("timer-min").value)*60+Number($("timer-sec").value);if(!Number.isSafeInteger(duration)||duration<1||duration>31536000)throw Error("Длительность: от 1 секунды до года.");await api("/v1/timers",{method:"POST",body:{duration_seconds:duration,label:$("timer-label").value.trim()||"Таймер"}});await alarms();notify("Таймер запущен.")});
 async function alarms(){const rows=await api("/v1/alarms");lastRows=rows;const out=$("alarm-list");out.replaceChildren();const sorted=rows.slice().sort((a,b)=>a.acknowledged-b.acknowledged||Date.parse(a.due_at)-Date.parse(b.due_at));for(const a of sorted){const base="/v1/alarms/"+encodeURIComponent(a.id),due=!a.acknowledged&&Date.parse(a.due_at)<=Date.now();const handles=[];if(due){handles.push(button("Подтвердить",async()=>{await api(base+"/ack?due_at="+encodeURIComponent(a.due_at),{method:"POST"});await alarms()}),button("+5 минут",async()=>{await api(base+"/snooze",{method:"POST",body:{seconds:300,due_at:a.due_at}});await alarms()}))}handles.push(button("Удалить",async()=>{if(!confirm("Удалить «"+a.label+"»?"))return;await api(base,{method:"DELETE"});await alarms()}));out.append(record(a.label,(a.kind==="timer"?"Таймер":"Будильник")+" · "+fmtTime(a.due_at)+(a.repeat?" · "+repeatLabel(a.repeat):"")+(a.acknowledged?" · Подтверждён":due?" · Пора!":""),handles))}if(!rows.length)out.append(node("p","Список пока пуст.","hint"));if(ringContext)scheduleRing()}
 click("alarm-refresh",alarms);
 let stopwatch=null,stopwatchAnchor=0,stopwatchTick=null,stopwatchPending=false,stopwatchSeq=0;
 function syncStopwatchControls(){
  const blocked=stopwatchPending||!stopwatch;
  $("stopwatch-start").disabled=blocked||stopwatch.running;
  $("stopwatch-pause").disabled=blocked||!stopwatch.running;
  $("stopwatch-reset").disabled=blocked||(!stopwatch.running&&!stopwatch.elapsed_ms);
 }
 function paintStopwatch(){if(!stopwatch)return;const ms=Math.min(315360000000,stopwatch.elapsed_ms+(stopwatch.running?Math.max(0,performance.now()-stopwatchAnchor):0)),n=Math.floor(ms/1000);$("stopwatch-time").textContent=[Math.floor(n/3600),Math.floor(n/60)%60,n%60].map(x=>String(x).padStart(2,"0")).join(":")}
 function renderStopwatch(v){stopwatch=v;stopwatchAnchor=performance.now();paintStopwatch();syncStopwatchControls();clearInterval(stopwatchTick);if(v.running&&currentPage==="alarms"&&!document.hidden)stopwatchTick=setInterval(paintStopwatch,250);$("stopwatch-status").textContent=v.running?"Запущен, состояние сохранено на сервере.":"Остановлен, состояние сохранено на сервере."}
 async function readStopwatch(){
  if(stopwatchPending)return;
  const seq=++stopwatchSeq,v=await api("/v1/stopwatch");
  if(seq===stopwatchSeq)renderStopwatch(v);
 }
 for(const a of ["start","pause","reset"])click("stopwatch-"+a,async()=>{
  ++stopwatchSeq;stopwatchPending=true;syncStopwatchControls();
  try{renderStopwatch(await api("/v1/stopwatch",{method:"POST",body:{action:a}}))}
  finally{stopwatchPending=false;syncStopwatchControls()}
 });
click("comp-wake-probe",async()=>{
 const out=$("comp-wake-status");
 out.textContent="Проверяю доступность…";
 try{
  const d=await api("/v1/components/wake/status");
  const mode=d.mode==="vosk"?"Vosk/Whisper":"TFLite ("+d.mode+")";
  const limits=Object.entries(d.thresholds||{}).map(([k,v])=>k+": "+v).join(", ");
  out.textContent=[mode+" отвечает",d.model,limits?"Пороги сервиса: "+limits:""].filter(Boolean).join(" · ");
 }catch(e){out.textContent="Не удалось проверить движок.";throw e}
});
async function componentsRead(){$("comp-wake-status").textContent="";const d=await api("/v1/components"),s=d.settings;const v=(id,x)=>$(id).value=x??"";const c=(id,x)=>$(id).checked=!!x;$("comp-airplay-enabled").checked=!!s.airplay.enabled;v("comp-airplay-name",s.airplay.name);v("comp-airplay-listen",s.airplay.listen_address);v("comp-airplay-iface",s.airplay.interface);v("comp-airplay-device",s.airplay.device);v("comp-airplay-delay",s.airplay.output_delay_ms);v("comp-airplay-vol",s.airplay.initial_volume_db);$("comp-bt-enabled").checked=!!s.bt_proxy.enabled;v("comp-bt-aliases",s.bt_proxy.aliases);$("comp-esphome-enabled").checked=!!s.esphome.enabled;v("comp-esphome-name",s.esphome.name);v("comp-esphome-mac",s.esphome.mac_address);v("comp-esphome-port",s.esphome.port);v("comp-esphome-model",s.esphome.model);v("comp-esphome-area",s.esphome.suggested_area);$("comp-sendspin-enabled").checked=!!s.sendspin.enabled;v("comp-sendspin-server",s.sendspin.server_addr);v("comp-sendspin-path",s.sendspin.path);v("comp-sendspin-name",s.sendspin.name);v("comp-sendspin-output",s.sendspin.output);v("comp-wake-engine",s.wake.engine);v("comp-wake-word",s.wake.wake_word);v("comp-wake-model",s.wake.model_path);v("comp-wake-threshold",s.wake.threshold);$("esphome-key-status").textContent=d.secrets.esphome_api_key_configured?"Ключ ESPHome сохранён на сервере.":"Ключ ESPHome не задан — ESPHome API работает без шифрования.";$("sendspin-psk-status").textContent=d.secrets.sendspin_psk_configured?"PSK Sendspin сохранён на сервере.":"PSK Sendspin не задан — используется Sentinel PSK."}
submit("components-form",async()=>{const body={airplay:{enabled:$("comp-airplay-enabled").checked,name:$("comp-airplay-name").value.trim(),interface:$("comp-airplay-iface").value.trim(),listen_address:$("comp-airplay-listen").value.trim(),device:$("comp-airplay-device").value.trim(),output_delay_ms:Number($("comp-airplay-delay").value),initial_volume_db:Number($("comp-airplay-vol").value)},bt_proxy:{enabled:$("comp-bt-enabled").checked,aliases:$("comp-bt-aliases").value.trim()},esphome:{enabled:$("comp-esphome-enabled").checked,name:$("comp-esphome-name").value.trim(),mac_address:$("comp-esphome-mac").value.trim(),port:Number($("comp-esphome-port").value),model:$("comp-esphome-model").value.trim(),suggested_area:$("comp-esphome-area").value.trim()},sendspin:{enabled:$("comp-sendspin-enabled").checked,server_addr:$("comp-sendspin-server").value.trim(),path:$("comp-sendspin-path").value.trim(),name:$("comp-sendspin-name").value.trim(),output:$("comp-sendspin-output").value.trim()},wake:{engine:$("comp-wake-engine").value,wake_word:$("comp-wake-word").value.trim(),model_path:$("comp-wake-model").value.trim(),threshold:Number($("comp-wake-threshold").value)}};await api("/v1/components",{method:"PUT",body});await componentsRead();notify("Настройки компонентов сохранены.")});
submit("esphome-key-form",async()=>{const k=$("esphome-key").value.trim();if(k.length<20)throw Error("Вставь base64-ключ ESPHome");await api("/v1/components/esphome/key",{method:"PUT",body:{api_key:k}});$("esphome-key").value="";await componentsRead();notify("Ключ ESPHome сохранён.")});
click("esphome-key-remove",async()=>{if(!confirm("Удалить ключ ESPHome?"))return;await api("/v1/components/esphome/key",{method:"DELETE"});await componentsRead();notify("Ключ ESPHome удалён.")});
submit("sendspin-psk-form",async()=>{const k=$("sendspin-psk").value.trim();if(k.length<20)throw Error("Вставь base64 PSK Sendspin");await api("/v1/components/sendspin/psk",{method:"PUT",body:{psk:k}});$("sendspin-psk").value="";await componentsRead();notify("PSK Sendspin сохранён.")});
click("sendspin-psk-remove",async()=>{if(!confirm("Удалить PSK Sendspin?"))return;await api("/v1/components/sendspin/psk",{method:"DELETE"});await componentsRead();notify("PSK Sendspin удалён.")});
 async function loadLogging(){
  const level=$("log-level"),status=$("logging-status");
  const station=$("station-log-level"),save=$("save-log-level");
  level.disabled=station.disabled=save.disabled=true;status.textContent="Загружаю уровень…";
  try{
   const d=await api("/v1/logging");
   level.value=d.level;station.value=d.station_level||"";
   level.disabled=save.disabled=false;station.disabled=typeof d.station_level!=="string";
   status.textContent="Core: "+d.level+" · станция: "+(d.station_level||"локально");
  }catch(e){status.textContent="Не удалось загрузить уровень.";throw e}
 }
 submit("logging-form",async()=>{
  const level=$("log-level");
  if(level.disabled)return;
  const body={level:level.value},station=$("station-log-level");
  if(!station.disabled)body.station_level=station.value;
  const d=await api("/v1/logging",{method:"PUT",body});
  level.value=d.level;station.value=d.station_level||"";
  $("logging-status").textContent="Сохранено: Core "+d.level+" · станция: "+(d.station_level||"локально");
  notify("Уровень логирования: "+d.level);
 });
 function hydrateUtilityPage(){clearInterval(stopwatchTick);if(!token)return;const page=currentPage,gen=generation;let tasks=[];if(page==="weather")tasks=[loadLocationPage,meteoStatus];else if(page==="lighting")tasks=[loadLighting];else if(page==="components")tasks=[componentsRead];else if(page==="logging")tasks=[loadLogging];else if(page==="organizer")tasks=[notesRead,remRead];else if(page==="alarms")tasks=[alarms,readStopwatch];else if(page==="voice")tasks=[geminiLiveStatus];for(const load of tasks)load().catch(e=>{if(page===currentPage&&gen===generation&&e.name!=="AbortError")notify(msg(e),true)})}
 window.addEventListener("hashchange",hydrateUtilityPage);window.addEventListener("pagehide",()=>clearInterval(stopwatchTick));document.addEventListener("visibilitychange",()=>{clearInterval(stopwatchTick);if(!document.hidden&&token&&currentPage==="alarms")readStopwatch().catch(e=>notify(msg(e),true))});

 function disableRing(){clearTimeout(ringTimer);ringTimer=null;if(ringContext)ringContext.close().catch(()=>{});ringContext=null;notified.clear();$("ring").setAttribute("aria-pressed","false");$("ring").textContent="Включить сигнал на вкладке"}
 function pulse(){const t=ringContext.currentTime;for(let i=0;i<2;i++){const o=ringContext.createOscillator(),v=ringContext.createGain();o.connect(v);v.connect(ringContext.destination);o.frequency.value=740;v.gain.setValueAtTime(.001,t+i*.26);v.gain.exponentialRampToValueAtTime(.09,t+i*.26+.02);v.gain.exponentialRampToValueAtTime(.001,t+i*.26+.19);o.start(t+i*.26);o.stop(t+i*.26+.2);o.onended=()=>{o.disconnect();v.disconnect()}}}
 function pollRing(){if(!ringContext)return;alarms().catch(e=>{if(!ringContext)return;if(e.status===401){disableRing();notify(msg(e),true);return}notify("Не удалось обновить будильники. Повтор через 30 секунд.",true);ringTimer=setTimeout(pollRing,30000)})}
 function scheduleRing(){clearTimeout(ringTimer);if(!ringContext||!token)return;const active=lastRows.filter(a=>!a.acknowledged);const current=new Set(active.map(a=>a.id+"|"+a.due_at));for(const k of notified)if(!current.has(k))notified.delete(k);let nearest=30000;const due=[];for(const a of active){const ms=Date.parse(a.due_at)-Date.now();const id=a.id+"|"+a.due_at;if(ms<=0&&!notified.has(id)){notified.add(id);due.push(a.label)}else if(ms>0)nearest=Math.min(nearest,ms)}if(due.length){if(ringContext.state==="running")pulse();notify("Пора: "+due.join(", ")+(ringContext.state==="running"?"":" (браузер приостановил звук)"))}ringTimer=setTimeout(pollRing,Math.max(nearest,200))}
 click("ring",async()=>{if(ringContext){disableRing();return}if(!token)throw Error("Сначала введи ключ доступа.");const Audio=window.AudioContext||window.webkitAudioContext;if(!Audio)throw Error("Звук в этом браузере недоступен.");ringContext=new Audio();try{await ringContext.resume();$("ring").setAttribute("aria-pressed","true");$("ring").textContent="Отключить сигнал";await alarms();if(notified.size===0)notify("Сигнал включён, пока эта вкладка открыта.")}catch(e){disableRing();throw e}});
 window.addEventListener("pagehide",()=>{clearTimeout(ringTimer);for(const a of pending)a.abort();if(audioURL)URL.revokeObjectURL(audioURL)});

 const ops={status:"Статус",volume_get:"Узнать громкость",volume_set:"Установить громкость",volume_up:"Громче",volume_down:"Тише",say:"Произнести текст",media_play:"Воспроизвести запись",playback_pause:"Пауза",playback_stop:"Стоп",playback_resume:"Продолжить"};
 for(const [k,v] of Object.entries(ops))$("job-op").add(new Option(v,k));
 const jobs=async()=>{const v=await api("/v1/device/jobs");$("jobs").replaceChildren(...(v.jobs||[]).slice(0,25).map(j=>record(ops[j.operation]||j.operation,[j.status,j.message,fmtTime(j.created_at)].filter(Boolean).join(" · "))))};
 function syncAnnouncement(){
  const say=$("job-op").value==="say",send=$("job-send"),tts=announcementTTS;
  $("job-say").hidden=!say;
  const legacy=latestMicState?.say_volume_supported===false,volume=$("job-volume");
  volume.disabled=!say||(legacy&&volume.value==="");
  const hints=[];
  if(say){
   if(!tts)hints.push("Обнови Core, чтобы проверить озвучку.");
   else if(tts.engine==="off")hints.push("Озвучка выключена. На сервере задай YAGPT_TTS_ENGINE=gemini_live или realtime_api.");
   else if(!tts.configured)hints.push("Для озвучки проверь ключ и настройки "+tts.engine+".");
   if(!latestMicState?.online)hints.push("Станция не в сети.");
   if(legacy&&volume.value!=="")hints.push("Убери разовую громкость или обнови клиент станции до 0.9.0.");
  }
  const note=legacy?"Для разовой громкости нужен клиент 0.9.0 или новее. Используется обычная громкость речи.":"Громкость действует только для этой фразы.";
  $("job-say-status").textContent=hints.join(" ")||(say?"Текст получит "+tts.engine+". "+note:"");
  send.textContent=say?"Произнести на станции":"Отправить команду";
  send.disabled=send.hasAttribute("aria-busy")||hints.length>0;
 }
 $("job-op").addEventListener("change",()=>{$("job-arg").value="";$("job-volume").value="";syncAnnouncement()});
 $("job-volume").addEventListener("input",syncAnnouncement);
 click("job-list",jobs);
 submit("job-form",async()=>{
  const operation=$("job-op").value,arg=$("job-arg").value.trim();
  if(operation==="say"){
   if(!arg||Array.from(arg).length>300)throw Error("Введи до 300 символов.");
   if(!announcementTTS?.configured||!latestMicState?.online)throw Error("Проверь озвучку и связь со станцией.");
   const body={text:arg},volume=$("job-volume");
   if(volume.value!==""){
    if(latestMicState.say_volume_supported===false)throw Error("Для разовой громкости обнови клиент станции до 0.9.0.");
    if(!volume.checkValidity())throw Error("Укажи целую громкость от 0 до 100.");
    body.volume=volume.valueAsNumber;
   }
   if(!confirm("Передать текст в "+announcementTTS.engine+" и произнести его на станции?"))return;
   await api("/v1/announce",{method:"POST",body});
   if($("job-op").value==="say"&&$("job-arg").value.trim()===arg){$("job-arg").value="";volume.value=""}
  }else{
   const body={operation};
   if(operation==="volume_set"){if(!/^([0-9]{1,2}|100)$/.test(arg))throw Error("Укажи громкость от 0 до 100.");body.value=Number(arg)}
   if(operation==="media_play")body.media_id=arg;
   await api("/v1/device/jobs",{method:"POST",body});
  }
  notify("Команда поставлена в очередь.");
  try{await jobs()}catch(e){if(e.name!=="AbortError")notify("Команда принята, но очередь не обновилась. Проверь её перед повтором.",true)}
 });
 let localMediaURL;async function mediaList(){const d=await api("/v1/media");$("media-items").replaceChildren(...(d.items||[]).map(m=>{const path="/v1/media/"+encodeURIComponent(m.id);return record(m.title,m.id+" · "+Math.round(m.duration_ms/1000)+" с",[
 button("Послушать здесь",async()=>{const b=await api(path,{blob:true});if(localMediaURL)URL.revokeObjectURL(localMediaURL);localMediaURL=URL.createObjectURL(b);$("media-preview").src=localMediaURL;$("media-preview").hidden=false;await $("media-preview").play()}),
 button("Выбрать для станции",async()=>{$("job-op").value="media_play";syncAnnouncement();$("job-arg").value=m.id;$("job-op").focus()}),button("Удалить",async()=>{if(!confirm("Удалить запись «"+m.title+"»?"))return;await api(path,{method:"DELETE"});await mediaList()})])}))}
 click("media-list",mediaList);submit("media-add",async()=>{const f=$("media-file").files[0];if(!f)throw Error("Выбери WAV.");await api("/v1/media?title="+encodeURIComponent($("media-title").value.trim()),{method:"POST",body:f,type:"audio/wav"});$("media-add").reset();await mediaList()});
 async function haLoad(){const c=await api("/v1/ha/settings");$("ha-url").value=c.url||"";$("ha-http").checked=Boolean(c.allow_private_http);$("ha-entities").value=JSON.stringify(c.entities||{},null,2);$("ha-aliases").value=JSON.stringify(c.aliases||{},null,2);$("ha-secret").value="";$("ha-fields").disabled=false}
 click("ha-load",haLoad);click("ha-local",()=>{
  if($("ha-fields").disabled){notify("Сначала нажми «Прочитать настройки».");return}
  if($("ha-url").value.trim()||$("ha-secret").value){notify("Адрес и токен остались без изменений. Пример: http://192.168.1.1:8123");return}
  $("ha-url").value="http://192.168.1.1:8123";
  notify("Это пример. Проверь адрес своего Home Assistant. Разрешай HTTP только в доверенной локальной сети.");
 });submit("ha-edit",async()=>{const body={url:$("ha-url").value,allow_private_http:$("ha-http").checked};try{body.entities=JSON.parse($("ha-entities").value);body.aliases=JSON.parse($("ha-aliases").value)}catch{throw Error("Проверь JSON устройств и псевдонимов.")}if($("ha-secret").value)body.token=$("ha-secret").value;if(!confirm("Сохранить настройки Home Assistant?"))return;await api("/v1/ha/settings",{method:"PUT",body});await haLoad()});click("ha-remove",async()=>{if(!confirm("Удалить настройки Home Assistant и сохранённый токен?"))return;await api("/v1/ha/settings",{method:"DELETE"});await haLoad()});
 submit("ha-preview-form",async()=>{const v=await api("/v1/ha/resolve",{method:"POST",body:{name:$("ha-name").value,action:$("ha-action").value}});show("ha-preview",JSON.stringify(v,null,2))});

 let contextEnabled=false, contexts=[], oauthTimer;
 function chatBinding(p,m){const id=$("chat-session").value;if(!id)return {};const c=contexts.find(x=>x.id===id);if(!c||c.owner!=="admin"||c.provider!==p||c.model!==(m||(p==="mock"?"mock":"")))throw Error("Выбери сессию для текущей модели.");return {session_id:id,model:c.model}}
 function contextOptions(){const sel=$("chat-session"),old=sel.value,provider=$("chat-provider").value,model=$("chat-model").value.trim()||(provider==="mock"?"mock":"");sel.replaceChildren(new Option("Без истории",""));for(const c of contexts.filter(c=>c.owner==="admin"&&c.provider===provider&&c.model===model))sel.add(new Option(c.model+" · "+c.id.slice(0,8),c.id));sel.value=contexts.some(c=>c.id===old)&&[...sel.options].some(o=>o.value===old)?old:""}
 $("chat-provider").addEventListener("change",contextOptions);$("chat-model").addEventListener("input",contextOptions);
 async function ctxRead(){const [d,r]=await Promise.all([api("/v1/sessions/settings"),api("/v1/sessions")]);contextEnabled=d.enabled;contexts=r.sessions||[];$("ctx-state").textContent=d.enabled?" История включена":" История отключена";$("ctx-toggle").textContent=d.enabled?"Отключить и очистить":"Включить историю";$("ctx-toggle").disabled=false;$("ctx-create").disabled=!d.enabled;$("ctx-clear").disabled=!contexts.length;contextOptions();$("ctx-list").replaceChildren(...contexts.map(c=>record(c.owner+" · "+c.provider+" / "+c.model,"Пар реплик: "+c.turns+" · до "+fmtTime(c.expires_at),[button("Удалить",async()=>{if(!confirm("Удалить историю этой сессии?"))return;await api("/v1/sessions/"+encodeURIComponent(c.id),{method:"DELETE"});await ctxRead()})])))}
 click("ctx-refresh",ctxRead);click("ctx-toggle",async()=>{if(contextEnabled&&!confirm("Отключить историю и удалить все сессии?"))return;await api("/v1/sessions/settings",{method:"PUT",body:{enabled:!contextEnabled}});await ctxRead()});click("ctx-clear",async()=>{if(!confirm("Удалить историю всех устройств и моделей?"))return;await api("/v1/sessions",{method:"DELETE"});await ctxRead()});click("ctx-create",async()=>{const provider=$("chat-provider").value,model=$("chat-model").value.trim()||(provider==="mock"?"mock":"");if(!model)throw Error("Сначала выбери точное название модели.");await api("/v1/sessions",{method:"POST",body:{owner:"admin",provider,model}});await ctxRead()});
 const oauth="/v1/auth/chatgpt/";async function oauthStatus(){clearTimeout(oauthTimer);const d=await api(oauth+"status");$("oauth-state").textContent=d.connected?"Аккаунт подключён":d.pending?"Ожидается завершение входа":d.state==="reauth_required"?"Срок входа истёк или доступ отозван. Войдите повторно.":"Нет подключения";$("oauth-start").disabled=!!(d.connected||d.pending);$("oauth-cancel").disabled=!d.pending;$("oauth-out").disabled=!d.connected&&d.state!=="reauth_required";if(!d.pending)$("oauth-link").replaceChildren();else if(currentPage==="providers"&&!document.hidden)oauthTimer=setTimeout(()=>oauthStatus().catch(()=>{}),5000)}
 click("oauth-check",oauthStatus);click("oauth-start",async()=>{const r=await api(oauth+"start",{method:"POST"});const u=new URL(r.authorize_url);if(u.origin!=="https://auth.openai.com"||u.username||u.password)throw Error("Сервер вернул недопустимый адрес входа.");const a=node("a","Продолжить на auth.openai.com ↗","button");a.href=u.href;a.target="_blank";a.rel="noopener noreferrer";$("oauth-link").replaceChildren(a);await oauthStatus()});click("oauth-cancel",async()=>{await api(oauth+"cancel",{method:"POST"});await oauthStatus()});click("oauth-out",async()=>{if(!confirm("Завершить подключение ChatGPT для этого сервера?"))return;await api(oauth+"logout",{method:"POST"});await oauthStatus()});window.addEventListener("pagehide",()=>clearTimeout(oauthTimer));

 async function micAction(op){syncMic();const d=await api("/v1/devices");renderDevice(d);if(!d.online||(op==="listen"||op==="dialog")&&((op==="dialog"?d.telemetry?.dialog_ready:d.telemetry?.explicit_listen_ready)!==true||d.telemetry?.mic_muted))throw Error("Станция недоступна или микрофон не готов к явной активации.");if(!confirm(op==="dialog"?"Начать явный диалог до 2 реплик и 30 секунд? Запись только во время полос на дисплее. История используется только если вы включили контекст.":op==="listen"?"Включить микрофон для одного запроса и передать запись голосовому серверу?":"Остановить текущий голосовой запрос?"))return;await api("/v1/device/jobs",{method:"POST",body:{operation:op,ttl_seconds:10}});await jobs()}
 click("listen-on",()=>micAction("listen"));click("dialog-on",()=>micAction("dialog"));click("listen-off",()=>micAction("listen_cancel"));
 const delItem=(path,caption,refresh)=>button("Удалить",async()=>{if(!confirm(caption))return;await api(path,{method:"DELETE"});await refresh()});
 async function notesRead(){const v=await api("/v1/notes");$("notes-list").replaceChildren(...(v.items||[]).map(n=>{const path="/v1/notes/"+encodeURIComponent(n.id),acts=[];if(n.kind!=="note")acts.push(button(n.checked?"Вернуть":"Отметить",async()=>{await api(path,{method:"PATCH",body:{checked:!n.checked}});await notesRead()}));acts.push(delItem(path,"Удалить запись?",notesRead));return record(n.text,({note:"Заметка",shopping:"Покупка",todo:"Дело"}[n.kind]||n.kind)+(n.checked?" · Выполнено":""),acts)}));if(!v.items?.length)$("notes-list").append(node("p","Нет сохранённых записей.","hint"))}
 async function remRead(){const v=await api("/v1/reminders");$("rem-list").replaceChildren(...(v.items||[]).map(n=>record(n.text,fmtTime(n.due_at)+(n.repeat==="daily"?" · Ежедневно":""),[delItem("/v1/reminders/"+encodeURIComponent(n.id),"Удалить будущие напоминания? Уже поставленное в очередь сообщение может прозвучать.",remRead)])));if(!v.items?.length)$("rem-list").append(node("p","Нет сохранённых напоминаний.","hint"))}
 click("org-read",()=>Promise.all([notesRead(),remRead()]));submit("note-form",async()=>{await api("/v1/notes",{method:"POST",body:{kind:$("note-kind").value,text:$("note-text").value.trim()}});$("note-text").value="";await notesRead();notify("Запись сохранена на сервере.")});submit("rem-form",async()=>{const t=new Date($("rem-time").value);if(!Number.isFinite(t.getTime())||t<=new Date())throw Error("Время должно быть в будущем.");await api("/v1/reminders",{method:"POST",body:{text:$("rem-text").value.trim(),due_at:t.toISOString(),repeat:$("rem-repeat").checked?"daily":"once",timezone:zone()}});$("rem-form").reset();await remRead();notify("Напоминание сохранено на сервере.")});
 async function radRead(){const v=await api("/v1/radio");$("rad-list").replaceChildren(...(v.entries||[]).map(n=>record(n.label,n.id,[button("Подробнее",async()=>{const x=await api("/v1/radio/"+encodeURIComponent(n.id));$("rad-id").value=x.id;$("rad-label").value=x.label;$("rad-url").value=x.url}),button("Включить",async()=>{if(!confirm("Запросить воспроизведение радиостанции «"+n.label+"» на колонке?"))return;await api("/v1/device/jobs",{method:"POST",body:{operation:"radio_play",radio_id:n.id}});await jobs()}),delItem("/v1/radio/"+encodeURIComponent(n.id),"Удалить разрешение на этот источник?",radRead)])))}
 click("rad-read",radRead);submit("rad-form",async()=>{if(!confirm("Разрешить этот адрес для ручного воспроизведения на станции?"))return;await api("/v1/radio",{method:"PUT",body:{id:$("rad-id").value.trim(),label:$("rad-label").value.trim(),url:$("rad-url").value.trim()}});await radRead()});

 let plCatalog=[],plDraft=[],plLists=[];
 const plKey=t=>t.kind+":"+t.id,plName=t=>plCatalog.find(x=>plKey(x)===plKey(t))?.title||t.id;
 function plTracks(){ $("pl-tracks").replaceChildren(...plDraft.map((t,i)=>{
  const up=button("Выше",()=>{[plDraft[i-1],plDraft[i]]=[plDraft[i],plDraft[i-1]];plTracks()});
  const down=button("Ниже",()=>{[plDraft[i],plDraft[i+1]]=[plDraft[i+1],plDraft[i]];plTracks()});
  up.disabled=i===0;down.disabled=i===plDraft.length-1;
  return record((i+1)+". "+plName(t),t.kind==="radio"?"Радиостанция":"Медиатека",[up,down,button("Убрать",()=>{plDraft.splice(i,1);plTracks()})]);
 }))}
 async function plState(){const q=await api("/v1/media/queue");$("pl-state").textContent=q.cursor.playlist?"Очередь: "+(plLists.find(x=>x.id===q.cursor.playlist)?.name||q.cursor.playlist)+" · "+(q.cursor.index+1)+". "+(q.track?plName(q.track):"нет записи"):"Очередь не выбрана";$("pl-shuffle").checked=q.cursor.shuffle;$("pl-repeat").checked=q.cursor.repeat==="all"}
 async function plRead(want){const [lists,media,radio]=await Promise.all([api("/v1/playlists"),api("/v1/media"),api("/v1/radio")]);plLists=lists.items;plCatalog=[...media.items.map(x=>({kind:"media",id:x.id,title:x.title})),...radio.entries.map(x=>({kind:"radio",id:x.id,title:x.label}))];const id=want||$("pl-list").value;$("pl-list").replaceChildren(...plLists.map(x=>new Option(x.name+" · "+x.count,x.id)));if(plLists.some(x=>x.id===id))$("pl-list").value=id;$("pl-source").replaceChildren(...plCatalog.map(x=>new Option((x.kind==="radio"?"Радио: ":"")+x.title,plKey(x))));await plState()}
 const selectedPL=()=>{const id=$("pl-list").value;if(!id)throw Error("Сначала выбери сохранённый плейлист.");return id};
 function plEdit(id,p){$("pl-editor").hidden=false;$("pl-id").value=id;$("pl-id").readOnly=!!id;$("pl-name").value=p.name;plDraft=p.tracks.map(({kind,id})=>({kind,id}));plTracks()}
 click("pl-read",()=>plRead());click("pl-new",()=>plEdit("",{name:"",tracks:[]}));
 click("pl-edit",async()=>{const id=selectedPL();plEdit(id,await api("/v1/playlists/"+encodeURIComponent(id)))});
 click("pl-add",()=>{const t=plCatalog.find(x=>plKey(x)===$("pl-source").value);if(!t||plDraft.length>=64)throw Error("Нужна запись каталога и не больше 64 записей.");plDraft.push({kind:t.kind,id:t.id});plTracks()});
 click("pl-save",async()=>{const id=$("pl-id").value.trim(),name=$("pl-name").value.trim();if(!id||!name||!plDraft.length)throw Error("Укажи ID, название и хотя бы одну запись.");if(!$("pl-id").readOnly&&plLists.some(x=>x.id===id))throw Error("Этот ID уже занят.");await api("/v1/playlists/"+encodeURIComponent(id),{method:"PUT",body:{name,tracks:plDraft}});$("pl-editor").hidden=true;await plRead(id)});
 click("pl-remove",async()=>{const id=selectedPL();if(!confirm("Удалить плейлист «"+id+"»? Файлы останутся в медиатеке."))return;await api("/v1/playlists/"+encodeURIComponent(id),{method:"DELETE"});$("pl-editor").hidden=true;await plRead()});
 const plAction=q=>api("/v1/media/queue/action",{method:"POST",body:q});
 click("pl-select",async()=>{await plAction({operation:"select",playlist:selectedPL(),execute:true});await plState()});
 for(const [id,operation] of [["pl-prev","previous"],["pl-play","play"],["pl-next","next"]])click(id,async()=>{const p=await plAction({operation,execute:false});if(!p.track)throw Error("Нет записи в очереди.");if(!confirm("Запросить на колонке «"+plName(p.track)+"»?"))return;const r=await plAction({operation,execute:true});await plState();if(r.queued)notify("Запрос на воспроизведение поставлен в очередь.")});
 click("pl-mode",async()=>{await plAction({operation:"mode",shuffle:$("pl-shuffle").checked,repeat:$("pl-repeat").checked?"all":"off",execute:true});await plState()});

 let extraIDs=new Set();
 const regPath="/v1/device-registry";
 async function extraRead(){
  const old=$("secondary-target").value;extraIDs.clear();$("secondary-list").replaceChildren();$("secondary-target").replaceChildren();$("secondary-jobs").replaceChildren();$("secondary-controls").disabled=true;
  const r=await api(regPath);
  for(const d of r.devices){const secondary=d.role==="secondary",state=d.revoked?"Доступ отозван":d.online?"В сети":"Не в сети";$("secondary-list").append(record(d.id,(secondary?"Дополнительная":"Основная")+" · "+state));if(secondary&&!d.revoked){extraIDs.add(d.id);$("secondary-target").add(new Option(d.id,d.id))}}
  if(extraIDs.has(old))$("secondary-target").value=old;
  $("secondary-controls").disabled=!extraIDs.size
 }
 click("secondary-read",extraRead);
 $("secondary-keytype").onchange=()=>{$("secondary-key").value=""};
 submit("secondary-enroll",async()=>{
  const id=$("secondary-id").value.trim(),input=$("secondary-key"),mode=$("secondary-keytype").value;let key=input.value;input.value="";
  if(!/^[a-zA-Z0-9_-]{1,64}$/.test(id)||!/^[a-f0-9]{64}$/.test(key)||key===token)throw Error("Проверь идентификатор и формат ключа дополнительной станции.");
  if(!confirm("Зарегистрировать дополнительную станцию «"+id+"»?"))return;
  let digest=key;
  if(mode==="token"){if(!window.isSecureContext||!crypto.subtle)throw Error("Для локального вычисления открой интерфейс на localhost или HTTPS.");const bytes=new TextEncoder().encode(key);key="";digest="";try{digest=Array.from(new Uint8Array(await crypto.subtle.digest("SHA-256",bytes)),v=>v.toString(16).padStart(2,"0")).join("")}finally{bytes.fill(0)}}
  await api(regPath,{method:"POST",body:{id,token_sha256:digest}});$("secondary-id").value="";await extraRead()
 });
 function extraPath(){const id=$("secondary-target").value;if(!extraIDs.has(id))throw Error("Сначала выбери дополнительную станцию.");return regPath+"/"+encodeURIComponent(id)+"/jobs"}
 $("secondary-target").onchange=()=>{$("secondary-jobs").replaceChildren()};
 $("secondary-op").onchange=()=>{const set=$("secondary-op").value==="volume_set";$("secondary-value-label").hidden=!set;$("secondary-value").required=set;$("secondary-value").disabled=!set};
 async function extraJobs(){const path=extraPath(),r=await api(path);if(path!==extraPath())return;$("secondary-jobs").replaceChildren(...(r.jobs||[]).map(j=>record(j.operation,j.status+(j.message?" · "+j.message:""))));if(!r.jobs?.length)$("secondary-jobs").textContent="Заданий нет."}
 click("secondary-jobs-read",extraJobs);
 submit("secondary-job",async()=>{const path=extraPath(),id=$("secondary-target").value,op=$("secondary-op").value,b={operation:op};if(!["status","volume_get","volume_set","playback_stop"].includes(op))throw Error("Недоступная операция.");if(op==="volume_set"){const raw=$("secondary-value").value,n=Number(raw);if(!raw||!Number.isInteger(n)||n<0||n>100)throw Error("Укажи громкость от 0 до 100.");b.value=n}if(!confirm("Отправить команду «"+$("secondary-op").selectedOptions[0].text+"» станции «"+id+"»?"))return;await api(path,{method:"POST",body:b});if(path===extraPath())await extraJobs()});
 // Calendar, optional RSS and staged provider settings are explicit admin actions.
 const calBase="/v1/calendar/events",calDay=d=>[d.getFullYear(),String(d.getMonth()+1).padStart(2,"0"),String(d.getDate()).padStart(2,"0")].join("-");
 const calToday=new Date(),calNext=new Date(calToday);calNext.setDate(calNext.getDate()+7);
 $("cal-zone").textContent=zone();$("cal-from").value=calDay(calToday);$("cal-to").value=calDay(calNext);
 async function calList(){const from=$("cal-from").value,to=$("cal-to").value;if(!from||!to||to<=from)throw Error("Конец периода должен быть позже начала.");
  const r=await api(calBase+"?"+new URLSearchParams({from,to,timezone:zone()})),rows=(r.items||[]).map(ev=>record(ev.title,fmtTime(ev.start_at)+" → "+fmtTime(ev.end_at),[button("Удалить",async()=>{if(!confirm("Удалить событие «"+ev.title+"»?"))return;await api(calBase+"/"+encodeURIComponent(ev.id),{method:"DELETE"});await calList()})]));
  $("cal-list").replaceChildren(...(rows.length?rows:[node("p","В выбранном периоде событий нет.")]))}
 submit("cal-filter",calList);submit("cal-create",async()=>{const title=$("cal-title").value.trim(),start=new Date($("cal-start").value),end=new Date($("cal-end").value);if(!title||!(end>start))throw Error("Укажи название и окончание позже начала.");
  await api(calBase,{method:"POST",body:{title,start_at:start.toISOString(),end_at:end.toISOString(),timezone:zone()}});$("cal-create").reset();const after=new Date(end);after.setDate(after.getDate()+1);$("cal-from").value=calDay(start);$("cal-to").value=calDay(after);await calList();notify("Событие создано.")});
 let feedSaved=null;const feedState=()=>{const value=$("feed-source").value;$("feed-save").disabled=feedSaved===null||feedSaved===value;$("feed-fetch").disabled=!feedSaved||feedSaved!==value};
 $("feed-source").onchange=()=>{$("feed-list").replaceChildren();feedState()};
 click("feed-read",async()=>{const r=await api("/v1/news/settings"),sel=$("feed-source");sel.replaceChildren(new Option("Отключено",""),...(r.catalog||[]).map(c=>new Option(c.name,c.id)));feedSaved=r.source||"";sel.value=feedSaved;sel.disabled=false;$("feed-list").replaceChildren();feedState()});
 click("feed-save",async()=>{const r=await api("/v1/news/settings",{method:"PUT",body:{source:$("feed-source").value}});feedSaved=r.source||"";feedState();notify("Источник сохранён. Новости не загружались.")});
 click("feed-fetch",async()=>{const selected=feedSaved;if(!selected||$("feed-source").value!==selected)return;const r=await api("/v1/news/headlines",{method:"POST",body:{execute:true}});if(feedSaved===selected&&$("feed-source").value===selected)$("feed-list").replaceChildren(...(r.titles||[]).map(t=>node("li",t)))});
 async function presetList(){const r=await api("/v1/provider-settings");$("preset-list").replaceChildren(...(r.providers||[]).map(p=>{const path="/v1/provider-settings/"+encodeURIComponent(p.id),actions=[];
  if(p.editable){const field=node("input");field.value=(p.models||[]).join(", ");field.placeholder="Модели через запятую";field.setAttribute("aria-label","Модели "+p.id);actions.push(field,button("Подготовить",async()=>{const models=field.value.split(",").map(x=>x.trim());if(models.some(x=>!x)||new Set(models).size!==models.length)throw Error("Укажи непустые имена моделей без повторов.");await api(path,{method:"PUT",body:{models}});await presetList();notify("Изменения подготовлены. Сервер не перезапускался.")}));if(p.configured)actions.push(button("Подготовить удаление",async()=>{if(!confirm("Подготовить удаление "+p.id+" после перезапуска?"))return;await api(path,{method:"DELETE"});await presetList()}))}
  return record(p.id,[p.active?"Активен":"Не активен",p.key_file_present?"Файл ключа есть":"Файла ключа нет",p.restart_required?"Ожидает перезапуска":"",p.editable?"":"Только чтение: "+(p.models||[]).join(", ")].filter(Boolean).join(" · "),actions)}))}
 click("preset-read",presetList);

 const DOT_DIGITS={"0":["01110","10001","10001","10001","10001","10001","01110"],"1":["00100","01100","00100","00100","00100","00100","01110"],"2":["01110","10001","00001","00010","00100","01000","11111"],"3":["11111","00010","00100","00010","00001","10001","01110"],"4":["00010","00110","01010","10010","11111","00010","00010"],"5":["11111","10000","11110","00001","00001","10001","01110"],"6":["00110","01000","10000","11110","10001","10001","01110"],"7":["11111","00001","00010","00100","01000","01000","01000"],"8":["01110","10001","10001","01110","10001","10001","01110"],"9":["01110","10001","10001","01111","00001","00010","01100"]};
 function renderDotClock(){const el=$("dot-clock");if(!el)return;const now=new Date(Date.now()+clockOffset),hh=String(now.getHours()).padStart(2,"0"),mm=String(now.getMinutes()).padStart(2,"0"),frag=document.createDocumentFragment();const addCol=(rows,r,c,colon)=>{const i=node("i");if(rows[r][c]==="1"){i.className=colon?"on colon":"on"}frag.append(i)};const addGap=(cols)=>{for(let c=0;c<cols;c++)for(let r=0;r<7;r++)frag.append(node("i"));};const addDigit=d=>{const rows=DOT_DIGITS[d];for(let c=0;c<5;c++)for(let r=0;r<7;r++)addCol(rows,r,c,false);};addDigit(hh[0]);addGap(1);addDigit(hh[1]);addGap(2);const colonRows=["0","0","1","0","1","0","0"];for(let r=0;r<7;r++)addCol(colonRows.map(x=>x),r,0,true);addGap(2);addDigit(mm[0]);addGap(1);addDigit(mm[1]);el.replaceChildren(frag)}
 renderDotClock();setInterval(()=>{if(currentPage==="overview"&&!document.hidden)renderDotClock()},1000);
 if(token)run($("auth-form").querySelector("button"),openSession);
})();
