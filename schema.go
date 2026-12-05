package main

import (
	"strings"

	"github.com/MoeForge/moego/json"
)

// rewriteJSON parses the request body, applies a format-aware scan for the
// client protocols CPA forwards, and returns the original bytes with only
// changed string literals replaced. Unknown shapes fall back to scanning every
// string value, except fields that are opaque by name.
func rewriteJSON(raw []byte, entries []entry) ([]byte, int, error) {
	root, err := parseBody(raw)
	if err != nil {
		return nil, 0, err
	}
	s := &bodyScanner{entries: entries}
	switch detectBodyFormat(root) {
	case "chat":
		s.chat(root)
	case "responses":
		s.responses(root)
	case "gemini":
		s.gemini(root)
	default:
		s.generic(root, "", false)
	}
	if s.hits == 0 {
		return raw, 0, nil
	}
	return applyTextEdits(raw, s.edits), s.hits, nil
}

func detectBodyFormat(root *jnode) string {
	if root == nil || root.kind != 'o' {
		return ""
	}
	if root.field("contents") != nil {
		return "gemini"
	}
	if root.field("messages") != nil {
		return "chat"
	}
	if root.field("input") != nil {
		return "responses"
	}
	if root.field("prompt") != nil {
		return "completions"
	}
	return ""
}

type bodyScanner struct {
	entries []entry
	edits   []textEdit
	hits    int
}

func (s *bodyScanner) addString(n *jnode, value string) {
	if n == nil || n.kind != 's' || value == n.str {
		return
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return
	}
	s.edits = append(s.edits, textEdit{start: n.start, end: n.end, text: encoded})
}

func (s *bodyScanner) text(n *jnode) {
	if n == nil || n.kind != 's' {
		return
	}
	value, hits := scanTextValue(n.str, s.entries)
	if hits == 0 {
		return
	}
	s.addString(n, value)
	s.hits += hits
}

func (s *bodyScanner) jsonText(n *jnode) {
	if n == nil {
		return
	}
	if n.kind != 's' {
		s.generic(n, "", false)
		return
	}
	value, hits := scanJSONText(n.str, s.entries)
	if hits == 0 {
		return
	}
	s.addString(n, value)
	s.hits += hits
}

// scanTextValue treats a value that looks like a JSON object/array as an
// embedded JSON document; everything else is ordinary text.
func scanTextValue(value string, entries []entry) (string, int) {
	trimmed := strings.TrimSpace(value)
	if strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[") {
		if nested, hits, err := rewriteJSON([]byte(value), entries); err == nil {
			if m := findMatches(value, entries); len(m) == 1 && m[0].start == 0 && m[0].end == len(value) {
				return "[REDACTED:" + m[0].alias + "]", 1
			}
			return string(nested), hits
		}
	}
	return maskText(value, entries)
}

// scanJSONText is used for tool-call arguments, which are JSON documents
// carried inside a JSON string. If parsing fails the value is treated as text.
func scanJSONText(value string, entries []entry) (string, int) {
	if nested, hits, err := rewriteJSON([]byte(value), entries); err == nil {
		return string(nested), hits
	}
	return maskText(value, entries)
}

// generic scans every string in the tree while skipping media payloads and
// opaque named fields. It is used for unknown request shapes and for embedded
// JSON documents inside text fields.
func (s *bodyScanner) generic(n *jnode, parentKey string, media bool) {
	if n == nil {
		return
	}
	switch n.kind {
	case 's':
		lower := strings.ToLower(n.str)
		if strings.HasPrefix(lower, "data:image/") || strings.HasPrefix(lower, "data:audio/") {
			return
		}
		s.text(n)
	case 'a':
		for _, item := range n.items {
			s.generic(item, parentKey, media)
		}
	case 'o':
		if objectMedia(n) {
			media = true
		}
		for _, m := range n.members {
			key := strings.ToLower(m.key)
			switch key {
			case "b64_json", "signature", "thoughtsignature", "thought_signature", "encrypted_content", "encryptedcontent":
				continue
			}
			if key == "data" && (media || parentKey == "inline_data" || parentKey == "inlinedata" || parentKey == "input_audio") {
				continue
			}
			if key == "inline_data" || key == "inlinedata" || key == "file_data" || key == "filedata" {
				continue
			}
			if key == "image_url" && mediaValue(m.value) {
				continue
			}
			if m.value.kind == 'o' {
				s.generic(m.value, key, false)
			} else {
				s.generic(m.value, key, media)
			}
		}
	}
}

func objectMedia(n *jnode) bool {
	for _, m := range n.members {
		if m.value.kind != 's' {
			continue
		}
		value := strings.ToLower(m.value.str)
		switch strings.ToLower(m.key) {
		case "type":
			switch value {
			case "base64", "input_audio", "image", "audio":
				return true
			}
		case "mime_type", "mimetype", "media_type":
			if strings.HasPrefix(value, "image/") || strings.HasPrefix(value, "audio/") {
				return true
			}
		}
	}
	return false
}

func mediaValue(n *jnode) bool {
	if n == nil {
		return false
	}
	if n.kind == 's' {
		value := strings.ToLower(n.str)
		return strings.HasPrefix(value, "data:image/") || strings.HasPrefix(value, "data:audio/")
	}
	if n.kind == 'o' {
		return mediaValue(n.field("url"))
	}
	return false
}

var chatStructuralKeys = map[string]bool{
	"model": true, "stream": true, "stream_options": true, "temperature": true,
	"top_p": true, "n": true, "stop": true, "max_tokens": true,
	"max_completion_tokens": true, "presence_penalty": true, "frequency_penalty": true,
	"logit_bias": true, "logprobs": true, "top_logprobs": true, "seed": true,
	"response_format": true, "tool_choice": true, "parallel_tool_calls": true,
	"service_tier": true, "store": true, "modalities": true, "audio": true,
	"prediction": true, "reasoning": true, "reasoning_effort": true, "thinking": true,
	"anthropic_version": true, "betas": true, "extra_body": true, "cache_control": true,
	"safety_identifier": true, "prompt_cache_key": true, "previous_response_id": true,
	"conversation": true, "include": true, "max_output_tokens": true, "text": true,
	"truncation": true, "background": true, "max_tool_calls": true,
}

func (s *bodyScanner) chat(root *jnode) {
	for _, m := range root.members {
		switch m.key {
		case "system":
			s.systemValue(m.value)
		case "messages":
			if m.value.kind == 'a' {
				for _, message := range m.value.items {
					s.chatMessage(message)
				}
			}
		case "prompt":
			s.promptValue(m.value)
		case "tools", "functions":
			s.toolDescriptions(m.value)
		case "metadata":
			s.generic(m.value, m.key, false)
		case "user":
			s.text(m.value)
		default:
			if !chatStructuralKeys[m.key] {
				s.generic(m.value, m.key, false)
			}
		}
	}
}

func (s *bodyScanner) chatMessage(n *jnode) {
	if n == nil || n.kind != 'o' {
		return
	}
	for _, m := range n.members {
		switch m.key {
		case "role", "name", "tool_call_id", "id":
			continue
		case "content":
			s.contentValue(m.value)
		case "tool_calls":
			s.toolCalls(m.value)
		case "function_call":
			if m.value.kind == 'o' {
				s.jsonText(m.value.field("arguments"))
			}
		case "refusal", "reasoning_content":
			s.text(m.value)
		case "reasoning":
			if m.value.kind == 's' {
				s.text(m.value)
			} else {
				s.generic(m.value, m.key, false)
			}
		default:
			s.generic(m.value, m.key, false)
		}
	}
}

func (s *bodyScanner) contentValue(n *jnode) {
	if n == nil {
		return
	}
	switch n.kind {
	case 's':
		s.text(n)
	case 'a':
		for _, item := range n.items {
			s.contentBlock(item)
		}
	}
}

func (s *bodyScanner) contentBlock(n *jnode) {
	if n == nil {
		return
	}
	if n.kind == 's' {
		s.text(n)
		return
	}
	if n.kind != 'o' {
		return
	}
	kind, _ := n.stringField("type")
	switch strings.ToLower(kind) {
	case "text", "input_text", "output_text":
		s.text(n.field("text"))
	case "image", "image_url", "input_image", "input_audio", "audio", "file", "document":
		return
	case "tool_use":
		s.generic(n.field("input"), "input", false)
	case "tool_result":
		s.contentValue(n.field("content"))
	case "thinking", "redacted_thinking":
		return
	default:
		if text := n.field("text"); text != nil {
			s.text(text)
			return
		}
		s.generic(n, "", false)
	}
}

func (s *bodyScanner) systemValue(n *jnode) {
	if n == nil {
		return
	}
	switch n.kind {
	case 's':
		s.text(n)
	case 'a':
		for _, block := range n.items {
			if block.kind == 's' {
				s.text(block)
			} else if block.kind == 'o' {
				s.text(block.field("text"))
			}
		}
	case 'o':
		s.text(n.field("text"))
	}
}

func (s *bodyScanner) promptValue(n *jnode) {
	if n == nil {
		return
	}
	switch n.kind {
	case 's':
		s.text(n)
	case 'a':
		for _, item := range n.items {
			if item.kind == 's' {
				s.text(item)
			} else {
				s.promptValue(item)
			}
		}
	}
}

func (s *bodyScanner) toolCalls(n *jnode) {
	if n == nil || n.kind != 'a' {
		return
	}
	for _, call := range n.items {
		if call.kind != 'o' {
			continue
		}
		if fn := call.field("function"); fn != nil && fn.kind == 'o' {
			s.jsonText(fn.field("arguments"))
			continue
		}
		s.jsonText(call.field("arguments"))
	}
}

// toolDescriptions rewrites natural-language descriptions only. Names, JSON
// schemas and other protocol structure must reach the provider byte for byte.
func (s *bodyScanner) toolDescriptions(n *jnode) {
	if n == nil || n.kind != 'a' {
		return
	}
	for _, tool := range n.items {
		if tool.kind != 'o' {
			continue
		}
		if fn := tool.field("function"); fn != nil && fn.kind == 'o' {
			s.text(fn.field("description"))
			continue
		}
		if tool.field("input_schema") != nil || tool.field("inputSchema") != nil {
			s.text(tool.field("description"))
			continue
		}
		if decls := tool.fieldAny("functionDeclarations", "function_declarations"); decls != nil && decls.kind == 'a' {
			for _, decl := range decls.items {
				if decl.kind == 'o' {
					s.text(decl.field("description"))
				}
			}
			continue
		}
		s.text(tool.field("description"))
	}
}

var responsesStructuralKeys = map[string]bool{
	"model": true, "stream": true, "store": true, "include": true,
	"max_output_tokens": true, "temperature": true, "top_p": true,
	"reasoning": true, "text": true, "truncation": true, "tool_choice": true,
	"parallel_tool_calls": true, "background": true, "service_tier": true,
	"safety_identifier": true, "prompt_cache_key": true, "previous_response_id": true,
	"conversation": true, "max_tool_calls": true, "top_logprobs": true,
	"presence_penalty": true, "frequency_penalty": true, "logprobs": true,
	"modalities": true,
}

func (s *bodyScanner) responses(root *jnode) {
	for _, m := range root.members {
		switch m.key {
		case "instructions":
			s.text(m.value)
		case "input":
			s.responsesInput(m.value)
		case "tools":
			s.toolDescriptions(m.value)
		case "metadata":
			s.generic(m.value, m.key, false)
		case "user":
			s.text(m.value)
		default:
			if !responsesStructuralKeys[m.key] {
				s.generic(m.value, m.key, false)
			}
		}
	}
}

func (s *bodyScanner) responsesInput(n *jnode) {
	if n == nil {
		return
	}
	switch n.kind {
	case 's':
		s.text(n)
	case 'a':
		for _, item := range n.items {
			s.responsesItem(item)
		}
	}
}

func (s *bodyScanner) responsesItem(n *jnode) {
	if n == nil {
		return
	}
	if n.kind == 's' {
		s.text(n)
		return
	}
	if n.kind != 'o' {
		return
	}
	kind, _ := n.stringField("type")
	switch kind {
	case "message":
		s.contentValue(n.field("content"))
	case "function_call":
		s.jsonText(n.field("arguments"))
	case "function_call_output":
		s.outputValue(n.field("output"))
	case "custom_tool_call":
		s.text(n.field("input"))
	case "custom_tool_call_output":
		s.text(n.field("output"))
	case "reasoning", "item_reference":
		return
	case "":
		switch {
		case n.field("content") != nil:
			s.contentValue(n.field("content"))
		case n.field("output") != nil:
			s.outputValue(n.field("output"))
		case n.field("arguments") != nil:
			s.jsonText(n.field("arguments"))
		default:
			s.generic(n, "", false)
		}
	default:
		s.generic(n, "", false)
	}
}

func (s *bodyScanner) outputValue(n *jnode) {
	if n == nil {
		return
	}
	switch n.kind {
	case 's':
		s.text(n)
	case 'a':
		for _, block := range n.items {
			if block.kind == 's' {
				s.text(block)
				continue
			}
			if block.kind != 'o' {
				continue
			}
			kind, _ := block.stringField("type")
			switch strings.ToLower(kind) {
			case "input_text", "output_text", "text":
				s.text(block.field("text"))
			case "input_image", "input_file":
			default:
				if text := block.field("text"); text != nil {
					s.text(text)
				} else {
					s.generic(block, "", false)
				}
			}
		}
	}
}

var geminiStructuralKeys = map[string]bool{
	"generationconfig": true, "generation_config": true, "safetysettings": true,
	"safety_settings": true, "toolconfig": true, "tool_config": true, "model": true,
	"cachedcontent": true, "cached_content": true, "labels": true, "store": true,
	"stream": true,
}

func (s *bodyScanner) gemini(root *jnode) {
	for _, m := range root.members {
		switch m.key {
		case "systemInstruction", "system_instruction":
			if m.value.kind == 'o' {
				s.geminiParts(m.value.field("parts"))
			}
		case "contents":
			if m.value.kind == 'a' {
				for _, content := range m.value.items {
					if content.kind == 'o' {
						s.geminiParts(content.field("parts"))
					}
				}
			}
		case "tools":
			s.geminiTools(m.value)
		default:
			if !geminiStructuralKeys[strings.ToLower(m.key)] {
				s.generic(m.value, m.key, false)
			}
		}
	}
}

func (s *bodyScanner) geminiParts(n *jnode) {
	if n == nil {
		return
	}
	switch n.kind {
	case 'a':
		for _, part := range n.items {
			s.geminiPart(part)
		}
	case 'o':
		s.geminiPart(n)
	}
}

func (s *bodyScanner) geminiPart(n *jnode) {
	if n == nil || n.kind != 'o' {
		return
	}
	handled := false
	if text := n.field("text"); text != nil {
		s.text(text)
		handled = true
	}
	if call := n.fieldAny("functionCall", "function_call"); call != nil && call.kind == 'o' {
		s.generic(call.field("args"), "args", false)
		handled = true
	}
	if response := n.fieldAny("functionResponse", "function_response"); response != nil && response.kind == 'o' {
		s.generic(response.field("response"), "response", false)
		handled = true
	}
	if n.fieldAny("inlineData", "inline_data", "fileData", "file_data", "thought", "thoughtSignature", "thought_signature") != nil {
		handled = true
	}
	if !handled {
		s.generic(n, "", false)
	}
}

func (s *bodyScanner) geminiTools(n *jnode) {
	if n == nil || n.kind != 'a' {
		return
	}
	for _, tool := range n.items {
		if tool.kind != 'o' {
			continue
		}
		decls := tool.fieldAny("functionDeclarations", "function_declarations")
		if decls == nil || decls.kind != 'a' {
			continue
		}
		for _, decl := range decls.items {
			if decl.kind == 'o' {
				s.text(decl.field("description"))
			}
		}
	}
}
