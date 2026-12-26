import importlib.util, json, re, sys
import numpy as np
from pathlib import Path
spec=importlib.util.spec_from_file_location('wt', Path(__file__).resolve().parents[1] / 'wake-tflite.py')
wt=importlib.util.module_from_spec(spec); spec.loader.exec_module(wt)
model=sys.argv[1]; smooth=int(sys.argv[2]); wt.SMOOTH=smooth
sp=wt.Spotter(model)
classes=['gemini','gpt','stop','snooze','resume']
items=[json.loads(l) for l in open('/tmp/wake-data-final2/manifest.jsonl')]
bad=re.compile(r'гемин|джемин|джипит|джип|стоп|пауз|отлож|продолж|хватит|останов|дальше')
def peaks(x):
    s=sp.score(np.asarray(x,dtype=np.float32))
    return np.array([float(s[:,1+i].max()) for i in range(5)],np.float32) if len(s) else np.zeros(5,np.float32)
pos={c:[] for c in classes}; neg_sent=[]; neg_word=[]
for it in items:
    if it['voice']!='piper-dmitri': continue
    if it['kind']=='neg_sent' and bad.search(it['text'].lower()): continue
    x=wt.read_wav(open(it['path'],'rb').read())
    if it['kind'].startswith('pos_'): pos[it['kind'][4:]].append(peaks(x))
    elif it['kind']=='neg_sent': neg_sent.append(peaks(x))
    elif it['kind']=='neg_word':
        if not bad.search(it['text'].lower()): neg_word.append(peaks(x))
P={c:np.array(v) for c,v in pos.items()}; ns=np.array(neg_sent); nw=np.array(neg_word)
print('smooth',smooth,'n',{c:len(v) for c,v in pos.items()},'clean_neg_sent',len(ns),'clean_neg_word',len(nw))
for i,c in enumerate(classes):
    row=[]
    for thr in [0.4,0.5,0.6,0.7,0.8]:
        rec=float((P[c][:,i]>=thr).mean()); fa_s=int((ns[:,i]>=thr).sum()); fa_w=int((nw[:,i]>=thr).sum())
        row.append(f'{thr}:r{rec:.2f}/s{fa_s}/w{fa_w}')
    print(c,' '.join(row))
