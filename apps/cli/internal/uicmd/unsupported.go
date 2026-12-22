//go:build !js && (!darwin || ios)

package uicmd

import "errors"

func run(string, []string, options) error {
	return errors.New("desktop UI control currently requires macOS")
}

func AppHomes() ([]string, error) {
	return nil, errors.New("--app currently requires macOS")
}
