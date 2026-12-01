#!/usr/bin/env python3
"""Screen dumps from test-vm.sh, without Pillow: QEMU's screendump writes binary PPM (P6).

  vm-image.py brightness FILE.ppm     mean brightness x10 (0-2550)
  vm-image.py png FILE.ppm...         each FILE.ppm -> FILE.png (the .ppm is kept)
"""
import struct
import sys
import zlib


def read_ppm(path):
    data = open(path, "rb").read()
    fields, pos = [], 0
    while len(fields) < 4:
        while data[pos:pos + 1].isspace():
            pos += 1
        if data[pos:pos + 1] == b"#":
            pos = data.index(b"\n", pos) + 1
            continue
        end = pos
        while not data[end:end + 1].isspace():
            end += 1
        fields.append(data[pos:end])
        pos = end
    if fields[0] != b"P6" or int(fields[3]) != 255:
        raise ValueError(f"{path}: not an 8-bit P6 PPM")
    w, h = int(fields[1]), int(fields[2])
    return w, h, data[pos + 1:pos + 1 + w * h * 3]


def brightness(path):
    w, h, px = read_ppm(path)
    n = w * h
    # Rec. 601 luma, as Pillow's convert("L") uses.
    luma = (299 * sum(px[0::3]) + 587 * sum(px[1::3]) + 114 * sum(px[2::3])) / 1000
    return int(luma / n * 10)


def write_png(path, w, h, px):
    stride = w * 3
    raw = b"".join(b"\x00" + px[y * stride:(y + 1) * stride] for y in range(h))

    def chunk(kind, body):
        return struct.pack(">I", len(body)) + kind + body + struct.pack(">I", zlib.crc32(kind + body))

    with open(path, "wb") as f:
        f.write(b"\x89PNG\r\n\x1a\n")
        f.write(chunk(b"IHDR", struct.pack(">IIBBBBB", w, h, 8, 2, 0, 0, 0)))
        f.write(chunk(b"IDAT", zlib.compress(raw, 6)))
        f.write(chunk(b"IEND", b""))


if __name__ == "__main__":
    cmd, files = sys.argv[1], sys.argv[2:]
    if cmd == "brightness":
        try:
            print(brightness(files[0]))
        except (OSError, ValueError):
            print(0)
    elif cmd == "png":
        for f in files:
            write_png(f[:-4] + ".png", *read_ppm(f))
    else:
        sys.exit(__doc__)
