#!/usr/bin/env bash
set -euo pipefail
umask 077
here=$(cd "$(dirname "$0")" && pwd)
release=${KERNEL_RELEASE:-$(uname -r)}
image=${QEMU_IMAGE:-localhost/swarmreplay-qemu:bookworm}
if [[ -n ${OUT:-} ]]; then mkdir -m 700 -- "$OUT"; else OUT=$(mktemp -d); fi
out=$(realpath "$OUT")
printf 'Evidence directory: %s/run\n' "$out"
stage=$(mktemp -d)
trap 'rm -rf -- "$stage"' EXIT
root="$stage/initramfs"
mkdir -p "$root"/{bin,dev,sys,proc,tmp}
(cd "$here" && CGO_ENABLED=0 go build -trimpath -o "$stage/swarmreplay" .)
install -m 0755 "$stage/swarmreplay" "$root/worker"
install -m 0755 "$here/guest-init.sh" "$root/init"
busybox=$(command -v busybox)
install -m 0755 "$busybox" "$root/bin/busybox"
while read -r lib; do cp -L --parents "$lib" "$root/"; done < <(ldd "$busybox" 2>/dev/null | awk '/=> \// {print $3} /^[[:space:]]*\// {print $1}')
module=$(/usr/sbin/modinfo -k "$release" -n e1000)
case "$module" in
    *.xz) xz -dc "$module" > "$root/e1000.ko" ;;
    *.zst) zstd -dc "$module" > "$root/e1000.ko" ;;
    *.gz) gzip -dc "$module" > "$root/e1000.ko" ;;
    *.ko) cp "$module" "$root/e1000.ko" ;;
    '(builtin)') ;;
    *) echo "Unsupported e1000 module: $module" >&2; exit 1 ;;
esac
(cd "$root" && find . -print0 | cpio --null --quiet -H newc -o | gzip -1) > "$stage/guest.cpio.gz"
cp "${KERNEL:-/boot/vmlinuz-$release}" "$stage/kernel"
opts=()
if [[ -n ${SWARMD:-} ]]; then
    install -m 0755 "$SWARMD" "$stage/swarmd"
    opts+=(-swarmd /payload/swarmd)
fi
if ! podman image exists "$image"; then podman build -t "$image" -f "$here/Containerfile" "$here"; fi
podman run --rm --pull=never --network=none --read-only --cap-drop=ALL \
    -v "$stage:/payload:ro" -v "$out:/results:rw" --entrypoint /payload/swarmreplay "$image" \
    -out /results/run -kernel /payload/kernel -initrd /payload/guest.cpio.gz \
    -lease "${LEASE:-8s}" "${opts[@]}"
