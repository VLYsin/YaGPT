#!/bin/sh
# Local-only lab. No SSH, ADB, physical devices or production state.
set -eu
ROOT=$(CDPATH= cd -- "$(dirname "$0")/.." && pwd)
D=$ROOT/runtime/station-lab
CORE=yagpt-lab-core
CLIENT=yagpt-lab-station
NET=yagpt-local-lab
LABEL=io.yagpt.local-lab=true
uid=$(id -u):$(id -g)
owned() {
  [ "$(docker inspect -f '{{index .Config.Labels "io.yagpt.local-lab"}}' "$1" 2>/dev/null)" = true ]
}
verify() {
  python3 - "$D" <<'PY'
import json,pathlib,sys
d=pathlib.Path(sys.argv[1])
s=json.loads((d/'state/device.json').read_text())
c=json.loads((d/'client/config.json').read_text())
assert s['id']==c['id']=='mini2-lab' and s['provider']=='mock'
assert c['server']=='https://172.30.230.10:8443' and c['state_dir']=='/client/state'
assert not any((d/'state'/n).exists() for n in ('secrets','oauth','providers.json'))
PY
  [ "$(docker network inspect "$NET" --format '{{.Internal}} {{range .IPAM.Config}}{{.Subnet}}{{end}}')" = 'true 172.30.230.0/24' ]
}
start() {
  verify
  for c in "$CORE" "$CLIENT"; do
    if docker inspect "$c" >/dev/null 2>&1; then
      owned "$c" || { echo "Refusing unrecognized container: $c" >&2; exit 1; }
    fi
  done
  if ! docker inspect "$CORE" >/dev/null 2>&1; then
    docker run -d --pull never --name "$CORE" --label "$LABEL" --network bridge \
      --cpus=.60 --memory=640m --memory-swap=640m --pids-limit=64 \
      --cap-drop ALL --security-opt no-new-privileges --user "$uid" --read-only \
      --tmpfs /tmp:rw,noexec,nosuid,nodev,size=32m,mode=1777 \
      -e GOMAXPROCS=1 -e GOMEMLIMIT=96MiB -e OMP_NUM_THREADS=1 \
      -p 127.0.0.1:18790:8080 -v "$D/state:/state" \
      -v "$D/bin/ya-chatgpt-core:/usr/local/bin/ya-chatgpt-core:ro" \
      -v "$ROOT/assets:/app/assets:ro" --log-opt max-size=1m --log-opt max-file=1 ya-chatgpt-core:0.12.0 >/dev/null
    docker network connect --ip 172.30.230.10 "$NET" "$CORE"
  else docker start "$CORE" >/dev/null; fi
  for i in 1 2 3 4 5; do
    docker exec "$CORE" /usr/local/bin/ya-chatgpt-core healthcheck >/dev/null 2>&1 && break
    sleep 1
  done
  docker exec "$CORE" /usr/local/bin/ya-chatgpt-core healthcheck
  if ! docker inspect "$CLIENT" >/dev/null 2>&1; then
    docker run -d --pull never --name "$CLIENT" --label "$LABEL" --network "$NET" --ip 172.30.230.20 \
      --cpus=.40 --memory=244m --memory-swap=244m --pids-limit=48 \
      --cap-drop ALL --security-opt no-new-privileges --user "$uid" --read-only \
      --tmpfs /tmp:rw,nosuid,nodev,size=16m,mode=1777 -e GOMAXPROCS=1 \
      -v "$D/tools/qemu/usr/bin/qemu-aarch64:/qemu-aarch64:ro" \
      -v "$D/tools/qemu/usr/bin/qemu-arm:/qemu-arm:ro" \
      -v "$D/sysroot:/firmware:ro" -v "$D/fake-hw:/fake-hw:ro" \
      -v "$D/fake-amixer:/usr/bin/amixer:ro" -v "$D/bin:/app:ro" \
      -v "$D/client:/client" --log-opt max-size=1m --log-opt max-file=1 \
      --entrypoint /qemu-aarch64 alpine:latest /app/yagpt-station -config /client/config.json serve --interval 5s >/dev/null
  else docker start "$CLIENT" >/dev/null; fi
}
stop() {
  for c in "$CLIENT" "$CORE"; do
    if owned "$c"; then docker stop -t 5 "$c" >/dev/null; fi
  done
}
case "${1:-status}" in
 start) start ;;
 stop) stop ;;
 status) docker ps -a --filter label="$LABEL" --format '{{.Names}} {{.Status}}' ;;
 rebuild-containers) stop; for c in "$CLIENT" "$CORE"; do if owned "$c"; then docker rm "$c" >/dev/null; fi; done; start ;;
 *) echo "usage: $0 start|stop|status|rebuild-containers" >&2; exit 2 ;;
esac
