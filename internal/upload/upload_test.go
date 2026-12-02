package upload

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The cases were checked against Node's busboy route (same status and
// message) when the port was written; they pin its semantics here.

const boundary = "XyZbOuNdArY"

var png = []byte("\x89PNG\r\n\x1a\n0000000000000000")

func part(headers []string, body []byte) []byte {
	var b bytes.Buffer
	fmt.Fprintf(&b, "--%s\r\n%s\r\n\r\n", boundary, strings.Join(headers, "\r\n"))
	b.Write(body)
	b.WriteString("\r\n")
	return b.Bytes()
}

func file(name, filename, ctype string, data []byte) []byte {
	h := []string{fmt.Sprintf(`Content-Disposition: form-data; name="%s"; filename="%s"`, name, filename)}
	if ctype != "" {
		h = append(h, "Content-Type: "+ctype)
	}
	return part(h, data)
}

func field(name, value string, extra ...string) []byte {
	return part(append([]string{fmt.Sprintf(`Content-Disposition: form-data; name="%s"`, name)}, extra...), []byte(value))
}

func fields(n int) [][]byte {
	out := make([][]byte, n)
	for i := range out {
		out[i] = field(fmt.Sprintf("f%d", i), "v")
	}
	return out
}

func body(parts ...[]byte) []byte {
	return append(bytes.Join(parts, nil), []byte("--"+boundary+"--\r\n")...)
}

type sinkRecorder struct {
	dir   string
	names []string
}

func (s *sinkRecorder) sink(name string) (io.WriteCloser, string, error) {
	s.names = append(s.names, name)
	p := filepath.Join(s.dir, fmt.Sprintf("input%d", len(s.names)))
	f, err := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	return f, p, err
}

func parse(t *testing.T, raw []byte, contentType string) (*Form, *Error, *sinkRecorder) {
	t.Helper()
	if contentType == "" {
		contentType = "multipart/form-data; boundary=" + boundary
	}
	r := httptest.NewRequest(http.MethodPost, "/api/removebg", bytes.NewReader(raw))
	r.Header.Set("Content-Type", contentType)
	rec := &sinkRecorder{dir: t.TempDir()}
	form, err := Parse(r, NodeLimits, rec.sink)
	return form, err, rec
}

func flat(parts ...[][]byte) [][]byte {
	var out [][]byte
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

func TestRefusals(t *testing.T) {
	cases := []struct {
		name   string
		raw    []byte
		status int
		msg    string
	}{
		{"20 fields + file is 21 parts: too many", body(flat(fields(20), [][]byte{file("file", "x.png", "image/png", png)})...), 400, "Too many multipart parts"},
		{"file + 20 fields", body(flat([][]byte{file("file", "x.png", "image/png", png)}, fields(20))...), 400, "Too many multipart parts"},
		{"21 fields", body(flat(fields(21), [][]byte{file("file", "x.png", "image/png", png)})...), 400, "Too many fields"},
		{"two files", body(file("file", "a.png", "image/png", png), file("file", "b.png", "image/png", png)), 400, "Only one file is allowed"},
		{"a file under another name", body(file("otro", "a.png", "image/png", png)), 400, "Unexpected file field"},
		{"a field named file", body(file("file", "a.png", "image/png", png), field("file", "texto")), 400, "Invalid file field"},
		{"filename=\"\" is a field", body(part([]string{`Content-Disposition: form-data; name="file"; filename=""`}, png)), 400, "Invalid file field"},
		{"no file", body(field("model", "u2net")), 400, "No file provided"},
		{"no closing boundary", file("file", "x.png", "image/png", png), 400, "Malformed multipart body"},
		{"empty body", nil, 400, "Malformed multipart body"},
		{"no boundary at all", []byte("x"), 400, "Malformed multipart body"},
		{"only the closing boundary", []byte("--" + boundary + "--"), 400, "No file provided"},
		{"malformed part header", body([]byte("--" + boundary + "\r\nno colon here\r\n\r\nx\r\n")), 400, "Malformed multipart body"},
	}
	for _, c := range cases {
		_, err, _ := parse(t, c.raw, "")
		if err == nil || err.Status != c.status || err.Message != c.msg {
			t.Errorf("%s: got %+v, want %d %q", c.name, err, c.status, c.msg)
		}
	}
}

func TestContentTypes(t *testing.T) {
	for ct, msg := range map[string]string{
		"":                                  "Expected multipart/form-data",
		"text/plain":                        "Expected multipart/form-data",
		"multipart/form-data":               "Expected multipart/form-data",
		"multipart/form-data; boundary=":    "Malformed multipart body",
		"multipart/form-data; charset=x":    "Malformed multipart body",
		"multipart/form-data;  boundary=\"": "Malformed multipart body",
	} {
		r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader("x"))
		if ct != "" {
			r.Header.Set("Content-Type", ct)
		}
		_, err := Parse(r, NodeLimits, nil)
		if err == nil || err.Status != 400 || err.Message != msg {
			t.Errorf("%q: got %+v, want %q", ct, err, msg)
		}
	}
	// Quoted boundary, upper-case type: accepted.
	form, err, _ := parse(t, body(file("file", "x.png", "image/png", png)), `MULTIPART/FORM-DATA; boundary="`+boundary+`"`)
	if err != nil || form.File == nil {
		t.Errorf("quoted boundary: %+v", err)
	}
}

func TestFileSizeLimitIsExclusive(t *testing.T) {
	limits := NodeLimits
	limits.FileSize = 64
	for size, tooLarge := range map[int]bool{63: false, 64: true, 65: true} {
		raw := body(file("file", "x.png", "image/png", bytes.Repeat([]byte{1}, size)))
		r := httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(raw))
		r.Header.Set("Content-Type", "multipart/form-data; boundary="+boundary)
		rec := &sinkRecorder{dir: t.TempDir()}
		form, err := Parse(r, limits, rec.sink)
		if tooLarge {
			if err == nil || err.Status != 413 || err.Message != "File too large. Max 50MB." {
				t.Errorf("%d bytes: %+v, want 413", size, err)
			}
			continue
		}
		if err != nil || form.File.Size != int64(size) {
			t.Errorf("%d bytes: %+v", size, err)
		}
	}
	// A later refusal still wins over the size, as busboy answered the size
	// only at the end.
	raw := body(file("file", "x.png", "image/png", bytes.Repeat([]byte{1}, 100)), file("otro", "y.png", "", png))
	r := httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(raw))
	r.Header.Set("Content-Type", "multipart/form-data; boundary="+boundary)
	if _, err := Parse(r, limits, (&sinkRecorder{dir: t.TempDir()}).sink); err == nil || err.Status != 400 {
		t.Errorf("got %+v, want the 400 of the second file", err)
	}
}

func TestStreamsTheFileToTheSink(t *testing.T) {
	data := bytes.Repeat([]byte("0123456789"), 20000)
	copy(data, png)
	form, err, rec := parse(t, body(field("model", "u2netp"), file("file", "foto.PNG", "IMAGE/PNG", data)), "")
	if err != nil {
		t.Fatal(err)
	}
	f := form.File
	if f.Name != "foto.PNG" || f.Type != "image/png" || f.Size != int64(len(data)) || !bytes.Equal(f.Head, data[:12]) {
		t.Errorf("file %+v", f)
	}
	written, _ := os.ReadFile(f.Path)
	if !bytes.Equal(written, data) {
		t.Error("the sink must hold the whole file")
	}
	if info, _ := os.Stat(f.Path); info.Mode().Perm() != 0o600 {
		t.Errorf("mode %o", info.Mode().Perm())
	}
	if v, _ := form.Get("model"); v != "u2netp" || len(rec.names) != 1 {
		t.Errorf("model %q, sinks %v", v, rec.names)
	}
}

func TestNamesTypesAndFields(t *testing.T) {
	cases := []struct {
		name     string
		part     []byte
		fileName string
		fileType string
	}{
		{"path stripped (busboy's basename)", file("file", `C:\\fotos\\b.png`, "image/png", png), "b.png", "image/png"},
		{"no Content-Type is text/plain", file("file", "x.jpg", "", png), "x.jpg", "text/plain"},
		{"malformed Content-Type is text/plain", file("file", "x", "image/png;;x", png), "x", "text/plain"},
		{"octet-stream without filename is a file", part([]string{`Content-Disposition: form-data; name="file"`, "Content-Type: application/octet-stream"}, png), "image", "application/octet-stream"},
		{"filename* wins and is decoded", part([]string{`Content-Disposition: form-data; name="file"; filename="plain.png"; filename*=UTF-8''dise%C3%B1o.png`}, png), "diseño.png", "text/plain"},
		// Declared difference: a raw UTF-8 name is UTF-8 (busboy read latin1).
		{"raw UTF-8 name", file("file", "diseño.png", "image/png", png), "diseño.png", "image/png"},
		{"raw latin1 name stays latin1", file("file", "dise\xf1o.png", "image/png", png), "diseño.png", "image/png"},
		{"a name that is only a directory", file("file", "dir/", "image/png", png), "image", "image/png"},
	}
	for _, c := range cases {
		form, err, _ := parse(t, body(c.part), "")
		if err != nil {
			t.Errorf("%s: %+v", c.name, err)
			continue
		}
		if form.File.Name != c.fileName || form.File.Type != c.fileType {
			t.Errorf("%s: name %q type %q, want %q %q", c.name, form.File.Name, form.File.Type, c.fileName, c.fileType)
		}
	}

	// Fields: cut at 4096 bytes, last value wins, charset honoured, a part
	// without disposition (or not form-data) skipped, a nameless field kept
	// as "undefined".
	long := strings.Repeat("a", 5000)
	form, err, _ := parse(t, body(
		field("model", "u2net"), field("model", long),
		field("latin", "\xe9t\xe9", "Content-Type: text/plain; charset=latin1"),
		part([]string{"Content-Type: text/plain"}, []byte("zzz")),
		part([]string{`Content-Disposition: attachment; name="skip"`}, []byte("zzz")),
		part([]string{`Content-Disposition: form-data`}, []byte("anon")),
		file("file", "x.png", "image/png", png),
	), "")
	if err != nil {
		t.Fatal(err)
	}
	if v, _ := form.Get("model"); v != long[:4096] {
		t.Errorf("model has %d bytes, want 4096", len(v))
	}
	if v, _ := form.Get("latin"); v != "été" {
		t.Errorf("latin %q", v)
	}
	if _, ok := form.Get("skip"); ok {
		t.Error("a non form-data part is skipped")
	}
	if v, _ := form.Get("undefined"); v != "anon" {
		t.Errorf("nameless field %q", v)
	}
}

type failingReader struct{ data []byte }

func (f *failingReader) Read(p []byte) (int, error) {
	if len(f.data) == 0 {
		return 0, errors.New("connection reset")
	}
	n := copy(p, f.data)
	f.data = f.data[n:]
	return n, nil
}

func TestClientGoneIsInvalidBody(t *testing.T) {
	raw := file("file", "x.png", "image/png", png)
	r := httptest.NewRequest(http.MethodPost, "/", &failingReader{data: raw[:len(raw)-4]})
	r.Header.Set("Content-Type", "multipart/form-data; boundary="+boundary)
	_, err := Parse(r, NodeLimits, (&sinkRecorder{dir: t.TempDir()}).sink)
	if err == nil || err.Status != 400 || err.Message != "Invalid request body" {
		t.Errorf("got %+v", err)
	}
}

func TestSinkFailureIsReportedNotFatal(t *testing.T) {
	r := httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(body(file("file", "x.png", "image/png", png), field("model", "u2net"))))
	r.Header.Set("Content-Type", "multipart/form-data; boundary="+boundary)
	form, err := Parse(r, NodeLimits, func(string) (io.WriteCloser, string, error) { return nil, "", errors.New("disk full") })
	if err != nil {
		t.Fatal(err)
	}
	if form.File == nil || form.File.Path != "" || form.File.SinkErr == nil || form.File.Size != int64(len(png)) {
		t.Errorf("file %+v", form.File)
	}
	if v, _ := form.Get("model"); v != "u2net" {
		t.Error("parsing goes on after the sink fails")
	}
}
