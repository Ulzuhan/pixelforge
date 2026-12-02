package drain

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/Ulzuhan/pixelforge/internal/jsstr"
)

var (
	actionArg = regexp.MustCompile(`^(begin|status|resume)$`)
	leaseArg  = regexp.MustCompile(`^[a-f0-9]{32}$`)
)

// clientIdle is socket.setTimeout(2000) of drain-control.mjs.
const clientIdle = 2 * time.Second

// maxAnswer is the longest answer read (in UTF-16 units, as data.length).
const maxAnswer = 256

// Main is scripts/drain-control.mjs as `pixelforge drain ACTION LEASE`, with
// exactly its contract: args are the words after "drain"; it prints the
// server's JSON (re-serialised, one line) on stdout and returns 0 only when
// the server answered {"ok":true,...}; bad arguments, no directory, no
// answer within 2 s of silence, more than 256 characters or ok≠true are 2.
func Main(args []string, dir string, stdout, stderr io.Writer) int {
	if len(args) != 2 || !actionArg.MatchString(args[0]) || !leaseArg.MatchString(args[1]) {
		fmt.Fprintln(stderr, "Usage: pixelforge drain {begin|status|resume} LEASE")
		return 2
	}
	if dir == "" {
		fmt.Fprintln(stderr, "Private drain control is unavailable")
		return 2
	}
	out, err := Ask(filepath.Join(dir, SocketName), args[0]+" "+args[1])
	if err != nil {
		return 2
	}
	fmt.Fprintln(stdout, out)
	return 0
}

// Ask sends one request line and returns the answer re-serialised as
// JSON.stringify would, or an error for anything Main exits 2 on.
func Ask(socket, request string) (string, error) {
	conn, err := net.DialTimeout("unix", socket, clientIdle)
	if err != nil {
		return "", err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(clientIdle))
	if _, err := conn.Write([]byte(request + "\n")); err != nil {
		return "", err
	}
	var data []byte
	buf := make([]byte, 512)
	for {
		_ = conn.SetDeadline(time.Now().Add(clientIdle))
		n, err := conn.Read(buf)
		data = append(data, buf[:n]...)
		if units(data) > maxAnswer {
			return "", errors.New("answer too long")
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", err
		}
	}
	value, err := parseOrdered(jsstr.UTF8(data))
	if err != nil {
		return "", err
	}
	obj, isObject := value.(*object)
	if !isObject || obj.get("ok") != true {
		return "", errors.New("ok is not true")
	}
	return stringify(value), nil
}

// units is the length of the bytes decoded as UTF-8, in UTF-16 units. (A
// sequence cut between two reads decodes to U+FFFD there, as Node's
// chunk-by-chunk toString does.)
func units(b []byte) int { return len(utf16.Encode([]rune(jsstr.UTF8(b)))) }

// object is a JSON object with its key order, as JSON.parse builds one.
type object struct {
	keys   []string
	values map[string]any
}

func (o *object) get(k string) any { return o.values[k] }

// parseOrdered is JSON.parse keeping key order (a repeated key keeps its
// first position and its last value). Numbers are float64.
func parseOrdered(text string) (any, error) {
	dec := json.NewDecoder(strings.NewReader(text))
	dec.UseNumber()
	v, err := parseValue(dec)
	if err != nil {
		return nil, err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("unexpected data after JSON")
	}
	return v, nil
}

func parseValue(dec *json.Decoder) (any, error) {
	t, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch v := t.(type) {
	case json.Delim:
		switch v {
		case '{':
			o := &object{values: map[string]any{}}
			for dec.More() {
				kt, err := dec.Token()
				if err != nil {
					return nil, err
				}
				k, _ := kt.(string)
				val, err := parseValue(dec)
				if err != nil {
					return nil, err
				}
				if _, seen := o.values[k]; !seen {
					o.keys = append(o.keys, k)
				}
				o.values[k] = val
			}
			if _, err := dec.Token(); err != nil {
				return nil, err
			}
			return o, nil
		case '[':
			var list []any
			for dec.More() {
				val, err := parseValue(dec)
				if err != nil {
					return nil, err
				}
				list = append(list, val)
			}
			if _, err := dec.Token(); err != nil {
				return nil, err
			}
			return list, nil
		}
		return nil, errors.New("unexpected delimiter")
	case json.Number:
		return jsstr.Number(string(v)), nil
	default:
		return v, nil // string, bool, nil
	}
}

// stringify is JSON.stringify for what parseOrdered returns.
func stringify(v any) string {
	switch x := v.(type) {
	case *object:
		var b bytes.Buffer
		b.WriteByte('{')
		for i, k := range x.keys {
			if i > 0 {
				b.WriteByte(',')
			}
			b.WriteString(jsstr.Quote(k))
			b.WriteByte(':')
			b.WriteString(stringify(x.values[k]))
		}
		b.WriteByte('}')
		return b.String()
	case []any:
		parts := make([]string, len(x))
		for i, e := range x {
			parts[i] = stringify(e)
		}
		return "[" + strings.Join(parts, ",") + "]"
	case string:
		return jsstr.Quote(x)
	case float64:
		if !jsstr.IsFinite(x) {
			return "null"
		}
		return jsstr.FormatNumber(x)
	case bool:
		if x {
			return "true"
		}
		return "false"
	}
	return "null"
}
