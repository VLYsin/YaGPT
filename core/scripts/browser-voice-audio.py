#!/usr/bin/env python3
"""Explicit preparation of two isolated audio endpoints for official browser Voice.
No source/sink defaults are changed; no microphone, playback, forwarding or login.
Only the user's later deliberate prepare command creates endpoints.
Works with both PulseAudio and PipeWire pactl output.
"""
import argparse,json,shlex,subprocess
NAMES=("yagpt_voice_input","yagpt_voice_output")
DESCRIPTIONS=("YaGPT_Browser_Input","YaGPT_Browser_Output")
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
  if row.get("name")!="module-null-sink":continue
  args=dict(a.split("=",1) for a in shlex.split(row.get("argument","") or "") if "=" in a)
  n=args.get("sink_name")
  if n not in NAMES:continue
  if n in result or not isinstance(row.get("index"),int):raise RuntimeError("Ambiguous YaGPT audio module")
  if args.get("sink_properties")!="device.description="+DESCRIPTIONS[NAMES.index(n)]:
   raise RuntimeError("Existing same-name audio module not owned by YaGPT")
  result[n]=row["index"]
 return result
def status(run):
 modules=owned(listing(run))
 return {"prepared":{n:n in modules for n in NAMES},"microphone_connected":False,"playback_connected":False,"default_devices_changed":False}
def prepare(run):
 initial=owned(listing(run))
 created=[]
 try:
  for n,description in zip(NAMES,DESCRIPTIONS):
   if n in initial:continue
   # Only virtual null sinks. No module-loopback, set-default, device changes or recording.
   index=run("load-module","module-null-sink","sink_name="+n,"rate=48000","channels=1","sink_properties=device.description="+description).strip()
   if not index.isdecimal():raise RuntimeError("Unexpected module ID")
   created.append((n,int(index)))
  present=owned(listing(run))
  if not all(n in present for n in NAMES):raise RuntimeError("Audio endpoint preparation incomplete")
  return status(run)
 except Exception:
  # Roll back only exact modules created by this invocation, not other audio devices.
  present=owned(listing(run))
  for n,index in reversed(created):
   if present.get(n)==index:run("unload-module",str(index))
  raise
def remove(run):
 for n,index in owned(listing(run)).items():
  if owned(listing(run)).get(n)==index:run("unload-module",str(index))
 return status(run)
def main():
 p=argparse.ArgumentParser(description=__doc__)
 p.add_argument("operation",choices=["status","prepare","remove"])
 a=p.parse_args()
 print(json.dumps({"status":status,"prepare":prepare,"remove":remove}[a.operation](cmd),ensure_ascii=False))
if __name__=="__main__":main()
