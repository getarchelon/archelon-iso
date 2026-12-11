#!/bin/bash
# Build the Archelon USB image. Runs as root on Arch Linux, or in a privileged
# archlinux container (that is how the GitHub Action runs it):
#
#   docker run --rm --privileged -v "$PWD:/build" -w /build archlinux:latest ./build.sh
#
# Output in out/: archelon-<version>-<date>-x86_64.iso (the Archelon release, and the day
# its packages were taken), split into parts below 2 GiB when it is bigger (GitHub
# release files must be smaller than that), SHA256SUMS, and build-info.env for the
# GitHub Action (version, date, commit).
#
# What goes on the image:
#   * a small live system (no desktop) that starts the Archelon installer
#   * every package Archelon installs, for any GPU and any supported laptop, as a local
#     pacman repo, so installing needs no internet
#   * Google Chrome, built here from the AUR package (Google's own download, checked)
#   * Archelon itself, with its shell and the Predator fan driver source prepared
# Package lists are split into words on purpose (SC2046); sh -c gets its arguments
# as $1/$2 (SC2016); the counts only list pacman's own file names (SC2012).
# shellcheck disable=SC2046,SC2016,SC2012
set -Eeuo pipefail

ARCHELON_REPO=${ARCHELON_REPO:-https://github.com/getarchelon/archelon-linux.git}
ARCHELON_REF=${ARCHELON_REF:-main}
here=$(cd "$(dirname "$0")" && pwd)
work=${WORK:-$here/work}
cache=${CACHE:-$here/cache}   # downloaded packages, kept between builds
out=${OUT:-$here/out}
part_size=${PART_SIZE:-1900M}

say() { printf '\n\e[1;31m==>\e[0m \e[1m%s\e[0m\n' "$*"; }
[[ $EUID -eq 0 ]] || { echo "run as root (or in a privileged container)" >&2; exit 1; }

say "Build tools"
if ! grep -q '^\[multilib\]' /etc/pacman.conf; then
  printf '\n[multilib]\nInclude = /etc/pacman.d/mirrorlist\n' >> /etc/pacman.conf
fi
sed -i -E 's/^#?ParallelDownloads.*/ParallelDownloads = 10/' /etc/pacman.conf
# A container has no CPU-specific microcode or kernel; nothing here needs a reboot.
pacman -Syu --noconfirm --needed archiso git base-devel python
rm -rf "$work" && mkdir -p "$work" "$out"
rm -f "$out"/archelon-* "$out"/SHA256SUMS "$out"/build-info.env   # an earlier build's files

git config --global --add safe.directory "*"
say "Archelon source ($ARCHELON_REF)"
src=$work/archelon
git clone -q "$ARCHELON_REPO" "$src"
git -C "$src" -c advice.detachedHead=false checkout -q "$ARCHELON_REF"
version=$(cat "$src/VERSION" 2>/dev/null || echo dev)
stamp=$(date -u +%Y.%m.%d)
commit=$(git -C "$src" rev-parse --short HEAD)
echo "Archelon $version, image $stamp, $commit"

say "Package list"
gpus=(gpu-intel gpu-amd gpu-nvidia gpu-nouveau gpu-generic)
# A VM's virtio GPU (QEMU, UTM) has its own list since Archelon 0.13.
[[ -f $src/packages/gpu-virtio.txt ]] && gpus+=(gpu-virtio)
lists=(base desktop "${gpus[@]}" apps)
read_list() { sed -e 's/#.*//' -e 's/[[:space:]]\+$//' -e '/^$/d' "$1"; }
{
  for l in "${lists[@]}"; do read_list "$src/packages/$l.txt"; done
  for f in "$src"/hardware/*/packages.txt; do [[ -f $f ]] && read_list "$f"; done
  # Every package a hardware quirk can add (third column of hardware/quirks.conf), so the
  # image installs offline on any machine. Archelon 0.11 dropped the quirks.
  if [[ -f $src/hardware/quirks.conf ]]; then
    sed -e 's/#.*//' "$src/hardware/quirks.conf" | awk -F'|' 'NF >= 3 {print $3}' | tr -s ' ' '\n' | sed '/^$/d'
  fi
  # The base system the USB installer sets up, and both CPU microcode packages.
  read_list "$here/packages-base.txt"
} | grep -v '^lib32-' | sort -u > "$work/wanted.txt"
# Only names the repos have (a renamed package shouldn't stop the build).
pacman -Slq | sort -u > "$work/available.txt"
comm -23 "$work/wanted.txt" "$work/available.txt" | sed 's/^/  not in the repos, skipped: /'
comm -12 "$work/wanted.txt" "$work/available.txt" > "$work/packages.txt"
echo "$(wc -l < "$work/packages.txt") packages asked for"

say "Downloading packages and dependencies"
repo=$work/airootfs/opt/archelon/repo
mkdir -p "$repo" "$work/db" "$cache"
# An empty package database makes pacman fetch every dependency, not just what this
# container lacks. Where a dependency has several providers pacman picks the default.
pacman -Sy --dbpath "$work/db" --noconfirm >/dev/null
# Only a Hyprland this Archelon was tested with (packages/hyprland-tested.txt, since 0.15):
# a newer one could leave a fresh install at a blank screen. The image waits for a release
# that lists it, as installs' updates do (archelon-update).
if [[ -f $src/lib/hyprland.sh && -f $src/packages/hyprland-tested.txt ]]; then
  # shellcheck source=/dev/null
  source "$src/lib/hyprland.sh"
  HYPRLAND_TESTED=$src/packages/hyprland-tested.txt   # read by hyprland_is_tested
  export HYPRLAND_TESTED
  hl=$(pacman -Si --dbpath "$work/db" hyprland | awk -F': ' '/^Version/ { print $2; exit }')
  if ! hyprland_is_tested "$hl"; then
    echo "Hyprland $hl isn't tested with Archelon $version (packages/hyprland-tested.txt); not building" >&2
    exit 1
  fi
  echo "Hyprland $hl: tested with Archelon $version"
fi
# shellcheck disable=SC2046
pacman -Sw --dbpath "$work/db" --cachedir "$cache" --noconfirm $(cat "$work/packages.txt")
pacman -Sp --dbpath "$work/db" --print-format '%r %f' $(cat "$work/packages.txt") > "$work/files.txt"
# Each GPU on its own too, in case a choice of provider differs from the full set.
for g in "${gpus[@]}"; do
  # shellcheck disable=SC2046
  pacman -Sw --dbpath "$work/db" --cachedir "$cache" --noconfirm \
    $(read_list "$here/packages-base.txt") $(read_list "$src/packages/base.txt") \
    $(read_list "$src/packages/desktop.txt") $(read_list "$src/packages/$g.txt" | grep -v '^lib32-') >/dev/null
  pacman -Sp --dbpath "$work/db" --print-format '%r %f' \
    $(read_list "$here/packages-base.txt") $(read_list "$src/packages/base.txt") \
    $(read_list "$src/packages/desktop.txt") $(read_list "$src/packages/$g.txt" | grep -v '^lib32-') >> "$work/files.txt"
done

say "Google Chrome"
local_repo=$work/airootfs/opt/archelon/local
mkdir -p "$local_repo"
id builder >/dev/null 2>&1 || useradd -m builder
rm -rf /home/builder/google-chrome
sudo -u builder git clone -q --depth 1 https://aur.archlinux.org/google-chrome.git /home/builder/google-chrome
# Same check as the Archelon installer: only Google's downloads, with a real checksum.
log() { echo "  $*"; }
# shellcheck source=/dev/null
source <(sed -n '/^chrome_pkgbuild_ok()/,/^}/p' "$src/steps/22-chrome.sh")
chrome_pkgbuild_ok /home/builder/google-chrome
sudo -u builder bash -c 'cd ~/google-chrome && makepkg --printsrcinfo' \
  | awk '$1 ~ /^(make|check)?depends(_x86_64)?$/ {print $3}' | xargs -r pacman -S --noconfirm --needed --asdeps
sudo -u builder bash -c 'cd ~/google-chrome && makepkg --noconfirm'
cp /home/builder/google-chrome/*.pkg.tar.zst "$local_repo/"
# Chrome's own dependencies, so it installs offline too.
chrome_deps=$(sudo -u builder bash -c 'cd ~/google-chrome && makepkg --printsrcinfo' | awk '$1 ~ /^depends(_x86_64)?$/ {print $3}' | sed 's/[<>=].*//')
# shellcheck disable=SC2086
pacman -Sw --dbpath "$work/db" --cachedir "$cache" --noconfirm $chrome_deps >/dev/null
# shellcheck disable=SC2086
pacman -Sp --dbpath "$work/db" --print-format '%r %f' $chrome_deps >> "$work/files.txt"
# The repo: exactly the files this build resolved (the cache may hold older versions).
# pacman 6 keeps signatures in its database and doesn't download .sig files, so fetch
# them from the mirror; repo-add then puts them in this repo's database, and the
# installer checks every package against the Arch keyring.
mirror=${MIRROR:-https://geo.mirror.pkgbuild.com}
sort -u "$work/files.txt" | while read -r r f; do
  [[ -s $cache/$f.sig ]] || echo "$mirror/$r/os/x86_64/$f.sig $cache/$f.sig"
done | xargs -r -P 16 -n 2 sh -c 'curl -fsSL --retry 3 -o "$2" "$1"' _
sort -u "$work/files.txt" | while read -r _ f; do
  ln -f "$cache/$f" "$repo/$f" 2>/dev/null || cp "$cache/$f" "$repo/$f"
  [[ -s $cache/$f.sig ]] || { echo "no signature for $f" >&2; exit 1; }
  cp "$cache/$f.sig" "$repo/$f.sig"
done
echo "$(ls "$repo"/*.pkg.tar.zst | wc -l) packages, $(du -sh "$repo" | cut -f1)"
repo-add -q "$repo/archelon.db.tar.gz" "$repo"/*.pkg.tar.zst
repo-add -q "$local_repo/archelon-local.db.tar.gz" "$local_repo"/*.pkg.tar.zst
ls "$local_repo"/*.pkg.tar.zst

say "Archelon Shell and drivers, prepared ahead"
mkdir -p "$src/prebuilt"
"$src/shell/build.sh" "$src/prebuilt/shell"
# The installed system uses this shell while its build inputs still match (steps/30-system.sh).
# The same key as Archelon's steps/30-system.sh checks: shell/key.sh since the shell's
# source moved into the repo (0.9), the build inputs before that.
if [[ -x $src/shell/key.sh ]]; then
  "$src/shell/key.sh" > "$src/prebuilt/shell.key"
else
  { cat "$src"/VERSION "$src"/shell/build.sh "$src"/shell/rebrand.py
    find "$src"/shell/overlay -type f | LC_ALL=C sort | xargs cat; } | sha256sum | cut -d' ' -f1 > "$src/prebuilt/shell.key"
fi
# The Predator's fan driver, for releases before 0.11 (which dropped hardware profiles).
predator=$src/hardware/predator-triton-500se/install.sh
if [[ -f $predator ]]; then
  eval "$(grep -E '^LINUWU_(REPO|COMMIT)=' "$predator")"
  git clone -q "$LINUWU_REPO" "$src/prebuilt/linuwu-sense"
  git -C "$src/prebuilt/linuwu-sense" -c advice.detachedHead=false checkout -q "$LINUWU_COMMIT"
fi
printf 'Archelon USB image %s (%s)\n' "$version" "$stamp" > "$src/prebuilt/from-usb"
# When this image was made: the installer never lets the clock run behind it (package
# signatures would look like they're from the future).
mkdir -p "$work/airootfs/opt/archelon"
date -u +%s > "$work/airootfs/opt/archelon/build-time"
mkdir -p "$work/airootfs/opt/archelon"
# As a tar archive: the image build drops file modes, and Archelon's scripts need theirs.
# No git history (half the size); get.sh turns the copy into a clone on the first update.
tar -C "$work" --exclude=./archelon/.git -cf "$work/airootfs/opt/archelon/archelon.tar" ./archelon
cp "$here/packages-base.txt" "$work/airootfs/opt/archelon/packages-base.txt"

say "Live system"
profile=$work/profile
cp -a /usr/share/archiso/configs/releng "$profile"
# Keep pacman's keyring setup, autologin and the clock; drop what a one-purpose
# installer doesn't run (ssh, cloud-init, screen readers, VM agents, mirror picking).
s=$profile/airootfs/etc/systemd/system
rm -rf "$s/cloud-init.target.wants" "$s/network-online.target.wants" "$s/sound.target.wants" \
  "$s/sockets.target.wants" "$s"/livecd-*.service "$s/choose-mirror.service" \
  "$s/dbus-org.freedesktop.ModemManager1.service" "$s/systemd-networkd-wait-online.service.d"
find "$s/multi-user.target.wants" -mindepth 1 ! -name pacman-init.service \
  ! -name systemd-resolved.service -delete
# NetworkManager runs the network (cable by itself, Wi-Fi from the installer's picker),
# instead of systemd-networkd and iwd: the same as the installed system, so the network
# joined here is simply copied over. The links systemctl enable would make.
ln -sf /usr/lib/systemd/system/NetworkManager.service "$s/multi-user.target.wants/NetworkManager.service"
ln -sf /usr/lib/systemd/system/NetworkManager.service "$s/dbus-org.freedesktop.NetworkManager.service"
ln -sf /usr/lib/systemd/system/NetworkManager-dispatcher.service "$s/dbus-org.freedesktop.nm-dispatcher.service"
rm -f "$profile"/airootfs/usr/local/bin/{Installation_guide,choose-mirror,livecd-sound}
rm -rf "$profile/airootfs/usr/local/share/livecd-sound" "$profile/airootfs/etc/ssh" "$profile/airootfs/etc/motd"
rm -f "$profile"/efiboot/loader/entries/0[23]-*.conf
sed -i 's/^title.*/title    Install Archelon/' "$profile/efiboot/loader/entries/01-archiso-linux.conf"
cp "$here/packages.x86_64" "$profile/packages.x86_64"
# Archelon artwork: its boot splash while the stick starts, and its name in the live system.
th=$profile/airootfs/usr/share/plymouth/themes/archelon
mkdir -p "$th" "$profile/airootfs/etc/plymouth"
cp "$src"/branding/plymouth/archelon/* "$th/"
printf '[Daemon]\nTheme=archelon\nShowDelay=0\n' > "$profile/airootfs/etc/plymouth/plymouthd.conf"
echo plymouth >> "$profile/packages.x86_64"
hooks=$profile/airootfs/etc/mkinitcpio.conf.d/archiso.conf
sed -i -E '/^HOOKS=/ s/\bmodconf\b/modconf kms plymouth/' "$hooks"
# Network boot (PXE) isn't offered, and its tools aren't on the live system.
sed -i -E '/^HOOKS=/ s/ archiso_pxe_[a-z]+//g; /^HOOKS=/ s/ memdisk//' "$hooks"
grep -q '^HOOKS=.*plymouth' "$hooks" || { echo "couldn't add the splash to $hooks" >&2; exit 1; }
for e in "$profile"/efiboot/loader/entries/*.conf; do
  sed -i -E '/^options/ s/$/ quiet splash loglevel=3 vt.global_cursor_default=0/' "$e"
done
mkdir -p "$profile/airootfs/usr/share/archelon" "$profile/airootfs/etc/pacman.d/hooks"
sed -e "s|@VERSION@|$version|" -e "s|@URL@|https://github.com/getarchelon/archelon-linux|g" \
  "$src/branding/os-release.in" > "$profile/airootfs/usr/share/archelon/os-release"
# /etc/os-release belongs to the filesystem package, so point it at Archelon's at boot.
mkdir -p "$profile/airootfs/etc/tmpfiles.d"
# Relative, so it also resolves inside the image while it is being built.
echo 'L+ /etc/os-release - - - - ../usr/share/archelon/os-release' > "$profile/airootfs/etc/tmpfiles.d/archelon.conf"
echo archelon-installer > "$profile/airootfs/etc/hostname"
cp "$src"/branding/logo/logo{.svg,-256.png,.ansi} "$profile/airootfs/usr/share/archelon/"
cp "$here/profiledef.sh" "$profile/profiledef.sh"
cp -a "$here/airootfs/." "$profile/airootfs/"
cp -a "$work/airootfs/." "$profile/airootfs/"
sed -i -e "s/@STAMP@/$version-$stamp/" -e "s/@LABEL@/$(date -u +%Y%m%d)/" "$profile/profiledef.sh"

say "Building the image"
rm -rf "$work/mkarchiso"
mkarchiso -v -r -w "$work/mkarchiso" -o "$out" "$profile"
iso=$out/archelon-$version-$stamp-x86_64.iso
size=$(stat -c %s "$iso")
echo "$(basename "$iso"): $((size / 1024 / 1024)) MiB"

say "Release files"
cd "$out"
sha256sum "$(basename "$iso")" > SHA256SUMS
printf 'version=%s\nstamp=%s\ncommit=%s\n' "$version" "$stamp" "$commit" > build-info.env
if ((size >= 2 * 1024 ** 3 - 1024 ** 2)); then
  split -b "$part_size" -d -a 1 "$(basename "$iso")" "$(basename "$iso").part"
  sha256sum "$(basename "$iso")".part* >> SHA256SUMS
  rm "$(basename "$iso")"
fi
ls -la
