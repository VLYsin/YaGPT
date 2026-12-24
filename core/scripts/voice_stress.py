#!/usr/bin/env python3
"""Synthetic local-only boundary and long-context regression."""
import json, pathlib, subprocess, tempfile, time, urllib.request as u, wave
root=pathlib.Path(__file__).resolve().parent.parent
token=(root/'state/api-token').read_text().strip()
base='http://127.0.0.1:18780'
def send(path,data,ctype='application/json'):
    t=time.monotonic()
    with u.urlopen(u.Request(base+path,data=data,headers={'Authorization':'Bearer '+token,'Content-Type':ctype},method='POST'),timeout=100) as r:
        b=r.read();print(path,len(b),round(time.monotonic()-t,3),'s',flush=True);return b
def synth(text):return send('/v1/tts',json.dumps({'text':text}).encode())
def resample(src,dst,duration=None):
    cmd=['ffmpeg','-hide_banner','-loglevel','error','-i',str(src)]
    if duration:cmd+=['-t',str(duration)]
    subprocess.run(cmd+['-ar','16000','-ac','1','-c:a','pcm_s16le',str(dst)],check=True)
with tempfile.TemporaryDirectory() as d:
    p=pathlib.Path(d)
    s='Сначала проверим красный автомобиль. На кухне стоит большой круглый стол. За окном сегодня светит солнце. В соседнем парке растут зелёные деревья. Последнее контрольное слово: библиотека.'
    (p/'long.wav').write_bytes(synth(s))
    resample(p/'long.wav',p/'long16.wav',20)
    text=json.loads(send('/v1/stt',(p/'long16.wav').read_bytes(),'audio/wav'))['text']
    print('Long phrase:',text,flush=True)
    assert 'библиотек' in text.lower(), 'Missing final word'
    assert text.lower().count('растут')<5, 'Decoder repetition'
    (p/'max.wav').write_bytes(synth(('Сегодня хороший день. '*30)[:550]))
    with wave.open(str(p/'max.wav')) as w: print('550 chars audio duration',round(w.getnframes()/w.getframerate(),2))
    resample(p/'max.wav',p/'max20.wav',20)
    text=json.loads(send('/v1/stt',(p/'max20.wav').read_bytes(),'audio/wav'))['text']
    assert 'хороший день' in text.lower()
print('VOICE STRESS PASS')
