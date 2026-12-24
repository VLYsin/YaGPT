"""Offline regression: ALSA synthetic counter over null, never opens hardware."""
import tempfile,pathlib,socket,struct,subprocess,os,threading,hashlib
with tempfile.TemporaryDirectory() as td:
 d=pathlib.Path(td)
 subprocess.run(['cc','-Wall','-Wextra','-Werror','-O2','-DPIC','-fPIC','-shared','-o',str(d/'libasound_module_pcm_rwake.so'),str(pathlib.Path(__file__).with_name('rwake.c')),'-lasound'],check=True)
 subprocess.run(['cc','-Wall','-Wextra','-Werror','-O2','-DPIC','-fPIC','-shared','-o',str(d/'libasound_module_pcm_rwfixture.so'),str(pathlib.Path(__file__).with_name('synthetic.c')),'-lasound'],check=True)
 mult=os.getenv('MULTI')=='1'
 offsets=[0,2186,4372,6558,12345,13438] if mult else [j*1093 for j in range(6)]
 data=b''.join(struct.pack('<6h',*( (i+x)%32101 for x in offsets)) for i in range(48000))
 (d/'alsa.conf').write_text(f'''
pcm.silence {{ type null }}
{pathlib.Path(__file__).with_name('multi.conf.in').read_text() if mult else 'pcm.fixture { type rwfixture slave.pcm silence }'}
pcm.wrapped {{ type rwake slave.pcm {("native6" if mult else "fixture")} socket "{d}/pcm.sock" mute_file "{d}/mute" unmuted_value "1" }}
''')
 env=dict(os.environ,ALSA_PLUGIN_DIR=td,ALSA_CONFIG_PATH=str(d/'alsa.conf'))
 def record(pcm):
  out=subprocess.run(['arecord','-q','-D',pcm,'-t','raw','-f','S16_LE','-r','48000','-c','6','--period-size',os.getenv('PERIOD','480'),'--buffer-size',str(4*int(os.getenv('PERIOD','480'))),'--samples','48000'],env=env,stdout=subprocess.PIPE,timeout=5,check=True)
  assert out.stdout==data,(pcm,len(out.stdout),next((i for i,(a,b) in enumerate(zip(data,out.stdout)) if a!=b),None),out.stdout[-24:].hex(),data[-24:].hex());return out.stdout
 record('fixture')
 def listener():
  s=socket.socket(socket.AF_UNIX,socket.SOCK_DGRAM);s.bind(str(d/'pcm.sock'));s.settimeout(.1);return s
 def test(label,mode,gate):
  if gate is not None:(d/'mute').write_text(gate)
  elif (d/'mute').exists():(d/'mute').unlink()
  s=listener() if mode!='absent' else None; packets=[]
  def read():
   while True:
    try:p=s.recv(2048)
    except socket.timeout:break
    packets.append(p)
    if mode=='dies':s.close();break
  th=threading.Thread(target=read) if mode in ('read','dies') else None
  if th:th.start()
  record('wrapped')
  if th:th.join()
  if mode=='stall':
   while True:
    try:packets.append(s.recv(2048))
    except socket.timeout:break
  if s:s.close();(d/'pcm.sock').unlink()
  if gate=='1' and mode!='absent':assert packets,label
  if mode=='stall':assert 0<len(packets)<100,label
  if gate!='1':assert not packets,label
  old=-1
  for p in packets:
   magic,sid,seq,rate=struct.unpack('<4sIII',p[:16]);assert len(p)==976 and magic==b'RWK1' and rate==48000 and seq>old;old=seq
   expect=b''.join(data[12*i:12*i+2] for i in range(seq*480,(seq+1)*480));assert p[16:]==expect
  print(label, 'packets',len(packets),'native bytes unchanged',len(data))
 for args in [('receiver absent','absent','1'),('receiver running','read','1'),('receiver dies','dies','1'),('queue saturated','stall','1'),('muted','read','0'),('mute unknown','read',None),('mute corrupt','read','10')]:test(*args)
 print('native sha256:',hashlib.sha256(data).hexdigest())
