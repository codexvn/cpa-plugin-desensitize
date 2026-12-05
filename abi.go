package main

/*
#include <stdint.h>
#include <stdlib.h>
typedef struct { void *ptr; size_t len; } cliproxy_buffer;
typedef struct { uint32_t abi_version; void *host_ctx; void *call; void *free_buffer; } cliproxy_host_api;
typedef int (*plugin_call_fn)(char*, uint8_t*, size_t, cliproxy_buffer*);
typedef void (*plugin_free_fn)(void*, size_t);
typedef void (*plugin_shutdown_fn)(void);
typedef struct { uint32_t abi_version; plugin_call_fn call; plugin_free_fn free_buffer; plugin_shutdown_fn shutdown; } cliproxy_plugin_api;
extern int desensitizeCall(char*, uint8_t*, size_t, cliproxy_buffer*);
extern void desensitizeFree(void*, size_t);
extern void desensitizeShutdown(void);
*/
import "C"

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"unsafe"

	"github.com/MoeForge/moego/json"
	"gopkg.in/yaml.v3"
)

//go:embed index.html
var page []byte

//go:embed app.js
var script []byte

var runtimeState struct {
	sync.RWMutex
	app *app
}

// CPA plugins run with the host working directory; keep state beside the other plugin state files.
const dataDir = "plugins/cpa-plugin-desensitize"

type lifecycle struct {
	ConfigYAML []byte `json:"config_yaml"`
}
type pluginConfig struct {
	WebDAV davConfig `yaml:"webdav"`
}
type managementRequest struct {
	Method string
	Path   string
	Body   []byte
}
type managementResponse struct {
	StatusCode int
	Headers    http.Header
	Body       []byte
}
type envelope struct {
	OK     bool      `json:"ok"`
	Result any       `json:"result,omitempty"`
	Error  *rpcError `json:"error,omitempty"`
}
type rpcError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}
type bodyEdit struct {
	Start       int    `json:"start"`
	End         int    `json:"end"`
	Replacement string `json:"replacement"`
}

func main() {}

//export cliproxy_plugin_init
func cliproxy_plugin_init(host *C.cliproxy_host_api, plugin *C.cliproxy_plugin_api) C.int {
	if host == nil || plugin == nil {
		return 1
	}
	plugin.abi_version = 1
	plugin.call = C.plugin_call_fn(C.desensitizeCall)
	plugin.free_buffer = C.plugin_free_fn(C.desensitizeFree)
	plugin.shutdown = C.plugin_shutdown_fn(C.desensitizeShutdown)
	return 0
}

//export desensitizeCall
func desensitizeCall(method *C.char, request *C.uint8_t, n C.size_t, response *C.cliproxy_buffer) C.int {
	if response == nil || method == nil {
		return 1
	}
	response.ptr = nil
	response.len = 0
	if uint64(n) > uint64(^uint(0)>>1) {
		return 1
	}
	var input []byte
	if n > 0 && request != nil {
		input = bytes.Clone(unsafe.Slice((*byte)(unsafe.Pointer(request)), int(n)))
	}
	out, err := handleMethod(C.GoString(method), input)
	var env envelope
	if err != nil {
		env = envelope{Error: &rpcError{Code: "plugin_error", Message: "plugin operation failed"}}
	} else {
		env = envelope{OK: true, Result: out}
	}
	raw, err := json.Marshal(env)
	if err != nil {
		return 1
	}
	response.ptr = C.CBytes(raw)
	if response.ptr == nil {
		return 1
	}
	response.len = C.size_t(len(raw))
	return 0
}

//export desensitizeFree
func desensitizeFree(ptr unsafe.Pointer, _ C.size_t) {
	if ptr != nil {
		C.free(ptr)
	}
}

//export desensitizeShutdown
func desensitizeShutdown() { runtimeState.Lock(); runtimeState.app = nil; runtimeState.Unlock() }

func handleMethod(method string, raw []byte) (any, error) {
	if method == "plugin.register" || method == "plugin.reconfigure" {
		var req lifecycle
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, err
		}
		var cfg pluginConfig
		if err := yaml.Unmarshal(req.ConfigYAML, &cfg); err != nil {
			return nil, err
		}
		runtimeState.Lock()
		defer runtimeState.Unlock()
		if runtimeState.app == nil {
			if err := os.MkdirAll(dataDir, 0o700); err != nil {
				return nil, err
			}
			st, err := openStore(filepath.Join(dataDir, "entries.json"))
			if err != nil {
				return nil, err
			}
			runtimeState.app = &app{state: st, dav: cfg.WebDAV}
		} else {
			runtimeState.app.ops.Lock()
			runtimeState.app.dav = cfg.WebDAV
			runtimeState.app.ops.Unlock()
		}
		return map[string]any{"schema_version": 8, "metadata": map[string]any{"Name": "cpa-plugin-desensitize", "Version": "0.1.0", "Author": "local", "GitHubRepository": "https://github.com/codexvn/cpa-plugin-desensitize", "ConfigFields": []any{}}, "capabilities": map[string]any{"request_body_patcher_after": true, "management_api": true}}, nil
	}
	runtimeState.RLock()
	a := runtimeState.app
	runtimeState.RUnlock()
	if a == nil {
		return nil, errors.New("not registered")
	}
	switch method {
	case "request.patch_body_after":
		changed, _, err := rewriteJSON(raw, a.state.snapshot())
		if err != nil {
			return nil, err
		}
		if string(changed) == string(raw) {
			return map[string]any{"edits": []bodyEdit{}}, nil
		}
		return map[string]any{"edits": []bodyEdit{{0, len(raw), string(changed)}}}, nil
	case "management.register":
		return map[string]any{"resources": []any{map[string]any{"Path": "/index", "Menu": "请求脱敏"}, map[string]any{"Path": "/app.js"}}, "routes": []any{map[string]any{"Method": "POST", "Path": "/plugins/cpa-plugin-desensitize/action"}}}, nil
	case "management.handle":
		var req managementRequest
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, err
		}
		if strings.HasPrefix(req.Path, "/v0/resource/") {
			if strings.HasSuffix(req.Path, "/app.js") {
				return managementResponse{StatusCode: 200, Headers: http.Header{"Content-Type": []string{"text/javascript; charset=utf-8"}}, Body: script}, nil
			}
			return managementResponse{StatusCode: 200, Headers: http.Header{"Content-Type": []string{"text/html; charset=utf-8"}}, Body: page}, nil
		}
		return a.manage(req), nil
	default:
		return nil, errors.New("unknown method")
	}
}

type actionRequest struct {
	Action  string       `json:"action"`
	Entries []inputEntry `json:"entries"`
	Alias   string       `json:"alias"`
	Enabled *bool        `json:"enabled"`
	Text    string       `json:"text"`
}

func (a *app) manage(req managementRequest) managementResponse {
	response := managementResponse{StatusCode: 200, Headers: http.Header{"Content-Type": []string{"application/json; charset=utf-8"}, "Cache-Control": []string{"no-store"}}}
	var in actionRequest
	if json.Unmarshal(req.Body, &in) != nil {
		response.StatusCode = 400
		response.Body = []byte(`{"error":"invalid request"}`)
		return response
	}
	var result any
	var err error
	a.ops.Lock()
	defer a.ops.Unlock()
	switch in.Action {
	case "list":
		result = map[string]any{"entries": a.state.snapshot(), "webdav": map[string]any{"url": a.dav.URL, "user": a.dav.User, "directory": a.dav.Directory, "auto_backup": a.dav.AutoBackup}}
	case "preview":
		result, err = a.state.add(in.Entries, false)
	case "add":
		result, err = a.state.add(in.Entries, true)
	case "toggle":
		if in.Enabled == nil {
			err = errors.New("missing status")
		} else {
			err = a.state.change(in.Alias, in.Enabled, false)
		}
	case "delete":
		err = a.state.change(in.Alias, nil, true)
	case "test":
		entries := a.state.snapshot()
		text, hits := maskText(in.Text, entries)
		if rewritten, count, errJSON := rewriteJSON([]byte(in.Text), entries); errJSON == nil {
			text, hits = string(rewritten), count
		}
		result = map[string]any{"text": text, "hits": hits}
	case "dav_test":
		err = a.davTest(context.Background())
	case "backup":
		err = a.backup(context.Background())
	case "restore":
		err = a.restore(context.Background())
	case "export":
		result = stateFile{Version: 1, Entries: a.state.snapshot()}
	default:
		err = errors.New("unknown action")
	}
	backupFailed := false
	if err == nil && a.dav.AutoBackup && (in.Action == "add" || in.Action == "toggle" || in.Action == "delete") {
		backupFailed = a.backup(context.Background()) != nil
	}
	if err != nil {
		response.StatusCode = 400
		result = map[string]any{"error": "operation failed"}
	} else {
		result = map[string]any{"result": result, "backup_failed": backupFailed}
	}
	response.Body, _ = json.Marshal(result)
	return response
}
