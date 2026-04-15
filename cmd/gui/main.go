package main

import (
	"flag"
	"fmt"
	"github.com/beratkara/kara-load-tester/internal/db"
	"github.com/beratkara/kara-load-tester/internal/server"
	"github.com/beratkara/kara-load-tester/internal/webembed"
	"io/fs"
	"log"
	"net"
	"os"
	"os/exec"
	"runtime"
	"time"
)

const heartbeatTimeout = 15 * time.Second

func main() {
	port := flag.Int("port", 8080, "Port for the web UI")
	dbPath := flag.String("db", "kara-load-tester.db", "SQLite history database path")
	flag.Parse()

	subFS, err := fs.Sub(webembed.FS, "web")
	if err != nil {
		log.Fatalf("error: cannot sub webFS: %v", err)
	}

	var database *db.DB
	if d, err := db.Open(*dbPath); err == nil {
		database = d
		defer database.Close()
	}

	actualPort := findPort(*port)
	addr := fmt.Sprintf(":%d", actualPort)
	url := fmt.Sprintf("http://localhost%s", addr)

	go func() {
		time.Sleep(400 * time.Millisecond)
		openBrowser(url)
	}()

	srv := server.New(subFS, database)
	srv.EnableHeartbeat(heartbeatTimeout, func() { os.Exit(0) })
	log.Fatal(srv.Start(addr))
}

func findPort(preferred int) int {
	for p := preferred; p < preferred+20; p++ {
		ln, err := net.Listen("tcp", fmt.Sprintf(":%d", p))
		if err == nil {
			ln.Close()
			return p
		}
	}
	ln, err := net.Listen("tcp", ":0")
	if err != nil {
		return preferred
	}
	p := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	return p
}

func openBrowser(url string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	case "darwin":
		cmd = exec.Command("open", url)
	default:
		for _, browser := range []string{"xdg-open", "sensible-browser", "x-www-browser", "firefox", "chromium", "chromium-browser", "google-chrome"} {
			if path, err := exec.LookPath(browser); err == nil {
				cmd = exec.Command(path, url)
				cmd.Env = os.Environ()
				if err := cmd.Start(); err == nil {
					return
				}
			}
		}
		return
	}
	cmd.Env = os.Environ()
	_ = cmd.Start()
}
