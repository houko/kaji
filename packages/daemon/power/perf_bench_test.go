//go:build !js

package power

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func BenchmarkPower_PmsetLowPowerMode(b *testing.B) {
	const sample = "System-wide power settings:\nCurrently in use:\n standby              1\n Sleep On Power Button 1\n hibernatefile        /var/vm/sleepimage\n powernap             1\n networkoversleep     0\n disksleep            10\n sleep                1\n hibernatemode        3\n ttyskeepawake        1\n displaysleep         10\n tcpkeepalive         1\n lowpowermode         0\n womp                 1\n"
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if pmsetLowPowerMode(sample) {
			b.Fatal("unexpected true")
		}
	}
}

func BenchmarkPower_SysfsConstrained(b *testing.B) {
	root := b.TempDir()
	write := func(rel, content string) {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			b.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content+"\n"), 0o644); err != nil {
			b.Fatal(err)
		}
	}
	write("sys/class/power_supply/AC/type", "Mains")
	write("sys/class/power_supply/AC/online", "1")
	write("sys/class/power_supply/BAT0/type", "Battery")
	write("sys/class/power_supply/BAT0/status", "Charging")
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if sysfsConstrained(root) {
			b.Fatal("unexpected true")
		}
	}
}

func BenchmarkPower_Constrained_Cached(b *testing.B) {
	_ = Constrained()
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		_ = Constrained()
	}
}

type noopAssertion struct{}

func (noopAssertion) Release()      {}
func (noopAssertion) Partial() bool { return false }

func BenchmarkPower_Holder_Set(b *testing.B) {
	h := newHolder(
		protocol.KeepAwakeSession,
		func(func(error)) (Assertion, error) { return noopAssertion{}, nil },
		func(time.Duration, func()) func() bool { return func() bool { return true } },
		ReleaseDelay,
		true,
		nil,
	)
	defer h.Close()
	h.Set("agent:1", true)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		h.Set("agent:1", true)
		h.Set("agent:2", true)
		h.Set("agent:2", false)
	}
}
