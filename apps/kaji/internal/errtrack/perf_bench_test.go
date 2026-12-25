//go:build !js && !ios && !android

package errtrack

import (
	"fmt"
	"strings"
	"testing"
)

func makeGoCrashTrace() string {
	var b strings.Builder
	b.WriteString("panic: runtime error: invalid memory address or nil pointer dereference\r\n")
	b.WriteString("[signal SIGSEGV: segmentation violation code=0x2 addr=0x0 pc=0x104a1b2c0]\r\n\r\n")
	b.WriteString("goroutine 42 [running]:\r\n")
	for i := 0; i < 40; i++ {
		fmt.Fprintf(&b, "github.com/yldm-ai/kaji/apps/kaji/internal/state.(*AppState).step%d(0x14000%04x, {0x1, 0x2})\r\n", i, i)
		fmt.Fprintf(&b, "\t/Users/builder/workspace/kaji/apps/kaji/internal/state/step_%d.go:%d +0x1a4\r\n", i, 100+i)
	}
	b.WriteString("\r\n")
	for g := 1; g < 20; g++ {
		fmt.Fprintf(&b, "goroutine %d [select]:\r\n", g)
		for f := 0; f < 10; f++ {
			fmt.Fprintf(&b, "runtime.selectgo(0x14000%04x, 0x0, 0x0, 0x0, 0x2, 0x1)\r\n", g*100+f)
			fmt.Fprintf(&b, "\t/usr/local/go/src/runtime/select.go:%d +0x5c0\r\n", 200+f)
		}
		b.WriteString("\r\n")
	}
	return b.String()
}

func makeObjCCrashTrace() string {
	var b strings.Builder
	b.WriteString("NSInvalidArgumentException: -[NSNull length]: unrecognized selector sent to instance 0x1\n")
	for i := 0; i < 45; i++ {
		fmt.Fprintf(&b, "%-3d AppKit Framework                    0x00000001891c4%03x -[NSView layoutSubtreeIfNeeded%d] + %d\n", i, i, i, 100+i*4)
	}
	return b.String()
}

func BenchmarkParseCrashGo(b *testing.B) {
	trace := makeGoCrashTrace()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		e, ok := parseCrash("go", trace)
		if !ok || e.Stacktrace == nil {
			b.Fatal("parseCrash failed")
		}
	}
}

func BenchmarkParseCrashObjC(b *testing.B) {
	trace := makeObjCCrashTrace()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		e, ok := parseCrash("objective-c", trace)
		if !ok || e.Stacktrace == nil {
			b.Fatal("parseCrash failed")
		}
	}
}
