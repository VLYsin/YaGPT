#!/usr/bin/env python3
"""Crash/reconnect acceptance. Only synthetic state and a network-none local container."""
import datetime, hashlib, http.client, json, os, pathlib, secrets
import signal, ssl, subprocess, sys, tempfile, time
P = pathlib.Path
IMAGE = os.environ.get('YAGPT_TEST_IMAGE', 'ya-chatgpt-core:0.12.0')

def worker(after):
    root = P('/state')
    tls = ssl.create_default_context(cafile=str(root/'device-tls/server.crt'))
    cfg = json.loads((root/'device.json').read_text())
    admin = (root/'api-token').read_text()
    second = (root/'second-token').read_text()
    def conn(role):
        if role == 'admin':
            return http.client.HTTPConnection('127.0.0.1',8080,timeout=12)
        return http.client.HTTPSConnection('localhost',8443,context=tls,timeout=12)
    def headers(role):
        key = {'admin':admin,'primary':cfg['token'],'secondary':second}[role]
        return {'Authorization':'Bearer '+key,'Content-Type':'application/json','X-Device-ID':{'admin':'','primary':cfg['id'],'secondary':'second'}[role]}
    def call(path, body=None, role='admin', expect=200, method=None):
        c = conn(role)
        try:
            c.request(method or ('GET' if body is None else 'POST'),path,None if body is None else json.dumps(body),headers(role))
            r = c.getresponse()
            raw = r.read()
            assert r.status==expect,(path,r.status,expect)
            return json.loads(raw) if raw else None
        finally:
            c.close()
    fixture = root/'fixture.json'
    sessions = '/device/v1/dialog-sessions'
    if after:
        ids = json.loads(fixture.read_text())
        assert time.monotonic()-ids['issued_before'] < 9, 'grant could have expired naturally'
        call(sessions,{'job_id':ids['grant']},'primary',404)
        assert ids['alarm'] in [v['id'] for v in call('/v1/alarms')]
        assert ids['calendar'] in [v['id'] for v in call('/v1/calendar/events?from='+ids['date'])['items']]
        assert call('/v1/voice/bridge/status')['local_speech'] is False
        assert call('/device/v1/heartbeat',role='secondary')['scope']=='secondary'
        print('PASS SIGKILL/restart: unused live grant revoked; alarm, calendar, bridge status and secondary enrollment persisted')
        return
    call('/device/v1/heartbeat',{'client_version':'0.10.0','jobs_ready':True,'explicit_listen_ready':True,'dialog_ready':True},'primary')
    call('/v1/device-registry',{'id':'second','token_sha256':hashlib.sha256(second.encode()).hexdigest()},expect=201)
    call('/device/v1/alarms',role='secondary',expect=404)
    call('/v1/device-registry',role='secondary',expect=404)
    call('/device/v1/turn-stream',{},'secondary',404)
    call('/device/v1/lighting-profile',role='secondary',expect=404)
    call(sessions,{'job_id':'a'*32},'secondary',404)
    jobs='/device/v1/jobs'
    def queue(op):
        return call('/v1/device/jobs',{'operation':op,'ttl_seconds':10},expect=201)['id']
    def ack(id):
        call(jobs+'/'+id+'/ack',{'status':'completed','message':'fixture'},'primary')
    def pending():
        c=conn('primary')
        c.request('GET',jobs+'?wait_ms=10000',headers=headers('primary'))
        for _ in range(20):
            try:
                call(jobs+'?wait_ms=10',role='primary',expect=429)
                return c
            except AssertionError: time.sleep(.02)
        c.close()
        raise AssertionError('no waiter registered')
    c=pending()
    t=time.monotonic()
    id=queue('status')
    r=c.getresponse()
    assert r.status==200 and [j['id'] for j in json.loads(r.read())['jobs']]==[id]
    c.close()
    ms=(time.monotonic()-t)*1000
    assert ms<1000,ms
    assert not call(jobs,role='secondary')['jobs']
    ack(id)
    c=pending()
    c.close()
    for _ in range(40):
        try:
            assert not call(jobs+'?wait_ms=5',role='primary')['jobs']
            break
        except AssertionError: time.sleep(.025)
    else: raise AssertionError('wait slot leaked after disconnect')
    grant=queue('dialog')
    assert call(sessions,{'job_id':grant},'primary')=={'mode':'stateless'}
    call(sessions,{'job_id':grant},'primary',404)
    ack(grant)
    now=datetime.datetime.now(datetime.timezone.utc)+datetime.timedelta(days=1)
    alarm=call('/v1/alarms',{'label':'fixture','due_at':now.isoformat(),'timezone':'UTC'},expect=201)
    event=call('/v1/calendar/events',{'title':'fixture','start_at':now.isoformat(),'end_at':(now+datetime.timedelta(minutes=1)).isoformat(),'timezone':'UTC'},expect=201)
    fixture.write_text(json.dumps(dict(issued_before=time.monotonic(),grant=queue('dialog'),date=now.date().isoformat(),alarm=alarm['id'],calendar=event['id'])))
    print('PASS enqueue-to-delivery %.1f ms; duplicate waiter 429; disconnect releases slot; secondary isolated; single-use stateless grant'%ms)

def main():
    os.umask(0o077)
    name='yagpt-fault-'+secrets.token_hex(6)
    def docker(*a):
        return subprocess.run(['docker',*a],timeout=45,check=True,stdout=subprocess.PIPE,text=True).stdout.strip()
    signal.signal(signal.SIGTERM,lambda *_:sys.exit(2))
    with tempfile.TemporaryDirectory(prefix='yagpt-fault-') as tmp:
        p=P(tmp);tls=p/'device-tls';tls.mkdir()
        (p/'api-token').write_text(secrets.token_hex(32))
        (p/'second-token').write_text(secrets.token_hex(32))
        (p/'device.json').write_text(json.dumps(dict(id='fixture-primary',provider='mock',token=secrets.token_hex(32),timezone='UTC')))
        subprocess.run(['openssl','req','-new','-newkey','rsa:2048','-x509','-nodes','-days','1','-subj','/CN=localhost','-addext','subjectAltName=DNS:localhost','-keyout',tls/'server.key','-out',tls/'server.crt'],check=True,capture_output=True)
        try:
            docker('run','-d','--pull','never','--name',name,'--network','none','--cpus','1','--memory','768m','--memory-swap','768m','--pids-limit','64','--cap-drop','ALL','--security-opt','no-new-privileges','--user',str(os.getuid())+':'+str(os.getgid()),'--read-only','--tmpfs','/tmp:rw,noexec,nosuid,nodev,size=32m,mode=1777','-e','GOMAXPROCS=1','-v',tmp+':/state','-v',str(P(__file__).resolve())+':/opt/fault.py:ro',IMAGE)
            for phase in ('before','after'):
                if phase=='after':
                    docker('kill','--signal','KILL',name)
                    docker('start',name)
                for _ in range(30):
                    try:docker('exec',name,'/usr/local/bin/ya-chatgpt-core','healthcheck'); break
                    except subprocess.CalledProcessError:time.sleep(.15)
                print(docker('exec',name,'python3','/opt/fault.py',phase),flush=True)
        finally:
            subprocess.run(['docker','rm','-f',name],check=True,timeout=30,stdout=subprocess.DEVNULL)
if __name__=='__main__':
    if len(sys.argv)>1:worker(sys.argv[1]=='after')
    else:main()
