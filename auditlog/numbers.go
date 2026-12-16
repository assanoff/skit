package auditlog

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/google/go-cmp/cmp"
)

// exactNumbers makes json.Unmarshal read the numbers of an any without losing
// digits: a float64 rounds an integer above 2^53, so two different numbers
// would compare equal.
var exactNumbers = json.WithUnmarshalers(json.UnmarshalFromFunc(readNumber))

// readNumber reads a JSON number into val as number does and leaves any other
// value to the default.
func readNumber(dec *jsontext.Decoder, val *any) error {
	if dec.PeekKind() != jsontext.KindNumber {
		return errors.ErrUnsupported
	}
	raw, err := dec.ReadValue()
	if err != nil {
		return fmt.Errorf("read number: %w", err)
	}
	*val = number(raw)
	return nil
}

// number returns a JSON number as a float64 or, when a float64 rounds it, as a
// longNumber.
func number(raw jsontext.Value) any {
	f, err := strconv.ParseFloat(string(raw), 64)
	if err == nil && parseDecimal(string(raw)) == parseDecimal(strconv.FormatFloat(f, 'g', -1, 64)) {
		return f
	}
	return longNumber(raw)
}

// longNumber is a JSON number with more digits than a float64 holds, as
// written. It is a string for cmp.Diff to print it whole: of a byte slice such
// as jsontext.Value it prints only the bytes that differ.
type longNumber string

// MarshalJSON writes the number back as it was read.
func (n longNumber) MarshalJSON() ([]byte, error) {
	return []byte(n), nil
}

// byValue makes cmp compare long numbers by value, not as text: Postgres writes
// a number of a JSONB column without its exponent.
var byValue = cmp.Comparer(sameNumber)

func sameNumber(a, b longNumber) bool {
	return parseDecimal(string(a)) == parseDecimal(string(b))
}

// decimal is the exact value of a JSON number, digits × 10^exp. The digits have
// no zeros around them, so equal numbers are equal decimals; zero is the zero
// decimal.
type decimal struct {
	negative bool
	digits   string
	exp      int
}

func parseDecimal(num string) decimal {
	mantissa, e, _ := strings.Cut(strings.ToLower(num), "e")
	mantissa, negative := strings.CutPrefix(mantissa, "-")
	whole, frac, _ := strings.Cut(mantissa, ".")
	exp, _ := strconv.Atoi(e) // no exponent is 0

	digits := strings.TrimRight(whole+frac, "0")
	exp += len(whole) - len(digits)
	digits = strings.TrimLeft(digits, "0")
	if digits == "" {
		return decimal{}
	}
	return decimal{negative: negative, digits: digits, exp: exp}
}
