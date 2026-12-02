//go:build !linux && !darwin

package main

import (
	"errors"
	"os"
)

func isTerminal(*os.File) bool { return false }

func withoutEcho(*os.File, func() error) error {
	return errors.New("no-echo input unsupported on this platform")
}
