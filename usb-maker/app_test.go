package main

import (
	"encoding/json"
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
