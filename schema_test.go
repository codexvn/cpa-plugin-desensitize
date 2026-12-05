package main

import (
	"encoding/base64"
	"strings"
	"testing"

	"github.com/MoeForge/moego/json"
)

func decodeObject(t *testing.T, raw []byte) map[string]any {
	t.Helper()
	var value map[string]any
	if err := json.Unmarshal(raw, &value); err != nil {
		t.Fatalf("output is not valid JSON: %v", err)
	}
	return value
}

func TestChatScansTextAndSkipsToolSchema(t *testing.T) {
	input := []byte(`{
		"model": "secret-model",
		"temperature": 0.2,
		"messages": [
			{"role": "user", "content": "please use secret now"},
			{"role": "user", "content": [
				{"type": "text", "text": "block secret"},
				{"type": "image_url", "image_url": {"url": "data:image/png;base64,c2VjcmV0"}}
			]},
			{"role": "assistant", "tool_calls": [
				{"id": "call_1", "type": "function", "function": {"name": "lookup", "arguments": "{\"q\":\"secret\"}"}}
			]}
		],
		"tools": [
			{"type": "function", "function": {
				"name": "lookup",
				"description": "find secret rows",
				"parameters": {"type": "object", "properties": {"secret": {"type": "string", "default": "secret"}}}
			}}
		]
	}`)
	entries := []entry{sampleEntry("S", "secret")}
	got, hits, err := rewriteJSON(input, entries)
	if err != nil || hits != 4 {
		t.Fatalf("rewrite failed: %v hits=%d", err, hits)
	}
	value := decodeObject(t, got)
	if value["model"] != "secret-model" {
		t.Fatalf("model was rewritten: %v", value["model"])
	}
	messages := value["messages"].([]any)
	if messages[0].(map[string]any)["content"] != "please use [REDACTED:S] now" {
		t.Fatalf("string content not redacted: %q", messages[0].(map[string]any)["content"])
	}
	blocks := messages[1].(map[string]any)["content"].([]any)
	if blocks[0].(map[string]any)["text"] != "block [REDACTED:S]" {
		t.Fatalf("text block not redacted: %q", blocks[0].(map[string]any)["text"])
	}
	image := blocks[1].(map[string]any)["image_url"].(map[string]any)["url"]
	if image != "data:image/png;base64,c2VjcmV0" {
		t.Fatalf("image payload was rewritten: %v", image)
	}
	call := messages[2].(map[string]any)["tool_calls"].([]any)[0].(map[string]any)
	var args map[string]any
	if err := json.Unmarshal([]byte(call["function"].(map[string]any)["arguments"].(string)), &args); err != nil {
		t.Fatalf("tool arguments invalid: %v", err)
	}
	if args["q"] != "[REDACTED:S]" {
		t.Fatalf("tool arguments not redacted: %v", args)
	}
	fn := value["tools"].([]any)[0].(map[string]any)["function"].(map[string]any)
	if fn["description"] != "find [REDACTED:S] rows" {
		t.Fatalf("tool description not redacted: %q", fn["description"])
	}
	props := fn["parameters"].(map[string]any)["properties"].(map[string]any)
	if props["secret"].(map[string]any)["default"] != "secret" {
		t.Fatalf("tool schema was rewritten: %v", props)
	}
}

func TestAnthropicBlocksAndToolUse(t *testing.T) {
	input := []byte(`{
		"system": [{"type": "text", "text": "system secret"}],
		"messages": [{"role": "user", "content": [
			{"type": "text", "text": "hello secret"},
			{"type": "image", "source": {"type": "base64", "media_type": "image/png", "data": "c2VjcmV0"}},
			{"type": "tool_use", "id": "t1", "name": "f", "input": {"q": "secret"}},
			{"type": "tool_result", "tool_use_id": "t1", "content": [
				{"type": "text", "text": "result secret"},
				{"type": "image", "source": {"type": "base64", "media_type": "image/png", "data": "c2VjcmV0"}}
			]}
		]}],
		"model": "m",
		"max_tokens": 10
	}`)
	entries := []entry{sampleEntry("S", "secret")}
	got, hits, err := rewriteJSON(input, entries)
	if err != nil || hits != 4 {
		t.Fatalf("rewrite failed: %v hits=%d", err, hits)
	}
	value := decodeObject(t, got)
	system := value["system"].([]any)[0].(map[string]any)
	if system["text"] != "system [REDACTED:S]" {
		t.Fatalf("system text not redacted: %q", system["text"])
	}
	blocks := value["messages"].([]any)[0].(map[string]any)["content"].([]any)
	if blocks[0].(map[string]any)["text"] != "hello [REDACTED:S]" {
		t.Fatalf("text block not redacted")
	}
	if blocks[1].(map[string]any)["source"].(map[string]any)["data"] != "c2VjcmV0" {
		t.Fatalf("image data was rewritten")
	}
	if blocks[2].(map[string]any)["input"].(map[string]any)["q"] != "[REDACTED:S]" {
		t.Fatalf("tool_use input not redacted")
	}
	result := blocks[3].(map[string]any)["content"].([]any)
	if result[0].(map[string]any)["text"] != "result [REDACTED:S]" {
		t.Fatalf("tool_result text not redacted")
	}
	if result[1].(map[string]any)["source"].(map[string]any)["data"] != "c2VjcmV0" {
		t.Fatalf("tool_result image data was rewritten")
	}
}

func TestResponsesItems(t *testing.T) {
	input := []byte(`{
		"instructions": "secret instructions",
		"input": [
			{"type": "message", "role": "user", "content": [
				{"type": "input_text", "text": "secret input"},
				{"type": "input_image", "image_url": "data:image/png;base64,c2VjcmV0"}
			]},
			{"type": "function_call", "name": "f", "call_id": "c1", "arguments": "{\"q\":\"secret\"}"},
			{"type": "function_call_output", "call_id": "c1", "output": "secret output"}
		],
		"tools": [{"type": "function", "name": "f", "description": "desc secret", "parameters": {"type": "object"}}],
		"model": "m"
	}`)
	entries := []entry{sampleEntry("S", "secret")}
	got, hits, err := rewriteJSON(input, entries)
	if err != nil || hits != 5 {
		t.Fatalf("rewrite failed: %v hits=%d", err, hits)
	}
	value := decodeObject(t, got)
	if value["instructions"] != "[REDACTED:S] instructions" {
		t.Fatalf("instructions not redacted")
	}
	inputItems := value["input"].([]any)
	blocks := inputItems[0].(map[string]any)["content"].([]any)
	if blocks[0].(map[string]any)["text"] != "[REDACTED:S] input" {
		t.Fatalf("input_text not redacted")
	}
	if blocks[1].(map[string]any)["image_url"] != "data:image/png;base64,c2VjcmV0" {
		t.Fatalf("input image was rewritten")
	}
	var args map[string]any
	if err := json.Unmarshal([]byte(inputItems[1].(map[string]any)["arguments"].(string)), &args); err != nil || args["q"] != "[REDACTED:S]" {
		t.Fatalf("function_call arguments not redacted: %v %v", args, err)
	}
	if inputItems[2].(map[string]any)["output"] != "[REDACTED:S] output" {
		t.Fatalf("function_call_output not redacted")
	}
	if value["tools"].([]any)[0].(map[string]any)["description"] != "desc [REDACTED:S]" {
		t.Fatalf("tool description not redacted")
	}
}

func TestResponsesStringInput(t *testing.T) {
	input := []byte(`{"input": "plain secret", "model": "m"}`)
	entries := []entry{sampleEntry("S", "secret")}
	got, hits, err := rewriteJSON(input, entries)
	if err != nil || hits != 1 {
		t.Fatalf("rewrite failed: %v hits=%d", err, hits)
	}
	if value := decodeObject(t, got); value["input"] != "plain [REDACTED:S]" {
		t.Fatalf("string input not redacted: %v", value["input"])
	}
}

func TestGeminiPartsAndFunctionCalls(t *testing.T) {
	input := []byte(`{
		"systemInstruction": {"parts": [{"text": "system secret"}]},
		"contents": [{"role": "user", "parts": [
			{"text": "hello secret"},
			{"inlineData": {"mimeType": "image/png", "data": "c2VjcmV0"}},
			{"functionCall": {"name": "f", "args": {"q": "secret"}}},
			{"functionResponse": {"name": "f", "response": {"result": "secret result"}}}
		]}],
		"tools": [{"functionDeclarations": [{
			"name": "f", "description": "desc secret",
			"parameters": {"type": "object", "properties": {"secret": {"type": "string"}}}
		}]}],
		"generationConfig": {"temperature": 0.1},
		"model": "m"
	}`)
	entries := []entry{sampleEntry("S", "secret")}
	got, hits, err := rewriteJSON(input, entries)
	if err != nil || hits != 5 {
		t.Fatalf("rewrite failed: %v hits=%d", err, hits)
	}
	value := decodeObject(t, got)
	system := value["systemInstruction"].(map[string]any)["parts"].([]any)[0].(map[string]any)
	if system["text"] != "system [REDACTED:S]" {
		t.Fatalf("system instruction not redacted")
	}
	parts := value["contents"].([]any)[0].(map[string]any)["parts"].([]any)
	if parts[0].(map[string]any)["text"] != "hello [REDACTED:S]" {
		t.Fatalf("text part not redacted")
	}
	if parts[1].(map[string]any)["inlineData"].(map[string]any)["data"] != "c2VjcmV0" {
		t.Fatalf("inlineData was rewritten")
	}
	if parts[2].(map[string]any)["functionCall"].(map[string]any)["args"].(map[string]any)["q"] != "[REDACTED:S]" {
		t.Fatalf("functionCall args not redacted")
	}
	response := parts[3].(map[string]any)["functionResponse"].(map[string]any)["response"].(map[string]any)
	if response["result"] != "[REDACTED:S] result" {
		t.Fatalf("functionResponse not redacted")
	}
	decl := value["tools"].([]any)[0].(map[string]any)["functionDeclarations"].([]any)[0].(map[string]any)
	if decl["description"] != "desc [REDACTED:S]" {
		t.Fatalf("declaration description not redacted")
	}
	props := decl["parameters"].(map[string]any)["properties"].(map[string]any)
	if _, ok := props["secret"]; !ok {
		t.Fatalf("tool schema was rewritten")
	}
}

func TestUnknownFormatFallbackAndOpaqueFields(t *testing.T) {
	input := []byte(`{"custom":{"value":"secret","signature":"secret","encrypted_content":"secret"}}`)
	entries := []entry{sampleEntry("S", "secret")}
	got, hits, err := rewriteJSON(input, entries)
	if err != nil || hits != 1 {
		t.Fatalf("rewrite failed: %v hits=%d", err, hits)
	}
	value := decodeObject(t, got)
	custom := value["custom"].(map[string]any)
	if custom["value"] != "[REDACTED:S]" {
		t.Fatalf("unknown format text not redacted")
	}
	if custom["signature"] != "secret" || custom["encrypted_content"] != "secret" {
		t.Fatalf("opaque fields were rewritten")
	}
}

func TestNumberLexemeIsPreserved(t *testing.T) {
	input := []byte(`{"temperature":0.10000000000000001,"messages":[{"role":"user","content":"secret"}]}`)
	entries := []entry{sampleEntry("S", "secret")}
	got, hits, err := rewriteJSON(input, entries)
	if err != nil || hits != 1 {
		t.Fatalf("rewrite failed: %v hits=%d", err, hits)
	}
	if !strings.Contains(string(got), "0.10000000000000001") {
		t.Fatalf("number lexeme changed: %s", got)
	}
}

func TestChatBase64TextIsNotDecoded(t *testing.T) {
	encoded := base64.StdEncoding.EncodeToString([]byte("please use secret now"))
	input := []byte(`{"messages":[{"role":"user","content":"` + encoded + `"}]}`)
	entries := []entry{sampleEntry("S", "secret")}
	got, hits, err := rewriteJSON(input, entries)
	if err != nil || hits != 0 || string(got) != string(input) {
		t.Fatalf("base64 text should stay untouched: %v hits=%d %s", err, hits, got)
	}
}
