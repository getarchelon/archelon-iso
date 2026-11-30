// Archelon USB Maker: puts the Archelon USB image on a stick, from Windows, macOS or Linux.
//
// It runs a small web page on this computer only (127.0.0.1, behind a random token) and
// opens it in the browser. From there: get the image (the newest release from GitHub, or
// a file already downloaded), check it against SHA256SUMS, pick a USB stick, write it,
// and read it back to confirm.
//
// Writing to a disk needs administrator rights, so only that step runs elevated: the app
// starts itself again as a helper (pkexec on Linux, the macOS password dialog, the
// Windows UAC prompt) which writes and reports progress through a small file.
package main

import (
	"crypto/rand"
	"encoding/hex"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"runtime"
)

const (
	repo    = "getarchelon/archelon-iso"
	appName = "Archelon USB Maker"
)

var version = "dev"

func main() {
	if len(os.Args) > 1 && os.Args[1] == "--helper" {
		os.Exit(helperMain(os.Args[2:]))
	}
	noBrowser := flag.Bool("no-browser", false, "don't open the browser; just print the address")
	port := flag.Int("port", 0, "port to listen on (default: any free port)")
	showVersion := flag.Bool("version", false, "print the version")
	flag.Parse()
	if *showVersion {
		fmt.Println(appName, version)
		return
	}

	tok := make([]byte, 16)
	if _, err := rand.Read(tok); err != nil {
		fatal(err)
	}
	token := hex.EncodeToString(tok)

	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", *port))
	if err != nil {
		fatal(err)
	}
	url := fmt.Sprintf("http://%s/%s/", ln.Addr(), token)

	app := newApp()
	srv := &http.Server{Handler: app.routes(token)}

	fmt.Printf("%s %s\n\nOpen this in your browser if it didn't open by itself:\n  %s\n\n"+
		"Keep this window open while the stick is being made. Close it when you're done.\n",
		appName, version, url)
	if !*noBrowser {
		openBrowser(url)
	}
	if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
		fatal(err)
	}
}

func openBrowser(url string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	case "darwin":
		cmd = exec.Command("open", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	_ = cmd.Start()
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, appName+":", err)
	if runtime.GOOS == "windows" {
		fmt.Fprintln(os.Stderr, "\nPress Enter to close.")
		fmt.Scanln()
	}
	os.Exit(1)
}
