package main

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/MoeForge/moego/json"
)

func TestBackupRestoreAndFailure(t *testing.T) {
	var saved []byte
	fail := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if fail {
			w.WriteHeader(500)
			return
		}
		user, pass, ok := r.BasicAuth()
		if !ok || user != "demo" || pass != "demo" {
			w.WriteHeader(401)
			return
		}
		switch r.Method {
		case "PROPFIND":
			w.WriteHeader(207)
		case "MKCOL":
			w.WriteHeader(201)
		case "PUT":
			saved, _ = io.ReadAll(r.Body)
			w.WriteHeader(201)
		case "GET":
			_, _ = w.Write(saved)
		default:
			w.WriteHeader(405)
		}
	}))
	defer server.Close()
	s, _ := openStore(filepath.Join(t.TempDir(), "entries.json"))
	a := &app{state: s, dav: davConfig{URL: server.URL, User: "demo", Password: "demo", Directory: "backup"}}
	_, _ = s.add([]inputEntry{{"A", "secret-example"}}, true)
	if err := a.davTest(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := a.backup(context.Background()); err != nil {
		t.Fatal(err)
	}
	_, _ = s.add([]inputEntry{{"B", "second-value"}}, true)
	if err := a.restore(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(s.snapshot()) != 1 {
		t.Fatal("restore did not replace")
	}
	fail = true
	if err := a.restore(context.Background()); err == nil || len(s.snapshot()) != 1 {
		t.Fatal("failed restore changed data")
	}
	a.dav.AutoBackup = true
	body, _ := json.Marshal(actionRequest{Action: "add", Entries: []inputEntry{{"C", "third-value"}}})
	response := a.manage(managementRequest{Body: body})
	var result struct {
		BackupFailed bool `json:"backup_failed"`
	}
	if err := json.Unmarshal(response.Body, &result); err != nil || response.StatusCode != 200 || !result.BackupFailed || len(s.snapshot()) != 2 {
		t.Fatal("automatic backup failure was not reported after local save")
	}
}

func TestWebDAVTimeoutReleasesManagementLock(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusMultiStatus)
		w.(http.Flusher).Flush()
		close(started)
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	defer server.Close()
	defer close(release)
	s, err := openStore(filepath.Join(t.TempDir(), "entries.json"))
	if err != nil {
		t.Fatal(err)
	}
	a := &app{state: s, dav: davConfig{URL: server.URL}}
	body, _ := json.Marshal(actionRequest{Action: "dav_test"})
	done := make(chan managementResponse, 1)
	go func() { done <- a.manage(managementRequest{Body: body}) }()
	<-started
	listBody, _ := json.Marshal(actionRequest{Action: "list"})
	listDone := make(chan managementResponse, 1)
	go func() { listDone <- a.manage(managementRequest{Body: listBody}) }()
	select {
	case response := <-done:
		if response.StatusCode == http.StatusOK {
			t.Fatal("hanging WebDAV response reported success")
		}
	case <-time.After(20 * time.Second):
		t.Fatal("WebDAV call did not time out")
	}
	select {
	case response := <-listDone:
		if response.StatusCode != 200 {
			t.Fatalf("list status %d", response.StatusCode)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("management lock remained held")
	}
}

func TestWebDAVRestoreTimeoutPreservesEntries(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer server.Close()
	s, err := openStore(filepath.Join(t.TempDir(), "entries.json"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.add([]inputEntry{{"A", "test-value"}}, true); err != nil {
		t.Fatal(err)
	}
	a := &app{state: s, dav: davConfig{URL: server.URL}}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if err := a.restore(ctx); err == nil || len(s.snapshot()) != 1 {
		t.Fatal("timed-out restore changed local entries")
	}
}

func TestWebDAVBodyReadFailureIsNotMasked(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusMultiStatus)
		_, _ = w.Write([]byte("partial"))
		w.(http.Flusher).Flush()
		panic(http.ErrAbortHandler)
	}))
	defer server.Close()
	s, err := openStore(filepath.Join(t.TempDir(), "entries.json"))
	if err != nil {
		t.Fatal(err)
	}
	a := &app{state: s, dav: davConfig{URL: server.URL}}
	if err := a.davTest(context.Background()); err == nil {
		t.Fatal("successful status masked WebDAV response body read failure")
	}
}

func TestWebDAVConnectTimeoutUsesCallerDeadline(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			_ = conn.Close()
		}
	}()
	s, err := openStore(filepath.Join(t.TempDir(), "entries.json"))
	if err != nil {
		t.Fatal(err)
	}
	a := &app{state: s, dav: davConfig{URL: "http://" + listener.Addr().String()}}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	started := time.Now()
	if err := a.davTest(ctx); err == nil {
		t.Fatal("hanging WebDAV connection reported success")
	}
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Fatalf("connection hang did not follow caller deadline: %s", elapsed)
	}
}
