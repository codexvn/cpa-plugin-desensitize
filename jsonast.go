package main

import (
	"bytes"
	"fmt"
	"sort"

	"github.com/MoeForge/moego/json"
)

// jnode is a compact JSON syntax tree that keeps the original byte span of
// every value. Rewrites replace only changed string literals, so key order,
// number lexemes, whitespace and untouched strings stay byte-identical.
type jnode struct {
	kind    byte // 'o' object, 'a' array, 's' string, 'p' primitive
	start   int
	end     int
	str     string
	members []jmember
	items   []*jnode
}

type jmember struct {
	key   string
	value *jnode
}

type textEdit struct {
	start int
	end   int
	text  []byte
}

type bodyParser struct {
	raw []byte
	i   int
}

func parseBody(raw []byte) (*jnode, error) {
	if len(raw) == 0 || !json.Valid(raw) {
		return nil, fmt.Errorf("invalid JSON")
	}
	p := &bodyParser{raw: raw}
	p.skipSpace()
	n, err := p.value()
	if err != nil {
		return nil, err
	}
	p.skipSpace()
	if p.i != len(raw) {
		return nil, fmt.Errorf("invalid JSON")
	}
	return n, nil
}

func (p *bodyParser) skipSpace() {
	for p.i < len(p.raw) {
		switch p.raw[p.i] {
		case ' ', '\t', '\n', '\r':
			p.i++
		default:
			return
		}
	}
}

func (p *bodyParser) value() (*jnode, error) {
	p.skipSpace()
	if p.i >= len(p.raw) {
		return nil, fmt.Errorf("invalid JSON")
	}
	switch p.raw[p.i] {
	case '{':
		return p.object()
	case '[':
		return p.array()
	case '"':
		return p.stringValue()
	default:
		return p.primitive()
	}
}

func (p *bodyParser) stringValue() (*jnode, error) {
	start := p.i
	value, err := p.string()
	if err != nil {
		return nil, err
	}
	return &jnode{kind: 's', start: start, end: p.i, str: value}, nil
}

func (p *bodyParser) string() (string, error) {
	if p.i >= len(p.raw) || p.raw[p.i] != '"' {
		return "", fmt.Errorf("invalid JSON")
	}
	start := p.i
	p.i++
	for p.i < len(p.raw) {
		switch p.raw[p.i] {
		case 92:
			p.i += 2
		case '"':
			p.i++
			var value string
			if err := json.Unmarshal(p.raw[start:p.i], &value); err != nil {
				return "", fmt.Errorf("invalid JSON")
			}
			return value, nil
		default:
			p.i++
		}
	}
	return "", fmt.Errorf("invalid JSON")
}

func (p *bodyParser) object() (*jnode, error) {
	n := &jnode{kind: 'o', start: p.i}
	p.i++
	p.skipSpace()
	if p.i < len(p.raw) && p.raw[p.i] == '}' {
		p.i++
		n.end = p.i
		return n, nil
	}
	for {
		p.skipSpace()
		key, err := p.string()
		if err != nil {
			return nil, err
		}
		p.skipSpace()
		if p.i >= len(p.raw) || p.raw[p.i] != ':' {
			return nil, fmt.Errorf("invalid JSON")
		}
		p.i++
		value, err := p.value()
		if err != nil {
			return nil, err
		}
		n.members = append(n.members, jmember{key: key, value: value})
		p.skipSpace()
		if p.i >= len(p.raw) {
			return nil, fmt.Errorf("invalid JSON")
		}
		switch p.raw[p.i] {
		case ',':
			p.i++
		case '}':
			p.i++
			n.end = p.i
			return n, nil
		default:
			return nil, fmt.Errorf("invalid JSON")
		}
	}
}

func (p *bodyParser) array() (*jnode, error) {
	n := &jnode{kind: 'a', start: p.i}
	p.i++
	p.skipSpace()
	if p.i < len(p.raw) && p.raw[p.i] == ']' {
		p.i++
		n.end = p.i
		return n, nil
	}
	for {
		value, err := p.value()
		if err != nil {
			return nil, err
		}
		n.items = append(n.items, value)
		p.skipSpace()
		if p.i >= len(p.raw) {
			return nil, fmt.Errorf("invalid JSON")
		}
		switch p.raw[p.i] {
		case ',':
			p.i++
		case ']':
			p.i++
			n.end = p.i
			return n, nil
		default:
			return nil, fmt.Errorf("invalid JSON")
		}
	}
}

func (p *bodyParser) primitive() (*jnode, error) {
	start := p.i
	for p.i < len(p.raw) {
		switch p.raw[p.i] {
		case ',', '}', ']', ' ', '\t', '\n', '\r':
			if p.i == start {
				return nil, fmt.Errorf("invalid JSON")
			}
			return &jnode{kind: 'p', start: start, end: p.i}, nil
		}
		p.i++
	}
	if p.i == start {
		return nil, fmt.Errorf("invalid JSON")
	}
	return &jnode{kind: 'p', start: start, end: p.i}, nil
}

func (n *jnode) field(key string) *jnode {
	if n == nil || n.kind != 'o' {
		return nil
	}
	for _, m := range n.members {
		if m.key == key {
			return m.value
		}
	}
	return nil
}

func (n *jnode) fieldAny(keys ...string) *jnode {
	for _, key := range keys {
		if value := n.field(key); value != nil {
			return value
		}
	}
	return nil
}

func (n *jnode) stringField(key string) (string, bool) {
	value := n.field(key)
	if value == nil || value.kind != 's' {
		return "", false
	}
	return value.str, true
}

func applyTextEdits(raw []byte, edits []textEdit) []byte {
	if len(edits) == 0 {
		return raw
	}
	sort.Slice(edits, func(i, j int) bool { return edits[i].start < edits[j].start })
	var out bytes.Buffer
	last := 0
	for _, e := range edits {
		if e.start < last || e.start >= e.end || e.end > len(raw) {
			continue
		}
		out.Write(raw[last:e.start])
		out.Write(e.text)
		last = e.end
	}
	out.Write(raw[last:])
	return out.Bytes()
}
