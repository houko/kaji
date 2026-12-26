//go:build (!darwin && !linux && !windows && !js) || ios || android

package power

import "errors"

const assertionSupported = false

func acquireAssertion(func(error)) (Assertion, error) {
	return nil, errors.New("keeping the computer awake is not supported on this platform")
}

func acquireDisplayAssertion(lost func(error)) (Assertion, error) { return acquireAssertion(lost) }
