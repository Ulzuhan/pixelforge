// Package models is scripts/container-entrypoint.mjs: the four ONNX models in
// U2NET_HOME, verified against a pinned sha256, before the server starts.
//
// Without this, the first job of each model would make rembg download it hot
// — minutes for the first request, and bytes checked by nothing but rembg.
// Here the download happens at start-up and the hash is FIXED in this file:
// if the origin does not serve byte for byte the model this application was
// audited with, the service refuses to start rather than process images with
// another network.
//
// One declared difference: Node trusted any file already present (it had
// been verified when downloaded, or seeded by the operator). Here a present
// file is hashed too, and one that does not match is downloaded again; a
// corrupt or substituted volume no longer goes unnoticed.
package models

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

// Base is where rembg publishes its models.
const Base = "https://github.com/danielgatis/rembg/releases/download/v0.0.0"

// Model is one file and its pinned hash.
type Model struct {
	File   string
	SHA256 string
}

// List is the same whitelist as the removebg route.
var List = []Model{
	{"isnet-general-use.onnx", "60920e99c45464f2ba57bee2ad08c919a52bbf852739e96947fbb4358c0d964a"},
	{"u2net.onnx", "8d10d2f3bb75ae3b6d527c77944fc5e7dcd94b29809d47a739a7a728a912b491"},
	{"silueta.onnx", "75da6c8d2f8096ec743d071951be73b4a8bc7b3e51d9a6625d63644f90ffeedb"},
	{"u2netp.onnx", "309c8469258dda742793dce0ebea8e6dd393174f89934733ecc8b14c76f4ddd8"},
}

// stall is how long a download may go without receiving a byte (undici's
// body and headers timeouts, which bounded Node's fetch).
const stall = 5 * time.Minute

// Ensure leaves every model of list in dir, verified, downloading from base
// what is missing or does not match. Any failure is an error: without its
// models the service must not start.
func Ensure(ctx context.Context, dir, base string, list []Model, client *http.Client, logf func(string, ...any)) error {
	if client == nil {
		client = &http.Client{Transport: &http.Transport{
			Proxy:                 http.ProxyFromEnvironment,
			ResponseHeaderTimeout: stall,
			TLSHandshakeTimeout:   30 * time.Second,
		}}
	}
	for _, m := range list {
		path := filepath.Join(dir, m.File)
		sum, err := hashFile(path)
		switch {
		case err == nil && sum == m.SHA256:
			continue // present and verified
		case err == nil:
			logf("[pixelforge] %s: sha256 %s, esperado %s — se descarga de nuevo", m.File, sum, m.SHA256)
		case !errors.Is(err, os.ErrNotExist):
			return fmt.Errorf("[pixelforge] %s: %w", m.File, err)
		}
		logf("[pixelforge] descargando %s…", m.File)
		if err := download(ctx, client, base+"/"+m.File, path, m); err != nil {
			return err
		}
		logf("[pixelforge] %s verificado.", m.File)
	}
	return nil
}

func hashFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// download writes to a temporary file in the same directory, hashing as it
// goes, and renames it into place only once the hash matches: there is never
// a half-written .onnx under its final name, even if the process dies.
func download(ctx context.Context, client *http.Client, url, path string, m Model) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	res, err := client.Do(req) // redirects followed (GitHub sends one)
	if err != nil {
		return fmt.Errorf("[pixelforge] %s: %w — sin modelo no se arranca", m.File, err)
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode > 299 {
		return fmt.Errorf("[pixelforge] %s: HTTP %d — sin modelo no se arranca", m.File, res.StatusCode)
	}

	tmp := path + ".descarga"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	h := sha256.New()
	_, err = io.Copy(io.MultiWriter(f, h), &stallReader{r: res.Body, cancel: cancel})
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(tmp)
		return fmt.Errorf("[pixelforge] %s: %w", m.File, err)
	}
	if seen := hex.EncodeToString(h.Sum(nil)); seen != m.SHA256 {
		os.Remove(tmp)
		return fmt.Errorf("[pixelforge] %s: sha256 %s, esperado %s — el origen no sirve el modelo auditado; no se arranca",
			m.File, seen, m.SHA256)
	}
	return os.Rename(tmp, path)
}

// stallReader cancels the download when no byte arrives for `stall`.
type stallReader struct {
	r      io.Reader
	cancel context.CancelFunc
	timer  *time.Timer
}

func (s *stallReader) Read(p []byte) (int, error) {
	if s.timer == nil {
		s.timer = time.AfterFunc(stall, s.cancel)
	} else {
		s.timer.Reset(stall)
	}
	n, err := s.r.Read(p)
	if err != nil {
		s.timer.Stop()
	}
	return n, err
}
