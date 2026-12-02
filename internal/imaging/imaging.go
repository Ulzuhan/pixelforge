// Package imaging holds the cheap checks of src/lib/imagen.ts and the
// process routes: whether an upload even looks like an image, which uploads
// are accepted by type or name, and the download name that comes back.
package imaging

import (
	"bytes"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/Ulzuhan/pixelforge/internal/jsstr"
)

// signatures are the FIRMAS of imagen.ts.
var signatures = [][]byte{
	{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a}, // PNG
	{0xff, 0xd8, 0xff},       // JPEG
	{0x47, 0x49, 0x46, 0x38}, // GIF
	{0x42, 0x4d},             // BMP
	{0x49, 0x49, 0x2a, 0x00}, // TIFF, little-endian
	{0x4d, 0x4d, 0x00, 0x2a}, // TIFF, big-endian
}

// LooksLikeImage is pareceImagen(datos) given the first bytes and the size:
// at least 12 bytes and a known signature. Not a substitute for PIL opening
// it; it is the cheap filter that spares a Python process for garbage.
func LooksLikeImage(head []byte, size int64) bool {
	if size < 12 || len(head) < 12 {
		return false
	}
	for _, sig := range signatures {
		if bytes.HasPrefix(head, sig) {
			return true
		}
	}
	// WebP has no contiguous signature: "RIFF", four size bytes, "WEBP".
	// (toString("ascii") drops each byte's high bit, and so does this.)
	return ascii(head[0:4]) == "RIFF" && ascii(head[8:12]) == "WEBP"
}

func ascii(b []byte) string {
	out := make([]byte, len(b))
	for i, c := range b {
		out[i] = c & 0x7f
	}
	return string(out)
}

// validTypes are the declared types the routes accept.
var validTypes = []string{"image/png", "image/jpeg", "image/jpg", "image/webp", "image/bmp", "image/tiff"}

var imageExt = regexp.MustCompile(`(?i)\.(png|jpe?g|webp|bmp|tiff?)$`)

// Accepted is `validTypes.includes(file.type) || /\.(png|jpe?g|webp|bmp|tiff?)$/i.test(file.name)`.
func Accepted(fileType, name string) bool {
	for _, t := range validTypes {
		if fileType == t {
			return true
		}
	}
	return imageExt.MatchString(name)
}

// InputExt is the extension of the saved input: the name's own (case kept)
// when it is an image one, else ".png".
func InputExt(name string) string {
	if m := imageExt.FindString(name); m != "" {
		return m
	}
	return ".png"
}

var lastExt = regexp.MustCompile(`\.[^.]+$`)

// ContentDisposition is cabeceraNombre(nombre, sufijo) with its disposition
// ("inline" for the PNG, "attachment" for the SVG): RFC 6266, an ASCII-only
// `filename=` and the real name in `filename*=UTF-8”`.
//
// The base is the name without its last extension, control characters,
// quotes, backslashes and slashes turned into "_", trimmed and cut to 80
// UTF-16 units (JavaScript's slice), or "image". Where the cut splits a
// surrogate pair, Node kept half of it and then encodeURIComponent threw (a
// 500 after the work was done); here that half is U+FFFD. Declared.
func ContentDisposition(disposition, name, suffix string) string {
	base := lastExt.ReplaceAllString(name, "")
	base = strings.Map(func(r rune) rune {
		if r <= 0x1f || r == 0x7f || r == '"' || r == '\\' || r == '/' {
			return '_'
		}
		return r
	}, base)
	base = jsstr.Slice(jsstr.Trim(base), 80)
	if base == "" {
		base = "image"
	}

	// Fallback: printable ASCII only, one "_" per UTF-16 unit replaced.
	var fallback strings.Builder
	for _, r := range base {
		switch {
		case r >= 0x20 && r <= 0x7e:
			fallback.WriteRune(r)
		case r >= 0x10000:
			fallback.WriteString("__")
		default:
			fallback.WriteByte('_')
		}
	}
	fallback.WriteString(suffix)

	// encodeURIComponent leaves !'()* alone; they are not attr-chars in RFC
	// 5987, so they are encoded too.
	encoded := jsstr.EncodeURIComponent(base + suffix)
	var real strings.Builder
	for i := 0; i < len(encoded); i++ {
		switch c := encoded[i]; c {
		case '\'', '(', ')', '!', '*':
			real.WriteString("%" + strings.ToUpper(strconv.FormatInt(int64(c), 16)))
		default:
			real.WriteByte(c)
		}
	}
	return disposition + `; filename="` + fallback.String() + `"; filename*=UTF-8''` + real.String()
}

// Megapixels is megapixeles(): Math.round(MAX_PIXELS / 1e6).
func Megapixels(maxPixels int64) int64 {
	return int64(math.Floor(float64(maxPixels)/1_000_000 + 0.5))
}
