package theme

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm/kaji/pkg/protocol"
)

// StateBucketDot is the status dot color for an agent or workspace state bucket (protocol.Bucket*): amber when the user must answer, red for an unread error, blue while working, green for an unread finish, and done (a quiet color) once everything is read.
func StateBucketDot(bucket string, dark bool, done core.Color) core.Color {
	switch bucket {
	case protocol.BucketNeedsInput:
		return DotWarning(dark)
	case protocol.BucketFailed:
		return DotDanger(dark)
	case protocol.BucketRunning:
		return DotRunning(dark)
	case protocol.BucketAttention:
		return DotSuccess(dark)
	}
	return done
}
