#!/usr/bin/env python3
import importlib.util,json,pathlib,unittest
p=pathlib.Path(__file__).with_name("browser-voice-audio.py")
s=importlib.util.spec_from_file_location("bridge",p);m=importlib.util.module_from_spec(s);s.loader.exec_module(m)
class Fake:
 def __init__(self):self.mods=[];self.calls=[];self.next=5;self.fail=False
 def run(self,*a):
  self.calls.append(a)
  if a==("list","short","modules"):
   return "".join(f"{v['index']}\t{v['name']}\t{v.get('argument','')}\n" for v in self.mods)
  if a[:2] in (("load-module","module-null-sink"),("load-module","module-remap-source")):
   if self.fail and self.mods:raise RuntimeError("fixture failure")
   n=self.next;self.next+=1
   self.mods.append({"name":a[1],"index":n,"argument":" ".join(a[2:])});return str(n)
  if a[0]=="unload-module":self.mods=[v for v in self.mods if v["index"]!=int(a[1])];return ""
  raise AssertionError(a)
class Cases(unittest.TestCase):
 def test_lifecycle(self):
  f=Fake();self.assertEqual(sum(m.status(f.run)["prepared"].values()),0)
  self.assertEqual(sum(m.prepare(f.run)["prepared"].values()),3)
  m.prepare(f.run);self.assertEqual(sum(x[0]=="load-module" for x in f.calls),3)
  self.assertTrue(any(c[:2]==("load-module","module-remap-source") and "source_name=yagpt_voice_input_mic" in c and "master=yagpt_voice_input.monitor" in c for c in f.calls))
  self.assertEqual(sum(m.remove(f.run)["prepared"].values()),0)
  self.assertTrue(all(x[0] in ("list","load-module","unload-module") for x in f.calls))
 def test_rollback(self):
  f=Fake();f.fail=True
  with self.assertRaises(RuntimeError):m.prepare(f.run)
  self.assertEqual(f.mods,[])
 def test_foreign(self):
  f=Fake();f.mods=[{"name":"module-null-sink","index":5,"argument":"sink_name=yagpt_voice_input sink_properties=device.description=Other"}]
  with self.assertRaises(RuntimeError):m.remove(f.run)
  self.assertEqual(len(f.mods),1)
if __name__=="__main__":unittest.main()
