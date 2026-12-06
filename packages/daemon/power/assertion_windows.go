//go:build !js

package power

import (
	"runtime"
	"sync"

	"golang.org/x/sys/windows"
)

const assertionSupported = true

const (
	esSystemRequired = 0x00000001
	esContinuous     = 0x80000000
)

var procSetThreadExecutionState = windows.NewLazySystemDLL("kernel32.dll").NewProc("SetThreadExecutionState")

// threadAssertion holds ES_SYSTEM_REQUIRED on a locked OS thread: SetThreadExecutionState applies to the calling thread, so the goroutine that set it must stay on that thread until it clears it.
type threadAssertion struct {
	stop chan struct{}
	done chan struct{}
	once sync.Once
}

func acquireAssertion(func(error)) (Assertion, error) {
	ready := make(chan error, 1)
	a := &threadAssertion{stop: make(chan struct{}), done: make(chan struct{})}
	go func() {
		runtime.LockOSThread()
		defer close(a.done)
		if r, _, err := procSetThreadExecutionState.Call(esContinuous | esSystemRequired); r == 0 {
			// Returning while locked ends the thread, which drops any state it set.
			ready <- err
			return
		}
		ready <- nil
		<-a.stop
		_, _, _ = procSetThreadExecutionState.Call(esContinuous)
		runtime.UnlockOSThread()
	}()
	if err := <-ready; err != nil {
		return nil, err
	}
	return a, nil
}

func (a *threadAssertion) Release() {
	a.once.Do(func() {
		close(a.stop)
		<-a.done
	})
}
