#!/bin/bash
# Test the image in a QEMU/KVM virtual machine, inside a container (nothing to install):
#
#   ./test-vm.sh out/archelon-<date>-x86_64.iso        (or the first .part0: parts are joined)
#
# HOST=1 runs QEMU on this machine instead of in a container: no docker, so no sudo (it
# needs qemu-base, qemu-hw-display-virtio-vga, edk2-ovmf, libarchive and read-write
# /dev/kvm). KEEP_PPM=1 keeps the raw screen dumps next to the PNGs.
#
# 1. Install: boots the image with archelon.test=1, which installs onto a blank 40 GB disk
#    with default answers (user "tester", password "tester") and powers off.
# 2. First boot: logs in on the console; Archelon finishes setting up (unattended in test
#    mode), reports to the serial port and restarts.
# 3. Desktop: logs in at the login screen and saves screenshots of the fresh desktop,
#    the launcher, five colour themes (ending on the default, Ocean), tiled terminals,
#    Files, the same windows floating (the Classic desktop) and snapped,
#    the Dock on Home, Neovim opened from Beacon, Beacon browsing apps and answering, Settings, the control
#    and notification centres and the lock screen (vm/shot-*.png).
# Exits non-zero if the install or the first-boot setup fails, or the disk isn't an
# encrypted btrfs, the firewall isn't on, or a rollback doesn't take after a restart.
#
# Harder conditions, each checked to have been handled with no one typing a command:
#   CLOCK=2019-01-01  both VMs start with the clock that far behind (a flat CMOS battery):
#                     every package signature must still check out (network time, systemd's
#                     own floor, or the installer's guard sets it right); the first boot syncs it
#   NOKEYS=1          the live system's keyring setup (pacman-init.service) never runs:
#                     the installer sets the package keys up itself
#   OFFLINE=1         no network while installing (the first boot is online again)
# The container script is single-quoted on purpose: it expands inside the container.
# shellcheck disable=SC2016
set -Eeuo pipefail

here=$(cd "$(dirname "$0")" && pwd)
iso=${1:?usage: $0 <image.iso or image.iso.part0>}
vm=${VM_DIR:-$here/vm}
minutes=${MINUTES:-20}
# ASKPASS=1: no key file in the initramfs, so the disk password is typed at each start
# (on the console before the first-boot setup, on the boot splash after it).
askpass=${ASKPASS:-0}
clock=${CLOCK:-} nokeys=${NOKEYS:-0} offline=${OFFLINE:-0}
mkdir -p "$vm"
if [[ $iso == *.part0 ]]; then
  cat "${iso%0}"* > "$vm/joined.iso"
  iso=$vm/joined.iso
fi
iso=$(realpath "$iso")

script='
set -euo pipefail
[[ -n ${HOST_RUN:-} ]] || pacman -Sy --noconfirm --needed qemu-base qemu-hw-display-virtio-vga \
  qemu-hw-display-virtio-gpu edk2-ovmf python >/dev/null
cd "$VM"
rm -f disk.qcow2 vars.fd shot-* *-serial.log
bsdtar -xf "$IMAGE" --strip-components 3 arch/boot/x86_64/vmlinuz-linux arch/boot/x86_64/initramfs-linux.img
label=$(dd if="$IMAGE" bs=1 skip=32808 count=32 status=none | tr -d " ")
qemu-img create -q -f qcow2 disk.qcow2 40G
cp /usr/share/edk2/x64/OVMF_VARS.4m.fd vars.fd
fw=(-drive if=pflash,format=raw,readonly=on,file=/usr/share/edk2/x64/OVMF_CODE.4m.fd
    -drive if=pflash,format=raw,file=vars.fd)
common=(-enable-kvm -machine q35 -cpu host -m 6G -smp 4
        -vga none -device virtio-vga,xres=1920,yres=1200)
[[ -n $CLOCK ]] && common+=(-rtc "base=$CLOCK")
net=(-nic user,model=virtio-net-pci)
install_net=("${net[@]}")
((OFFLINE)) && install_net=(-nic none)

echo "== install (label $label)${CLOCK:+, clock $CLOCK}$( ((NOKEYS)) && echo ", no keyring service")$( ((OFFLINE)) && echo ", offline")"
start=$SECONDS
timeout 1800 qemu-system-x86_64 "${common[@]}" "${install_net[@]}" "${fw[@]}" \
  -kernel vmlinuz-linux -initrd initramfs-linux.img \
  -append "archisobasedir=arch archisolabel=$label archelon.test=1$( ((ASKPASS)) && echo " archelon.test.askpass=1")$( ((NOKEYS)) && echo " systemd.mask=pacman-init.service")" \
  -drive file="$IMAGE",media=cdrom,readonly=on \
  -drive file=disk.qcow2,if=virtio \
  -display none -serial file:install-serial.log -no-reboot || true
echo "   VM ran $((SECONDS - start))s"
grep -a "ARCHELON-TEST" install-serial.log || { echo "   no result; last lines:"; tail -30 install-serial.log; exit 1; }
grep -aq "ARCHELON-TEST: installed" install-serial.log || exit 1
# A firmware boot entry for the new system, set to start next, naming a real partition
# (one made inside the chroot by bootctl names a blank one, and firmware skips it).
entry=$(grep -a "ARCHELON-TEST: boot entry" install-serial.log || true)
[[ -n $entry ]] || { echo "   no firmware boot entry (Linux Boot Manager, BootNext)"; exit 1; }
[[ $entry == *"HD(1,GPT,"* && $entry != *00000000-0000-0000-0000-000000000000* ]] \
  || { echo "   the boot entry names no real partition: $entry"; exit 1; }
if ((NOKEYS)); then grep -aq "ARCHELON-TEST: keyring set up by the installer" install-serial.log || { echo "   NOKEYS: the installer did not set the keys up"; exit 1; }; fi
# CLOCK: every package signature was checked while the machine clock said $CLOCK; the
# install getting this far is the proof it was handled. Who moved it is only reported:
# network time (online), systemd at boot (it never runs behind its own build date), or
# the installer guard against the image build time.
if [[ -n $CLOCK ]]; then
  grep -aq "ARCHELON-TEST: clock moved forward" install-serial.log \
    && echo "   CLOCK: the installer moved the clock forward" \
    || echo "   CLOCK: already set right before the installer looked (network time or systemd)"
fi

echo "== first boot and desktop (up to $MINUTES minutes)"
keys() {   # type a string with sendkey
  python3 -c "
import sys
m = {\" \": \"spc\", \"-\": \"minus\", \".\": \"dot\", \"/\": \"slash\", \";\": \"semicolon\"}
for c in sys.argv[1]:
    print(\"sendkey \" + m.get(c, c))
" "$1" | while read -r k; do echo "$k"; sleep 0.08; done   # too fast and keys get dropped
}
shot() { echo "screendump $VM/shot-$1.ppm"; }
# Mean brightness of the screen now (0-255). The text console is ~4, the login screen
# (black, one small box) under 1.5, the desktop with its wallpaper well above 3.
brightness() {
  echo "screendump $VM/probe.ppm" >&3; sleep 2   # fd 3: the monitor, even inside $(...)
  python3 "$TOOL" brightness "$VM/probe.ppm" 2>/dev/null || echo 0
}
# Wait (up to $2 seconds) until brightness, x10, is in [$1).
wait_screen() {   # wait_screen LOW HIGH SECONDS
  local t=0 b ok=0
  while ((t < $3)); do
    b=$(brightness); t=$((t + 7))
    if ((b >= $1 && b < $2)); then ok=$((ok + 1)); ((ok >= 2)) && return 0; else ok=0; fi
    sleep 5
  done
  return 1
}
touch firstboot-serial.log
start=$SECONDS
{
  exec 3>&1
  if ((ASKPASS)); then
    sleep 20; shot 00-password; keys tester; echo "sendkey ret"; sleep 25
  else
    sleep 40
  fi
  shot 00-console
  keys tester; echo "sendkey ret"; sleep 3; keys tester; echo "sendkey ret"
  n=1
  while ((SECONDS - start < MINUTES * 60)); do
    sleep 20; shot "01-setup-$(printf %02d $n)"; n=$((n + 1))
    grep -aq "ARCHELON-TEST: first boot" firstboot-serial.log && break
  done
  if grep -aq "ARCHELON-TEST: first boot ok" firstboot-serial.log; then
    # Restarting into the login screen, then the desktop.
    sleep 10
    if ((ASKPASS)); then sleep 15; shot 02-splash-password; keys tester; echo "sendkey ret"; sleep 10; fi
    for try in 1 2 3; do
      wait_screen 1 15 300 || true; shot 02-greeter
      keys tester; echo "sendkey ret"; sleep 2; keys tester; echo "sendkey ret"
      wait_screen 30 2560 90 && break
      echo "sendkey esc"; sleep 1; echo "sendkey esc"; sleep 2   # back to a fresh prompt
    done
    sleep 2; shot desktop-first     # the first frame after logging in: Archelon, not stock
    sleep 13; shot desktop
    echo "sendkey meta_l-spc"; sleep 4; shot launcher; echo "sendkey esc"; sleep 2
    # Each theme set from a terminal that then closes, so the desktop is clear; ends on
    # the default, ocean.
    for t in ember violet white crimson ocean; do
      echo "sendkey meta_l-ret"; sleep 9; keys "archelon-theme $t; exit"; echo "sendkey ret"
      sleep 12; shot "theme-$t"
    done
    echo "sendkey meta_l-ret"; sleep 9; keys fastfetch; echo "sendkey ret"; sleep 3
    echo "sendkey meta_l-ret"; sleep 9; keys btop; echo "sendkey ret"; sleep 3
    echo "sendkey meta_l-ret"; sleep 9; keys "ls -la /usr/share/archelon"; echo "sendkey ret"
    sleep 8; shot windows
    # Mission Control (Super + Tab): the three terminals laid out side by side under the
    # workspaces. Esc puts them back.
    echo "sendkey meta_l-tab"; sleep 3; shot mission-control
    echo "sendkey esc"; sleep 2
    # Files, tiled beside the terminals: no window buttons in its header.
    echo "sendkey meta_l-e"; sleep 6; shot files-tiled
    # The Classic desktop (Super + Shift + K): the same windows float where they were,
    # each with its titlebar (built at login; given a minute more in case it is not yet).
    echo "sendkey meta_l-shift-k"; sleep 75; shot floating
    # Snap the window in front to the left half (Super + Alt + Left): Snap Assist offers
    # the others for the right.
    echo "sendkey meta_l-alt-left"; sleep 3; shot floating-snap
    echo "sendkey esc"; sleep 1
    # Back to tiling for the pictures after this.
    echo "sendkey meta_l-shift-k"; sleep 3
    # A second space, then Home (Super + D): the Dock is up
    # there, with the terminals that are open.
    echo "sendkey meta_l-2"; sleep 3
    echo "sendkey meta_l-d"; sleep 4; shot dock
    # The all-in-one search: browse apps by use (the "apps " chip), then an answer.
    echo "sendkey meta_l-spc"; sleep 3; keys "apps "; sleep 2; shot spotlight-apps
    echo "sendkey esc"; sleep 1; echo "sendkey esc"; sleep 2
    echo "sendkey meta_l-spc"; sleep 3; keys "5 km in miles"; sleep 2; shot spotlight-answer
    echo "sendkey esc"; sleep 2
    # Neovim from Beacon: an app that runs in a terminal (archelon-terminal: foot here,
    # in a VM; Ghostty with a graphics card). It opens with the Archelon config; :q closes.
    echo "sendkey meta_l-spc"; sleep 3; keys "neovim"; sleep 2; echo "sendkey ret"; sleep 8; shot neovim
    echo "sendkey esc"; echo "sendkey shift-semicolon"; keys q; echo "sendkey ret"; sleep 2
    # Plugins: Spotlight › Plugins, the page of one plugin, and plugin entries in the search.
    echo "sendkey meta_l-spc"; sleep 3; keys "plugins "; sleep 2; shot spotlight-plugins
    keys "focus"; sleep 1; echo "sendkey ret"; sleep 2; shot spotlight-plugin-page
    echo "sendkey esc"; sleep 1; echo "sendkey esc"; sleep 1; echo "sendkey esc"; sleep 2
    echo "sendkey meta_l-spc"; sleep 3; keys "theme oce"; sleep 2; shot spotlight-plugin-entry
    echo "sendkey esc"; sleep 2
    # Settings (Archelon Settings), when this Archelon has it: each section, a sub-page,
    # and a search. Opened from a terminal that then closes.
    for sec in network bluetooth sound displays appearance desktop desktop/bar notifications input spotlight power lock security apps system; do
      echo "sendkey meta_l-ret"; sleep 8; keys "archelon-shell ipc call archelonSettings open $sec; exit"; echo "sendkey ret"
      sleep 5; shot "settings-${sec/\//-}"
    done
    keys "dark"; sleep 2; shot settings-search
    echo "sendkey esc"; sleep 1; echo "sendkey esc"; sleep 2
    # The control centre and notification centre, opened from a terminal that closes.
    echo "sendkey meta_l-ret"; sleep 8; keys "archelon-shell ipc call control-center toggle; exit"; echo "sendkey ret"
    sleep 4; shot control-center; echo "sendkey esc"; sleep 2
    echo "sendkey meta_l-ret"; sleep 8; keys "notify-send Archelon hello; archelon-shell ipc call notifications toggle; exit"; echo "sendkey ret"
    sleep 4; shot notification-center; echo "sendkey esc"; sleep 2
    # The capture toolbar (Alt + Shift + 5): record a selection to begin with, then a
    # window; Enter records the selection, the same key stops it.
    echo "sendkey meta_l-ret"; sleep 8; keys "ls -la /usr/share/archelon"; echo "sendkey ret"; sleep 2
    echo "sendkey alt-shift-5"; sleep 3; shot capture-toolbar
    echo "sendkey left"; sleep 1; shot capture-window
    echo "sendkey right"; sleep 1; echo "sendkey ret"; sleep 5; shot capture-recording
    echo "sendkey alt-shift-5"; sleep 4; shot capture-saved
    echo "sendkey meta_l-q"; sleep 2
    # The lock screen: locked, a wrong password, then the right one.
    echo "sendkey meta_l-ret"; sleep 8; keys "archelon-shell ipc call lock lock; exit"; echo "sendkey ret"
    sleep 5; shot lock
    keys "wrongpass"; echo "sendkey ret"; sleep 4; shot lock-wrong
    keys tester; echo "sendkey ret"; sleep 5; shot lock-unlocked
  fi
  sleep 2; echo quit
} | qemu-system-x86_64 "${common[@]}" "${net[@]}" "${fw[@]}" -drive file=disk.qcow2,if=virtio \
      -display none -serial file:firstboot-serial.log -monitor stdio >/dev/null 2>&1 || true
echo "   took $((SECONDS - start))s"
python3 "$TOOL" png "$VM"/shot-*.ppm
((KEEP_PPM)) || rm -f "$VM"/shot-*.ppm
grep -a "ARCHELON-TEST" firstboot-serial.log || { echo "first boot: no result"; tail -40 firstboot-serial.log; exit 1; }
grep -aq "ARCHELON-TEST: first boot ok" firstboot-serial.log
# Security: an encrypted btrfs root, the firewall on, snapshots, and a rollback that took.
grep -aqE "ARCHELON-TEST: root /dev/mapper/root\[/@\] +btrfs" firstboot-serial.log || { echo "root: not encrypted btrfs on @"; exit 1; }
grep -aq "ARCHELON-TEST: firewall Status: active" firstboot-serial.log || { echo "firewall: not active"; exit 1; }
grep -aq "ARCHELON-TEST: rollback ok" firstboot-serial.log || { echo "rollback: not confirmed after the restart"; exit 1; }
grep -aq "ARCHELON-TEST: plugins 5 built-in, sandbox held" firstboot-serial.log \
  || { echo "plugins: $(grep -a "ARCHELON-TEST: plugins" firstboot-serial.log || echo no report)"; exit 1; }
# Hardening, from the restart after the first-boot setup (AppArmor takes effect then).
grep -aq "ARCHELON-TEST: hardening apparmor=Y kptr=2 kexec=1" firstboot-serial.log \
  || { echo "hardening: not in effect ($(grep -a "ARCHELON-TEST: hardening" firstboot-serial.log || echo no report))"; exit 1; }
'
if [[ ${HOST:-0} = 1 ]]; then
  VM=$vm IMAGE=$iso TOOL=$here/vm-image.py HOST_RUN=1 MINUTES=$minutes ASKPASS=$askpass \
    CLOCK=$clock NOKEYS=$nokeys OFFLINE=$offline KEEP_PPM=${KEEP_PPM:-0} bash -c "$script"
else
  docker run --rm --device /dev/kvm -v "$iso:/image.iso:ro" -v "$vm:/vm" -v "$here/vm-image.py:/vm-image.py:ro" \
    -e VM=/vm -e IMAGE=/image.iso -e TOOL=/vm-image.py -e MINUTES="$minutes" -e ASKPASS="$askpass" \
    -e CLOCK="$clock" -e NOKEYS="$nokeys" -e OFFLINE="$offline" -e KEEP_PPM="${KEEP_PPM:-0}" \
    archlinux:latest bash -c "$script"
fi
echo "Screenshots in $vm"
