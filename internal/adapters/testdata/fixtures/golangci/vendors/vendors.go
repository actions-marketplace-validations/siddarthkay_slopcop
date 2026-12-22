// Package vendors is first-party code whose name merely starts with "vendor".
package vendors

import "errors"

func fail() error { return errors.New("failed") }

func IgnoresTheError() {
	fail() // want: code/ignored-error
}
