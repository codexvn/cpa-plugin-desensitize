package main

import (
	"encoding/base64"
	"fmt"
	"strings"
	"testing"

	"github.com/MoeForge/moego/json"
)

func sampleEntry(alias, value string) entry {
	n, d, r := fingerprint(value)
	return entry{Alias: alias, Enabled: true, Length: n, SHA256: d, Rolling: r}
}

func TestMatchCollisionOverlapAndUTF8(t *testing.T) {
	entries := []entry{sampleEntry("short", "abc"), sampleEntry("long", "abcd"), sampleEntry("unicode", "秘密"), sampleEntry("disabled", "other")}
	entries[3].Enabled = false
	collision := sampleEntry("collision", "zzzz")
	collision.Rolling = entries[1].Rolling
	entries = append(entries, collision)
	got, hits := maskText("abcd / 秘密 / other", entries)
	if got != "[REDACTED:long] / [REDACTED:unicode] / other" || hits != 2 {
		t.Fatalf("mask mismatch: %q %d", got, hits)
	}
}

func TestJSONEscapesAndNestedValues(t *testing.T) {
	entries := []entry{sampleEntry("S", "秘密"), sampleEntry("P", "pass\"word")}
	input := []byte(`{"秘密":"\u79d8\u5bc6","content":"pass\"word","args":"{\"text\":\"\\u79d8\\u5bc6\"}","data":"秘密"}`)
	got, hits, err := rewriteJSON(input, entries)
	if err != nil || hits != 4 {
		t.Fatalf("rewrite failed: %v %d", err, hits)
	}
	var value map[string]any
	if err = json.Unmarshal(got, &value); err != nil {
		t.Fatal(err)
	}
	if value["秘密"] != "[REDACTED:S]" || value["content"] != "[REDACTED:P]" || value["data"] != "[REDACTED:S]" || !strings.Contains(value["args"].(string), "[REDACTED:S]") {
		t.Fatalf("unexpected output %s", got)
	}
}

func TestNestedJSONWholeStringAndKeys(t *testing.T) {
	input := []byte(`{"args":"{\"secret-key\":\"value\"}","other":"{\"secret-key\":\"visible secret\"}"}`)
	entries := []entry{sampleEntry("ALL", `{"secret-key":"value"}`), sampleEntry("KEY", "secret-key"), sampleEntry("VALUE", "secret")}
	got, hits, err := rewriteJSON(input, entries)
	if err != nil || hits != 2 {
		t.Fatalf("rewrite failed: %v, hits %d", err, hits)
	}
	var result map[string]string
	if err := json.Unmarshal(got, &result); err != nil {
		t.Fatal(err)
	}
	if result["args"] != "[REDACTED:ALL]" || result["other"] != `{"secret-key":"visible [REDACTED:VALUE]"}` {
		t.Fatalf("unexpected rewritten strings: %#v", result)
	}
}

func TestMediaContextAndPlainFieldNames(t *testing.T) {
	entries := []entry{sampleEntry("S", "secret")}
	input := []byte(`{"data":"secret","image":"secret","audio":"secret","plain":{"data":"secret","type":"text"},"picture":{"data":"secret","media_type":"image/png","caption":"secret"},"source":{"data":"secret","type":"base64"},"inline_data":{"data":"secret","mime_type":"image/png"},"image_url":"data:image/png;base64,secret","b64_json":"secret"}`)
	got, hits, err := rewriteJSON(input, entries)
	if err != nil || hits != 5 {
		t.Fatalf("rewrite failed: %v %d %s", err, hits, got)
	}
	var value map[string]any
	if err = json.Unmarshal(got, &value); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"data", "image", "audio"} {
		if value[key] != "[REDACTED:S]" {
			t.Fatalf("plain field %s was skipped", key)
		}
	}
	if value["plain"].(map[string]any)["data"] != "[REDACTED:S]" || value["picture"].(map[string]any)["caption"] != "[REDACTED:S]" {
		t.Fatal("text context skipped")
	}
	if value["picture"].(map[string]any)["data"] != "secret" || value["source"].(map[string]any)["data"] != "secret" || value["inline_data"].(map[string]any)["data"] != "secret" || value["image_url"] != "data:image/png;base64,secret" || value["b64_json"] != "secret" {
		t.Fatal("media data was modified")
	}
}

func TestInvalidJSON(t *testing.T) {
	if _, _, err := rewriteJSON([]byte(`{"content":"x"`), nil); err == nil {
		t.Fatal("invalid JSON accepted")
	}
}

func BenchmarkScanLengths(b *testing.B) {
	text := strings.Repeat("x", 100*1024)
	for _, count := range []int{1, 10, 30} {
		entries := make([]entry, 0, count)
		for i := 1; i <= count; i++ {
			entries = append(entries, sampleEntry(fmt.Sprintf("E%d", i), strings.Repeat("y", i+5)))
		}
		b.Run(fmt.Sprintf("lengths-%d", count), func(b *testing.B) {
			for b.Loop() {
				_, _ = maskText(text, entries)
			}
		})
	}
}

func TestBase64BinaryLiteralFragmentIsRedacted(t *testing.T) {
	// A canonical base64 value that decodes to binary is ambiguous: it could be
	// an opaque payload, or plain text that happens to decode. Literal matching
	// is kept so a registered value cannot pass through unredacted.
	binary := append([]byte{0xff, 0xfe, 0x00, 0x80, 0xc3, 0x28, 0x81, 0x82}, []byte("secret payload with binary neighbours")...)
	encoded := base64.StdEncoding.EncodeToString(binary)
	entries := []entry{sampleEntry("FRAG", encoded[6:18])}
	input := []byte(`{"data":"` + encoded + `"}`)
	got, hits, err := rewriteJSON(input, entries)
	if err != nil || hits != 1 || string(got) == string(input) {
		t.Fatalf("binary payload fragment was not redacted: %v %d %s", err, hits, got)
	}
	if !strings.Contains(string(got), "[REDACTED:FRAG]") {
		t.Fatalf("unexpected binary payload output %s", got)
	}
}

func TestEncodedTextWithoutLiteralHitStaysUntouched(t *testing.T) {
	binary := append([]byte{1, 2, 3, 4, 5, 6, 7, 8}, []byte("secret in valid utf8 but with controls")...)
	encoded := base64.StdEncoding.EncodeToString(binary)
	entries := []entry{sampleEntry("S", "secret")}
	input := []byte(`{"content":"` + encoded + `"}`)
	got, hits, err := rewriteJSON(input, entries)
	if err != nil || hits != 0 || string(got) != string(input) {
		t.Fatalf("control-character payload changed: %v %d %s", err, hits, got)
	}
}

func TestInvalidBase64UsesLiteralMasking(t *testing.T) {
	// Values that are not canonical base64 are plain text and get literal
	// replacement, so registered content is never skipped.
	value := strings.Repeat("c2VjcmV0", 2) + "A"
	entries := []entry{sampleEntry("FRAG", "c2Vj")}
	got, hits, err := rewriteJSON([]byte(`{"content":"`+value+`"}`), entries)
	if err != nil || hits != 2 {
		t.Fatalf("invalid base64 text was not masked: %v %d %s", err, hits, got)
	}
	var decoded map[string]string
	if err = json.Unmarshal(got, &decoded); err != nil || decoded["content"] != "[REDACTED:FRAG]cmV0[REDACTED:FRAG]cmV0A" {
		t.Fatalf("unexpected invalid base64 output %v %q", err, decoded["content"])
	}
}

func TestLongDigitStringIsStillMasked(t *testing.T) {
	entries := []entry{sampleEntry("CARD", "1234567890123456")}
	got, hits, err := rewriteJSON([]byte(`{"content":"0012345678901234567"}`), entries)
	if err != nil || hits != 1 {
		t.Fatalf("digit string rewrite failed: %v %d", err, hits)
	}
	var value map[string]string
	if err = json.Unmarshal(got, &value); err != nil {
		t.Fatal(err)
	}
	if value["content"] != "00[REDACTED:CARD]7" {
		t.Fatalf("unexpected digit-string output %q", value["content"])
	}
}

func TestDataURITextWithoutLiteralHitStaysUntouched(t *testing.T) {
	binary := append([]byte{0xff, 0xfe, 0x00, 0x80}, []byte("secret")...)
	uri := "data:application/octet-stream;base64," + base64.StdEncoding.EncodeToString(binary)
	entries := []entry{sampleEntry("S", "secret")}
	input := []byte(`{"content":"` + uri + `"}`)
	got, hits, err := rewriteJSON(input, entries)
	if err != nil || hits != 0 || string(got) != string(input) {
		t.Fatalf("binary data uri changed: %v %d %s", err, hits, got)
	}
}

func TestShortPlainAlphanumericStringIsStillMasked(t *testing.T) {
	entries := []entry{sampleEntry("P", "pass")}
	got, hits, err := rewriteJSON([]byte(`{"content":"password"}`), entries)
	if err != nil || hits != 1 {
		t.Fatalf("short plain string rewrite failed: %v %d", err, hits)
	}
	var value map[string]string
	if err = json.Unmarshal(got, &value); err != nil {
		t.Fatal(err)
	}
	if value["content"] != "[REDACTED:P]word" {
		t.Fatalf("unexpected short plain output %q", value["content"])
	}
}
