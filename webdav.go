package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/MoeForge/moego/json"
)

const webDAVOperationTimeout = 15 * time.Second

type davConfig struct {
	URL        string `yaml:"url"`
	User       string `yaml:"user"`
	Password   string `yaml:"password"`
	Directory  string `yaml:"directory"`
	AutoBackup bool   `yaml:"auto_backup"`
}
type app struct {
	state *store
	dav   davConfig
	ops   sync.Mutex
}

func (a *app) davURL(file bool) (string, error) {
	u, err := url.Parse(a.dav.URL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return "", errors.New("invalid WebDAV URL")
	}
	u.Path = path.Join(u.Path, a.dav.Directory)
	if !strings.HasSuffix(u.Path, "/") {
		u.Path += "/"
	}
	if file {
		u.Path += "entries.json"
	}
	u.RawQuery = ""
	u.Fragment = ""
	return u.String(), nil
}
func (a *app) davCall(ctx context.Context, method, target string, body []byte) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, target, bytes.NewReader(body))
	if err != nil {
		return nil, errors.New("invalid WebDAV request")
	}
	if a.dav.User != "" {
		req.SetBasicAuth(a.dav.User, a.dav.Password)
	}
	if method == "PROPFIND" {
		req.Header.Set("Depth", "0")
	}
	if method == "PUT" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, errors.New("WebDAV connection failed")
	}
	return resp, nil
}
func closeDAV(resp *http.Response) error {
	if resp == nil {
		return nil
	}
	_, errRead := io.Copy(io.Discard, resp.Body)
	errClose := resp.Body.Close()
	if errRead != nil {
		return errors.New("read WebDAV response failed")
	}
	if errClose != nil {
		return errors.New("close WebDAV response failed")
	}
	return nil
}
func (a *app) davTest(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, webDAVOperationTimeout)
	defer cancel()
	target, err := a.davURL(false)
	if err != nil {
		return err
	}
	resp, err := a.davCall(ctx, "PROPFIND", target, nil)
	if err != nil {
		return err
	}
	errClose := closeDAV(resp)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return errors.New("WebDAV connection rejected")
	}
	return errClose
}
func (a *app) backup(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, webDAVOperationTimeout)
	defer cancel()
	if err := a.ensureDAVDirectory(ctx); err != nil {
		return err
	}
	target, err := a.davURL(true)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(stateFile{Version: 1, Entries: a.state.snapshot()})
	if err != nil {
		return errors.New("encode backup failed")
	}
	resp, err := a.davCall(ctx, "PUT", target, raw)
	if err != nil {
		return err
	}
	errClose := closeDAV(resp)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return errors.New("WebDAV backup failed")
	}
	return errClose
}

func (a *app) ensureDAVDirectory(ctx context.Context) error {
	base, err := url.Parse(a.dav.URL)
	if err != nil || (base.Scheme != "http" && base.Scheme != "https") || base.Host == "" || base.User != nil {
		return errors.New("invalid WebDAV URL")
	}
	base.RawQuery, base.Fragment = "", ""
	if strings.Trim(a.dav.Directory, "/") == "" {
		return nil
	}
	for _, segment := range strings.Split(strings.Trim(a.dav.Directory, "/"), "/") {
		if segment == "" || segment == "." || segment == ".." {
			return errors.New("invalid WebDAV directory")
		}
		base.Path = path.Join(base.Path, segment) + "/"
		resp, err := a.davCall(ctx, "MKCOL", base.String(), nil)
		if err != nil {
			return err
		}
		code := resp.StatusCode
		errClose := closeDAV(resp)
		if code != http.StatusCreated && code != http.StatusMethodNotAllowed {
			return errors.New("WebDAV directory creation failed")
		}
		if errClose != nil {
			return errClose
		}
	}
	return nil
}
func (a *app) restore(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, webDAVOperationTimeout)
	defer cancel()
	target, err := a.davURL(true)
	if err != nil {
		return err
	}
	resp, err := a.davCall(ctx, "GET", target, nil)
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		_ = closeDAV(resp)
		return errors.New("WebDAV restore failed")
	}
	raw, err := io.ReadAll(resp.Body)
	errClose := resp.Body.Close()
	if err != nil {
		return errors.New("read backup failed")
	}
	if errClose != nil {
		return errors.New("close WebDAV response failed")
	}
	entries, err := decodeState(raw)
	if err != nil {
		return err
	}
	a.state.mu.Lock()
	defer a.state.mu.Unlock()
	return a.state.saveLocked(entries)
}
