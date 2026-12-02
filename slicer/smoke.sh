#!/bin/sh
# Manual NAS smoke test for the slicer image (phase P0). Run from the repo root on the Docker host:
#   slicer/smoke.sh                 build + test
#   SKIP_BUILD=1 slicer/smoke.sh    test an existing image
#   IMAGE=name:tag                  default printbridge-slicer:local
# Needs only docker + a POSIX shell. Slices a generated cube with both engines, network none,
# the same isolation flags as bridge/docker-compose.yml, then checks `docker inspect`.
# Never touches other containers; removes its own temp dir and container. No printer, no credentials.
set -eu

IMAGE=${IMAGE:-printbridge-slicer:local}
FAILS=0
ok()   { echo "ok   $*"; }
fail() { echo "FAIL $*"; FAILS=$((FAILS + 1)); }

if [ -z "${SKIP_BUILD:-}" ]; then
  docker build -f slicer/Dockerfile -t "$IMAGE" . || { echo "build failed"; exit 1; }
fi

W=$(mktemp -d)
CN=slicer-smoke-$$
trap 'rm -rf "$W"; docker rm -f "$CN" >/dev/null 2>&1 || true' EXIT
chmod 777 "$W"

# 30 mm cube, ascii STL, plus a second one for the two-colour run
cube() {
  n=$1; echo "solid $n"
  for f in "0 0 -1 0,0,0 30,30,0 30,0,0" "0 0 -1 0,0,0 0,30,0 30,30,0" \
           "0 0 1 0,0,30 30,0,30 30,30,30" "0 0 1 0,0,30 30,30,30 0,30,30" \
           "0 -1 0 0,0,0 30,0,0 30,0,30" "0 -1 0 0,0,0 30,0,30 0,0,30" \
           "1 0 0 30,0,0 30,30,0 30,30,30" "1 0 0 30,0,0 30,30,30 30,0,30" \
           "0 1 0 30,30,0 0,30,0 0,30,30" "0 1 0 30,30,0 0,30,30 30,30,30" \
           "-1 0 0 0,30,0 0,0,0 0,0,30" "-1 0 0 0,30,0 0,0,30 0,30,30"; do
    set -- $f
    echo " facet normal $1 $2 $3"; echo "  outer loop"
    for v in "$4" "$5" "$6"; do echo "   vertex $(echo "$v" | tr , ' ')"; done
    echo "  endloop"; echo " endfacet"
  done
  echo "endsolid $n"
}
cube cube > "$W/cube.stl"
cube cube2 > "$W/cube2.stl"
chmod 644 "$W"/*.stl

# same isolation as the compose service
run() {
  docker run --rm --network none --read-only --cap-drop ALL --security-opt no-new-privileges \
    --user 10001:10001 --memory 1536m --cpus 2 --pids-limit 256 \
    --tmpfs /tmp:size=512m --tmpfs /home/slicer:size=256m,uid=10001,gid=10001 \
    -v "$W":/work --entrypoint /opt/bin/xrun "$IMAGE" "$@"
}

hdr() { grep -E "^; $1 " "$2/plate_1.gcode" | head -1; }

echo "== manifest"
M=$(docker run --rm --entrypoint cat "$IMAGE" /cfg/manifest.json)
for id in m-h2d04 m-h2d08 p-h2d08-040-standard p-h2d04-020-standard f-h2d08-pla-basic f-h2d04-pla-basic; do
  echo "$M" | grep -q "\"id\": \"$id\"" && ok "manifest $id" || fail "manifest $id missing"
done

echo "== engines --help"
run /opt/bin/bambu-studio --help >/dev/null 2>&1 && ok "bambu-studio --help" || fail "bambu-studio --help"
run /opt/bin/orca-slicer --help >/dev/null 2>&1 && ok "orca-slicer --help" || fail "orca-slicer --help"

echo "== bambu studio: cube, H2D 0.8, 1 filament (2 entries, one per extruder)"
mkdir "$W/bs" && chmod 777 "$W/bs"
F=/cfg/bs/f-h2d08-pla-basic.json
run /opt/bin/bambu-studio --slice 0 \
  --load-settings "/cfg/bs/m-h2d08.json;/cfg/bs/p-h2d08-040-standard.json" \
  --load-filaments "$F;$F" --export-3mf out.3mf --outputdir /work/bs /work/cube.stl >"$W/bs/log.txt" 2>&1 \
  && ok "bs exit 0" || fail "bs exit nonzero (see $W/bs/log.txt)"
grep -q '"return_code": *0' "$W/bs/result.json" 2>/dev/null && ok "bs result.json return_code 0" || fail "bs result.json"
hdr printer_model "$W/bs" | grep -q "Bambu Lab H2D" && ok "bs gcode printer_model H2D" || fail "bs gcode printer_model"
hdr nozzle_diameter "$W/bs" | grep -q "0.8,0.8" && ok "bs gcode nozzle 0.8,0.8" || fail "bs gcode nozzle"
[ -s "$W/bs/out.3mf" ] && ok "bs out.3mf $(wc -c < "$W/bs/out.3mf") bytes" || fail "bs out.3mf"

echo "== orca: two cubes, 2 filaments, H2D 0.8"
mkdir "$W/orca" && chmod 777 "$W/orca"
S=/cfg/orca/system/BBL
run /opt/bin/orca-slicer --slice 0 --arrange 1 --allow-newer-file --load-filament-ids "1,2" \
  --load-settings "$S/machine/Bambu Lab H2D 0.8 nozzle.json;$S/process/0.40mm Standard @BBL H2D 0.8 nozzle.json" \
  --load-filaments "$S/filament/Bambu PLA Basic @BBL H2D 0.8 nozzle.json;$S/filament/Bambu PLA Matte @BBL H2D 0.8 nozzle.json" \
  --export-3mf out.3mf --outputdir /work/orca /work/cube.stl /work/cube2.stl >"$W/orca/log.txt" 2>&1 \
  && ok "orca exit 0" || fail "orca exit nonzero (see $W/orca/log.txt)"
grep -q '"return_code": *0' "$W/orca/result.json" 2>/dev/null && ok "orca result.json return_code 0" || fail "orca result.json"
hdr printer_model "$W/orca" | grep -q "Bambu Lab H2D" && ok "orca gcode printer_model H2D" || fail "orca gcode printer_model"
hdr nozzle_diameter "$W/orca" | grep -q "0.8,0.8" && ok "orca gcode nozzle 0.8,0.8" || fail "orca gcode nozzle"
[ "$(grep -c '^T1' "$W/orca/plate_1.gcode" 2>/dev/null || echo 0)" -gt 0 ] && ok "orca gcode uses T1 (second filament)" || fail "orca gcode has no T1"

echo "== docker inspect isolation (same flags as compose)"
docker run -d --name "$CN" --network none --read-only --cap-drop ALL --security-opt no-new-privileges \
  --user 10001:10001 --memory 1536m --cpus 2 --pids-limit 256 \
  --tmpfs /tmp:size=512m --tmpfs /home/slicer:size=256m,uid=10001,gid=10001 \
  --entrypoint sleep "$IMAGE" 120 >/dev/null
chk() { # label template expected [container]
  got=$(docker inspect -f "$2" "${4:-$CN}")
  [ "$got" = "$3" ] && ok "$1 = $3" || fail "$1: got '$got', want '$3'"
}
chk NetworkMode '{{.HostConfig.NetworkMode}}' none
chk ReadonlyRootfs '{{.HostConfig.ReadonlyRootfs}}' true
chk CapDrop '{{.HostConfig.CapDrop}}' '[ALL]'
chk CapAdd '{{.HostConfig.CapAdd}}' '[]'
chk SecurityOpt '{{.HostConfig.SecurityOpt}}' '[no-new-privileges]'
chk Privileged '{{.HostConfig.Privileged}}' false
chk User '{{.Config.User}}' 10001:10001
chk PidsLimit '{{.HostConfig.PidsLimit}}' 256
chk Memory '{{.HostConfig.Memory}}' 1610612736
chk NanoCpus '{{.HostConfig.NanoCpus}}' 2000000000
chk Mounts '{{len .Mounts}}' 0
# lo only; kernel fallback tunnel devices (tunl0, sit0, ...) exist but are down and unroutable
NET=$(docker exec "$CN" sh -c "tail -n +3 /proc/net/dev | cut -d: -f1 | tr -d ' '" | grep -vE '^(lo|tunl0|sit0|ip6tnl0|gre0|gretap0|erspan0|ip_vti0|ip6_vti0|ip6gre0)$' || true)
[ -z "$NET" ] && ok "no network interface besides loopback" || fail "interfaces: $NET"
docker exec "$CN" sh -c 'touch /opt/x 2>/dev/null' && fail "rootfs writable" || ok "rootfs read-only"

echo "== docker inspect of the compose-created slicer container (what actually runs)"
# bring it up first: cd bridge && docker compose up -d slicer. NO_COMPOSE=1 skips (image-only test).
if [ -z "${NO_COMPOSE:-}" ]; then
  # SLICER_CONTAINER names the running container directly (deploy layouts other than the repo, e.g. the NAS).
  CC=${SLICER_CONTAINER:-$(docker compose -f bridge/docker-compose.yml ps -q slicer 2>/dev/null | head -1)}
  if [ -z "$CC" ]; then
    fail "compose slicer container not found (docker compose up -d slicer, or NO_COMPOSE=1)"
  else
    chk "compose NetworkMode" '{{.HostConfig.NetworkMode}}' none "$CC"
    chk "compose ReadonlyRootfs" '{{.HostConfig.ReadonlyRootfs}}' true "$CC"
    chk "compose CapDrop" '{{.HostConfig.CapDrop}}' '[ALL]' "$CC"
    chk "compose CapAdd" '{{.HostConfig.CapAdd}}' '[]' "$CC"
    # compose writes the long form of the same option
    chk "compose SecurityOpt" '{{.HostConfig.SecurityOpt}}' '[no-new-privileges:true]' "$CC"
    chk "compose Privileged" '{{.HostConfig.Privileged}}' false "$CC"
    chk "compose User" '{{.Config.User}}' 10001:10001 "$CC"
    chk "compose PidsLimit" '{{.HostConfig.PidsLimit}}' 256 "$CC"
    chk "compose Memory" '{{.HostConfig.Memory}}' 1610612736 "$CC"
    chk "compose NanoCpus" '{{.HostConfig.NanoCpus}}' 2000000000 "$CC"
    chk "compose PidMode" '{{.HostConfig.PidMode}}' '' "$CC"
    chk "compose IpcMode" '{{.HostConfig.IpcMode}}' private "$CC"
    chk "compose fsize ulimit" '{{range .HostConfig.Ulimits}}{{if eq .Name "fsize"}}{{.Soft}}/{{.Hard}}{{end}}{{end}}' 1073741824/1073741824 "$CC"
    chk "compose bind mounts" '{{range .Mounts}}{{.Destination}}={{.RW}} {{end}}' '/jobs=true ' "$CC"
    NETC=$(docker inspect -f '{{range $k, $v := .NetworkSettings.Networks}}{{$k}} {{end}}' "$CC")
    [ "$NETC" = "none " ] && ok "compose attached networks = none" || fail "compose networks: '$NETC'"
  fi
fi

echo
[ "$FAILS" -eq 0 ] && { echo "smoke OK"; exit 0; } || { echo "smoke: $FAILS failure(s)"; exit 1; }
