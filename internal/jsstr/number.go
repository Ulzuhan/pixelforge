package jsstr

import (
	"math"
	"math/big"
	"strconv"
	"strings"
)

// Number is JavaScript's Number(string): what the Node server applied to
// every numeric environment variable and to the vectorize settings. The rules
// that matter in practice:
//
//   - surrounding whitespace is ignored, and an empty string is 0;
//   - decimal and exponent forms parse ("1.5", "1e3");
//   - 0x / 0o / 0b integer prefixes parse;
//   - "Infinity" (exactly that spelling, optionally signed) is infinite;
//   - anything else is NaN.
func Number(s string) float64 {
	s = Trim(s)
	if s == "" {
		return 0
	}
	switch s {
	case "Infinity", "+Infinity":
		return math.Inf(1)
	case "-Infinity":
		return math.Inf(-1)
	}
	if len(s) > 2 && s[0] == '0' {
		base := 0
		switch s[1] {
		case 'x', 'X':
			base = 16
		case 'o', 'O':
			base = 8
		case 'b', 'B':
			base = 2
		}
		if base != 0 {
			digits := s[2:]
			if strings.ContainsAny(digits, "_+-") {
				return math.NaN()
			}
			n, ok := new(big.Int).SetString(digits, base)
			if !ok {
				return math.NaN()
			}
			f, _ := new(big.Float).SetInt(n).Float64()
			return f
		}
	}
	// strconv accepts spellings JavaScript does not: underscores, hex floats,
	// "inf" and "nan" in any case.
	for _, r := range s {
		if !(r >= '0' && r <= '9' || r == '.' || r == 'e' || r == 'E' || r == '+' || r == '-') {
			return math.NaN()
		}
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		if ne, ok := err.(*strconv.NumError); ok && ne.Err == strconv.ErrRange {
			return f // ±Inf or 0, as JavaScript rounds
		}
		return math.NaN()
	}
	return f
}

// IsFinite is Number.isFinite.
func IsFinite(f float64) bool { return !math.IsNaN(f) && !math.IsInf(f, 0) }

// IsInteger is Number.isInteger.
func IsInteger(f float64) bool { return IsFinite(f) && f == math.Trunc(f) }

// IsSafeInteger is Number.isSafeInteger.
func IsSafeInteger(f float64) bool { return IsInteger(f) && math.Abs(f) <= 1<<53-1 }

// FormatNumber is String(n) (Number.prototype.toString) for a float64.
func FormatNumber(f float64) string {
	switch {
	case math.IsNaN(f):
		return "NaN"
	case math.IsInf(f, 1):
		return "Infinity"
	case math.IsInf(f, -1):
		return "-Infinity"
	case f == 0:
		return "0" // and -0
	}
	abs := math.Abs(f)
	if abs >= 1e-6 && abs < 1e21 {
		return strconv.FormatFloat(f, 'f', -1, 64)
	}
	s := strconv.FormatFloat(f, 'e', -1, 64) // 1.5e-07, 1e+21
	mantissa, exp, _ := strings.Cut(s, "e")
	sign := exp[:1]
	exp = strings.TrimLeft(exp[1:], "0")
	return mantissa + "e" + sign + exp
}
