#!/usr/bin/env bash
# Smoke test: build, mount, exercise, unmount.
# Run from WSL:  bash scripts/verify.sh
set -u

BIN="./gofs"
MNT="/tmp/gofs"
LOG="gofs.log"

mkdir -p "$MNT"
fusermount -u "$MNT" 2>/dev/null || true   # clear any stale mount
rm -rf "${MNT:?}"/* 2>/dev/null || true    # clear any artifacts from a previous failed run

echo "=== mount ==="
"$BIN" --mountpoint "$MNT" --backend "mem" > "$LOG" 2>&1 &
PID=$!
if [ $? -eq 0 ]; then
  echo "OK!"
else
  echo "mount FAILED"
  exit 1
fi

# Wait until the mount is live ~5s max.
for _ in $(seq 1 5); do
  sleep 1
done    

echo "=== mount table ==="
mount | grep -i "$MNT" && echo "OK!" || echo "(not in mount table)"

echo "=== ls -l $MNT ==="
ls -l "$MNT"

echo "=== echo 'hello, world' > $MNT/hello ==="
echo 'hello, world' > "$MNT/hello"

echo "=== stat $MNT/hello ==="
stat "$MNT/hello"

echo "=== cat $MNT/hello ==="
cat "$MNT/hello"

echo "=== mkdir $MNT/world ==="
mkdir "$MNT/world"

echo "=== stat $MNT/world ==="
stat "$MNT/world"

echo "=== mkdir $MNT/world/new ==="
mkdir "$MNT/world/new"

echo "=== ls $MNT/world ==="
ls "$MNT/world"

echo "=== rm -r $MNT/world/new ==="
rm -r "$MNT/world/new"

echo "=== ls $MNT/world ==="
ls "$MNT/world"

echo "=== mv $MNT/hello $MNT/hello_new ==="
mv "$MNT/hello" "$MNT/hello_new"

echo "=== ls -l $MNT ==="
ls -l "$MNT"

echo "=== mv $MNT/hello_new $MNT/world/hello ==="
mv "$MNT/hello_new" "$MNT/world/hello"

echo "=== ls $MNT/world ==="
ls "$MNT/world"

echo "=== unmount ==="
fusermount -u "$MNT" && echo "OK!" || { echo "unmount FAILED"; exit 1; }

echo "=== cleanup ==="
rm -rf "${MNT:?}"/* 2>/dev/null && echo "OK!" || { echo "cleanup FAILED"; exit 1; }

wait "$PID" 2>/dev/null
