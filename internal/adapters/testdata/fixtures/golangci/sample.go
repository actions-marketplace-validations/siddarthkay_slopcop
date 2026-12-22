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
