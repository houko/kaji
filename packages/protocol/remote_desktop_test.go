package protocol

import (
	"bytes"
	"testing"
)

func TestRemoteDesktopFrameRoundTrip(t *testing.T) {
	header := RemoteDesktopFrameHeader{Seq: 7, Width: 100, Height: 50, CursorX: 3, CursorY: -1,
		Rects: []RemoteDesktopRect{{X: 0, Y: 0, W: 10, H: 10}, {X: 90, Y: 40, W: 10, H: 10}}}
	jpegs := [][]byte{[]byte("first"), []byte("second!")}
	raw, err := EncodeRemoteDesktopFrame(42, header, jpegs)
	if err != nil {
		t.Fatal(err)
	}
	if !IsRemoteDesktopOpcode(raw[0]) {
		t.Fatalf("opcode %#x is not a remote desktop one", raw[0])
	}
	f, err := DecodeRemoteDesktopFrame(raw)
	if err != nil {
		t.Fatal(err)
	}
	if f.StreamID != 42 || f.Header.Seq != 7 || len(f.JPEGs) != 2 || !bytes.Equal(f.JPEGs[1], jpegs[1]) || f.Header.Rects[1].Len != len(jpegs[1]) {
		t.Fatalf("decoded %+v", f)
	}
}

func TestRemoteDesktopFrameRejectsRectanglesOutsideTheFrame(t *testing.T) {
	header := RemoteDesktopFrameHeader{Width: 10, Height: 10, Rects: []RemoteDesktopRect{{X: 5, Y: 5, W: 10, H: 10}}}
	raw, err := EncodeRemoteDesktopFrame(1, header, [][]byte{[]byte("x")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := DecodeRemoteDesktopFrame(raw); err == nil {
		t.Fatal("a rectangle past the frame decoded")
	}
	if _, err := DecodeRemoteDesktopFrame(raw[:len(raw)-1]); err == nil {
		t.Fatal("a frame cut short decoded")
	}
}

func TestRemoteDesktopControlFrames(t *testing.T) {
	op, sid, seq, _, err := DecodeRemoteDesktopControl(EncodeRemoteDesktopAck(9, 1<<40))
	if err != nil || op != RemoteDesktopOpAck || sid != 9 || seq != 1<<40 {
		t.Fatalf("ack decoded as %v %d %d %v", op, sid, seq, err)
	}
	op, sid, _, reason, err := DecodeRemoteDesktopControl(EncodeRemoteDesktopEnd(9, "turned off"))
	if err != nil || op != RemoteDesktopOpEnd || sid != 9 || reason != "turned off" {
		t.Fatalf("end decoded as %v %d %q %v", op, sid, reason, err)
	}
	if IsRemoteDesktopOpcode(byte(FileOpBegin)) || IsRemoteDesktopOpcode(byte(TerminalOpOutput)) {
		t.Fatal("file and terminal opcodes read as remote desktop ones")
	}
}
