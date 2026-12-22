package sample

import "errors"

func fail() error { return errors.New("failed") }

func IgnoresTheError() {
	fail() // want: code/ignored-error
}

func ChecksTheError() error {
	if err := fail(); err != nil {
		return err
	}
	return nil
}

func BlanketNolint() {
	fail() //nolint // want: artifact/blanket-suppression
}

func UnexplainedNolint() {
	/* want: artifact/lint-suppressed-silently */ fail() //nolint:errcheck
}

func ExplainedNolint() {
	fail() //nolint:errcheck // the caller has nothing to do with the error
}

// gocyclo is quiet here at SlopCop's limit, which says nothing about the
// repository's. The directive is not reported as unused.
func NolintForALimit() {
	_ = fail() //nolint:gocyclo // generated dispatch table
}

func SameBodyTwice(n int) int {
	if n > 0 { // want: shape/duplicate-block
		n++
	} else {
		n++
	}
	return n
}

func SameOperandTwice(n int) bool {
	return n == n // want: structure/duplicate-condition
}

func double(n int) int { return n * 2 }

func apply(ns []int, f func(int) int) []int {
	out := make([]int, 0, len(ns))
	for _, n := range ns {
		out = append(out, f(n))
	}
	return out
}

func ForwardingLiteral(ns []int) []int {
	return apply(ns, func(n int) int { return double(n) }) // want: structure/passthrough-wrapper
}

func SixParameters(a, b, c, d, e, f int) int { return a + b + c + d + e + f }

func SevenParameters(a, b, c, d, e, f, g int) int { // want: structure/not-simplest-form
	return a + b + c + d + e + f + g
}
