#!/bin/busybox sh
set -eu
bb=/bin/busybox
$bb mount -t devtmpfs devtmpfs /dev
$bb mount -t proc proc /proc
$bb mount -t sysfs sysfs /sys
$bb hostname "$1"
if [ -e /e1000.ko ]; then $bb insmod /e1000.ko; fi
$bb ip link set lo up
$bb ip link set eth0 up
$bb ip addr add 10.0.2.15/24 dev eth0
if ! /worker -worker "$2"; then
    echo "worker failed" >&2
    $bb poweroff -f
fi
exec $bb sleep 3600
