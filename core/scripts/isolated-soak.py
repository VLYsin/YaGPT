#!/usr/bin/env python3
"""Offline reliability soak: local image only, no production volumes or ports."""
import concurrent.futures, datetime, io, json, os, pathlib, secrets, signal
import subprocess as sp
import sys, tempfile, time, urllib.error, urllib.request, wave

P = pathlib.Path
def worker(n):
    from audioop import ratecv
    token = P('/state/api-token').read_text().strip()
    times = {}
    def call(path, obj=None, first=False):
        data = obj if isinstance(obj, bytes) else None if obj is None else json.dumps(obj).encode()
        h = {'Authorization':'Bearer '+token,'Content-Type':'audio/wav' if isinstance(obj,bytes) else 'application/json'}
        start = time.monotonic()
        with urllib.request.urlopen(urllib.request.Request('http://127.0.0.1:8080'+path,data,headers=h),timeout=45) as r:
            raw = r.readline() if first else r.read()
            out = json.loads(raw) if 'application/json' in r.headers.get('Content-Type','') else raw
        times[path] = round((time.monotonic()-start)*1000,1)
        return out
    assert call('/healthz')['status']=='ok'
    version = call('/v1/status')['version']
    chat={'provider':'mock','model':'mock','text':'Привет'}
    assert call('/v1/chat/stream',chat,True).strip()
    assert 'Привет' in call('/v1/chat',chat)['text']
    ids=P('/state/fixture-ids')
    if n==0:
        timer=call('/v1/timers',{'label':'fixture','duration_seconds':21600})
        rem=call('/v1/reminders',{'text':'fixture','due_at':(datetime.datetime.now(datetime.timezone.utc)+datetime.timedelta(hours=6)).isoformat()})
        ids.write_text(json.dumps([timer['id'],rem['id']]))
    timer,rem=json.loads(ids.read_text())
    assert timer in [v['id'] for v in call('/v1/timers')]
    assert rem in [v['id'] for v in call('/v1/reminders')['items']]
    if n%10==0:
        with concurrent.futures.ThreadPoolExecutor(1) as pool:
            voice=pool.submit(call,'/v1/tts',{'text':'Сегодня хороший день. Последнее слово библиотека.'})
            for _ in range(100):
                if call('/v1/status')['busy']:break
                time.sleep(.02)
            try:call('/v1/chat',chat)
            except urllib.error.HTTPError as e:assert e.code==429
            else:raise AssertionError('missing busy response')
            wav=voice.result()
        with wave.open(io.BytesIO(wav)) as w:
            assert w.getnchannels()==1 and w.getsampwidth()==2
            pcm,_=ratecv(w.readframes(w.getnframes()),2,1,w.getframerate(),16000,None)
        b=io.BytesIO()
        with wave.open(b,'wb') as w:
            w.setparams((1,2,16000,0,'NONE',''));w.writeframes(pcm)
        assert 'библиотек' in call('/v1/stt',b.getvalue())['text'].lower()
    print(json.dumps({'version':version,'ms':times,'peak_bytes':int(P('/sys/fs/cgroup/memory.peak').read_text()),'audio_busy':n%10==0}))

def main():
    os.umask(0o077)
    minutes=int(sys.argv[1]) if len(sys.argv)>1 else 20
    if not 20<=minutes<=25:raise SystemExit('duration must be 20..25 minutes')
    name='yagpt-offline-soak-'+secrets.token_hex(5)
    print('container',name,flush=True)
    def docker(*a,timeout=60):return sp.run(['docker',*a],capture_output=True,timeout=timeout,check=True,text=True).stdout.strip()
    signal.signal(signal.SIGTERM,lambda *_:sys.exit(2))
    with tempfile.TemporaryDirectory(prefix='yagpt-soak-') as tmp:
        p=P(tmp);tls=p/'device-tls';tls.mkdir()
        (p/'api-token').write_text(secrets.token_hex(32))
        (p/'device.json').write_text(json.dumps(dict(id='soak-mock',token=secrets.token_hex(32),provider='mock',timezone='UTC')))
        sp.run(['openssl','req','-new','-newkey','rsa:2048','-x509','-nodes','-days','1','-subj','/CN=localhost','-keyout',tls/'server.key','-out',tls/'server.crt'],check=True,capture_output=True)
        started=time.monotonic(); errors=0;n=0;restarted=False
        try:
            docker('run','-d','--pull','never','--name',name,'--network','none','--cpus','1','--memory','768m','--memory-swap','768m','--pids-limit','64','--cap-drop','ALL','--security-opt','no-new-privileges','--user','1000:1000','--read-only','--tmpfs','/tmp:rw,noexec,nosuid,nodev,size=32m,mode=1777','-e','GOMAXPROCS=1','-e','OMP_NUM_THREADS=1','-e','OPENBLAS_NUM_THREADS=1','-v',tmp+':/state','-v',str(P(__file__).resolve())+':/opt/soak.py:ro','ya-chatgpt-core:0.8.0')
            while time.monotonic()-started < minutes*60:
                if not restarted and time.monotonic()-started>=minutes*30:
                    docker('restart',name);restarted=True
                try:
                    for _ in range(20):
                        try:docker('exec',name,'/usr/local/bin/ya-chatgpt-core','healthcheck');break
                        except sp.CalledProcessError:time.sleep(.25)
                    row=json.loads(docker('exec',name,'python3','/opt/soak.py','--worker',str(n)))
                    print(json.dumps(dict(round=n,after_restart=restarted,**row)),flush=True)
                except sp.CalledProcessError as e:
                    errors+=1
                    print('FAIL round',n, 'reason',e.stderr.strip().splitlines()[-1:] or [e.returncode],flush=True)
                    if n==0:break
                n+=1;time.sleep(15)
        finally:docker('rm','-f',name)
        print(json.dumps(dict(rounds=n,errors=errors,restarted=restarted,elapsed_s=round(time.monotonic()-started))),flush=True)
        return bool(errors) or not restarted

if __name__=='__main__':
    if len(sys.argv)>1 and sys.argv[1]=='--worker':worker(int(sys.argv[2]))
    else:sys.exit(main())
