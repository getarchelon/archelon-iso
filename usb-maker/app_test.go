package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The page's API answers only this app's own page: the right token, the 127.0.0.1 host
// (no DNS rebinding), and actions as JSON POSTs (other sites can't send those here).
func TestAPIOnlyServesItsOwnPage(t *testing.T) {
	srv := httptest.NewServer((&App{}).routes("tok"))
	defer srv.Close()
	do := func(method, path, host, ctype, body string) int {
		req, _ := http.NewRequest(method, srv.URL+path, strings.NewReader(body))
		if host != "" {
			req.Host = host
		}
		if ctype != "" {
			req.Header.Set("Content-Type", ctype)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	cases := []struct {
		name, method, path, host, ctype string
		want                            int
	}{
		{"page", "GET", "/tok/", "", "", 200},
		{"state", "GET", "/tok/api/state", "", "", 200},
		{"wrong token", "GET", "/nope/api/state", "", "", 404},
		{"other host (DNS rebinding)", "GET", "/tok/api/state", "evil.example:80", "", 403},
		{"action as GET", "GET", "/tok/api/quit", "", "", 403},
		{"action as a form post", "POST", "/tok/api/reset", "", "application/x-www-form-urlencoded", 403},
		{"action as JSON", "POST", "/tok/api/reset", "", "application/json", 200},
	}
	for _, c := range cases {
		if got := do(c.method, c.path, c.host, c.ctype, "{}"); got != c.want {
			t.Errorf("%s: status %d, want %d", c.name, got, c.want)
		}
	}
}

func TestWriteNeedsAnImageFirst(t *testing.T) {
	srv := httptest.NewServer((&App{}).routes("tok"))
	defer srv.Close()
	resp, err := http.Post(srv.URL+"/tok/api/write", "application/json", strings.NewReader(`{"disk":"/dev/sdz"}`))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var body map[string]string
	json.NewDecoder(resp.Body).Decode(&body)
	if resp.StatusCode != 400 || !strings.Contains(body["error"], "image first") {
		t.Fatalf("status %d, %v", resp.StatusCode, body)
	}
}

// What the page says when the elevated writer ends: cancelled at the password prompt,
// cut off partway, or finished.
func TestWriteOutcomes(t *testing.T) {
	img := &Image{Name: "archelon-0.1.0-2026.11.29-x86_64.iso", Size: 3_000_000_000}
	progressArg := func(args []string) string {
		for i, a := range args {
			if a == "--progress" {
				return args[i+1]
			}
		}
		t.Fatal("no --progress")
		return ""
	}
	cases := []struct {
		name   string
		helper func(prog string) error
		want   string
	}{
		{"password prompt closed", func(string) error { return errors.New("exit status 126") }, "didn't start"},
		{"cut off partway", func(prog string) error {
			writeProgress(prog, Progress{Phase: "writing", Done: 1_200_000_000, Total: img.Size})
			return errors.New("exit status 1")
		}, "stopped partway (1.2 GB of 3.0 GB)"},
		{"helper reported why", func(prog string) error {
			writeProgress(prog, Progress{Phase: "done", Error: "what's on the stick doesn't match", Finished: true})
			return errors.New("exit status 1")
		}, "doesn't match"},
		{"finished", func(prog string) error {
			writeProgress(prog, Progress{Phase: "done", Done: img.Size, Total: img.Size, Finished: true})
			return nil
		}, ""},
	}
	defer func(old func([]string) error) { elevate = old }(elevate)
	for _, c := range cases {
		elevate = func(args []string) error { return c.helper(progressArg(args)) }
		a := &App{}
		a.startJob("write", img.Size)
		a.write(img, Disk{ID: "/dev/sdz", Label: "Test stick"})
		if c.want == "" {
			if !a.job.OK || a.job.Error != "" {
				t.Errorf("%s: job %+v", c.name, a.job)
			}
		} else if a.job.OK || !strings.Contains(a.job.Error, c.want) {
			t.Errorf("%s: error %q, want it to say %q", c.name, a.job.Error, c.want)
		}
	}
}
