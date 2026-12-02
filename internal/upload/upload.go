// Package upload is src/lib/multipart.ts: the multipart/form-data body of
// the two process routes, with busboy's limits and its way of telling files
// from fields, but streamed: the file goes to disk as it arrives instead of
// being held in memory (Node kept several 50 MiB copies of it).
//
// Limits, as Node configured busboy: one file of less than 50 MiB (busboy
// stops at exactly the limit, so 50 MiB itself is too large), 20 fields of
// at most 4096 bytes each (longer values are cut, not refused), 21 parts
// (busboy counts the closing delimiter of each part and complains on the
// 21st, so 21 parts are already too many).
package upload

import (
	"bytes"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"strings"

	"github.com/Ulzuhan/pixelforge/internal/config"
)

// Limits are busboy's limits.
type Limits struct {
	FileSize  int64
	Files     int
	Fields    int
	FieldSize int
	Parts     int
}

// NodeLimits are the ones the Node routes used.
var NodeLimits = Limits{FileSize: config.MaxUploadBytes, Files: 1, Fields: 20, FieldSize: 4096, Parts: 21}

// Error is a MultipartError: the status (400 or 413) and the message the
// route answers with.
type Error struct {
	Status  int
	Message string
}

func (e *Error) Error() string { return e.Message }

func fail(status int, message string) *Error { return &Error{Status: status, Message: message} }

// File is the uploaded file: its name (`info.filename || "image"`), its type
// as File.type, its size and first bytes, and where it was written.
type File struct {
	Name string
	Type string
	Size int64
	// Head is up to the first 12 bytes, for the magic-number check.
	Head []byte
	// Path is where the bytes are, "" if the sink could not be opened.
	Path string
	// SinkErr is why the sink could not be opened. The route reports it
	// where Node would have failed to write the file (after validating).
	SinkErr error
}

// Form is the FormData the routes read: the fields (FormData.set: the last
// value of a name wins) and the file.
type Form struct {
	Fields map[string]string
	File   *File
}

// Get is formData.get(name) for a field: the value and whether it is set.
func (f *Form) Get(name string) (string, bool) {
	v, ok := f.Fields[name]
	return v, ok
}

// Sink opens where the file named name is written. It returns the writer and
// the path, or an error (the parse goes on discarding the bytes).
type Sink func(name string) (w io.WriteCloser, path string, err error)

// Parse is parseMultipart(request). The body must be read by nothing else
// meanwhile. What follows a refusal is left unread: the route answers first
// and discards the rest afterwards, as Node's busboy kept consuming it.
func Parse(r *http.Request, limits Limits, sink Sink) (*Form, *Error) {
	contentType := strings.Join(r.Header.Values("Content-Type"), ", ")
	if !strings.HasPrefix(strings.ToLower(contentType), "multipart/form-data;") {
		return nil, fail(400, "Expected multipart/form-data")
	}
	ct, ok := parseContentType(contentType)
	boundary, hasBoundary := ct.Params["boundary"]
	if !ok || ct.Type != "multipart" || ct.Subtype != "form-data" || !hasBoundary {
		return nil, fail(400, "Malformed multipart body")
	}
	body := &recordingReader{r: r.Body}
	p := &parser{limits: limits, sink: sink, form: &Form{Fields: map[string]string{}}}
	err := p.run(multipart.NewReader(body, boundary))
	if p.file != nil && p.file.w != nil {
		p.file.w.Close()
	}
	if err == nil && p.failure == nil {
		if p.tooLarge {
			err = fail(413, "File too large. Max 50MB.")
		} else if !p.fileSeen {
			err = fail(400, "No file provided")
		}
	}
	if p.failure != nil {
		err = p.failure
	}
	if err != nil {
		if body.err != nil && err.Status == 400 && err.Message == "Malformed multipart body" {
			err = fail(400, "Invalid request body")
		}
		return nil, err
	}
	return p.form, nil
}

// recordingReader remembers a read error of the body itself (the client went
// away mid-upload), which Node reported as "Invalid request body".
type recordingReader struct {
	r   io.Reader
	err error
}

func (b *recordingReader) Read(p []byte) (int, error) {
	n, err := b.r.Read(p)
	if err != nil && !errors.Is(err, io.EOF) && b.err == nil {
		b.err = err
	}
	return n, err
}

type parser struct {
	limits Limits
	sink   Sink
	form   *Form

	parts, files, fields int
	fileSeen, tooLarge   bool
	failure              *Error // the first fail() wins
	file                 *openFile
}

type openFile struct {
	w    io.WriteCloser
	meta *File
}

func (p *parser) fail(status int, message string) {
	if p.failure == nil {
		p.failure = fail(status, message)
	}
}

// run walks the parts. It returns the Malformed error when the multipart
// structure breaks. A refusal goes to p.failure and ends the walk: busboy
// answered the first one, and nothing after it could change the answer. The
// size limit is not a refusal yet: busboy only reported it at the end, so the
// walk goes on and a later refusal still wins over it.
func (p *parser) run(mr *multipart.Reader) *Error {
	for {
		// Raw: busboy never decoded Content-Transfer-Encoding.
		part, err := mr.NextRawPart()
		// Exactly io.EOF is the final delimiter; a body that ends before it
		// comes back as a wrapped EOF ("Unexpected end of form" in busboy).
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fail(400, "Malformed multipart body")
		}
		if err := p.part(part); err != nil {
			return err
		}
		// The delimiter after this part: busboy's `++parts === partsLimit`.
		p.parts++
		if p.parts == p.limits.Parts {
			p.fail(400, "Too many multipart parts")
			return nil
		}
		if p.failure != nil {
			// Already refused (every refusal but the size is a 400, and
			// that one waits for the end): nothing after it can change the
			// answer.
			return nil
		}
	}
}

// part handles one part as busboy's header callback and data handler did.
func (p *parser) part(part *multipart.Part) *Error {
	discard := func() *Error {
		if _, err := io.Copy(io.Discard, part); err != nil {
			return fail(400, "Malformed multipart body")
		}
		return nil
	}
	rawDisp := part.Header["Content-Disposition"]
	if len(rawDisp) == 0 {
		return discard()
	}
	disp, ok := parseDisposition(rawDisp[0])
	if !ok || disp.Type != "form-data" {
		return discard()
	}
	name, hasName := disp.Params["name"]
	hasName = hasName && name != ""
	var filename string
	hasFilename := false
	if v := disp.Params["filename*"]; v != "" {
		filename, hasFilename = v, true
	} else if v := disp.Params["filename"]; v != "" {
		filename, hasFilename = v, true
	}
	if hasFilename {
		filename = basename(filename)
	}
	partType, charset := "text/plain", "utf8"
	if raw := part.Header["Content-Type"]; len(raw) > 0 {
		if ct, ok := parseContentType(raw[0]); ok {
			partType = ct.Type + "/" + ct.Subtype
			if cs, ok := ct.Params["charset"]; ok {
				charset = strings.ToLower(cs)
			}
		}
	}

	if partType == "application/octet-stream" || hasFilename {
		// A refusal ends the walk: the rest of the body is the route's to
		// discard after answering.
		if p.files == p.limits.Files {
			p.fail(400, "Only one file is allowed")
			return nil
		}
		p.files++
		if !hasName || name != "file" {
			p.fail(400, "Unexpected file field")
			return nil
		}
		return p.readFile(part, filename, partType)
	}

	if p.fields == p.limits.Fields {
		p.fail(400, "Too many fields")
		return nil
	}
	p.fields++
	var value bytes.Buffer
	if _, err := io.CopyN(&value, part, int64(p.limits.FieldSize)); err != nil && !errors.Is(err, io.EOF) {
		return fail(400, "Malformed multipart body")
	}
	if err := discard(); err != nil {
		return err
	}
	if !hasName {
		name = "undefined" // FormData.set(undefined, …)
	}
	if name == "file" {
		p.fail(400, "Invalid file field")
		return nil
	}
	p.form.Fields[name] = decodeField(value.Bytes(), charset)
	return nil
}

// readFile streams the file part to the sink, up to the size limit (reaching
// it exactly is already too large, as in busboy) and discards the rest.
func (p *parser) readFile(part *multipart.Part, filename, partType string) *Error {
	p.fileSeen = true
	if filename == "" {
		filename = "image"
	}
	meta := &File{Name: filename, Type: fileType(partType)}
	w, path, err := p.sink(filename)
	if err != nil {
		meta.SinkErr = err
		w = nil
	} else {
		meta.Path = path
	}
	p.file = &openFile{w: w, meta: meta}

	buf := make([]byte, 64*1024)
	for {
		n, rerr := part.Read(buf)
		if n > 0 && !p.tooLarge {
			chunk := buf[:n]
			if room := p.limits.FileSize - meta.Size; int64(len(chunk)) >= room {
				chunk = chunk[:room]
				p.tooLarge = true
			}
			if len(meta.Head) < 12 {
				meta.Head = append(meta.Head, chunk[:min(len(chunk), 12-len(meta.Head))]...)
			}
			meta.Size += int64(len(chunk))
			if p.file.w != nil {
				if _, err := p.file.w.Write(chunk); err != nil {
					meta.SinkErr = err
					p.file.w.Close()
					p.file.w = nil
				}
			}
		}
		if errors.Is(rerr, io.EOF) {
			break
		}
		if rerr != nil {
			return fail(400, "Malformed multipart body")
		}
	}
	if p.file.w != nil {
		if err := p.file.w.Close(); err != nil && meta.SinkErr == nil {
			meta.SinkErr = err
		}
		p.file.w = nil
	}
	if !p.tooLarge {
		p.form.File = meta
	}
	return nil
}

// fileType is what `new File([...], name, {type})` keeps of busboy's
// mimeType: lower-case, or "" if it has characters outside U+0020–U+007E
// (busboy's tokens never do).
func fileType(t string) string {
	for i := 0; i < len(t); i++ {
		if t[i] < 0x20 || t[i] > 0x7e {
			return ""
		}
	}
	return strings.ToLower(t)
}
