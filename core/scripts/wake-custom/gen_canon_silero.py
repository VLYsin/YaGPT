#!/usr/bin/env python3
"""Targeted canonical-word samples with Silero voices."""
import os, json, wave
import numpy as np
import torch
SR=16000; TTS='/tmp/piper-voices'
POS={
 'gemini':['Гемини','Гемини.','Гемини!','Джемини','Джемини!','Джимини'],
 'gpt':['Джипити','Джипити.','Джипити!','Джепити','Жипити','Джи пи ти'],
 'stop':['Стоп','Стоп!','Стоп.','Стоп,','Стоп-стоп','Хватит'],
 'snooze':['Пауза','Пауза.','Пауза!','Пауза,','Отложи','Пауза?'],
 'resume':['Продолжи','Продолжи.','Продолжи!','Продолжай','Дальше','Продолжай!'],
}
out='/tmp/wake-data-canon-silero'; os.makedirs(out, exist_ok=True)
items=[]; n=0
def emit(model, voice, text, kind):
    global n
    n+=1; p=os.path.join(out, f'{n:05d}.wav')
    try:
        t=model.apply_tts(text=text, speaker=voice, sample_rate=24000)
        x=t.numpy().astype(np.float32)
        x=np.interp(np.linspace(0,len(x)-1,int(len(x)*SR/24000)),np.arange(len(x)),x).astype(np.float32)
        with wave.open(p,'wb') as w:
            w.setnchannels(1); w.setsampwidth(2); w.setframerate(SR)
            w.writeframes(np.clip(x*32767,-32767,32767).astype(np.int16).tobytes())
        items.append({'path':p,'kind':kind,'voice':'silero-'+voice,'text':text})
    except Exception as e: print('fail',voice,text,e,flush=True)
torch.set_num_threads(8)
m31=torch.package.PackageImporter(os.path.join(TTS,'v3_1_ru.pt')).load_pickle('tts_models','model'); m31.to(torch.device('cpu'))
for cls,texts in POS.items():
    for text in texts:
        for _ in range(5): emit(m31,'random',text,'pos_'+cls)
m4=torch.package.PackageImporter(os.path.join(TTS,'v4_ru.pt')).load_pickle('tts_models','model'); m4.to(torch.device('cpu'))
for v in ['aidar','baya','kseniya','xenia','eugene']:
    for cls,texts in POS.items():
        for text in texts[:2]: emit(m4,v,text,'pos_'+cls)
open(os.path.join(out,'manifest.jsonl'),'w',encoding='utf-8').write('\n'.join(json.dumps(i,ensure_ascii=False) for i in items)+'\n')
print('silero canon', len(items))
