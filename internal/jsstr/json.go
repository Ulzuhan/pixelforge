package jsstr

import (
	"strings"
)

// Quote is JSON.stringify for a string: `"` and `\` escaped, \b \t \n \f \r
// short, every other control character as \u00xx (lower-case hex), and
// nothing else touched. encoding/json differs on U+2028/U+2029 and, by
// default, on < > &; a session cookie must be the same bytes Node signs.
func Quote(s string) string {
	const hex = "0123456789abcdef"
	var b strings.Builder
	b.Grow(len(s) + 2)
	b.WriteByte('"')
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch c {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\b':
			b.WriteString(`\b`)
		case '\t':
			b.WriteString(`\t`)
		case '\n':
			b.WriteString(`\n`)
		case '\f':
			b.WriteString(`\f`)
		case '\r':
			b.WriteString(`\r`)
		default:
			if c < 0x20 {
				b.WriteString(`\u00`)
				b.WriteByte(hex[c>>4])
				b.WriteByte(hex[c&15])
			} else {
				b.WriteByte(c)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}

// Object writes a JSON object with its keys in the given order, as
// JSON.stringify does for an object literal. Values are strings (quoted),
// float64 (FormatNumber; NaN and ±Infinity become null), bool, nil (null), or
// Raw (written as is). A key whose value is Undefined is left out.
func Object(pairs ...Pair) string {
	var b strings.Builder
	b.WriteByte('{')
	first := true
	for _, p := range pairs {
		if _, skip := p.Value.(undefined); skip {
			continue
		}
		if !first {
			b.WriteByte(',')
		}
		first = false
		b.WriteString(Quote(p.Key))
		b.WriteByte(':')
		switch v := p.Value.(type) {
		case string:
			b.WriteString(Quote(v))
		case float64:
			if IsFinite(v) {
				b.WriteString(FormatNumber(v))
			} else {
				b.WriteString("null")
			}
		case int:
			b.WriteString(FormatNumber(float64(v)))
		case bool:
			if v {
				b.WriteString("true")
			} else {
				b.WriteString("false")
			}
		case Raw:
			b.WriteString(string(v))
		case nil:
			b.WriteString("null")
		default:
			panic("jsstr.Object: unsupported value")
		}
	}
	b.WriteByte('}')
	return b.String()
}

// Pair is one key of Object.
type Pair struct {
	Key   string
	Value any
}

// Raw is JSON written as it is.
type Raw string

type undefined struct{}

// Undefined is a value JSON.stringify leaves out of an object.
var Undefined any = undefined{}
