package remotedesktop

import (
	"image"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

type benchStaticBackend struct {
	display protocol.RemoteDisplay
	img     *image.RGBA
}

func (b *benchStaticBackend) Supported() (bool, string) { return true, "" }
func (b *benchStaticBackend) Displays() []protocol.RemoteDisplay {
	return []protocol.RemoteDisplay{b.display}
}
func (b *benchStaticBackend) Capture(protocol.RemoteDisplay) (*image.RGBA, error) { return b.img, nil }
func (b *benchStaticBackend) Cursor() (int, int)                                  { return 100, 100 }
func (b *benchStaticBackend) Permissions() (string, string) {
	return protocol.RemoteDesktopPermGranted, protocol.RemoteDesktopPermGranted
}
func (b *benchStaticBackend) RequestGrant(string) error              { return nil }
func (b *benchStaticBackend) MoveTo(int, int, string) error          { return nil }
func (b *benchStaticBackend) Button(string, bool) error              { return nil }
func (b *benchStaticBackend) Click(string, int) error                { return nil }
func (b *benchStaticBackend) Scroll(int, int) error                  { return nil }
func (b *benchStaticBackend) Key(string, []string, bool, bool) error { return nil }
func (b *benchStaticBackend) Type(string) error                      { return nil }

func BenchmarkSessionScreenshot1080p(b *testing.B) {
	be := &benchStaticBackend{
		display: protocol.RemoteDisplay{ID: 1, Width: 1920, Height: 1080, Scale: 1, Primary: true},
		img:     makePatternRGBA(1920, 1080),
	}
	svc := New(Options{
		Backend:         be,
		Enabled:         func() bool { return false },
		SessionsEnabled: func() bool { return true },
		SessionIdle:     time.Minute,
	})
	defer svc.SessionsTurnedOff()
	ctrl := Controller{ID: "ag1", Name: "Bench"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		shot, err := svc.SessionScreenshot(ctrl, 0)
		if err != nil || len(shot.JPEG) == 0 {
			b.Fatalf("shot failed: err=%v len=%d", err, len(shot.JPEG))
		}
	}
}

func BenchmarkSessionScreenshotRetina(b *testing.B) {
	be := &benchStaticBackend{
		display: protocol.RemoteDisplay{ID: 1, Width: 1512, Height: 982, Scale: 2, Primary: true},
		img:     makePatternRGBA(3024, 1964),
	}
	svc := New(Options{
		Backend:         be,
		Enabled:         func() bool { return false },
		SessionsEnabled: func() bool { return true },
		SessionIdle:     time.Minute,
	})
	defer svc.SessionsTurnedOff()
	ctrl := Controller{ID: "ag1", Name: "Bench"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		shot, err := svc.SessionScreenshot(ctrl, 0)
		if err != nil || len(shot.JPEG) == 0 {
			b.Fatalf("shot failed: err=%v len=%d", err, len(shot.JPEG))
		}
	}
}
