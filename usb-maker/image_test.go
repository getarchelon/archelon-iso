package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

func sha(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }

func writeFile(t *testing.T, path string, b []byte) {
	t.Helper()
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

// pattern makes n bytes that differ from offset to offset, so a misplaced block shows.
func pattern(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(i*7 + i/4096)
	}
	return b
}

func TestNewerOrdersByVersionThenDate(t *testing.T) {
	want := []string{
		"archelon-0.10.0-2026.01.01-x86_64.iso", // 0.10 is newer than 0.9
		"archelon-0.9.0-2026.12.31-x86_64.iso",
		"archy47-0.3.0-2026.11.29-x86_64.iso",        // from before the rename
		"archelon-0.1.0-2026.12.07-x86_64.iso.part0", // weekly refresh of 0.1.0
		"archelon-0.1.0-2026.11.29-x86_64.iso",
		"archelon-2026.12.31-x86_64.iso", // from before version numbers
		"archelon-custom.iso",
	}
	got := append([]string(nil), want...)
	for i, j := 0, len(got)-1; i < j; i, j = i+1, j-1 { // reversed
		got[i], got[j] = got[j], got[i]
	}
	for i := 0; i < len(got); i++ { // simple insertion sort with newer()
		for j := i; j > 0 && newer(got[j], got[j-1]); j-- {
			got[j], got[j-1] = got[j-1], got[j]
		}
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("order:\n got  %q\n want %q", got, want)
	}
}

func TestParseSums(t *testing.T) {
	sum := strings.Repeat("ab", 32)
	in := fmt.Sprintf("%s  other.iso\n%s *archelon-x.iso\nshort  archelon-y.iso\n%s  archelon-x.iso.part0\n",
		strings.Repeat("cd", 32), strings.ToUpper(sum), strings.Repeat("ef", 32))
	if got := parseSums(strings.NewReader(in), "archelon-x.iso"); got != sum {
		t.Fatalf("got %q", got)
	}
	if got := parseSums(strings.NewReader(in), "archelon-y.iso"); got != "" {
		t.Fatalf("a malformed line matched: %q", got)
	}
}

func TestImageFromPartsFolderAndIso(t *testing.T) {
	dir := t.TempDir()
	data := pattern(5000)
	iso := "archelon-0.1.0-2026.11.29-x86_64.iso"
	writeFile(t, filepath.Join(dir, iso+".part0"), data[:2000])
	writeFile(t, filepath.Join(dir, iso+".part1"), data[2000:4000])
	writeFile(t, filepath.Join(dir, iso+".part2"), data[4000:])
	writeFile(t, filepath.Join(dir, "SHA256SUMS"), []byte(sha(data)+"  "+iso+"\n"))

	for _, p := range []string{filepath.Join(dir, iso+".part1"), dir, `"` + filepath.Join(dir, iso+".part0") + `"`} {
		img, err := imageFromPath(p)
		if err != nil {
			t.Fatalf("%s: %v", p, err)
		}
		if img.Name != iso || len(img.Parts) != 3 || img.Size != 5000 || img.SHA256 != sha(data) {
			t.Fatalf("%s: got %+v", p, img)
		}
		if got, err := hashImage(img, func(int64) {}); err != nil || got != sha(data) {
			t.Fatalf("hash of the joined parts: %v %s", err, got)
		}
	}

	// A missing middle part: stop at the gap, so the size no longer matches.
	os.Remove(filepath.Join(dir, iso+".part1"))
	img, err := imageFromPath(filepath.Join(dir, iso+".part0"))
	if err != nil || len(img.Parts) != 1 {
		t.Fatalf("gap: %v %+v", err, img)
	}

	single := filepath.Join(t.TempDir(), "archelon-0.2.0-2027.01.01-x86_64.iso")
	writeFile(t, single, data)
	if img, err := imageFromPath(single); err != nil || img.Size != 5000 || img.SHA256 != "" {
		t.Fatalf("single iso: %v %+v", err, img)
	}
	if _, err := imageFromPath(filepath.Join(dir, "SHA256SUMS")); err == nil {
		t.Fatal("SHA256SUMS was taken for an image")
	}
}

func TestFindImagesNewestFirst(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"archelon-2026.11.29-x86_64.iso", "archelon-0.1.0-2026.11.29-x86_64.iso.part0",
		"archelon-0.1.0-2026.11.29-x86_64.iso.part1", "archelon-0.1.0-2026.12.07-x86_64.iso", "notes.txt"} {
		writeFile(t, filepath.Join(dir, n), []byte("x"))
	}
	var names []string
	for _, img := range findImages(dir) {
		names = append(names, img.Name)
	}
	want := []string{"archelon-0.1.0-2026.12.07-x86_64.iso", "archelon-0.1.0-2026.11.29-x86_64.iso",
		"archelon-2026.11.29-x86_64.iso"}
	if !reflect.DeepEqual(names, want) {
		t.Fatalf("got %q", names)
	}
}

// fakeGitHub serves a release description and its files; files support Range, and the
// first request for each name in drop is cut off halfway.
type fakeGitHub struct {
	files    map[string][]byte
	drop     map[string]bool
	mu       sync.Mutex
	requests map[string][]string // name -> Range headers seen
}

func (f *fakeGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, "/dl/")
	data, ok := f.files[name]
	if !ok {
		http.NotFound(w, r)
		return
	}
	f.mu.Lock()
	first := len(f.requests[name]) == 0
	f.requests[name] = append(f.requests[name], r.Header.Get("Range"))
	f.mu.Unlock()
	if first && f.drop[name] {
		w.Header().Set("Content-Length", fmt.Sprint(len(data)))
		w.WriteHeader(http.StatusOK)
		w.Write(data[:len(data)/2])
		w.(http.Flusher).Flush()
		panic(http.ErrAbortHandler) // the connection drops mid-file
	}
	http.ServeContent(w, r, name, time.Time{}, strings.NewReader(string(data)))
}

func releaseJSON(base string, names ...string) string {
	var assets []string
	for _, n := range names {
		assets = append(assets, fmt.Sprintf(`{"name":%q,"size":%d,"browser_download_url":"%s/dl/%s"}`, n, sizes[n], base, n))
	}
	return `{"tag_name":"v0.1.0","name":"Archelon 0.1.0","published_at":"2026-11-30T01:00:00Z","assets":[` +
		strings.Join(assets, ",") + `]}`
}

var sizes = map[string]int{}

func TestLatestReleaseAndDownload(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	iso := "archelon-0.1.0-2026.11.29-x86_64.iso"
	data := pattern(3<<20 + 777)
	gh := &fakeGitHub{
		files: map[string][]byte{
			iso + ".part0": data[:2<<20], iso + ".part1": data[2<<20:],
			"SHA256SUMS":                   []byte(sha(data) + "  " + iso + "\n"),
			"archelon-usb-maker-linux-x64": []byte("binary"),
		},
		drop:     map[string]bool{iso + ".part0": true},
		requests: map[string][]string{},
	}
	for n, b := range gh.files {
		sizes[n] = len(b)
	}
	var api string
	mux := http.NewServeMux()
	mux.Handle("/dl/", gh)
	mux.HandleFunc("/latest", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") == "" {
			t.Error("no User-Agent: GitHub's API refuses those")
		}
		fmt.Fprint(w, api)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	api = releaseJSON(srv.URL, "archelon-usb-maker-linux-x64", iso+".part1", "SHA256SUMS", iso+".part0")
	latestURL, fetchWait = srv.URL+"/latest", time.Millisecond

	rel, err := latestRelease()
	if err != nil {
		t.Fatal(err)
	}
	var order []string
	for _, a := range rel.Assets {
		order = append(order, a.Name)
	}
	if want := []string{iso + ".part0", iso + ".part1", "SHA256SUMS"}; !reflect.DeepEqual(order, want) {
		t.Fatalf("assets %q, want %q", order, want)
	}
	if rel.ISO != iso || rel.Size != int64(len(data)) || rel.Tag != "v0.1.0" {
		t.Fatalf("release %+v", rel)
	}

	// An older download in the cache, which a checked new one replaces.
	old := filepath.Join(cacheDir(), "v0.0.9")
	os.MkdirAll(old, 0o755)
	writeFile(t, filepath.Join(old, "archelon-0.0.9-2026.10.01-x86_64.iso"), []byte("old"))

	var last int64
	img, err := download(rel, func(n int64) { last = n })
	if err != nil {
		t.Fatal(err)
	}
	if got := gh.requests[iso+".part0"]; len(got) != 2 || got[1] != fmt.Sprintf("bytes=%d-", 1<<20) {
		t.Fatalf("part0 requests (Range headers) %q: want a drop, then a resume from the middle", got)
	}
	if last != int64(len(data)) || img.Size != int64(len(data)) || img.SHA256 != sha(data) || img.Source != "release" {
		t.Fatalf("image %+v, progress %d", img, last)
	}
	if got, _ := hashImage(img, func(int64) {}); got != sha(data) {
		t.Fatal("downloaded files don't make the image")
	}
	pruneCache(rel.Tag)
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatal("the older download is still in the cache")
	}
	if _, err := os.Stat(img.Parts[0]); err != nil {
		t.Fatal("pruning removed the current download")
	}

	// A second download finds everything in place and fetches nothing.
	n := len(gh.requests[iso+".part1"])
	if _, err := download(rel, func(int64) {}); err != nil || len(gh.requests[iso+".part1"]) != n {
		t.Fatalf("re-download: %v, requests %d -> %d", err, n, len(gh.requests[iso+".part1"]))
	}

	// No SHA256SUMS, or nothing published yet: clear errors, not a broken image.
	api = releaseJSON(srv.URL, iso+".part0")
	if _, err := latestRelease(); err == nil || !strings.Contains(err.Error(), "SHA256SUMS") {
		t.Fatalf("no sums: %v", err)
	}
	latestURL = srv.URL + "/nothing"
	if _, err := latestRelease(); err == nil || !strings.Contains(err.Error(), "no release") {
		t.Fatalf("404: %v", err)
	}
}

func TestDownloadGivesUpAfterRetries(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "busy", http.StatusServiceUnavailable)
	}))
	defer srv.Close()
	fetchWait = time.Millisecond
	rel := &Release{Tag: "v9", Assets: []Asset{{Name: "archelon-9.0.0-2030.01.01-x86_64.iso", Size: 10, URL: srv.URL}}}
	if _, err := download(rel, func(int64) {}); err == nil || !strings.Contains(err.Error(), "503") {
		t.Fatalf("got %v", err)
	}
}
