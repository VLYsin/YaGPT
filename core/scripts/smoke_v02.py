#!/usr/bin/env python3
"""Check v0.2 localhost integrations without cloud, actual HA devices or real location."""
import datetime, json, pathlib, time, urllib.request as u, urllib.error as ue
from urllib.parse import quote
root=pathlib.Path(__file__).resolve().parent.parent
base='http://127.0.0.1:18780'
token=(root/'state/api-token').read_text().strip()
def request(path,method='GET',body=None,expect=200):
    h={'Authorization':'Bearer '+token,'Content-Type':'application/json'}
    t=time.monotonic()
    try:
        with u.urlopen(u.Request(base+path,data=None if body is None else json.dumps(body).encode(),headers=h,method=method),timeout=15) as r:
            b=r.read();assert r.status==expect,(path,r.status,expect)
            print(method,path,r.status,round(time.monotonic()-t,3),'s',flush=True)
            return json.loads(b) if b else None
    except ue.HTTPError as e:
        if e.code!=expect:raise
        print(method,path,e.code);return json.loads(e.read())
assert request('/v1/status')['version'] in ('0.2.0','0.3.0','0.4.0','0.5.0','0.6.0','0.7.0','0.8.0','0.9.0','0.10.0','0.11.0','0.12.0','0.12.1')
if not request('/v1/ha/status')['configured']:
    request('/v1/ha/check','POST',{},409)
if request('/v1/music/status')['mode']=='links':
    m=request('/v1/music/search','POST',{'query':'test jazz'})
    assert m['search_url'].startswith('https://music.youtube.com/search?') and not m['items']
assert request('/v1/music/open','POST',{'video_id':'dQw4w9WgXcQ'})['url'].startswith('https://music.youtube.com/')
if not request('/v1/location')['configured']:
    request('/v1/weather',expect=409)
version=request('/v1/status')['version']
if version in ('0.3.0','0.4.0','0.5.0','0.6.0','0.7.0','0.8.0','0.9.0','0.10.0','0.11.0','0.12.0','0.12.1') and request('/v1/devices')['online']:
    print('Device online: skip due alarm mutation to avoid physical playback. Run with station stopped for full alarm smoke.')
    raise SystemExit(0)
preview=request('/v1/commands','POST',{'text':'поставь таймер на 1 секунду','timezone':'Europe/Moscow'})
assert preview['intent']=='timer' and not preview['executed']
t=request('/v1/commands','POST',{'text':'поставь таймер на 1 секунду','timezone':'Europe/Moscow','execute':True})
a=t['alarm'];assert t['executed']
try:
    time.sleep(1.05);assert any(x['id']==a['id'] for x in request('/v1/alarms?due=true'))
    a2=request('/v1/alarms/'+a['id']+'/snooze','POST',{'seconds':1,'due_at':a['due_at']})
    assert a2['due_at']!=a['due_at']
    time.sleep(1.05)
    assert request('/v1/alarms/'+a['id']+'/ack?due_at='+quote(a2['due_at'],safe=''),'POST',{})['acknowledged']
finally:request('/v1/alarms/'+a['id'],'DELETE',expect=204)
print('0.2 integration smoke PASS')
