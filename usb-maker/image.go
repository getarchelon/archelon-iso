package main

// The image: one .iso, or the .iso.partN files it was split into (GitHub caps release
// files at 2 GiB), read back to back. SHA256SUMS names the joined .iso.

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

type Image struct {
	Name     string   `json:"name"`     // the joined .iso's name
	Parts    []string `json:"parts"`    // files to read, in order
	Size     int64    `json:"size"`     // total bytes
	SHA256   string   `json:"sha256"`   // expected, from SHA256SUMS ("" if none)
	Verified bool     `json:"verified"` // the files match SHA256SUMS
	Source   string   `json:"source"`   // "release" or "file"
}

var partRe = regexp.MustCompile(`^(.+\.iso)\.part(\d+)$`)

// imageFromPath accepts an .iso, any of its .partN files, or a folder holding them.
func imageFromPath(p string) (*Image, error) {
	p = strings.Trim(strings.TrimSpace(p), `"'`)
	if strings.HasPrefix(p, "~") {
		if h, err := os.UserHomeDir(); err == nil {
			p = filepath.Join(h, p[1:])
		}
	}
	st, err := os.Stat(p)
	if err != nil {
		return nil, fmt.Errorf("can't open %s: %w", p, err)
	}
	dir, base := filepath.Dir(p), filepath.Base(p)
	if st.IsDir() {
		dir, base = p, ""
		found := findImages(p)
		if len(found) == 0 {
			return nil, fmt.Errorf("no archelon .iso or .iso.part files in %s", p)
		}
		base = filepath.Base(found[0].Parts[0])
	}
	img := &Image{Source: "file"}
	if m := partRe.FindStringSubmatch(base); m != nil {
		img.Name = m[1]
		img.Parts = partsOf(dir, m[1])
	} else if strings.HasSuffix(strings.ToLower(base), ".iso") {
		img.Name = base
		img.Parts = []string{filepath.Join(dir, base)}
	} else {
		return nil, errors.New("that isn't an .iso file or an .iso.part file")
	}
	for _, part := range img.Parts {
		st, err := os.Stat(part)
		if err != nil {
			return nil, err
		}
		img.Size += st.Size()
	}
	img.SHA256 = lookupSum(filepath.Join(dir, "SHA256SUMS"), img.Name)
	return img, nil
}

func partsOf(dir, iso string) []string {
	entries, _ := os.ReadDir(dir)
	type part struct {
		n    int
		path string
	}
	var parts []part
	for _, e := range entries {
		if m := partRe.FindStringSubmatch(e.Name()); m != nil && m[1] == iso {
			n, _ := strconv.Atoi(m[2])
			parts = append(parts, part{n, filepath.Join(dir, e.Name())})
		}
	}
	sort.Slice(parts, func(i, j int) bool { return parts[i].n < parts[j].n })
	out := make([]string, 0, len(parts))
	for i, p := range parts {
		if p.n != i { // a part is missing: stop at the gap so the size check catches it
			break
		}
		out = append(out, p.path)
	}
	return out
}

// findImages lists archelon images in a folder (for the "found in Downloads" shortcut).
func findImages(dir string) []*Image {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	seen := map[string]bool{}
	var out []*Image
	for _, e := range entries {
		name := e.Name()
		if l := strings.ToLower(name); !strings.HasPrefix(l, "archelon") && !strings.HasPrefix(l, "archy47") {
			continue
		}
		iso := name
		if m := partRe.FindStringSubmatch(name); m != nil {
			iso = m[1]
		} else if !strings.HasSuffix(strings.ToLower(name), ".iso") {
			continue
		}
		if seen[iso] {
			continue
		}
		seen[iso] = true
		if img, err := imageFromPath(filepath.Join(dir, name)); err == nil {
			out = append(out, img)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return newer(out[i].Name, out[j].Name) })
	return out
}

// Image names: archelon-<version>-<package date>-x86_64.iso, or the older
// archelon-<date>-x86_64.iso from before Archelon had version numbers. Images from
// before the rename are called archy47-*; they sort the same way.
var nameRe = regexp.MustCompile(`^(?:archelon|archy47)-(?:(\d+)\.(\d+)\.(\d+)-)?(\d{4})\.(\d{2})\.(\d{2})`)

// imageKey orders images: version first (an unversioned image is older than any
// versioned one), then the package date. Unrecognised names come last.
func imageKey(name string) []int {
	m := nameRe.FindStringSubmatch(name)
	if m == nil {
		return nil
	}
	key := make([]int, 0, 6)
	for _, s := range m[1:] {
		n, _ := strconv.Atoi(s) // "" (no version) is 0
		key = append(key, n)
	}
	return key
}

// newer reports whether image a should be offered before image b.
func newer(a, b string) bool {
	ka, kb := imageKey(a), imageKey(b)
	if ka == nil || kb == nil {
		if (ka == nil) != (kb == nil) {
			return ka != nil
		}
		return a > b
	}
	for i := range ka {
		if ka[i] != kb[i] {
			return ka[i] > kb[i]
		}
	}
	return a > b
}

func lookupSum(sums, name string) string {
	f, err := os.Open(sums)
	if err != nil {
		return ""
	}
	defer f.Close()
	return parseSums(f, name)
}

func parseSums(r io.Reader, name string) string {
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) == 2 && strings.TrimPrefix(fields[1], "*") == name && len(fields[0]) == 64 {
			return strings.ToLower(fields[0])
		}
	}
	return ""
}

// openImage reads the parts back to back.
func openImage(parts []string) (io.ReadCloser, error) {
	var files []*os.File
	var readers []io.Reader
	for _, p := range parts {
		f, err := os.Open(p)
		if err != nil {
			for _, f := range files {
				f.Close()
			}
			return nil, err
		}
		files = append(files, f)
		readers = append(readers, f)
	}
	return &multiCloser{io.MultiReader(readers...), files}, nil
}

type multiCloser struct {
	io.Reader
	files []*os.File
}

func (m *multiCloser) Close() error {
	for _, f := range m.files {
		f.Close()
	}
	return nil
}

// hashImage computes the joined image's SHA-256, reporting progress.
func hashImage(img *Image, progress func(done int64)) (string, error) {
	r, err := openImage(img.Parts)
	if err != nil {
		return "", err
	}
	defer r.Close()
	h := sha256.New()
	buf := make([]byte, 4<<20)
	var done int64
	for {
		n, err := r.Read(buf)
		if n > 0 {
			h.Write(buf[:n])
			done += int64(n)
			progress(done)
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", err
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// ---- GitHub release -------------------------------------------------------

type Release struct {
	Tag    string  `json:"tag"`
	Name   string  `json:"name"`
	Date   string  `json:"date"`
	Assets []Asset `json:"assets"`
	Size   int64   `json:"size"`
	ISO    string  `json:"iso"`
}

type Asset struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
	URL  string `json:"url"`
}

var httpClient = &http.Client{Timeout: 0}

// Where the newest release is described (a variable so tests can serve their own).
var latestURL = "https://api.github.com/repos/" + repo + "/releases/latest"

// How often a cut-off download is resumed before giving up, and the first wait.
var (
	fetchTries = 5
	fetchWait  = 2 * time.Second
)

func latestRelease() (*Release, error) {
	req, _ := http.NewRequest("GET", latestURL, nil)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "archelon-usb-maker")
	c := &http.Client{Timeout: 20 * time.Second}
	resp, err := c.Do(req)
	if err != nil {
		return nil, fmt.Errorf("can't reach GitHub: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == 404 {
		return nil, errors.New("no release has been published yet")
	}
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("GitHub answered %s", resp.Status)
	}
	var raw struct {
		Tag       string `json:"tag_name"`
		Name      string `json:"name"`
		Published string `json:"published_at"`
		Assets    []struct {
			Name string `json:"name"`
			Size int64  `json:"size"`
			URL  string `json:"browser_download_url"`
		} `json:"assets"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		return nil, err
	}
	rel := &Release{Tag: raw.Tag, Name: raw.Name, Date: raw.Published}
	var sums *Asset
	type numbered struct {
		n int
		a Asset
	}
	var parts []numbered
	for _, a := range raw.Assets {
		asset := Asset{a.Name, a.Size, a.URL}
		switch m := partRe.FindStringSubmatch(a.Name); {
		case a.Name == "SHA256SUMS":
			sums = &asset
		case m != nil:
			n, _ := strconv.Atoi(m[2])
			parts = append(parts, numbered{n, asset})
			rel.ISO = m[1]
		case strings.HasSuffix(a.Name, ".iso") && rel.ISO == "":
			parts = append(parts, numbered{0, asset})
			rel.ISO = a.Name
		}
	}
	if len(parts) == 0 || sums == nil {
		return nil, errors.New("the newest release has no image files (or no SHA256SUMS)")
	}
	sort.Slice(parts, func(i, j int) bool { return parts[i].n < parts[j].n })
	for _, p := range parts {
		rel.Assets = append(rel.Assets, p.a)
		rel.Size += p.a.Size
	}
	rel.Assets = append(rel.Assets, *sums)
	return rel, nil
}

func cacheDir() string {
	d, err := os.UserCacheDir()
	if err != nil {
		d = os.TempDir()
	}
	return filepath.Join(d, "archelon-usb-maker")
}

// download fetches a release into the cache, resuming files cut off earlier: on a
// dropped connection it waits and carries on where it stopped, a few times over.
func download(rel *Release, progress func(done int64)) (*Image, error) {
	dir := filepath.Join(cacheDir(), rel.Tag)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	var before int64
	for _, a := range rel.Assets {
		dst := filepath.Join(dir, a.Name)
		var err error
		wait := fetchWait
		for try := 1; try <= fetchTries; try++ {
			// Progress counts the image only (its total), not the small SHA256SUMS.
			report := func(n int64) { progress(before + n) }
			if a.Name == "SHA256SUMS" {
				report = func(int64) { progress(before) }
			}
			if err = fetch(a, dst, report); err == nil {
				break
			}
			if try < fetchTries {
				time.Sleep(wait)
				wait *= 2
			}
		}
		if err != nil {
			return nil, fmt.Errorf("downloading %s: %w", a.Name, err)
		}
		if a.Name != "SHA256SUMS" {
			before += a.Size
		}
	}
	img, err := imageFromPath(filepath.Join(dir, filepath.Base(rel.Assets[0].Name)))
	if err != nil {
		return nil, err
	}
	img.Source = "release"
	return img, nil
}

// pruneCache removes every downloaded release but keep (the one just checked), so
// weekly images don't pile up at 3 GB each.
func pruneCache(keep string) {
	entries, err := os.ReadDir(cacheDir())
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.IsDir() && e.Name() != keep {
			_ = os.RemoveAll(filepath.Join(cacheDir(), e.Name()))
		}
	}
}

func fetch(a Asset, dst string, progress func(int64)) error {
	if st, err := os.Stat(dst); err == nil && st.Size() == a.Size {
		progress(a.Size)
		return nil
	}
	tmp := dst + ".download"
	var have int64
	if st, err := os.Stat(tmp); err == nil && st.Size() < a.Size {
		have = st.Size()
	}
	req, _ := http.NewRequest("GET", a.URL, nil)
	req.Header.Set("User-Agent", "archelon-usb-maker")
	if have > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", have))
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	flags := os.O_CREATE | os.O_WRONLY
	switch resp.StatusCode {
	case http.StatusPartialContent:
		flags |= os.O_APPEND
	case http.StatusOK:
		flags |= os.O_TRUNC
		have = 0
	default:
		return fmt.Errorf("server answered %s", resp.Status)
	}
	f, err := os.OpenFile(tmp, flags, 0o644)
	if err != nil {
		return err
	}
	buf := make([]byte, 1<<20)
	done := have
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, err := f.Write(buf[:n]); err != nil {
				f.Close()
				return err
			}
			done += int64(n)
			progress(done)
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			f.Close()
			return rerr // keep the partial file: the next try resumes it
		}
	}
	if err := f.Close(); err != nil {
		return err
	}
	if done != a.Size {
		return fmt.Errorf("got %d bytes, expected %d", done, a.Size)
	}
	return os.Rename(tmp, dst)
}
