#!/usr/bin/env python3
"""Offline local Mat-TTS fixed Russian cues; no provider, user recording or playback."""
import array,io,json,os,pathlib,struct,subprocess,sys,wave,math
root=pathlib.Path(__file__).resolve().parent.parent
out=pathlib.Path(sys.argv[1] if len(sys.argv)>1 else root/'runtime/feedback-mat')
phrases={'offline':'Нет связи с сервером.','auth':'Нужен вход в аккаунт.','busy':'Сервис занят. Попробуйте позже.','no-speech':'Не разобрала. Повторите, пожалуйста.'}
frames=b''
for text in phrases.values():
 b=json.dumps({'text':text},ensure_ascii=False).encode()
 frames+=struct.pack('>I',len(b))+b
cmd=['docker','run','--rm','-i','--network','none','--read-only','--tmpfs','/tmp:rw,noexec,nosuid,nodev,size=16m','--memory','512m','--memory-swap','512m','--cpus','1','-v',str(root/'runtime/mattts')+':/models/mattts:ro','--entrypoint','/usr/local/bin/python3','ya-chatgpt-core:0.9.0','-I','-B','/usr/local/bin/mattts-worker.py','/models/mattts','sveta','neutral']
r=subprocess.run(cmd,input=frames,capture_output=True,timeout=60,check=True)
fp=io.BytesIO(r.stdout);result={}
for name in phrases:
 n=struct.unpack('>I',fp.read(4))[0];assert 0<n<=8<<20
 with wave.open(io.BytesIO(fp.read(n))) as w:
  assert w.getnchannels()==1 and w.getsampwidth()==2 and w.getframerate()==24000
  a=array.array('h');a.frombytes(w.readframes(w.getnframes()))
  count=len(a)*2//3;assert 1600<=count<=80000
  b=array.array('h')
  for i in range(count):
   x=1.5*i;j=int(x);v=round(a[j]*(1-(x-j))+a[min(j+1,len(a)-1)]*(x-j))
   b.append(max(-32768,min(32767,v)))
  buf=io.BytesIO()
  with wave.open(buf,'wb') as z:z.setparams((1,2,16000,0,'NONE','not compressed'));z.writeframes(b.tobytes())
  result[name]=buf.getvalue()
assert not fp.read()
os.umask(0o077);out.mkdir(mode=0o700,parents=False,exist_ok=False)
for name,wav in result.items():
 (out/(name+'.wav')).write_bytes(wav);print(name,len(wav),round((len(wav)-44)/32000,2),'seconds')
