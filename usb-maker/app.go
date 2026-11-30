package main

// The web page's back end: state the page polls, and the actions it starts. One job
// (download, check or write) runs at a time.

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

//go:embed ui.html
var uiHTML []byte

type Job struct {
	Kind     string `json:"kind"`  // download, check, write
	Phase    string `json:"phase"` // see Progress, plus "waiting" (password prompt) for writes
	Done     int64  `json:"done"`
	Total    int64  `json:"total"`
	Running  bool   `json:"running"`
	Error    string `json:"error,omitempty"`
	OK       bool   `json:"ok"`
	Started  int64  `json:"started"` // unix ms, for the speed and time-left estimate
	DiskName string `json:"diskName,omitempty"`
}

type App struct {
	mu         sync.Mutex
	image      *Image
	release    *Release
	releaseErr string
	disks      []Disk
	disksErr   string
	found      []*Image
	job        Job
}

func newApp() *App {
	a := &App{}
	go a.refreshRelease()
	a.refreshDisks()
	a.scanDownloads()
	return a
}

func (a *App) refreshRelease() {
	rel, err := latestRelease()
	a.mu.Lock()
	defer a.mu.Unlock()
	a.release, a.releaseErr = rel, ""
	if err != nil {
		a.releaseErr = err.Error()
	}
}

func (a *App) refreshDisks() {
	disks, err := listDisks()
	a.mu.Lock()
	defer a.mu.Unlock()
	a.disks, a.disksErr = disks, ""
	if err != nil {
		a.disksErr = err.Error()
	}
}

func (a *App) scanDownloads() {
	var found []*Image
	if home, err := os.UserHomeDir(); err == nil {
		for _, d := range []string{"Downloads", "Desktop", ""} {
			found = append(found, findImages(filepath.Join(home, d))...)
		}
		found = append(found, findImages(filepath.Join(cacheDir()))...)
		if entries, err := os.ReadDir(cacheDir()); err == nil {
			for _, e := range entries {
				if e.IsDir() {
					found = append(found, findImages(filepath.Join(cacheDir(), e.Name()))...)
				}
			}
		}
	}
	a.mu.Lock()
	a.found = found
	a.mu.Unlock()
}

func (a *App) state() map[string]any {
	a.mu.Lock()
	defer a.mu.Unlock()
	return map[string]any{
		"version": version, "os": runtime.GOOS,
		"image": a.image, "release": a.release, "releaseErr": a.releaseErr,
		"disks": a.disks, "disksErr": a.disksErr, "found": a.found, "job": a.job,
	}
}

// startJob claims the single job slot.
func (a *App) startJob(kind string, total int64) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.job.Running {
		return errors.New("wait for the current step to finish")
	}
	a.job = Job{Kind: kind, Phase: kind, Total: total, Running: true, Started: time.Now().UnixMilli()}
	return nil
}

func (a *App) setProgress(done int64) {
	a.mu.Lock()
	a.job.Done = done
	a.mu.Unlock()
}

func (a *App) endJob(err error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.job.Running = false
	a.job.OK = err == nil
	if err != nil {
		a.job.Error = err.Error()
	}
}

// check hashes the image against SHA256SUMS.
func (a *App) check(img *Image) {
	if img.SHA256 == "" {
		a.mu.Lock()
		a.image = img
		a.mu.Unlock()
		a.endJob(nil)
		return
	}
	sum, err := hashImage(img, a.setProgress)
	if err == nil && sum != img.SHA256 {
		err = errors.New("the image is damaged or incomplete: its checksum doesn't match SHA256SUMS. Download it again")
	}
	a.mu.Lock()
	img.Verified = err == nil
	if err == nil {
		a.image = img
	}
	a.mu.Unlock()
	a.endJob(err)
}

// elevate runs the helper with administrator rights (a variable so tests can fake it).
var elevate = runElevated

func (a *App) write(img *Image, d Disk) {
	prog := filepath.Join(os.TempDir(), fmt.Sprintf("archelon-usb-maker-%d.json", time.Now().UnixNano()))
	defer os.Remove(prog)
	args := []string{"--helper", "--device", d.ID, "--size", fmt.Sprint(img.Size), "--progress", prog}
	if img.SHA256 != "" {
		args = append(args, "--sha256", img.SHA256)
	}
	args = append(args, img.Parts...)

	a.mu.Lock()
	a.job.Phase, a.job.DiskName = "waiting", d.Label
	a.mu.Unlock()

	done := make(chan error, 1)
	go func() { done <- elevate(args) }()
	var last Progress
	poll := func() {
		b, err := os.ReadFile(prog)
		if err != nil || json.Unmarshal(b, &last) != nil {
			return
		}
		a.mu.Lock()
		if last.Phase != a.job.Phase { // restart the speed estimate for each phase
			a.job.Started = time.Now().UnixMilli()
		}
		a.job.Phase, a.job.Done = last.Phase, last.Done
		a.mu.Unlock()
	}
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-tick.C:
			poll()
		case err := <-done:
			poll()
			switch {
			case last.Error != "":
				a.endJob(errors.New(last.Error))
			case last.Finished:
				a.endJob(nil)
			case last.Phase != "":
				// It got going, then stopped without saying why (it couldn't even report).
				a.endJob(fmt.Errorf("writing stopped partway (%s of %s): the stick may have been pulled out, "+
					"or the computer ran out of space for temporary files. Try again, or use another stick",
					humanSize(last.Done), humanSize(img.Size)))
			case err != nil:
				a.endJob(errors.New("writing didn't start: the password or permission prompt was closed, or the helper failed (" + err.Error() + ")"))
			default:
				a.endJob(errors.New("the writer stopped before it finished"))
			}
			go func() { time.Sleep(time.Second); a.refreshDisks() }()
			return
		}
	}
}

func (a *App) routes(token string) http.Handler {
	mux := http.NewServeMux()
	base := "/" + token + "/"
	mux.HandleFunc(base, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != base {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Write(uiHTML)
	})
	reply := func(w http.ResponseWriter, v any, err error) {
		w.Header().Set("Content-Type", "application/json")
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
			return
		}
		json.NewEncoder(w).Encode(v)
	}
	api := func(name string, fn func(r *http.Request) (any, error)) {
		mux.HandleFunc(base+"api/"+name, func(w http.ResponseWriter, r *http.Request) {
			// Only this app's own page: right Host (no DNS rebinding), and actions are
			// JSON POSTs, which other sites can't send here without CORS approval.
			if !strings.HasPrefix(r.Host, "127.0.0.1:") {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
			if name != "state" && (r.Method != http.MethodPost || r.Header.Get("Content-Type") != "application/json") {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
			v, err := fn(r)
			reply(w, v, err)
		})
	}

	api("state", func(r *http.Request) (any, error) { return a.state(), nil })
	api("refresh", func(r *http.Request) (any, error) {
		a.refreshDisks()
		a.scanDownloads()
		go a.refreshRelease()
		return a.state(), nil
	})
	api("download", func(r *http.Request) (any, error) {
		a.mu.Lock()
		rel := a.release
		a.mu.Unlock()
		if rel == nil {
			return nil, errors.New("no release to download")
		}
		if err := a.startJob("download", rel.Size); err != nil {
			return nil, err
		}
		go func() {
			img, err := download(rel, a.setProgress)
			if err != nil {
				a.endJob(err)
				return
			}
			a.mu.Lock()
			a.job.Kind, a.job.Phase, a.job.Done, a.job.Total = "check", "check", 0, img.Size
			a.job.Started = time.Now().UnixMilli()
			a.mu.Unlock()
			a.check(img)
			if img.Verified {
				pruneCache(rel.Tag) // older downloads aren't needed once this one checks out
				a.scanDownloads()
			}
		}()
		return a.state(), nil
	})
	api("use", func(r *http.Request) (any, error) {
		var body struct{ Path string }
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			return nil, err
		}
		img, err := imageFromPath(body.Path)
		if err != nil {
			return nil, err
		}
		if err := a.startJob("check", img.Size); err != nil {
			return nil, err
		}
		go a.check(img)
		return a.state(), nil
	})
	api("write", func(r *http.Request) (any, error) {
		var body struct{ Disk string }
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			return nil, err
		}
		a.mu.Lock()
		img := a.image
		a.mu.Unlock()
		if img == nil {
			return nil, errors.New("choose the image first")
		}
		d, err := findDisk(body.Disk)
		if err != nil {
			return nil, err
		}
		if d.Size < img.Size {
			return nil, fmt.Errorf("that stick is too small: it holds %s and the image is %s",
				humanSize(d.Size), humanSize(img.Size))
		}
		if err := a.startJob("write", img.Size); err != nil {
			return nil, err
		}
		go a.write(img, *d)
		return a.state(), nil
	})
	// "Choose another" image, and "Make another" stick after a finished write.
	api("reset", func(r *http.Request) (any, error) {
		var body struct{ Image bool }
		_ = json.NewDecoder(r.Body).Decode(&body)
		a.mu.Lock()
		if !a.job.Running {
			a.job = Job{}
			if body.Image {
				a.image = nil
			}
		}
		a.mu.Unlock()
		a.refreshDisks()
		return a.state(), nil
	})
	api("quit", func(r *http.Request) (any, error) {
		a.mu.Lock()
		busy := a.job.Running && a.job.Kind == "write"
		a.mu.Unlock()
		if busy {
			return nil, errors.New("the stick is still being written")
		}
		go func() { time.Sleep(200 * time.Millisecond); os.Exit(0) }()
		return map[string]bool{"ok": true}, nil
	})
	return mux
}
