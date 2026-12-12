<p align="center"><img src="docs/logo.svg" width="154" alt="Archelon logo: a pixel-art sea turtle swimming side on"></p>

<h1 align="center">Archelon USB image</h1>
<p align="center"><b>Install Archelon, customisable and opinionated agentic Linux on Hyprland, from a USB stick. No internet needed.</b></p>

<p align="center"><img src="https://raw.githubusercontent.com/getarchelon/archelon-linux/main/docs/screenshots/desktop.png" alt="The Archelon desktop: a flat black bar on the top edge, and clock, weather, calendar and agent-limit widgets over the Archelon wallpaper" width="860"></p>

A bootable USB image that installs [Archelon](https://github.com/getarchelon/archelon-linux) with
**no internet connection and no downloads**. Every package Archelon needs, for any GPU
and any supported laptop, is on the stick, so the install runs at the speed of the disk.

Every [Archelon release](https://github.com/getarchelon/archelon-linux/releases) gets an image, built
by a GitHub Action within half an hour of the release and published under the same
version on the [Releases](../../releases) page (`v0.1.0`). Every Monday the newest release
is rebuilt with that week's packages (`v0.1.0-2026.12.07`), so the stick never installs
stale software. Images are named `archelon-<version>-<package date>-x86_64.iso`.

## Install

**Easiest: [Archelon USB Maker](usb-maker/README.md)**, for Windows, macOS and Linux.
Download the `archelon-usb-maker` file for your computer from the newest release and run
it. It downloads the image, checks it, writes it to your USB stick and checks the stick,
which covers steps 1 and 2 below. Then carry on from step 3.

Or by hand:

1. **Download** the newest release. The image is bigger than GitHub's 2 GiB file limit,
   so it comes in parts. Download every `.part` file and `SHA256SUMS`, then join them:
   - Linux or macOS: `cat archelon-*.iso.part* > archelon.iso`
   - Windows (Command Prompt): `copy /b archelon-<version>-<date>-x86_64.iso.part0+archelon-<version>-<date>-x86_64.iso.part1 archelon.iso`

   Check it on Linux with `sha256sum -c SHA256SUMS` (the joined file must keep the name
   listed there).
2. **Write it to a USB stick** of 8 GB or more: Fedora Media Writer, balenaEtcher,
   Ventoy, or `sudo dd if=archelon.iso of=/dev/sdX bs=4M status=progress oflag=sync`.
3. **Start the computer from the stick.** Archelon needs UEFI. Turn off Secure Boot in the
   firmware settings if the computer has an NVIDIA GPU.
4. **Connect to Wi-Fi, if you like.** Not needed: everything is on the stick. Online,
   your first login also sets up the extras and AI tools straight away, and the network
   is kept on the installed system. Choose it with the arrow keys; Esc installs offline.
5. **Answer a few questions** with the arrow keys (type to search the long lists): disk,
   keyboard, time zone, language, user name and password, and whether to encrypt the
   disk (yes unless you say no; it can use your login password). A review screen shows
   every answer and lets you change any of them; then type the disk's name to confirm.
   Everything on that disk is erased.
6. **Restart and log in.** Archelon finishes setting up on the first login: your desktop,
   theme and apps. If you're online it also offers the extras (development, gaming,
   office…) and installs the AI tools; offline it finishes without them, and running
   `~/.local/share/archelon/install.sh` later adds them.

## The disk it makes

- **Encrypted** (LUKS2) unless you said no. The password is asked at every power-on, on
  the boot splash. A Bluetooth keyboard can't type it there yet: use the built-in one or
  a USB keyboard.
- **btrfs**, in subvolumes: `@` (the system), `@home`, `@var_log`, `@pkg` (the package
  cache) and `@snapshots`, with zstd compression.
- **Snapshots** (snapper) before every package change and before Archelon's system
  fixes; `archelon-rollback` puts the system back to one, leaving your home folder alone.
- **systemd-boot** on a 1 GB EFI partition, a firewall (ufw) that lets nothing in, and
  zram for swap.

## What's on the image

| Part | What |
|---|---|
| Live system | A small Arch Linux system (no desktop) that starts the installer on screen 1. Alt+F2 gives a root shell. |
| Package repo | `/opt/archelon/repo`: every package Archelon installs, with dependencies, as signed Arch packages. |
| Google Chrome | Built in the Action from the AUR package (Google's own download, source and checksum checked). |
| Archelon | Its source, the shell built ahead of time, and the Predator fan driver source. |

Steam and the 32-bit libraries aren't on the image: the gaming extra downloads them.

## Build it yourself

On Arch Linux as root, or anywhere with Docker:

```sh
docker run --rm --privileged -v "$PWD:/build" -w /build archlinux:latest ./build.sh
```

The image lands in `out/`. `ARCHELON_REF=<tag or branch>` builds another Archelon version (`v0.1.0`, `main`), and
`ARCHELON_REPO=/path` a local copy (mount it into the container).
