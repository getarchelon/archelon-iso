package main

// The elevated helper: writes the image to the stick and reads it back to check it.
// It reports through a small JSON file that the app (not elevated) polls, because the
// macOS and Windows elevation prompts don't pass a program's output back while it runs.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
)

type Progress struct {
	Phase    string `json:"phase"` // preparing, writing, checking, done
	Done     int64  `json:"done"`
	Total    int64  `json:"total"`
	Error    string `json:"error,omitempty"`
	Finished bool   `json:"finished"`
}

const (
	chunk = 4 << 20 // 4 MiB writes: fast on every stick, a multiple of every sector size
	head  = 1 << 20 // the partition tables live here; written last (see writeImage)
)

func writeProgress(path string, p Progress) {
	if path == "" {
		return
	}
	b, _ := json.Marshal(p)
	tmp := path + ".tmp"
	if os.WriteFile(tmp, b, 0o644) == nil {
		_ = os.Rename(tmp, path)
	}
}

func helperMain(args []string) int {
	fs := flag.NewFlagSet("helper", flag.ContinueOnError)
	device := fs.String("device", "", "disk to write")
	size := fs.Int64("size", 0, "image size in bytes")
	sum := fs.String("sha256", "", "expected SHA-256 of the image")
	progress := fs.String("progress", "", "progress file")
	testFile := fs.Bool("test-file", false, "write to a regular file (tests only)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	report := func(p Progress) { writeProgress(*progress, p) }
	fail := func(err error) int {
		report(Progress{Phase: "done", Error: err.Error(), Finished: true})
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if *device == "" || *size <= head || fs.NArg() == 0 {
		return fail(errors.New("helper: missing --device, --size or image files"))
	}

	var d *Disk
	var openW func() (blockDev, error)
	var openR func() (*os.File, error)
	if *testFile {
		d = &Disk{ID: *device}
		openW = func() (blockDev, error) { return os.OpenFile(*device, os.O_WRONLY|os.O_CREATE, 0o644) }
		openR = func() (*os.File, error) { return os.Open(*device) }
	} else {
		// Check again here: this is the side with the rights to write anywhere.
		var err error
		if d, err = findDisk(*device); err != nil {
			return fail(err)
		}
		if d.Size < *size {
			return fail(fmt.Errorf("the stick holds %s; the image needs %s", humanSize(d.Size), humanSize(*size)))
		}
		openW = func() (blockDev, error) {
			f, err := openDiskWrite(d)
			if err != nil {
				return nil, err
			}
			return diskFile{f}, nil
		}
		openR = func() (*os.File, error) { return openDiskRead(d) }
		report(Progress{Phase: "preparing", Total: *size})
		if err := prepareDisk(d); err != nil {
			return fail(err)
		}
	}

	written, err := writeImage(fs.Args(), *size, openW, func(n int64) {
		report(Progress{Phase: "writing", Done: n, Total: *size})
	})
	if err != nil {
		return fail(fmt.Errorf("writing: %w", err))
	}
	if *sum != "" && written != *sum {
		return fail(errors.New("the image files changed or are damaged (their checksum doesn't match SHA256SUMS); download them again"))
	}
	onStick, err := readBack(*size, openR, func(n int64) {
		report(Progress{Phase: "checking", Done: n, Total: *size})
	})
	if err != nil {
		return fail(fmt.Errorf("reading the stick back: %w", err))
	}
	if onStick != written {
		return fail(errors.New("what's on the stick doesn't match the image; the stick may be faulty, so try another"))
	}
	if !*testFile {
		finishDisk(d)
	}
	report(Progress{Phase: "done", Done: *size, Total: *size, Finished: true})
	return 0
}

// writeImage copies the image to the disk and returns its SHA-256. The first MiB (the
// partition tables) goes on last: until then the stick has no readable partitions, so
// no OS mounts one halfway through (Windows would then refuse the rest of the writes),
// and a stick pulled out early never looks bootable.
// blockDev is what writeImage needs from the stick (an *os.File; a recorder in tests).
type blockDev interface {
	io.WriterAt
	Sync() error
	Close() error
}

// diskFile is the stick, opened for writing; its Sync is the platform's (syncDisk).
type diskFile struct{ *os.File }

func (f diskFile) Sync() error { return syncDisk(f.File) }

func writeImage(parts []string, size int64, open func() (blockDev, error), progress func(int64)) (string, error) {
	src, err := openImage(parts)
	if err != nil {
		return "", err
	}
	defer src.Close()
	dev, err := open()
	if err != nil {
		return "", err
	}
	defer dev.Close()

	h := sha256.New()
	first := make([]byte, head)
	if _, err := io.ReadFull(src, first); err != nil {
		return "", err
	}
	h.Write(first)
	// Blank the old partition tables first, so nothing mounts the stick's old layout.
	if _, err := dev.WriteAt(make([]byte, head), 0); err != nil {
		return "", err
	}

	buf := make([]byte, chunk)
	off := int64(head)
	for {
		n, rerr := io.ReadFull(src, buf)
		if n > 0 {
			h.Write(buf[:n])
			w := n
			if r := w % 512; r != 0 { // devices only take whole sectors
				for i := n; i < n+512-r; i++ {
					buf[i] = 0
				}
				w += 512 - r
			}
			if _, err := dev.WriteAt(buf[:w], off); err != nil {
				return "", err
			}
			off += int64(n)
			progress(off - head)
		}
		if rerr == io.EOF || rerr == io.ErrUnexpectedEOF {
			break
		}
		if rerr != nil {
			return "", rerr
		}
	}
	if off != size {
		return "", fmt.Errorf("read %d bytes of the image, expected %d (is a part missing?)", off, size)
	}
	if _, err := dev.WriteAt(first, 0); err != nil {
		return "", err
	}
	if err := dev.Sync(); err != nil {
		return "", err
	}
	progress(size)
	return hex.EncodeToString(h.Sum(nil)), nil
}

func readBack(size int64, open func() (*os.File, error), progress func(int64)) (string, error) {
	dev, err := open()
	if err != nil {
		return "", err
	}
	defer dev.Close()
	h := sha256.New()
	buf := make([]byte, chunk)
	var done int64
	for done < size {
		want := int64(chunk)
		if size-done < want {
			want = (size - done + 511) / 512 * 512 // whole sectors
		}
		n, err := io.ReadFull(dev, buf[:want])
		use := int64(n)
		if done+use > size {
			use = size - done
		}
		h.Write(buf[:use])
		done += use
		progress(done)
		if err != nil && done < size {
			return "", err
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
