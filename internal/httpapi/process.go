package httpapi

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Ulzuhan/pixelforge/internal/config"
	"github.com/Ulzuhan/pixelforge/internal/imaging"
	"github.com/Ulzuhan/pixelforge/internal/jsstr"
	"github.com/Ulzuhan/pixelforge/internal/queue"
	"github.com/Ulzuhan/pixelforge/internal/ratelimit"
	"github.com/Ulzuhan/pixelforge/internal/session"
	"github.com/Ulzuhan/pixelforge/internal/upload"
)

// processKind is what differs between src/app/api/removebg/route.ts and
// src/app/api/vectorize/route.ts; everything else is the same route.
type processKind struct {
	mode        string // process.py's subcommand
	output      string // file name in the job directory
	contentType string
	disposition string // inline (previewed in the page) or attachment
	suffix      string // appended to the download name
	failed      string // the 500 when Python left no output
	logTag      string // console.error tags
	csp         string // the response's own CSP, if any
	// options reads the form's settings into process.py flags, or names the
	// error (400) for a value that is not allowed.
	options func(f *upload.Form) (flags []string, refusal string)
}

var removebg = &processKind{
	mode:        "removebg",
	output:      "output.png",
	contentType: "image/png",
	disposition: "inline",
	suffix:      "-nobg.png",
	failed:      "Background removal failed. Check server logs.",
	logTag:      "rembg",
	options:     removebgOptions,
}

var vectorize = &processKind{
	mode:        "vectorize",
	output:      "output.svg",
	contentType: "image/svg+xml",
	disposition: "attachment",
	suffix:      ".svg",
	failed:      "Vectorization failed. Check server logs.",
	logTag:      "vtracer",
	// An SVG is a document: forced to download and, if opened anyway,
	// sandboxed with no sources at all.
	csp:     "default-src 'none'; sandbox",
	options: vectorizeOptions,
}

// models is the whitelist: `model` travels to rembg's new_session(), which
// tries to resolve and download a name it does not know.
var models = []string{"isnet-general-use", "u2net", "u2netp", "silueta"}

func removebgOptions(f *upload.Form) ([]string, string) {
	model, _ := f.Get("model")
	if model == "" {
		model = "u2net"
	}
	if model == "isnet-general-use" && queue.LimitedForISNet() {
		return nil, "ISNet is unavailable with this memory limit. Select another model."
	}
	if !slices.Contains(models, model) {
		return nil, "Unknown model. Supported: " + strings.Join(models, ", ")
	}
	flags := []string{"--model", model}
	if v, _ := f.Get("alphaMatting"); v == "true" {
		flags = append(flags, "--alpha-matting")
	}
	if v, _ := f.Get("postProcess"); v == "true" {
		flags = append(flags, "--post-process")
	}
	return flags, ""
}

// vectorizeOptions checks the ten settings against the ranges process.py
// documents (argparse would otherwise exit with an error and leave a 500).
// A blank setting means its default.
func vectorizeOptions(f *upload.Form) ([]string, string) {
	choice := func(name string, allowed ...string) (string, bool) {
		raw, ok := f.Get(name)
		if !ok || raw == "" {
			return allowed[0], true
		}
		return raw, slices.Contains(allowed, raw)
	}
	integer := func(name string, lo, hi, def float64) (string, bool) {
		raw, ok := f.Get(name)
		if !ok || jsstr.Trim(raw) == "" {
			return jsstr.FormatNumber(def), true
		}
		n := jsstr.Number(jsstr.Trim(raw))
		if !jsstr.IsInteger(n) || n < lo || n > hi {
			return "", false
		}
		return jsstr.FormatNumber(n), true
	}
	type setting struct {
		key, flag, value string
		ok               bool
	}
	var settings []setting
	add := func(key, flag string, value string, ok bool) {
		settings = append(settings, setting{key, flag, value, ok})
	}
	v, ok := choice("colormode", "color", "binary")
	add("colormode", "--colormode", v, ok)
	v, ok = choice("hierarchical", "stacked", "cutout")
	add("hierarchical", "--hierarchical", v, ok)
	v, ok = choice("curveMode", "spline", "polygon", "pixel")
	add("curveMode", "--curve-mode", v, ok)
	v, ok = integer("filterSpeckle", 0, 64, 4)
	add("filterSpeckle", "--filter-speckle", v, ok)
	v, ok = integer("colorPrecision", 1, 12, 6)
	add("colorPrecision", "--color-precision", v, ok)
	v, ok = integer("layerDifference", 1, 64, 16)
	add("layerDifference", "--layer-difference", v, ok)
	v, ok = integer("cornerThreshold", 1, 180, 60)
	add("cornerThreshold", "--corner-threshold", v, ok)
	v, ok = integer("lengthThreshold", 1, 64, 4)
	add("lengthThreshold", "--length-threshold", v, ok)
	v, ok = integer("spliceThreshold", 1, 90, 45)
	add("spliceThreshold", "--splice-threshold", v, ok)
	v, ok = integer("pathPrecision", 1, 12, 8)
	add("pathPrecision", "--path-precision", v, ok)

	var flags []string
	for _, s := range settings {
		if !s.ok {
			return nil, "Invalid value for " + s.key + "."
		}
		flags = append(flags, s.flag, s.value)
	}
	return flags, ""
}

// drainLimit bounds what is read and discarded of a body after answering.
const drainLimit = config.MaxUploadBytes + config.MaxMultipartOverhead

// process is POST /api/removebg and POST /api/vectorize. The order of the
// refusals is session 401, origin 403, editor account 412, Content-Length 413, rate
// limit per account then per IP 429, draining 503, then the multipart body
// (400/413), the settings (400), the type (400), the first bytes (400), the
// queue (503), Python (400/413/500), the output (413).
func (s *Server) process(k *processKind) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		rc := http.NewResponseController(w)
		// Answer first, then read and discard what the client still sends,
		// as Node did: a refused upload gets its refusal, not a reset.
		_ = rc.EnableFullDuplex()
		defer s.discardBody(r, rc)

		account := s.editorAccount(w, r)
		if account == nil {
			return
		}
		if r.ContentLength > drainLimit {
			fail(w, http.StatusRequestEntityTooLarge, "File too large. Max 50MB.")
			return
		}
		limit := s.cfg.MaxRequestsPerHour
		if after, ok := s.limiter.Allow("account:"+account.Sub, limit, ratelimit.Window); !ok {
			failRetry(w, http.StatusTooManyRequests, "Too many requests", after)
			return
		}
		if after, ok := s.limiter.Allow("ip:"+clientIP(r), limit, ratelimit.Window); !ok {
			failRetry(w, http.StatusTooManyRequests, "Too many requests", after)
			return
		}

		// Admitted before the upload is read, released after its cleanup:
		// what the drain counts as `admitidas`.
		release, ok := s.drain.Admit()
		if !ok {
			failRetry(w, http.StatusServiceUnavailable, "Temporarily unavailable", 30)
			return
		}
		var workDir string
		defer func() {
			// Whatever happened, the job directory (the user's image) goes.
			if workDir != "" {
				_ = os.RemoveAll(workDir)
			}
			release()
		}()

		sink := func(name string) (io.WriteCloser, string, error) {
			dir, err := s.newJobDir()
			if err != nil {
				return nil, "", err
			}
			workDir = dir
			path := filepath.Join(dir, "input"+imaging.InputExt(name))
			f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
			if err != nil {
				return nil, "", err
			}
			return f, path, nil
		}
		form, perr := upload.Parse(r, upload.NodeLimits, sink)
		// The body is in: from here on only a closed connection ends the
		// request (as in Node), and that is what cancels the job.
		_ = rc.SetReadDeadline(time.Time{})
		if perr != nil {
			fail(w, perr.Status, perr.Message)
			return
		}

		flags, refusal := k.options(form)
		if refusal != "" {
			fail(w, http.StatusBadRequest, refusal)
			return
		}
		file := form.File
		if file == nil {
			fail(w, http.StatusBadRequest, "No file provided")
			return
		}
		if file.Size > config.MaxUploadBytes {
			fail(w, http.StatusRequestEntityTooLarge, "File too large. Max 50MB.")
			return
		}
		if !imaging.Accepted(file.Type, file.Name) {
			fail(w, http.StatusBadRequest, "Invalid file type. Supported: PNG, JPEG, WebP, BMP, TIFF")
			return
		}
		// Where Node created the job directory: failing to is a 500.
		if file.Path == "" {
			s.logger.Printf("%s error: %v", errorTag(k), file.SinkErr)
			fail(w, http.StatusInternalServerError, "Processing failed")
			return
		}
		if !imaging.LooksLikeImage(file.Head, file.Size) {
			fail(w, http.StatusBadRequest, "That file is not an image.")
			return
		}
		if file.SinkErr != nil { // writing the input failed
			s.logger.Printf("%s error: %v", errorTag(k), file.SinkErr)
			fail(w, http.StatusInternalServerError, "Processing failed")
			return
		}

		output := filepath.Join(workDir, k.output)
		args := append([]string{s.cfg.Processor, k.mode, file.Path, output}, flags...)
		var stderr string
		// One turn at a time: each of these is a Python that can take
		// minutes and more than a gigabyte.
		id := jobID(r)
		queued := time.Now()
		var started time.Time
		err := s.queue.RunFor(r.Context(), account.Sub, id, nil, func() error {
			started = time.Now()
			res, err := s.runner.Run(r.Context(), args...)
			stderr = res.Stderr
			return err
		})
		if err != nil {
			s.processFailed(w, r, k, err, stderr)
			return
		}
		w.Header().Set("Server-Timing", fmt.Sprintf("queue;dur=%d, process;dur=%d", started.Sub(queued).Milliseconds(), time.Since(started).Milliseconds()))

		info, err := os.Stat(output)
		if err != nil {
			s.logger.Printf("%s stderr: %s", k.logTag, stderr)
			fail(w, http.StatusInternalServerError, k.failed)
			return
		}
		if info.Size() > s.cfg.MaxOutputBytes {
			fail(w, http.StatusRequestEntityTooLarge, "Processed output is too large")
			return
		}
		out, err := os.Open(output)
		if err != nil {
			s.logger.Printf("%s error: %v", errorTag(k), err)
			fail(w, http.StatusInternalServerError, "Processing failed")
			return
		}
		defer out.Close()
		h := w.Header()
		h.Set("Content-Type", k.contentType)
		h.Set("Content-Disposition", imaging.ContentDisposition(k.disposition, file.Name, k.suffix))
		if k.csp != "" {
			h.Set("Content-Security-Policy", k.csp)
		}
		h.Set("Content-Length", strconv.FormatInt(info.Size(), 10))
		w.WriteHeader(http.StatusOK)
		_, _ = io.Copy(w, out)
	}
}

// processFailed is the route's catch.
func (s *Server) processFailed(w http.ResponseWriter, r *http.Request, k *processKind, err error, stderr string) {
	var low *queue.LowMemory
	switch {
	// A full queue is not a server fault: there is no room right now, and
	// the client is told when to come back.
	case errors.Is(err, queue.ErrDuplicate):
		fail(w, http.StatusConflict, "Job already in progress")
	case errors.As(err, &low):
		failRetry(w, http.StatusServiceUnavailable,
			"The server is waiting for memory headroom right now. Try again in a moment.", 30)
	case errors.Is(err, queue.ErrQueueFull):
		failRetry(w, http.StatusServiceUnavailable, "The machine is busy right now. Try again in a moment.", 30)
	case errors.Is(err, queue.ErrCancelled) || r.Context().Err() != nil:
		fail(w, 499, "Request cancelled")
	// What does not open is not an image: the client's error, a 400.
	case strings.Contains(stderr, "PIXELFORGE_NO_ES_UNA_IMAGEN"):
		fail(w, http.StatusBadRequest, "That file is not an image.")
	// An image that asks for more memory than it is lent is refused too:
	// a flat 8000×8000 PNG is 197 KB on disk and 64 megapixels.
	case strings.Contains(stderr, "PIXELFORGE_IMAGEN_DEMASIADO_GRANDE"):
		fail(w, http.StatusRequestEntityTooLarge,
			fmt.Sprintf("Image has too many pixels. Max %d megapixels.", imaging.Megapixels(s.cfg.MaxPixels)))
	default:
		s.logger.Printf("%s error: %v\n%s", errorTag(k), err, stderr)
		fail(w, http.StatusInternalServerError, "Processing failed")
	}
}

func errorTag(k *processKind) string {
	if k.mode == "removebg" {
		return "RemoveBG"
	}
	return "Vectorize"
}

// newJobDir creates TMP_DIR (0700, and forced to 0700) and a fresh
// TMP_DIR/<12 hex> (0700) for one job.
func (s *Server) newJobDir() (string, error) {
	if err := os.MkdirAll(s.cfg.TmpDir, 0o700); err != nil {
		return "", err
	}
	if err := os.Chmod(s.cfg.TmpDir, 0o700); err != nil {
		return "", err
	}
	var id [6]byte
	if _, err := rand.Read(id[:]); err != nil {
		return "", err
	}
	dir := filepath.Join(s.cfg.TmpDir, hex.EncodeToString(id[:]))
	if err := os.Mkdir(dir, 0o700); err != nil {
		return "", err
	}
	return dir, nil
}

// discardBody runs after the handler: the answer is flushed to the client,
// then what is left of the body (up to the upload limit) is read and thrown
// away, so a refused upload ends with its refusal rather than a reset.
func (s *Server) discardBody(r *http.Request, rc *http.ResponseController) {
	if r.ContentLength > drainLimit {
		return // Go closes the connection instead
	}
	_ = rc.Flush()
	_ = rc.SetReadDeadline(time.Now().Add(time.Minute))
	_, _ = io.Copy(io.Discard, io.LimitReader(r.Body, drainLimit))
}

// Only fixed-length random handles are tracked. Legacy clients without
// a handle use exactly the same admission, scheduling and cancellation.
func jobID(r *http.Request) string {
	id := r.Header.Get("X-PixelForge-Job")
	if len(id) != 32 {
		return ""
	}
	if _, err := hex.DecodeString(id); err != nil {
		return ""
	}
	return id
}

// Authenticate normally even for clients without a tag. A stale tab must
// not use another account's quota, upload directory or queue position.
func (s *Server) editorAccount(w http.ResponseWriter, r *http.Request) *session.Account {
	account, err := s.account(r)
	if err != nil {
		sessionUnavailable(w)
		return nil
	}
	if account == nil {
		fail(w, http.StatusUnauthorized, "Sign in to use this")
		return nil
	}
	if !s.sameOrigin(r) {
		rejectCrossOrigin(w)
		return nil
	}
	if tags := r.Header.Values("X-PixelForge-Editor"); len(tags) > 0 &&
		(len(tags) != 1 || !s.sessions.MatchesEditor(account.Sub, tags[0])) {
		fail(w, http.StatusPreconditionFailed, "Return to the account that opened this editor")
		return nil
	}
	return account
}

func (s *Server) jobStatus(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	account := s.editorAccount(w, r)
	if account == nil {
		return
	}
	phase := s.queue.Phase(account.Sub, jobID(r))
	if phase == "" {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	writeJSON(w, http.StatusOK, `{"phase":"`+phase+`"}`)
}
