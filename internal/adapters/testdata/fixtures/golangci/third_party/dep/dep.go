// Package dep stands for code copied in from somewhere else. Nothing here is
// reported, whatever it does.
package dep

import "errors"

func fail() error { return errors.New("failed") }

func IgnoresTheError() {
	fail()
}
