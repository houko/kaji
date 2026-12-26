//go:build !unix && !js

package uilink

func refused(error) bool { return false }
