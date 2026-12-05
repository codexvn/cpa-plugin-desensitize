package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/MoeForge/moego/json"
)

type store struct {
	mu      sync.RWMutex
	path    string
	entries []entry
}
type stateFile struct {
	Version int     `json:"version"`
	Entries []entry `json:"entries"`
}

func openStore(path string) (*store, error) {
	s := &store{path: path}
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read entries: %w", err)
	}
	entries, err := decodeState(raw)
	if err != nil {
		return nil, err
	}
	s.entries = entries
	return s, nil
}

func decodeState(raw []byte) ([]entry, error) {
	var state stateFile
	if err := json.Unmarshal(raw, &state); err != nil || state.Version != 1 {
		return nil, errors.New("invalid entries file")
	}
	aliases := map[string]bool{}
	hashes := map[string]bool{}
	for _, e := range state.Entries {
		key := strings.ToLower(e.Alias)
		if strings.TrimSpace(e.Alias) == "" || e.Length <= 0 || len(e.SHA256) != 64 || aliases[key] || hashes[e.SHA256] {
			return nil, errors.New("invalid entries file")
		}
		for _, c := range e.SHA256 {
			if !strings.ContainsRune("0123456789abcdef", c) {
				return nil, errors.New("invalid entries file")
			}
		}
		aliases[key] = true
		hashes[e.SHA256] = true
	}
	return state.Entries, nil
}

func (s *store) snapshot() []entry {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]entry(nil), s.entries...)
}

func (s *store) saveLocked(entries []entry) error {
	raw, err := json.Marshal(stateFile{Version: 1, Entries: entries})
	if err != nil {
		return errors.New("encode entries")
	}
	if err = os.MkdirAll(filepath.Dir(s.path), 0700); err != nil {
		return fmt.Errorf("create entries directory: %w", err)
	}
	f, err := os.CreateTemp(filepath.Dir(s.path), ".entries-*")
	if err != nil {
		return fmt.Errorf("create entries file: %w", err)
	}
	name := f.Name()
	defer os.Remove(name)
	if err = f.Chmod(0600); err == nil {
		_, err = f.Write(raw)
	}
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err == nil {
		err = closeErr
	}
	if err != nil {
		return fmt.Errorf("write entries: %w", err)
	}
	if err = os.Rename(name, s.path); err != nil {
		return fmt.Errorf("replace entries: %w", err)
	}
	s.entries = append([]entry(nil), entries...)
	return nil
}

type inputEntry struct {
	Alias string `json:"alias"`
	Value string `json:"value"`
}
type entryResult struct {
	Alias  string `json:"alias"`
	Status string `json:"status"`
	SHA256 string `json:"sha256"`
	Length int    `json:"length"`
}

func (s *store) add(inputs []inputEntry, commit bool) ([]entryResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entries := append([]entry(nil), s.entries...)
	results := make([]entryResult, 0, len(inputs))
	for _, in := range inputs {
		alias := strings.TrimSpace(in.Alias)
		result := entryResult{Alias: alias, Status: "ok"}
		if alias == "" || in.Value == "" {
			result.Status = "invalid"
		} else {
			n, digest, rolling := fingerprint(in.Value)
			result.SHA256 = digest
			result.Length = n
			for _, e := range entries {
				if strings.EqualFold(e.Alias, alias) {
					if e.SHA256 == digest {
						result.Status = "duplicate"
					} else {
						result.Status = "alias_conflict"
					}
					break
				}
				if e.SHA256 == digest {
					result.Status = "duplicate"
					break
				}
			}
			if result.Status == "ok" {
				entries = append(entries, entry{alias, true, n, digest, rolling})
			}
		}
		results = append(results, result)
	}
	if commit && len(entries) != len(s.entries) {
		if err := s.saveLocked(entries); err != nil {
			return nil, err
		}
	}
	return results, nil
}

func (s *store) change(alias string, enabled *bool, remove bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	entries := append([]entry(nil), s.entries...)
	for i, e := range entries {
		if e.Alias == alias {
			if remove {
				entries = append(entries[:i], entries[i+1:]...)
			} else if enabled != nil {
				entries[i].Enabled = *enabled
			}
			return s.saveLocked(entries)
		}
	}
	return errors.New("entry not found")
}
