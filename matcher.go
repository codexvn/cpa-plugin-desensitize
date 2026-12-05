package main

import (
	"crypto/sha256"
	"encoding/hex"
	"sort"
	"strings"
	"unicode/utf8"
)

const rollingBase uint64 = 257

type entry struct {
	Alias   string `json:"alias"`
	Enabled bool   `json:"enabled"`
	Length  int    `json:"length"`
	SHA256  string `json:"sha256"`
	Rolling uint64 `json:"rolling"`
}

func fingerprint(value string) (int, string, uint64) {
	b := []byte(value)
	h := sha256.Sum256(b)
	var r uint64
	for _, c := range b {
		r = r*rollingBase + uint64(c) + 1
	}
	return len(b), hex.EncodeToString(h[:]), r
}

type match struct {
	start, end int
	alias      string
}

func findMatches(text string, entries []entry) []match {
	b := []byte(text)
	index := make(map[int]map[uint64][]entry)
	for _, e := range entries {
		if !e.Enabled || e.Length <= 0 || e.Length > len(b) {
			continue
		}
		if index[e.Length] == nil {
			index[e.Length] = make(map[uint64][]entry)
		}
		index[e.Length][e.Rolling] = append(index[e.Length][e.Rolling], e)
	}
	var matches []match
	for length, byHash := range index {
		var power uint64 = 1
		for i := 1; i < length; i++ {
			power *= rollingBase
		}
		var rolling uint64
		for _, c := range b[:length] {
			rolling = rolling*rollingBase + uint64(c) + 1
		}
		for i := 0; ; i++ {
			if possible := byHash[rolling]; len(possible) > 0 && (i == 0 || utf8.RuneStart(b[i])) && (i+length == len(b) || utf8.RuneStart(b[i+length])) {
				hash := sha256.Sum256(b[i : i+length])
				digest := hex.EncodeToString(hash[:])
				for _, e := range possible {
					if digest == e.SHA256 {
						matches = append(matches, match{i, i + length, e.Alias})
					}
				}
			}
			if i+length == len(b) {
				break
			}
			rolling = (rolling-(uint64(b[i])+1)*power)*rollingBase + uint64(b[i+length]) + 1
		}
	}
	sort.Slice(matches, func(i, j int) bool {
		if matches[i].start != matches[j].start {
			return matches[i].start < matches[j].start
		}
		if matches[i].end != matches[j].end {
			return matches[i].end > matches[j].end
		}
		return matches[i].alias < matches[j].alias
	})
	result := matches[:0]
	end := 0
	for _, m := range matches {
		if m.start >= end {
			result = append(result, m)
			end = m.end
		}
	}
	return result
}

func maskText(text string, entries []entry) (string, int) {
	matches := findMatches(text, entries)
	if len(matches) == 0 {
		return text, 0
	}
	return applyMatches(text, matches), len(matches)
}

func applyMatches(text string, matches []match) string {
	var out strings.Builder
	start := 0
	for _, m := range matches {
		out.WriteString(text[start:m.start])
		out.WriteString("[REDACTED:")
		out.WriteString(m.alias)
		out.WriteByte(']')
		start = m.end
	}
	out.WriteString(text[start:])
	return out.String()
}
