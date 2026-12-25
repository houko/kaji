package client

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Notify sends a fire-and-forget session message that has no correlated response.
func (c *Client) Notify(ctx context.Context, msgType string, data any) error {
	envBytes, err := encodeSessionFrame(msgType, "", data)
	if err != nil {
		return err
	}
	return c.writeRaw(ctx, websocket.MessageText, envBytes)
}

// --- Local speech models & voice session ---

func (c *Client) ListLocalSpeechModels(ctx context.Context) ([]protocol.LocalSpeechModel, error) {
	var out []protocol.LocalSpeechModel
	err := c.Call(ctx, protocol.MsgSpeechLocalModelsListReq, nil, &out)
	return out, err
}

func (c *Client) DownloadLocalSpeechModel(ctx context.Context, modelID string) error {
	return c.Call(ctx, protocol.MsgSpeechLocalModelsDownloadReq, protocol.LocalSpeechModelRequest{ModelID: modelID}, nil)
}

func (c *Client) DeleteLocalSpeechModel(ctx context.Context, modelID string) error {
	return c.Call(ctx, protocol.MsgSpeechLocalModelsDeleteReq, protocol.LocalSpeechModelRequest{ModelID: modelID}, nil)
}

// EnsureVoiceSession returns (creating if needed) the hidden voice-mode orchestration session for a workspace or cwd.
func (c *Client) EnsureVoiceSession(ctx context.Context, req protocol.VoiceSessionEnsureRequest) (protocol.SessionSnapshot, error) {
	var out protocol.SessionSnapshot
	err := c.Call(ctx, protocol.MsgVoiceSessionEnsureReq, req, &out)
	return out, err
}

// --- Streaming dictation ---

// DictationStreamOptions configures a streaming dictation session.
type DictationStreamOptions struct {
	Format   string // defaults to protocol.DictationPCMFormat
	Language string
	Site     string // protocol.SpeechSiteDictation (default) or protocol.SpeechSiteVoiceMode
	// OnPartial receives the transcript of all committed segments so far. It runs on the client read loop and must not block.
	OnPartial func(text string)
}

// DictationStream sends sequenced 16-bit PCM chunks to the daemon and collects partial and final transcripts (port of Paseo's DictationStreamSender).
type DictationStream struct {
	c         *Client
	id        string
	format    string
	onPartial func(string)

	mu      sync.Mutex
	nextSeq int
	ackSeq  int
	err     error
	done    chan struct{}
	final   string
	ended   bool
}

// StartDictationStream opens a daemon dictation session.
func (c *Client) StartDictationStream(ctx context.Context, opts DictationStreamOptions) (*DictationStream, error) {
	format := opts.Format
	if format == "" {
		format = protocol.DictationPCMFormat
	}
	ds := &DictationStream{
		c:         c,
		id:        "dict-" + uuid.NewString(),
		format:    format,
		onPartial: opts.OnPartial,
		ackSeq:    -1,
		done:      make(chan struct{}),
	}
	c.mu.Lock()
	if c.dictations == nil {
		c.dictations = make(map[string]*DictationStream)
	}
	c.dictations[ds.id] = ds
	c.mu.Unlock()

	err := c.Call(ctx, protocol.MsgDictationStartReq, protocol.DictationStartRequest{
		DictationID: ds.id,
		Format:      format,
		Language:    opts.Language,
		Site:        opts.Site,
	}, nil)
	if err != nil {
		c.dropDictation(ds.id)
		return nil, err
	}
	return ds, nil
}

// ID returns the dictation stream ID.
func (ds *DictationStream) ID() string { return ds.id }

// AckSeq returns the highest contiguous chunk sequence the daemon has acknowledged.
func (ds *DictationStream) AckSeq() int {
	ds.mu.Lock()
	defer ds.mu.Unlock()
	return ds.ackSeq
}

var dictationPCMPool = sync.Pool{
	New: func() any {
		b := make([]byte, 0, 8192)
		return &b
	},
}

// Send streams one chunk of 16-bit mono PCM samples.
func (ds *DictationStream) Send(ctx context.Context, samples []int16) error {
	if len(samples) == 0 {
		return nil
	}
	need := len(samples) * 2
	bp := dictationPCMPool.Get().(*[]byte)
	raw := *bp
	if cap(raw) < need {
		raw = make([]byte, need)
	} else {
		raw = raw[:need]
	}
	for i, v := range samples {
		binary.LittleEndian.PutUint16(raw[i*2:], uint16(v))
	}
	encoded := base64.StdEncoding.EncodeToString(raw)
	if cap(raw) <= 64<<10 {
		*bp = raw
		dictationPCMPool.Put(bp)
	}
	ds.mu.Lock()
	if ds.err != nil {
		err := ds.err
		ds.mu.Unlock()
		return err
	}
	if ds.ended {
		ds.mu.Unlock()
		return errors.New("dictation stream already finished")
	}
	seq := ds.nextSeq
	ds.nextSeq++
	ds.mu.Unlock()
	return ds.c.Notify(ctx, protocol.MsgDictationChunk, protocol.DictationChunkMessage{
		DictationID: ds.id,
		Seq:         seq,
		AudioBase64: encoded,
		Format:      ds.format,
	})
}

// Finish seals the stream and waits for the final transcript (bounded by ctx and the daemon's adaptive timeout).
func (ds *DictationStream) Finish(ctx context.Context) (string, error) {
	ds.mu.Lock()
	if ds.err != nil {
		err := ds.err
		ds.mu.Unlock()
		return "", err
	}
	ds.ended = true
	finalSeq := ds.nextSeq - 1
	ds.mu.Unlock()

	var accepted protocol.DictationFinishResponse
	if err := ds.c.Call(ctx, protocol.MsgDictationFinishReq, protocol.DictationFinishRequest{DictationID: ds.id, FinalSeq: finalSeq}, &accepted); err != nil {
		// The final event may already have arrived before the stream was dropped.
		select {
		case <-ds.done:
			return ds.result()
		default:
		}
		ds.c.dropDictation(ds.id)
		return "", err
	}
	wait := time.Duration(accepted.TimeoutMs)*time.Millisecond + 5*time.Second
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-ds.done:
		return ds.result()
	case <-timer.C:
		ds.Cancel()
		return "", errors.New("timed out waiting for final transcription")
	case <-ctx.Done():
		ds.Cancel()
		return "", ctx.Err()
	}
}

// Cancel drops the stream on the daemon without waiting for a transcript.
func (ds *DictationStream) Cancel() {
	ds.c.dropDictation(ds.id)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = ds.c.Notify(ctx, protocol.MsgDictationCancel, protocol.DictationCancelMessage{DictationID: ds.id})
}

func (ds *DictationStream) result() (string, error) {
	ds.mu.Lock()
	defer ds.mu.Unlock()
	return ds.final, ds.err
}

func (ds *DictationStream) handle(ev protocol.DictationStreamEvent) (terminal bool) {
	switch ev.Kind {
	case protocol.DictationEventAck:
		ds.mu.Lock()
		if ev.AckSeq > ds.ackSeq {
			ds.ackSeq = ev.AckSeq
		}
		ds.mu.Unlock()
	case protocol.DictationEventPartial:
		if ds.onPartial != nil {
			ds.onPartial(ev.Text)
		}
	case protocol.DictationEventFinal, protocol.DictationEventError:
		ds.mu.Lock()
		if ev.Kind == protocol.DictationEventFinal {
			ds.final = ev.Text
		} else {
			ds.err = errors.New(ev.Error)
		}
		select {
		case <-ds.done:
		default:
			close(ds.done)
		}
		ds.mu.Unlock()
		return true
	}
	return false
}

func (c *Client) dropDictation(id string) {
	c.mu.Lock()
	delete(c.dictations, id)
	c.mu.Unlock()
}

func (c *Client) dispatchDictationEvent(sm protocol.SessionMessage) {
	var ev protocol.DictationStreamEvent
	if json.Unmarshal(sm.Data, &ev) != nil {
		return
	}
	c.mu.RLock()
	ds := c.dictations[ev.DictationID]
	c.mu.RUnlock()
	if ds == nil {
		return
	}
	if ds.handle(ev) {
		c.dropDictation(ev.DictationID)
	}
}
