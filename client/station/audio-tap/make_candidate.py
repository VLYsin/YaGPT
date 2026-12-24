#!/usr/bin/env python3
"""Generate candidate only. Refuses any other firmware config; never mounts or writes station."""
import argparse,hashlib,pathlib
parser=argparse.ArgumentParser()
parser.add_argument("original",type=pathlib.Path)
parser.add_argument("output",type=pathlib.Path)
args=parser.parse_args()
raw=args.original.read_bytes()
expected="ab2657934d990088416c77b33c667955134bef6cf574a2a9e82afb3582e798b8"
if hashlib.sha256(raw).hexdigest()!=expected:raise SystemExit("Unreviewed native ALSA config; refusing")
s=raw.decode()
start=s.index("  capture.pcm {")
open_brace=s.index("{",start);depth=1;end=open_brace+1
while depth:
 if s[end]=="{":depth+=1
 if s[end]=="}":depth-=1
 end+=1
native=s[open_brace+1:end-1].strip("\n")
indented="\n".join("  "+line for line in native.splitlines())
replacement='''  capture.pcm {
    type rwake
    slave.pcm {
'''+indented+'''
    }
    socket "/tmp/yagpt-wake/pcm.sock"
    mute_file "/sys/class/gpio/gpio414/value"
    unmuted_value "1"
  }'''
candidate=s[:start]+replacement+s[end:]+'\n# YaGPT experimental PCM wrapper; not installed into /etc/asound.conf.\npcm_type.rwake {\n    lib "/data/opt/etc/yagpt-client/wake-experimental/libasound_module_pcm_rwake.so"\n}\n'
args.output.write_text(candidate)
