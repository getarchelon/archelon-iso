package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The elevated helper, end to end, writing to a regular file (--test-file).
func TestHelperWritesAndChecks(t *testing.T) {
	dir := t.TempDir()
	// Not a whole number of sectors or chunks, split unevenly, like a real image's parts.
	data := pattern(2*chunk + head + 12345)
	parts := []string{filepath.Join(dir, "img.iso.part0"), filepath.Join(dir, "img.iso.part1")}
	writeFile(t, parts[0], data[:chunk+999])
	writeFile(t, parts[1], data[chunk+999:])
	stick := filepath.Join(dir, "stick.img")
	writeFile(t, stick, bytes.Repeat([]byte{0xee}, len(data)+5000)) // an old layout on the stick
	prog := filepath.Join(dir, "progress.json")

	run := func(sum string, files ...string) (int, Progress) {
		args := []string{"--test-file", "--device", stick, "--size", fmt.Sprint(len(data)),
			"--sha256", sum, "--progress", prog}
		code := helperMain(append(args, files...))
		var p Progress
		b, _ := os.ReadFile(prog)
		json.Unmarshal(b, &p)
		return code, p
	}

	code, p := run(sha(data), parts...)
	if code != 0 || !p.Finished || p.Error != "" || p.Done != int64(len(data)) {
		t.Fatalf("exit %d, progress %+v", code, p)
	}
	got, _ := os.ReadFile(stick)
	if !bytes.Equal(got[:len(data)], data) {
		t.Fatal("the stick doesn't hold the image")
	}

	// Damaged image files: refused after writing, before anyone boots from it.
	code, p = run(strings.Repeat("0", 64), parts...)
	if code == 0 || !strings.Contains(p.Error, "checksum") {
		t.Fatalf("bad checksum: exit %d, %+v", code, p)
	}

	// A part missing: the size doesn't add up.
	code, p = run(sha(data), parts[0])
	if code == 0 || !strings.Contains(p.Error, "part missing") {
		t.Fatalf("missing part: exit %d, %+v", code, p)
	}

	// No device, or an image too small to be one: refused up front.
	if helperMain([]string{"--test-file", "--size", "10", parts[0]}) == 0 {
		t.Fatal("helper ran without --device")
	}
}

// The partition tables (first MiB) are written last, so a stick pulled out early never
// looks bootable: check the order the writes reach the device in.
func TestPartitionTablesWrittenLast(t *testing.T) {
	dir := t.TempDir()
	data := pattern(head + chunk + 100)
	src := filepath.Join(dir, "img.iso")
	writeFile(t, src, data)
	dev := &recorder{}
	_, err := writeImage([]string{src}, int64(len(data)), func() (blockDev, error) { return dev, nil }, func(int64) {})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(dev.data[:len(data)], data) {
		t.Fatal("the recorded device doesn't hold the image")
	}
	if len(dev.offsets) < 3 || dev.offsets[0] != 0 || dev.offsets[len(dev.offsets)-1] != 0 {
		t.Fatalf("write offsets %v: want a blank first MiB first, the real one last", dev.offsets)
	}
	for _, o := range dev.offsets[1 : len(dev.offsets)-1] {
		if o < head {
			t.Fatalf("write at %d before the end: %v", o, dev.offsets)
		}
	}
}

// recorder is a stick in memory that remembers where each write went.
type recorder struct {
	offsets []int64
	data    []byte
}

func (r *recorder) WriteAt(b []byte, off int64) (int, error) {
	r.offsets = append(r.offsets, off)
	if end := int(off) + len(b); end > len(r.data) {
		r.data = append(r.data, make([]byte, end-len(r.data))...)
	}
	copy(r.data[off:], b)
	return len(b), nil
}
func (r *recorder) Sync() error  { return nil }
func (r *recorder) Close() error { return nil }
