package jsstr

import (
	"math"
	"testing"
)

func TestLen(t *testing.T) {
	cases := map[string]int{"": 0, "abc": 3, "ñ": 1, "🦊": 2, "🏖️": 3, "a🦊b": 4}
	for in, want := range cases {
		if got := Len(in); got != want {
			t.Errorf("Len(%q) = %d, want %d", in, got, want)
		}
	}
}

func TestTrim(t *testing.T) {
	cases := map[string]string{
		"  a  ":           "a",
		"\ufeffa\u2028":   "a",
		"\u0085a\u0085":   "\u0085a\u0085", // NEL is not JS whitespace
		"\u00a0\u3000x\t": "x",
	}
	for in, want := range cases {
		if got := Trim(in); got != want {
			t.Errorf("Trim(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSlice(t *testing.T) {
	for _, c := range []struct {
		in   string
		end  int
		want string
	}{{"abcdef", 3, "abc"}, {"ab🦊", 3, "ab�"}, {"ab🦊", 4, "ab🦊"}, {"ab", 10, "ab"}, {"x", 0, ""}} {
		if got := Slice(c.in, c.end); got != c.want {
			t.Errorf("Slice(%q, %d) = %q, want %q", c.in, c.end, got, c.want)
		}
	}
}

func TestLower(t *testing.T) {
	cases := map[string]string{"ANA@EXAMPLE.COM": "ana@example.com", "İ": "i̇", "ΟΔΟΣ": "οδος", "Σ": "σ"}
	for in, want := range cases {
		if got := Lower(in); got != want {
			t.Errorf("Lower(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestNumber(t *testing.T) {
	cases := map[string]float64{
		"": 0, "  ": 0, "12": 12, " 12 ": 12, "1.5": 1.5, "1e3": 1000, "0x10": 16, "0o7": 7, "0b11": 3,
		"-0": math.Copysign(0, -1), "+5": 5, ".5": 0.5, "5.": 5, "Infinity": math.Inf(1), "-Infinity": math.Inf(-1),
		"0x1ffffffffffffffff": 36893488147419103232,
	}
	for in, want := range cases {
		if got := Number(in); got != want {
			t.Errorf("Number(%q) = %v, want %v", in, got, want)
		}
	}
	for _, in := range []string{"abc", "1_000", "0x", "-0x10", "inf", "NaN", "1e", ".", "--1", "١", "12px"} {
		if got := Number(in); !math.IsNaN(got) {
			t.Errorf("Number(%q) = %v, want NaN", in, got)
		}
	}
	if !IsSafeInteger(9007199254740991) || IsSafeInteger(9007199254740992) || IsSafeInteger(1.5) {
		t.Error("IsSafeInteger")
	}
}

func TestFormatNumber(t *testing.T) {
	cases := map[float64]string{0: "0", math.Copysign(0, -1): "0", 1: "1", 1.5: "1.5", 1764660000000: "1764660000000",
		1e21: "1e+21", 1.5e-7: "1.5e-7", 123456789012345680000: "123456789012345680000", 0.000001: "0.000001"}
	for in, want := range cases {
		if got := FormatNumber(in); got != want {
			t.Errorf("FormatNumber(%v) = %q, want %q", in, got, want)
		}
	}
}

func TestURIComponent(t *testing.T) {
	if got := EncodeURIComponent(`{"a":"é 🦊/!*'()~-_."}`); got != "%7B%22a%22%3A%22%C3%A9%20%F0%9F%A6%8A%2F!*'()~-_.%22%7D" {
		t.Errorf("encode: %s", got)
	}
	for in, want := range map[string]string{"a%20b": "a b", "%C3%A9": "é", "%2F%3b": "/;", "plain": "plain", "%F0%9F%A6%8A": "🦊"} {
		if got, err := DecodeURIComponent(in); err != nil || got != want {
			t.Errorf("decode %q: %q %v", in, got, err)
		}
	}
	for _, in := range []string{"%", "%2", "%zz", "%C3", "%C3%28", "%ED%A0%80", "%C0%AF", "%FF"} {
		if _, err := DecodeURIComponent(in); err == nil {
			t.Errorf("decode %q must throw", in)
		}
	}
}

func TestQuote(t *testing.T) {
	if got := Quote("a\"\\\b\f\n\r\t\x01\x7f<>&\u2028é"); got != `"a\"\\\b\f\n\r\t\u0001`+"\x7f<>&\u2028é\"" {
		t.Errorf("got %s", got)
	}
}
