# Archelon USB Maker

Makes an Archelon USB stick from **Windows, macOS or Linux**. It downloads the newest
image from this repo's Releases (or uses one you already downloaded), checks it against
`SHA256SUMS`, writes it to the USB stick you pick, and reads the stick back to confirm.
There's nothing to join or type.

## Use it

Download the file for your computer from the newest
[release](https://github.com/getarchelon/archelon-iso/releases/latest) and run it. It opens in
your browser. That page only runs on your computer.

| Computer | File | First start |
|---|---|---|
| Windows 10/11 | `archelon-usb-maker-windows-x64.exe` | Double-click. If SmartScreen says "Windows protected your PC", choose **More info**, then **Run anyway**. |
| Mac with Apple silicon (M1 or later) | `archelon-usb-maker-macos-apple-silicon` | In Terminal: `chmod +x archelon-usb-maker-macos-*` and `xattr -d com.apple.quarantine archelon-usb-maker-macos-*`, then `./archelon-usb-maker-macos-apple-silicon` |
| Mac with Intel | `archelon-usb-maker-macos-intel` | As above. |
| Linux | `archelon-usb-maker-linux-x64` (or `-arm64`) | `chmod +x archelon-usb-maker-linux-*` then run it. |

Then:

1. **The image:** click *Download the newest release*. Or pick an image it found in your
   Downloads folder, or paste the path to an `.iso` or `.iso.part0` file. It's checked
   against `SHA256SUMS` before anything is written.
2. **The USB stick:** 8 GB or bigger. Only USB and SD card drives are listed, never the
   disk your computer runs from.
3. **Write:** tick the box and press *Write to the stick*. Writing to a disk needs
   administrator rights, so Windows shows a permission (UAC) prompt, and macOS and Linux
   ask for your password. After writing, it reads the whole image back from the stick and
   compares it.

Then start the computer you're installing on from the stick (see the main README).

## How it works

- One Go program per OS, standard library only. It serves a page on `127.0.0.1` behind a
  random token and opens it in your browser. Requests from other sites, or without the
  token, are refused.
- Only the write step runs with administrator rights: the app starts itself again as a
  helper (`--helper`) through `pkexec` on Linux, the macOS password dialog, or the
  Windows UAC prompt. The helper checks again that the target is a USB stick and not
  the system disk, unmounts it, writes the image, and reads it back. It reports progress
  through a small file in the temp folder.
- The first MiB (the partition tables) is written last, so no OS mounts the stick halfway
  through, and a stick pulled out early doesn't look bootable.
- Downloads are cached (and resumed if cut off) in the user cache folder, under
  `archelon-usb-maker/`.

## Build

```sh
usb-maker/build.sh          # every OS into usb-maker/dist/ (uses Docker if Go isn't installed)
```

Test the writer without a stick: `archelon-usb-maker --helper --test-file --device /tmp/stick.img
--size <bytes> --sha256 <sum> --progress /tmp/p.json out/archelon-*.iso.part*`
