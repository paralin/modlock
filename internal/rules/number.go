package rules

import (
	"math"
	"strconv"
	"strings"
)

// Number reads text as the host does: a whole decimal number, without the
// leading plus sign, underscores or hexadecimal digits that Go also takes.
func Number(text string) (float64, bool) {
	if strings.HasPrefix(text, "+") || strings.ContainsAny(text, "_xX") {
		return 0, false
	}
	number, err := strconv.ParseFloat(text, 64)
	return number, err == nil && !math.IsNaN(number)
}

// NumberText writes number as the host does: in the fewest digits that read
// back as number, with an exponent only when that is shorter, such as 1e+05
// but 1000.
func NumberText(number float64) string {
	fixed, exponent := strconv.FormatFloat(number, 'f', -1, 64), strconv.FormatFloat(number, 'e', -1, 64)
	if len(exponent) < len(fixed) {
		return exponent
	}
	return fixed
}
