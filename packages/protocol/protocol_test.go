package protocol

import (
	"bytes"
	"encoding/json"
	"testing"
	"time"
)

func TestEnvelopeAndSessionRoundTrip(t *testing.T) {
	reqPayload, err := MarshalSessionPayload(CreateSessionRequest{
		WorkspaceID: "ws-1",
		Config: SessionConfig{
			Provider: "claude",
			Model:    "claude-sonnet-4-6",
			Mode:     "default",
		},
		Prompt: "Fix the failing unit test",
	})
	if err != nil {
		t.Fatal(err)
	}
	sess := SessionMessage{
		Type:      MsgCreateSessionReq,
		RequestID: "req-42",
		Data:      reqPayload,
	}
	sessBytes, err := json.Marshal(sess)
	if err != nil {
		t.Fatal(err)
	}
	env := Envelope{
		Type:    EnvelopeSession,
		Payload: sessBytes,
	}
	wire, err := json.Marshal(env)
	if err != nil {
		t.Fatal(err)
	}

	var decoded Envelope
	if err := json.Unmarshal(wire, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.Type != EnvelopeSession {
		t.Fatalf("expected session envelope, got %q", decoded.Type)
	}
	var decodedSess SessionMessage
	if err := json.Unmarshal(decoded.Payload, &decodedSess); err != nil {
		t.Fatal(err)
	}
	if decodedSess.RequestID != "req-42" || decodedSess.Type != MsgCreateSessionReq {
		t.Fatalf("unexpected session message: %+v", decodedSess)
	}
	var decodedReq CreateSessionRequest
	if err := json.Unmarshal(decodedSess.Data, &decodedReq); err != nil {
		t.Fatal(err)
	}
	if decodedReq.Config.Provider != "claude" || decodedReq.Prompt != "Fix the failing unit test" {
		t.Fatalf("unexpected create session request: %+v", decodedReq)
	}
}

func TestTerminalBinaryFrames(t *testing.T) {
	frame := EncodeTerminalFrame(TerminalOpOutput, 3, []byte("hello world\r\n"))
	dec, err := DecodeTerminalFrame(frame)
	if err != nil {
		t.Fatal(err)
	}
	if dec.Opcode != TerminalOpOutput || dec.Slot != 3 || !bytes.Equal(dec.Payload, []byte("hello world\r\n")) {
		t.Fatalf("unexpected terminal frame: %+v", dec)
	}

	resizeRaw, err := EncodeTerminalResize(2, 40, 120, "claim")
	if err != nil {
		t.Fatal(err)
	}
	decResize, err := DecodeTerminalFrame(resizeRaw)
	if err != nil {
		t.Fatal(err)
	}
	dims, err := DecodeTerminalResize(decResize.Payload)
	if err != nil {
		t.Fatal(err)
	}
	if dims.Rows != 40 || dims.Cols != 120 || dims.Intent != "claim" {
		t.Fatalf("unexpected resize payload: %+v", dims)
	}
}

func TestFileTransferBinaryFrames(t *testing.T) {
	raw := EncodeFileTransferFrame(FileOpChunk, 99, []byte("chunk-bytes"))
	dec, err := DecodeFileTransferFrame(raw)
	if err != nil {
		t.Fatal(err)
	}
	if dec.Opcode != FileOpChunk || dec.StreamID != 99 || string(dec.Payload) != "chunk-bytes" {
		t.Fatalf("unexpected file transfer frame: %+v", dec)
	}
}

func TestTimelineRowSerialization(t *testing.T) {
	code := 0
	row := TimelineRow{
		SessionID: "se-1",
		Epoch:     1,
		Sequence:  5,
		Timestamp: time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC),
		Item: TimelineItem{
			Type:       TimelineToolCall,
			CallID:     "call-1",
			ToolName:   "Bash",
			ToolStatus: ToolCallCompleted,
			Detail: &ToolCallDetail{
				Type:     ToolDetailShell,
				Command:  "go test ./...",
				ExitCode: &code,
				Output:   "ok",
			},
		},
	}
	b, err := json.Marshal(row)
	if err != nil {
		t.Fatal(err)
	}
	var got TimelineRow
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	if got.Item.Detail == nil || got.Item.Detail.Command != "go test ./..." || *got.Item.Detail.ExitCode != 0 {
		t.Fatalf("unexpected timeline row: %+v", got)
	}
}
