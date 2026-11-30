#!/bin/bash
# The USB Maker end to end, on an emulated USB stick, inside a container (KVM, nothing
# to install):
#
#   usb-maker/test-vm.sh <folder with the image parts and SHA256SUMS> <archelon-usb-maker-linux-x64>
#
# 1. Write: an Arch VM gets the image on a data disk and an 8 GB QEMU usb-storage stick
#    that already has a mounted FAT partition (a used stick). As a normal user (pkexec
#    through a polkit rule), the USB Maker is driven through its page's API: it must
#    offer only the stick, check the image, unmount the old partition, write and read
#    back. The stick's SHA-256 must then match SHA256SUMS.
# 2. Boot: the stick alone, then with a blank 40 GB disk, from UEFI as a USB drive;
#    screenshots of the installer go to <work>/boot-nodisk.png and boot-disk.png.
# Work files (about 12 GB) go to $WORK, default ~/.cache/archelon-usb-maker-test.
# The container and guest scripts are single-quoted on purpose (SC2016).
# shellcheck disable=SC2016
set -Eeuo pipefail
images=$(realpath "${1:?usage: $0 <image folder> <usb-maker binary>}")
maker=$(realpath "${2:?usage: $0 <image folder> <usb-maker binary>}")
work=${WORK:-$HOME/.cache/archelon-usb-maker-test}
mkdir -p "$work/data"
rm -f "$work"/data/*
cp "$images"/archelon-*.iso* "$images/SHA256SUMS" "$work/data/"
install -m755 "$maker" "$work/data/usb-maker"

cat > "$work/data/guest.sh" <<'GUEST'
#!/bin/bash
# Inside the VM, as root (cloud-init). Results go to the serial port.
exec > >(tee /dev/ttyS0) 2>&1
say() { echo "E2E: $*"; }
fail() { echo "E2E-RESULT: FAIL $*"; sync; systemctl poweroff; exit 1; }
set -u
cd /data
iso=$(ls archelon-*.iso.part0 2>/dev/null | sed 's/\.part0$//'); [ -n "$iso" ] || iso=$(ls archelon-*.iso)
sum=$(awk -v n="$iso" '$2 == n {print $1}' SHA256SUMS)
size=$(cat "$iso"* | wc -c)
first=$(ls "$iso"* | head -1)
say "image $iso, $size bytes"
pacman -Sy --noconfirm --needed polkit >/dev/null 2>&1 || fail "couldn't install polkit"
cat > /etc/polkit-1/rules.d/49-e2e.rules <<'EOF'
polkit.addRule(function (action, subject) {
  if (action.id == "org.freedesktop.policykit.exec" && subject.user == "tester") return polkit.Result.YES;
});
EOF
systemctl restart polkit
useradd -m tester
install -m755 /data/usb-maker /home/tester/usb-maker
stick=$(lsblk -dn -o PATH,TRAN | awk '$2 == "usb" {print $1}')
[ -n "$stick" ] || fail "no USB disk in the VM"
mkdir -p /media/old && mount "${stick}1" /media/old && say "old stick holds: $(ls /media/old)"
runuser -u tester -- bash -c 'cd ~ && ./usb-maker --no-browser --port 9000 > maker.log 2>&1 &'
sleep 3
tok=$(grep -o '127.0.0.1:9000/[0-9a-f]*/' /home/tester/maker.log | cut -d/ -f2)
api=http://127.0.0.1:9000/$tok/api
post() { curl -s -X POST -H 'Content-Type: application/json' -d "$2" "$api/$1"; }
wait_job() {
  local j last=""
  for _ in $(seq 1 900); do
    j=$(curl -s "$api/state" | python3 -c 'import json,sys; j=json.load(sys.stdin)["job"]; print(j["phase"], j["running"], j["ok"], j.get("error",""))')
    set -- $j
    [ "$1" != "$last" ] && { say "  $1" >&2; last=$1; }
    [ "$2" = False ] && { echo "$j"; return; }
    sleep 1
  done
  echo "timeout"
}
offered=$(curl -s "$api/state" | python3 -c 'import json,sys; print(" ".join(d["id"] for d in json.load(sys.stdin)["disks"] or []))')
say "offered: [$offered]"
[ "$offered" = "$stick" ] || fail "only $stick may be offered, never the VM's own disks"
post use "{\"path\":\"/data/$first\"}" >/dev/null
r=$(wait_job); say "image check: $r"; case $r in *" True "*|*" True") ;; *) fail "image check: $r" ;; esac
t0=$SECONDS
post write "{\"disk\":\"$stick\"}" >/dev/null
r=$(wait_job); say "write: $r ($((SECONDS - t0))s)"; case $r in *" True "*|*" True") ;; *) fail "write: $r" ;; esac
mountpoint -q /media/old && fail "the old partition is still mounted"
got=$(head -c "$size" "$stick" | sha256sum | cut -c1-64)
[ "$got" = "$sum" ] || fail "stick sha256 $got, SHA256SUMS says $sum"
say "the stick matches SHA256SUMS ($sum)"
echo "E2E-RESULT: PASS"
sync; systemctl poweroff
GUEST

docker run --rm --device /dev/kvm -v "$work:/w" archlinux:latest bash -c '
set -euo pipefail
pacman -Sy --noconfirm --needed qemu-base qemu-hw-display-virtio-vga qemu-hw-display-virtio-gpu \
  edk2-ovmf e2fsprogs dosfstools mtools python-pillow >/dev/null
cd /w
url=https://geo.mirror.pkgbuild.com/images/latest/Arch-Linux-x86_64-cloudimg.qcow2
if [ ! -f cloud.qcow2 ]; then
  curl -fsSL -o cloud.part "$url"
  [ "$(sha256sum < cloud.part | cut -c1-64)" = "$(curl -fsSL "$url.SHA256" | cut -c1-64)" ] || { echo "cloud image checksum mismatch"; exit 1; }
  mv cloud.part cloud.qcow2
fi
rm -f vm.qcow2 data.img stick.img vars.fd target.qcow2 boot-*.png *.ppm serial.log mon.sock
qemu-img create -q -f qcow2 -b cloud.qcow2 -F qcow2 vm.qcow2 20G
mkfs.ext4 -q -d /w/data data.img 5G
truncate -s 8G stick.img
echo "start=2048, type=c" | sfdisk -q stick.img
mkfs.fat -F 32 -n OLDSTICK --offset 2048 stick.img $(( 8 * 1024 * 1024 - 1024 )) >/dev/null
echo "holiday photos" > photos.txt && mcopy -i stick.img@@1M photos.txt ::/
mkdir -p seed
printf "instance-id: e2e\nlocal-hostname: e2e\n" > seed/meta-data
printf "#cloud-config\nruncmd:\n  - [sh, -c, \"mkdir -p /data && mount -o ro /dev/vdb /data && bash /data/guest.sh\"]\n" > seed/user-data
python3 -m http.server 8517 --directory seed >/dev/null 2>&1 &

echo "== write: the USB Maker in a VM, onto an emulated USB stick"
timeout 1500 qemu-system-x86_64 -enable-kvm -machine q35 -cpu host -m 3G -smp 4 \
  -drive file=vm.qcow2,if=virtio -drive file=data.img,if=virtio,format=raw,readonly=on \
  -device qemu-xhci -drive if=none,id=stick,file=stick.img,format=raw \
  -device usb-storage,drive=stick,removable=on \
  -nic user,model=virtio-net-pci -smbios "type=1,serial=ds=nocloud;s=http://10.0.2.2:8517/" \
  -display none -serial file:serial.log -no-reboot || true
grep -a "E2E" serial.log | tr -d "\r" | sed "s/^.*cloud-init\[[0-9]*\]: //" | awk "!seen[\$0]++"
grep -aq "E2E-RESULT: PASS" serial.log || exit 1

for mode in nodisk disk; do
  echo "== boot the stick from UEFI ($mode)"
  rm -f vars.fd target.qcow2 mon.sock
  cp /usr/share/edk2/x64/OVMF_VARS.4m.fd vars.fd
  extra=()
  if [ $mode = disk ]; then qemu-img create -q -f qcow2 target.qcow2 40G; extra=(-drive file=target.qcow2,if=virtio); fi
  qemu-system-x86_64 -enable-kvm -machine q35 -cpu host -m 4G -smp 4 \
    -drive if=pflash,format=raw,readonly=on,file=/usr/share/edk2/x64/OVMF_CODE.4m.fd \
    -drive if=pflash,format=raw,file=vars.fd "${extra[@]}" \
    -device qemu-xhci -drive if=none,id=stick,file=stick.img,format=raw,readonly=on \
    -device usb-storage,drive=stick,bootindex=0 \
    -vga none -device virtio-vga -display none -monitor unix:/w/mon.sock,server,nowait -daemonize
  python3 - "$mode" <<PY
import socket, sys, time
from PIL import Image
s = socket.socket(socket.AF_UNIX); s.connect("/w/mon.sock"); s.settimeout(2)
time.sleep(60)
s.sendall(f"screendump /w/boot-{sys.argv[1]}.ppm\n".encode()); time.sleep(2)
try: s.recv(65536)
except OSError: pass
Image.open(f"/w/boot-{sys.argv[1]}.ppm").save(f"/w/boot-{sys.argv[1]}.png")
s.sendall(b"quit\n"); time.sleep(2)
PY
  echo "   screenshot: boot-$mode.png"
done
'
echo "Screenshots in $work"
