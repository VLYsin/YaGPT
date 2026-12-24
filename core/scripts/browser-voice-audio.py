#!/usr/bin/env python3
"""Explicit preparation of isolated audio endpoints for official browser Voice.
No source/sink defaults are changed; no microphone, playback, forwarding or login.
Only the user's later deliberate prepare command creates endpoints.
Works with both PulseAudio and PipeWire pactl output.
"""
import argparse,json,shlex,subprocess
NAMES=("yagpt_voice_input","yagpt_voice_output")
MIC_SOURCE="yagpt_voice_input_mic"
MIC_MASTER="yagpt_voice_input.monitor"
DESCRIPTIONS=("YaGPT_Browser_Input","YaGPT_Browser_Output")
MIC_DESCRIPTION="YaGPT_Browser_Microphone"
def cmd(*args):
 return subprocess.run(["pactl",*args],check=True,capture_output=True,text=True,timeout=5).stdout
def listing(run):
 rows=[]
 for line in run("list","short","modules").splitlines():
  parts=line.split("\t",2)
  if len(parts)<2 or not parts[0].strip().isdigit():continue
  rows.append({"index":int(parts[0]),"name":parts[1],"argument":parts[2] if len(parts)==3 else ""})
 return rows
def owned(rows):
 result={}
 for row in rows:
  if not isinstance(row.get("index"),int):continue
  try: args=dict(a.split("=",1) for a in shlex.split(row.get("argument","") or "") if "=" in a)
  except ValueError:continue
  key=None
  if row.get("name")=="module-null-sink" and args.get("sink_name") in NAMES:
   n=args["sink_name"]
   if args.get("sink_properties")!="device.description="+DESCRIPTIONS[NAMES.index(n)]:
    raise RuntimeError("Existing same-name audio module not owned by YaGPT")
   key=n
  elif row.get("name")=="module-remap-source" and args.get("source_name")==MIC_SOURCE:
   if args.get("master")!=MIC_MASTER or args.get("source_properties")!="device.description="+MIC_DESCRIPTION:
    raise RuntimeError("Existing same-name microphone module not owned by YaGPT")
   key=MIC_SOURCE
  if key is None:continue
  if key in result:raise RuntimeError("Ambiguous YaGPT audio module")
  result[key]=row["index"]
 return result
def status(run):
 modules=owned(listing(run))
 return {"prepared":{n:n in modules for n in NAMES+(MIC_SOURCE,)},"microphone_connected":False,"playback_connected":False,"default_devices_changed":False}
def prepare(run):
 initial=owned(listing(run))
 created=[]
 try:
  for n,description in zip(NAMES,DESCRIPTIONS):
   if n in initial:continue
   mono=n==NAMES[0]
   index=run("load-module","module-null-sink","sink_name="+n,"rate=48000","channels="+("1" if mono else "2"),"channel_map="+("mono" if mono else "front-left,front-right"),"sink_properties=device.description="+description).strip()
   if not index.isdecimal():raise RuntimeError("Unexpected module ID")
   created.append((n,int(index)))
  present=owned(listing(run))
  if NAMES[0] in present and MIC_SOURCE not in present:
   index=run("load-module","module-remap-source","source_name="+MIC_SOURCE,"master="+MIC_MASTER,"rate=48000","channels=1","channel_map=mono","master_channel_map=mono","source_properties=device.description="+MIC_DESCRIPTION).strip()
   if not index.isdecimal():raise RuntimeError("Unexpected module ID")
   created.append((MIC_SOURCE,int(index)))
  present=owned(listing(run))
  if not all(n in present for n in NAMES+(MIC_SOURCE,)):raise RuntimeError("Audio endpoint preparation incomplete")
  return status(run)
 except Exception:
  present=owned(listing(run))
  for n,index in reversed(created):
   if present.get(n)==index:run("unload-module",str(index))
  raise
def remove(run):
 owned_now=owned(listing(run))
 for n,index in reversed(list(owned_now.items())):
  if owned(listing(run)).get(n)==index:run("unload-module",str(index))
 return status(run)
def main():
 p=argparse.ArgumentParser(description=__doc__)
 p.add_argument("operation",choices=["status","prepare","remove"])
 a=p.parse_args()
 print(json.dumps({"status":status,"prepare":prepare,"remove":remove}[a.operation](cmd),ensure_ascii=False))
if __name__=="__main__":
 main()
