package main

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestStoreRestartAndNoPlaintext(t *testing.T) {
	file := filepath.Join(t.TempDir(), "entries.json")
	s, err := openStore(file)
	if err != nil {
		t.Fatal(err)
	}
	result, err := s.add([]inputEntry{{"A", "sample-secret"}, {"a", "different"}, {"B", "sample-secret"}}, true)
	if err != nil {
		t.Fatal(err)
	}
	if result[1].Status != "alias_conflict" || result[2].Status != "duplicate" {
		t.Fatalf("unexpected result %+v", result)
	}
	raw, err := os.ReadFile(file)
	if err != nil || strings.Contains(string(raw), "sample-secret") {
		t.Fatal("entry leaked to disk")
	}
	reloaded, err := openStore(file)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := maskText("sample-secret", reloaded.snapshot())
	if got != "[REDACTED:A]" {
		t.Fatalf("reload mismatch %q", got)
	}
	no := false
	if err = reloaded.change("A", &no, false); err != nil {
		t.Fatal(err)
	}
	again, err := openStore(file)
	if err != nil || again.snapshot()[0].Enabled {
		t.Fatalf("status not persisted: %v", err)
	}
}

func TestConcurrentAddAndRead(t *testing.T) {
	s, _ := openStore(filepath.Join(t.TempDir(), "entries.json"))
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 10; j++ {
				_, _ = s.add([]inputEntry{{"same", "value"}}, true)
				_ = s.snapshot()
			}
		}()
	}
	wg.Wait()
	if len(s.snapshot()) != 1 {
		t.Fatal("duplicate insertion")
	}
}
