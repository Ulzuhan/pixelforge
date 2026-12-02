package upload

import (
	"encoding/base64"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/Ulzuhan/pixelforge/internal/jsstr"
)

// The parsers of busboy 1.6 (lib/utils.js) for Content-Type and
// Content-Disposition, which decide what Node considered a file, its name and
// its type. They work on the header's bytes, as busboy did on its latin1
// string (one character per byte).

func isToken(c byte) bool {
	if c >= 0x80 || c <= 0x20 || c == 0x7f {
		return false
	}
	return !strings.ContainsRune(`"(),/:;<=>?@[\]{}`, rune(c))
}

func isQDText(c byte) bool {
	if c >= 0x80 {
		return true
	}
	return c == '\t' || (c >= 0x20 && c != '"' && c != '\\' && c != 0x7f)
}

func isCharset(c byte) bool {
	if c >= 0x80 {
		return false
	}
	return isAlnum(c) || strings.IndexByte("!#$%&+-^_`{}~", c) >= 0
}

func isExtendedValue(c byte) bool {
	if c >= 0x80 {
		return false
	}
	return isAlnum(c) || strings.IndexByte("!#$&+-.^_`|~", c) >= 0
}

func isAlnum(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

func hexValue(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c >= 'a' && c <= 'f':
		return int(c-'a') + 10
	case c >= 'A' && c <= 'F':
		return int(c-'A') + 10
	}
	return -1
}

// contentType is busboy's parseContentType: type and subtype lower-cased,
// params with lower-cased names (the first of each kept). ok=false for
// anything malformed, which busboy treated as no Content-Type at all.
type contentType struct {
	Type, Subtype string
	Params        map[string]string
}

func parseContentType(s string) (contentType, bool) {
	if s == "" {
		return contentType{}, false
	}
	i := 0
	for ; i < len(s); i++ {
		if !isToken(s[i]) {
			if s[i] != '/' || i == 0 {
				return contentType{}, false
			}
			break
		}
	}
	if i == len(s) {
		return contentType{}, false
	}
	ct := contentType{Type: strings.ToLower(s[:i]), Params: map[string]string{}}
	i++
	subStart := i
	for ; i < len(s); i++ {
		if !isToken(s[i]) {
			if i == subStart {
				return contentType{}, false
			}
			if !parseParams(s, i, ct.Params) {
				return contentType{}, false
			}
			break
		}
	}
	if i == subStart {
		return contentType{}, false
	}
	ct.Subtype = strings.ToLower(s[subStart:i])
	return ct, true
}

// parseParams is parseContentTypeParams: `; name=token` or `; name="quoted"`,
// whitespace around the semicolons.
func parseParams(s string, i int, params map[string]string) bool {
	for i < len(s) {
		for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
			i++
		}
		if i == len(s) {
			break
		}
		if s[i] != ';' {
			return false
		}
		i++
		for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
			i++
		}
		if i == len(s) {
			return false
		}
		nameStart := i
		for ; i < len(s); i++ {
			if !isToken(s[i]) {
				if s[i] != '=' {
					return false
				}
				break
			}
		}
		if i == len(s) {
			return false
		}
		name := s[nameStart:i]
		i++
		if i == len(s) {
			return false
		}
		value, next, ok := paramValue(s, i)
		if !ok {
			return false
		}
		i = next
		name = strings.ToLower(name)
		if _, seen := params[name]; !seen {
			params[name] = value
		}
	}
	return true
}

// paramValue reads a quoted string (backslash escapes) or a token at s[i].
func paramValue(s string, i int) (value string, next int, ok bool) {
	if s[i] == '"' {
		i++
		var b strings.Builder
		escaping := false
		for ; i < len(s); i++ {
			c := s[i]
			if escaping {
				escaping = false
				if c == '\\' || c == '"' {
					b.WriteByte(c)
					continue
				}
				// Any other escaped character keeps its backslash, and must
				// still be qdtext.
				if !isQDText(c) {
					return "", 0, false
				}
				b.WriteByte('\\')
				b.WriteByte(c)
				continue
			}
			if c == '\\' {
				escaping = true
				continue
			}
			if c == '"' {
				return b.String(), i + 1, true
			}
			if !isQDText(c) {
				return "", 0, false
			}
			b.WriteByte(c)
		}
		return "", 0, false // no closing quote
	}
	start := i
	for ; i < len(s); i++ {
		if !isToken(s[i]) {
			if i == start {
				return "", 0, false
			}
			break
		}
	}
	return s[start:i], i, true
}

// disposition is busboy's parseDisposition with its default (null) parameter
// decoder: the type lower-cased and the params, `name*` ones decoded from
// their RFC 5987 charset.
//
// One declared difference: a plain (non-extended) value is read as UTF-8
// when its bytes are valid UTF-8, and as latin1 otherwise. Busboy always took
// it as latin1, so the UTF-8 name a browser sends ("diseño.png") came back
// garbled ("diseÃ±o") in the download's name.
type disposition struct {
	Type   string
	Params map[string]string
}

func parseDisposition(s string) (disposition, bool) {
	if s == "" {
		return disposition{}, false
	}
	d := disposition{Params: map[string]string{}}
	i := 0
	for ; i < len(s); i++ {
		if !isToken(s[i]) {
			if !parseDispositionParams(s, i, d.Params) {
				return disposition{}, false
			}
			break
		}
	}
	d.Type = strings.ToLower(s[:i])
	return d, true
}

func parseDispositionParams(s string, i int, params map[string]string) bool {
	for i < len(s) {
		for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
			i++
		}
		if i == len(s) {
			break
		}
		if s[i] != ';' {
			return false
		}
		i++
		for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
			i++
		}
		if i == len(s) {
			return false
		}
		nameStart := i
		for ; i < len(s); i++ {
			if !isToken(s[i]) {
				if s[i] == '=' {
					break
				}
				return false
			}
		}
		if i == len(s) {
			return false
		}
		name := s[nameStart:i]
		var value string
		if strings.HasSuffix(name, "*") {
			// Extended value: charset'language'percent-encoded.
			i++
			charsetStart := i
			for ; i < len(s); i++ {
				if !isCharset(s[i]) {
					if s[i] != '\'' {
						return false
					}
					break
				}
			}
			if i == len(s) {
				return false
			}
			charset := s[charsetStart:i]
			i++
			for ; i < len(s); i++ {
				if s[i] == '\'' {
					break
				}
			}
			if i == len(s) {
				return false
			}
			i++
			if i == len(s) {
				return false
			}
			var raw []byte
			high := false
			for ; i < len(s); i++ {
				c := s[i]
				if isExtendedValue(c) {
					raw = append(raw, c)
					continue
				}
				if c == '%' {
					if i+2 < len(s) && hexValue(s[i+1]) >= 0 && hexValue(s[i+2]) >= 0 {
						b := byte(hexValue(s[i+1])<<4 | hexValue(s[i+2]))
						raw = append(raw, b)
						if b >= 0x80 {
							high = true
						}
						i += 2
						continue
					}
					return false
				}
				break
			}
			decoded, ok := convertToUTF8(raw, charset, high)
			if !ok {
				return false
			}
			value = decoded
		} else {
			i++
			if i == len(s) {
				return false
			}
			raw, next, ok := paramValue(s, i)
			if !ok {
				return false
			}
			i = next
			value = plainValue(raw)
		}
		name = strings.ToLower(name)
		if _, seen := params[name]; !seen {
			params[name] = value
		}
	}
	return true
}

// plainValue is the declared difference above: UTF-8 when valid, latin1
// (busboy's reading) when not.
func plainValue(raw string) string {
	if utf8.ValidString(raw) {
		return raw
	}
	return jsstr.Latin1(raw)
}

// convertToUTF8 is busboy's getDecoder(charset)(data) for the charsets it
// names; an unknown one went to TextDecoder, and is refused here (the part
// is then skipped, as busboy did when TextDecoder threw).
func convertToUTF8(data []byte, charset string, high bool) (string, bool) {
	if len(data) == 0 {
		return "", true
	}
	switch strings.ToLower(charset) {
	case "utf-8", "utf8":
		if !high {
			return string(data), true
		}
		return jsstr.UTF8(data), true
	case "latin1", "ascii", "us-ascii", "iso-8859-1", "iso8859-1", "iso88591", "iso_8859-1",
		"windows-1252", "iso_8859-1:1987", "cp1252", "x-cp1252":
		return jsstr.Latin1(string(data)), true
	case "utf16le", "utf-16le", "ucs2", "ucs-2":
		units := make([]uint16, 0, len(data)/2)
		for i := 0; i+1 < len(data); i += 2 {
			units = append(units, uint16(data[i])|uint16(data[i+1])<<8)
		}
		return string(utf16.Decode(units)), true
	case "base64":
		return base64.StdEncoding.EncodeToString(data), true
	}
	return "", false
}

// decodeField is convertToUTF8(field, partCharset): a field's bytes in the
// charset its part declared (utf-8 by default).
func decodeField(data []byte, charset string) string {
	if s, ok := convertToUTF8(data, charset, true); ok {
		return s
	}
	return jsstr.UTF8(data)
}

// basename is busboy's: what follows the last / or \, and "" for "." and "..".
func basename(p string) string {
	if i := strings.LastIndexAny(p, `/\`); i >= 0 {
		p = p[i+1:]
	}
	if p == "." || p == ".." {
		return ""
	}
	return p
}
