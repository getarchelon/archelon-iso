#!/bin/bash
# Test the image in a QEMU/KVM virtual machine, inside a container (nothing to install):
#
#   ./test-vm.sh out/archy47-<date>-x86_64.iso        (or the first .part0: parts are joined)
#
# 1. Install: boots the image with archy47.test=1, which installs onto a blank 40 GB disk
#    with default answers (user "tester", password "tester") and powers off.
# 2. First boot: logs in on the console; Archy47 finishes setting up (unattended in test
#    mode), reports to the serial port and restarts.
# 3. Desktop: logs in at the login screen and saves screenshots of the fresh desktop,
#    the launcher and tiled terminals (vm/shot-*.png).
# Exits non-zero if the install or the first-boot setup fails.
# The container script is single-quoted on purpose: it expands inside the container.
# shellcheck disable=SC2016
set -Eeuo pipefail

here=$(cd "$(dirname "$0")" && pwd)
iso=${1:?usage: $0 <image.iso or image.iso.part0>}
vm=${VM_DIR:-$here/vm}
minutes=${MINUTES:-20}
mkdir -p "$vm"
if [[ $iso == *.part0 ]]; then
  cat "${iso%0}"* > "$vm/joined.iso"
  iso=$vm/joined.iso
fi
iso=$(realpath "$iso")

docker run --rm --device /dev/kvm -v "$iso:/image.iso:ro" -v "$vm:/vm" -e MINUTES="$minutes" \
  archlinux:latest bash -c '
set -euo pipefail
pacman -Sy --noconfirm --needed qemu-base qemu-hw-display-virtio-vga qemu-hw-display-virtio-gpu \
  edk2-ovmf python-pillow >/dev/null
cd /vm
rm -f disk.qcow2 vars.fd shot-* *-serial.log
bsdtar -xf /image.iso --strip-components 3 arch/boot/x86_64/vmlinuz-linux arch/boot/x86_64/initramfs-linux.img
label=$(dd if=/image.iso bs=1 skip=32808 count=32 status=none | tr -d " ")
qemu-img create -q -f qcow2 disk.qcow2 40G
cp /usr/share/edk2/x64/OVMF_VARS.4m.fd vars.fd
fw=(-drive if=pflash,format=raw,readonly=on,file=/usr/share/edk2/x64/OVMF_CODE.4m.fd
    -drive if=pflash,format=raw,file=vars.fd)
common=(-enable-kvm -machine q35 -cpu host -m 6G -smp 4
        -vga none -device virtio-vga,xres=1920,yres=1200
        -nic user,model=virtio-net-pci)

echo "== install (label $label)"
start=$SECONDS
timeout 1800 qemu-system-x86_64 "${common[@]}" "${fw[@]}" \
  -kernel vmlinuz-linux -initrd initramfs-linux.img \
  -append "archisobasedir=arch archisolabel=$label archy47.test=1" \
  -drive file=/image.iso,media=cdrom,readonly=on \
  -drive file=disk.qcow2,if=virtio \
  -display none -serial file:install-serial.log -no-reboot || true
echo "   VM ran $((SECONDS - start))s"
grep -a "ARCHY47-TEST" install-serial.log || { echo "   no result; last lines:"; tail -30 install-serial.log; exit 1; }
grep -aq "ARCHY47-TEST: installed" install-serial.log || exit 1

echo "== first boot and desktop (up to $MINUTES minutes)"
keys() {   # type a string with sendkey
  python3 -c "
import sys
m = {\" \": \"spc\", \"-\": \"minus\", \".\": \"dot\", \"/\": \"slash\"}
for c in sys.argv[1]:
    print(\"sendkey \" + m.get(c, c))
" "$1"
}
shot() { echo "screendump /vm/shot-$1.ppm"; }
touch firstboot-serial.log
start=$SECONDS
{
  sleep 40; shot 00-console
  keys tester; echo "sendkey ret"; sleep 3; keys tester; echo "sendkey ret"
  n=1
  while ((SECONDS - start < MINUTES * 60)); do
    sleep 20; shot "01-setup-$(printf %02d $n)"; n=$((n + 1))
    grep -aq "ARCHY47-TEST: first boot" firstboot-serial.log && break
  done
  if grep -aq "ARCHY47-TEST: first boot ok" firstboot-serial.log; then
    # Restarting into the login screen, then the desktop.
    sleep 60; shot 02-greeter
    keys tester; echo "sendkey ret"; sleep 2; keys tester; echo "sendkey ret"
    sleep 75; shot desktop
    echo "sendkey meta_l-spc"; sleep 4; shot launcher; echo "sendkey esc"; sleep 2
    echo "sendkey meta_l-ret"; sleep 6; keys fastfetch; echo "sendkey ret"; sleep 3
    echo "sendkey meta_l-ret"; sleep 6; keys btop; echo "sendkey ret"; sleep 3
    echo "sendkey meta_l-ret"; sleep 6; keys "ls -la /usr/share/archy47"; echo "sendkey ret"
    sleep 8; shot windows
  fi
  sleep 2; echo quit
} | qemu-system-x86_64 "${common[@]}" "${fw[@]}" -drive file=disk.qcow2,if=virtio \
      -display none -serial file:firstboot-serial.log -monitor stdio >/dev/null 2>&1 || true
echo "   took $((SECONDS - start))s"
python3 -c "
import glob
from PIL import Image
for f in sorted(glob.glob(\"/vm/shot-*.ppm\")):
    Image.open(f).save(f[:-4] + \".png\")
"
rm -f /vm/shot-*.ppm
grep -a "ARCHY47-TEST" firstboot-serial.log || { echo "first boot: no result"; tail -40 firstboot-serial.log; exit 1; }
grep -aq "ARCHY47-TEST: first boot ok" firstboot-serial.log
'
echo "Screenshots in $vm"
