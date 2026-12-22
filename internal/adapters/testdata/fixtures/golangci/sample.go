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
