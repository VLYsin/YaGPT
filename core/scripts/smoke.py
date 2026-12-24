#!/usr/bin/env python3
"""Local synthetic-only API smoke; never uses real AI providers."""
import argparse, datetime, json, pathlib, subprocess, tempfile, time, urllib.error, urllib.request, wave
parser=argparse.ArgumentParser()
parser.add_argument("--restart", action="store_true", help="Restart only the YaGPT Core container to test persistence")
args=parser.parse_args()
root=pathlib.Path(__file__).resolve().parent.parent
token=(root/"state/api-token").read_text().strip()
base="http://127.0.0.1:18780"
def request(path,method="GET",body=None,ctype="application/json",auth=True):
    headers={"Content-Type":ctype}
    if auth:headers["Authorization"]="Bearer "+token
    started=time.monotonic()
    with urllib.request.urlopen(urllib.request.Request(base+path,data=body,headers=headers,method=method),timeout=100) as response:
        data=response.read()
        print(method,path,response.status,response.headers.get("Content-Type",""),len(data),round(time.monotonic()-started,3),"s",flush=True)
        return data
def j(path,method="GET",body=None):
    return json.loads(request(path,method,None if body is None else json.dumps(body).encode()))
assert j("/healthz")["status"]=="ok"
assert j("/v1/status")["max_concurrent"]==1
assert j("/v1/models?provider=mock")==["mock"]
assert "utc" in j("/v1/time")
assert any(p["id"]=="mock" for p in j("/v1/providers"))
assert b"YaGPT Core" in request("/swagger/",auth=False)
assert "paths" in json.loads(request("/openapi.json",auth=False))
try:
    request("/v1/status",auth=False)
    raise AssertionError("unauthorized request succeeded")
except urllib.error.HTTPError as error:
    assert error.code==401
assert "Привет" in j("/v1/chat","POST",{"provider":"mock","text":"Привет"})["text"]
with tempfile.TemporaryDirectory() as d:
    p=pathlib.Path(d)
    (p/"tts.wav").write_bytes(request("/v1/tts","POST",json.dumps({"text":"Привет Владимир. Сегодня хороший день."}).encode()))
    with wave.open(str(p/"tts.wav")) as w:
        assert w.getnchannels()==1 and w.getnframes()>0
    subprocess.run(["ffmpeg","-hide_banner","-loglevel","error","-i",str(p/"tts.wav"),"-ar","16000","-ac","1","-c:a","pcm_s16le",str(p/"input.wav")],check=True)
    b=(p/"input.wav").read_bytes()
    text=json.loads(request("/v1/stt","POST",b,"audio/wav"))["text"]
    print("STT:",text)
    assert "привет" in text.lower() and "хороший день" in text.lower()
    (p/"voice.wav").write_bytes(request("/v1/voice?provider=mock","POST",b,"audio/wav"))
    with wave.open(str(p/"voice.wav")) as w:
        assert w.getnchannels()==1 and w.getnframes()>0
alarm=j("/v1/alarms","POST",{"label":"temporary smoke test","due_at":(datetime.datetime.now(datetime.timezone.utc)+datetime.timedelta(minutes=5)).isoformat()})
try:
    if args.restart:
        subprocess.run(["docker","compose","restart","core"],cwd=root,check=True)
        for _ in range(25):
            try:
                request("/healthz",auth=False)
                break
            except OSError:
                time.sleep(.4)
        else:
            raise RuntimeError("restart failed")
    assert any(a["id"]==alarm["id"] for a in j("/v1/alarms"))
finally:
    request("/v1/alarms/"+alarm["id"],"DELETE")
print("SMOKE PASS")
