//go:build loadtest

package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"go-museion/internal/platform/db/dbtest"
)

const (
	loadClients = 20
	loadBookMB  = 40
	loadCovers  = 5 // of the books have the largest cover allowed; the others a small one
	// maxLoadMB is what the server may take at its peak. A cover of 40 megapixels takes 160 MB
	// to decode, and the garbage collector lets the heap grow to more than twice what is in
	// use. Two covers at once, or uploads kept in memory, would be over it.
	maxLoadMB = 700
)

// Many clients at once must not make the server use more memory than a small host has.
// Every upload ends well in the end, as the clients that are refused try again.
func TestLoadParallelUploads(t *testing.T) {
	dbtest.SQLiteOnly(t, "the memory of the server does not depend on the database")
	options := dbtest.Migrated(t)
	port := freePort(t)
	cmd := serverCommand(t, "DB_DRIVER=sqlite", "DB_NAME="+options.Name, "PORT="+port, "SETUP_TOKEN="+testSetupToken, "MIN_FREE_DISK_MB=0")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	url := "http://127.0.0.1:" + port
	waitUntilHealthy(t, url)
	token := loadLogin(t, url)

	covers := [2][]byte{pngImage(t, 8000, 5000), pngImage(t, 10, 10)}
	var refused atomic.Int64
	var clients sync.WaitGroup
	for i := range loadClients {
		clients.Go(func() {
			padding := make([]byte, loadBookMB<<20)
			_, _ = rand.NewChaCha8([32]byte{byte(i)}).Read(padding)
			book := zipFile(t, testFile{"1.png", covers[min(i/loadCovers, 1)]}, testFile{"padding.bin", padding})
			refused.Add(uploadUntilAdded(t, cmd, url, token, book))
		})
	}
	clients.Wait()
	for id := 1; id <= loadClients; id++ {
		waitForCover(t, url, token, id)
	}

	if refused.Load() == 0 {
		t.Error("no upload was refused, so the limit was not tested")
	}
	peak := peakMemoryMB(t, cmd.Process.Pid)
	t.Logf("peak memory %d MB, %d uploads refused", peak, refused.Load())
	if peak > maxLoadMB {
		t.Errorf("the server took %d MB, want at most %d", peak, maxLoadMB)
	}
	if n := countFiles(t, filepath.Join(cmd.Dir, "data", "books")); n != loadClients {
		t.Errorf("%d books stored, want %d", n, loadClients)
	}
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		t.Errorf("server: %v, want a clean exit", err)
	}
}

// uploadUntilAdded uploads book to the server of cmd until it is not refused any more, and
// returns how often it was.
func uploadUntilAdded(t *testing.T, cmd *exec.Cmd, url, token string, book []byte) (refused int64) {
	t.Helper()
	for t.Context().Err() == nil && cmd.ProcessState == nil {
		status, err := loadUpload(t, url, token, book)
		switch {
		case err != nil || status == http.StatusServiceUnavailable: // refused, maybe while it still sends
			refused++
			time.Sleep(100 * time.Millisecond)
		case status == http.StatusCreated:
			return refused
		default:
			t.Errorf("upload = %d", status)
			return refused
		}
	}
	return refused
}

func waitForCover(t *testing.T, url, token string, id int) {
	t.Helper()
	for deadline := time.Now().Add(time.Minute); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, url+"/library/books/"+strconv.Itoa(id)+"/cover", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		if res.StatusCode == http.StatusOK {
			return
		}
	}
	t.Fatalf("book %d has no cover", id)
}

func freePort(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	return strconv.Itoa(l.Addr().(*net.TCPAddr).Port)
}

func waitUntilHealthy(t *testing.T, url string) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if res, err := http.Get(url + "/health"); err == nil {
			_ = res.Body.Close()
			return
		}
	}
	t.Fatal("the server did not start")
}

// loadLogin registers the first account and returns its token.
func loadLogin(t *testing.T, url string) string {
	t.Helper()
	post := func(path, body string) []byte {
		res, err := http.Post(url+path, "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = res.Body.Close() }()
		answer, err := io.ReadAll(res.Body)
		if err != nil || res.StatusCode >= 300 {
			t.Fatalf("%s = %d %s, %v", path, res.StatusCode, answer, err)
		}
		return answer
	}
	post("/auth/register", `{"username":"owner","email":"owner@example.com","password":"`+testPassword+`","setup_token":"`+testSetupToken+`"}`)
	var session struct{ Token string }
	if err := json.Unmarshal(post("/auth/login", `{"username":"owner","password":"`+testPassword+`"}`), &session); err != nil {
		t.Fatal(err)
	}
	return session.Token
}

func loadUpload(t *testing.T, url, token string, book []byte) (status int, err error) {
	form := uploadRequest(t, "", testFile{"book.cbz", book})
	body, err := io.ReadAll(form.Body)
	if err != nil {
		return 0, err
	}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, url+"/library/books/upload", bytes.NewReader(body))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", form.Header.Get("Content-Type"))
	req.Header.Set("Authorization", "Bearer "+token)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, err
	}
	return res.StatusCode, res.Body.Close()
}

// peakMemoryMB returns the most memory that a process has had at once.
func peakMemoryMB(t *testing.T, pid int) int {
	t.Helper()
	f, err := os.Open(fmt.Sprintf("/proc/%d/status", pid))
	if err != nil {
		t.Skip("only Linux tells the peak memory of a process: ", err)
	}
	defer func() { _ = f.Close() }()
	for lines := bufio.NewScanner(f); lines.Scan(); {
		if v, ok := strings.CutPrefix(lines.Text(), "VmHWM:"); ok {
			kb, err := strconv.Atoi(strings.TrimSuffix(strings.TrimSpace(v), " kB"))
			if err != nil {
				t.Fatal(err)
			}
			return kb >> 10
		}
	}
	t.Fatal("no peak memory")
	return 0
}
