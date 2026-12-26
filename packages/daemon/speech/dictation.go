//go:build !js

package speech

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unsafe"

	"github.com/yldm-ai/kaji/packages/protocol"
)

var (
	b64DecodePool = sync.Pool{
		New: func() any {
			b := make([]byte, 0, 16*1024)
			return &b
		},
	}
	pendingPCMPool = sync.Pool{
		New: func() any {
			b := make([]int16, 0, 80*1024)
			return &b
		},
	}
	scratchPCMPool = sync.Pool{
		New: func() any {
			b := make([]int16, 0, 4*1024)
			return &b
		},
	}
)

func getPendingPCM() ([]int16, *[]int16) {
	bp := pendingPCMPool.Get().(*[]int16)
	return (*bp)[:0], bp
}

func putPendingPCM(bp *[]int16, s []int16) {
	if bp == nil {
		return
	}
	if cap(s) <= 256*1024 {
		*bp = s[:0]
		pendingPCMPool.Put(bp)
	}
}

func getScratchPCM() ([]int16, *[]int16) {
	bp := scratchPCMPool.Get().(*[]int16)
	return (*bp)[:0], bp
}

func putScratchPCM(bp *[]int16, s []int16) {
	if bp == nil {
		return
	}
	if cap(s) <= 32*1024 {
		*bp = s[:0]
		scratchPCMPool.Put(bp)
	}
}

func decodeBase64Pooled(s string) ([]byte, *[]byte, error) {
	bp := b64DecodePool.Get().(*[]byte)
	maxLen := base64.StdEncoding.DecodedLen(len(s))
	if cap(*bp) < maxLen {
		*bp = make([]byte, maxLen)
	} else {
		*bp = (*bp)[:maxLen]
	}
	src := unsafe.Slice(unsafe.StringData(s), len(s))
	n, err := base64.StdEncoding.Decode(*bp, src)
	if err != nil {
		b64DecodePool.Put(bp)
		return nil, nil, err
	}
	return (*bp)[:n], bp, nil
}

func putB64Buf(bp *[]byte) {
	if bp != nil && cap(*bp) <= 256*1024 {
		b64DecodePool.Put(bp)
	}
}

// Streaming dictation tuning, mirroring Paseo's dictation-stream-manager defaults.
const (
	dictationSampleRate             = 16000
	defaultDictationFinalTimeout    = 10 * time.Second
	defaultDictationAutoCommit      = 15 * time.Second
	dictationFinalTimeoutMax        = 5 * time.Minute
	dictationTimeoutPerPendingSeg   = 15 * time.Second
	dictationTimeoutPerAudioSecond  = 1500 * time.Millisecond
	dictationTimeoutPerMissingSeq   = 250 * time.Millisecond
	defaultDictationSilencePeak     = 300
	defaultDictationSilenceCommit   = 800 * time.Millisecond
	dictationMinSilenceCommitLength = time.Second
	dictationSegmentTimeout         = 2 * time.Minute
	// Input rates outside this range are rejected: upsampling from a tiny rate would multiply each chunk into an unbounded allocation.
	dictationMinInputRate = 8000
	dictationMaxInputRate = 192000
	// liveBacklog is how many chunks of about 100 ms wait for a recognizer that is still connecting.
	liveBacklog = 256
)

// SegmentTranscriber transcribes one committed 16 kHz mono WAV segment for a speech site.
type SegmentTranscriber func(ctx context.Context, wav []byte, site, language string) (string, error)

// DictationEmitter delivers stream events to the client that owns the stream.
type DictationEmitter func(protocol.DictationStreamEvent)

// DictationManager runs chunked PCM dictation streams: it reorders sequenced chunks, resamples them to 16 kHz, commits segments on a size budget or a pause after speech, transcribes each segment, and pushes partial and final transcripts (port of Paseo's DictationStreamManager on top of segment STT).
type DictationManager struct {
	transcribe SegmentTranscriber
	// recognize serves the streams of a voice call, which are recognized while the user speaks and not segment by segment.
	recognize func(ctx context.Context, audio <-chan []int16, partial func(string)) (string, error)
	debugDir  string

	// Tunables; tests shrink them.
	FinalTimeout     time.Duration
	AutoCommit       time.Duration
	SilenceCommit    time.Duration
	SilencePeakLimit int

	mu      sync.Mutex
	streams map[string]*dictationStream
}

type dictationSegment struct {
	text  string
	final bool
}

type dictationStream struct {
	id       string
	owner    string
	format   string
	site     string
	language string
	emit     DictationEmitter
	ctx      context.Context
	cancel   context.CancelFunc
	// emitMu is taken while m.mu is still held and released after delivery, so events reach the client in the order they were computed even though segments finish on separate goroutines.
	emitMu sync.Mutex

	resampler           *pcm16Resampler
	received            map[int][]int16
	scratchPCM          []int16
	scratchResampled    []int16
	scratchResampledPtr *[]int16
	nextSeq             int
	ackSeq              int

	pending         []int16
	pendingPtr      *[]int16
	peakSinceCommit int
	heardSpeech     bool
	trailingSilence int
	segments        []*dictationSegment
	inFlight        int
	awaitingFinal   bool
	finishRequested bool
	finishSealed    bool
	finalSeq        int
	finalTimer      *time.Timer
	debugAudio      []int16
	debugRecording  string
	finished        bool

	// live carries the audio to the recognizer of a voice call, nil for a stream that is transcribed in segments. It is closed once the stream is sealed.
	live     chan []int16
	liveDone bool // the recognizer has given its final text
}

// NewDictationManager creates a manager. debugDir, when non-empty, receives a WAV of every finished or failed stream.
func NewDictationManager(transcribe SegmentTranscriber, debugDir string) *DictationManager {
	m := &DictationManager{
		transcribe:       transcribe,
		debugDir:         debugDir,
		FinalTimeout:     defaultDictationFinalTimeout,
		AutoCommit:       defaultDictationAutoCommit,
		SilenceCommit:    defaultDictationSilenceCommit,
		SilencePeakLimit: defaultDictationSilencePeak,
		streams:          make(map[string]*dictationStream),
	}
	if v := envDuration("KAJI_DICTATION_AUTO_COMMIT_SECONDS"); v >= 0 {
		m.AutoCommit = v
	}
	if v := envInt("KAJI_DICTATION_SILENCE_PEAK_THRESHOLD"); v > 0 {
		m.SilencePeakLimit = v
	}
	return m
}

func isDictationDebugEnabled() bool {
	v := strings.ToLower(strings.TrimSpace(os.Getenv("KAJI_DICTATION_DEBUG")))
	return v == "1" || v == "true" || v == "yes"
}

func envDuration(name string) time.Duration {
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" {
		return -1
	}
	f, err := strconv.ParseFloat(raw, 64)
	if err != nil || f < 0 {
		return -1
	}
	return time.Duration(f * float64(time.Second))
}

func envInt(name string) int {
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" {
		return 0
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return 0
	}
	return n
}

// Active reports the number of live streams.
func (m *DictationManager) Active() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.streams)
}

// Start opens (or restarts) a stream. owner scopes the stream to one connection for CancelOwner.
func (m *DictationManager) Start(owner string, req protocol.DictationStartRequest, emit DictationEmitter) (protocol.DictationStartResponse, error) {
	id := strings.TrimSpace(req.DictationID)
	if id == "" {
		return protocol.DictationStartResponse{}, errors.New("dictationId is required")
	}
	format := strings.TrimSpace(req.Format)
	if format == "" {
		format = protocol.DictationPCMFormat
	}
	inputRate := parsePCMRate(format, dictationSampleRate)
	if inputRate < dictationMinInputRate || inputRate > dictationMaxInputRate {
		return protocol.DictationStartResponse{}, fmt.Errorf("unsupported dictation sample rate %d (want %d-%d Hz)", inputRate, dictationMinInputRate, dictationMaxInputRate)
	}
	m.Cancel(id)

	ctx, cancel := context.WithCancel(context.Background())
	pending, pendingPtr := getPendingPCM()
	st := &dictationStream{
		id:         id,
		owner:      owner,
		format:     format,
		site:       normalizeSite(req.Site),
		language:   strings.TrimSpace(req.Language),
		emit:       emit,
		ctx:        ctx,
		cancel:     cancel,
		pending:    pending,
		pendingPtr: pendingPtr,
		ackSeq:     -1,
		finalSeq:   -1,
	}
	if inputRate != dictationSampleRate {
		st.resampler = newPCM16Resampler(inputRate, dictationSampleRate)
	}
	if st.site == protocol.SpeechSiteCall {
		if m.recognize == nil {
			cancel()
			putPendingPCM(pendingPtr, pending)
			return protocol.DictationStartResponse{}, errNoEveryAPI
		}
		st.live = make(chan []int16, liveBacklog)
	}
	m.mu.Lock()
	m.streams[id] = st
	m.mu.Unlock()
	if st.live != nil {
		go m.runLive(st)
	}
	return protocol.DictationStartResponse{DictationID: id, AckSeq: -1}, nil
}

// Chunk ingests one sequenced PCM chunk and acks the highest contiguous sequence. It returns false when the stream is unknown (never started or already dropped).
func (m *DictationManager) Chunk(msg protocol.DictationChunkMessage) bool {
	m.mu.Lock()
	st := m.streams[msg.DictationID]
	if st == nil {
		m.mu.Unlock()
		return false
	}
	emit := st.emit
	if msg.Format != "" && msg.Format != st.format {
		ev := m.failLockedEvent(st, "Mismatched dictation stream format: "+msg.Format, false)
		m.unlockAndEmitOne(st, emit, ev)
		return true
	}
	if msg.Seq >= st.nextSeq {
		if msg.Seq == st.nextSeq {
			// In-order fast path: bypass map insert/delete and avoid extra PCM copies on little-endian hosts.
			raw, bp, err := decodeBase64Pooled(msg.AudioBase64)
			var samples []int16
			if err == nil {
				if len(raw)%2 != 0 {
					err = errors.New("PCM16 chunk length must be even")
				} else if hostLittleEndian && (len(raw) == 0 || uintptr(unsafe.Pointer(unsafe.SliceData(raw)))%2 == 0) {
					if len(raw) > 0 {
						samples = unsafe.Slice((*int16)(unsafe.Pointer(unsafe.SliceData(raw))), len(raw)/2)
					}
				} else {
					samples, err = decodePCM16LEInto(st.scratchPCM, raw)
					if err == nil {
						st.scratchPCM = samples
					}
				}
			}
			if err != nil {
				putB64Buf(bp)
				ev := m.failLockedEvent(st, "Invalid dictation audio chunk: "+err.Error(), false)
				m.unlockAndEmitOne(st, emit, ev)
				return true
			}
			if st.resampler != nil {
				m.appendResampledLocked(st, samples)
			} else {
				m.appendLocked(st, samples)
			}
			putB64Buf(bp)
			st.nextSeq++
			st.ackSeq = st.nextSeq - 1
		} else if _, dup := st.received[msg.Seq]; !dup {
			raw, bp, err := decodeBase64Pooled(msg.AudioBase64)
			var samples []int16
			if err == nil {
				samples, err = decodePCM16LE(raw)
				putB64Buf(bp)
			}
			if err != nil {
				ev := m.failLockedEvent(st, "Invalid dictation audio chunk: "+err.Error(), false)
				m.unlockAndEmitOne(st, emit, ev)
				return true
			}
			if st.received == nil {
				st.received = make(map[int][]int16, 4)
			}
			st.received[msg.Seq] = samples
		}
		if len(st.received) > 0 {
			for {
				samples, ok := st.received[st.nextSeq]
				if !ok {
					break
				}
				delete(st.received, st.nextSeq)
				if st.resampler != nil {
					m.appendResampledLocked(st, samples)
				} else {
					m.appendLocked(st, samples)
				}
				st.nextSeq++
				st.ackSeq = st.nextSeq - 1
			}
		}
	}
	ackEv := protocol.DictationStreamEvent{DictationID: st.id, Kind: protocol.DictationEventAck, AckSeq: st.ackSeq}
	if !st.finishRequested {
		m.unlockAndEmitOne(st, emit, ackEv)
		return true
	}
	var evBuf [4]protocol.DictationStreamEvent
	events := append(evBuf[:0], ackEv)
	events = append(events, m.sealLocked(st)...)
	if finalEv, ok := m.finalizeLockedEvent(st); ok {
		events = append(events, finalEv)
	}
	m.unlockAndEmit(st, emit, events)
	return true
}

// Finish marks the last sequence number and returns the adaptive finalization timeout.
func (m *DictationManager) Finish(req protocol.DictationFinishRequest) (protocol.DictationFinishResponse, error) {
	m.mu.Lock()
	st := m.streams[req.DictationID]
	if st == nil {
		m.mu.Unlock()
		return protocol.DictationFinishResponse{}, errors.New("dictation stream not started")
	}
	emit := st.emit
	// Unlike Paseo, the daemon handles each session message on its own goroutine, so finish can overtake the chunks sent before it. A finish that arrives before any chunk therefore waits for them like any other gap; the timeout reports the no-audio case.
	st.finishRequested = true
	st.finalSeq = req.FinalSeq
	events := m.sealLocked(st)
	events = append(events, m.finalizeLocked(st)...)
	timeout := m.estimateTimeoutLocked(st)
	if !st.finished {
		if st.finalTimer != nil {
			st.finalTimer.Stop()
		}
		st.finalTimer = time.AfterFunc(timeout, func() { m.timeout(st) })
	}
	m.unlockAndEmit(st, emit, events)
	return protocol.DictationFinishResponse{DictationID: req.DictationID, TimeoutMs: int(timeout / time.Millisecond)}, nil
}

// Cancel drops a stream without emitting events.
func (m *DictationManager) Cancel(id string) {
	m.mu.Lock()
	if st := m.streams[id]; st != nil {
		m.cleanupLocked(st)
	}
	m.mu.Unlock()
}

// CancelOwner drops every stream owned by a disconnected client.
func (m *DictationManager) CancelOwner(owner string) {
	m.mu.Lock()
	for _, st := range m.streams {
		if st.owner == owner {
			m.cleanupLocked(st)
		}
	}
	m.mu.Unlock()
}

// unlockAndEmitOne releases m.mu and delivers a single event without allocating a slice.
func (m *DictationManager) unlockAndEmitOne(st *dictationStream, emit DictationEmitter, ev protocol.DictationStreamEvent) {
	st.emitMu.Lock()
	m.mu.Unlock()
	defer st.emitMu.Unlock()
	if emit != nil {
		emit(ev)
	}
}

// unlockAndEmit releases m.mu and delivers events for st in computation order.
func (m *DictationManager) unlockAndEmit(st *dictationStream, emit DictationEmitter, events []protocol.DictationStreamEvent) {
	st.emitMu.Lock()
	m.mu.Unlock()
	defer st.emitMu.Unlock()
	emitAll(emit, events)
}

func emitAll(emit DictationEmitter, events []protocol.DictationStreamEvent) {
	if emit == nil {
		return
	}
	for _, ev := range events {
		emit(ev)
	}
}

func samplesFor(d time.Duration) int {
	return int(d.Seconds() * dictationSampleRate)
}

func (m *DictationManager) appendResampledLocked(st *dictationStream, in []int16) {
	if len(in) == 0 {
		return
	}
	prevLen := len(st.pending)
	var peak int
	st.pending, peak = st.resampler.appendWithPeak(st.pending, in)
	added := len(st.pending) - prevLen
	if added == 0 {
		return
	}
	if m.debugDir != "" {
		st.debugAudio = append(st.debugAudio, st.pending[prevLen:]...)
	}
	m.afterAppendLocked(st, added, peak)
}

func (m *DictationManager) appendLocked(st *dictationStream, samples []int16) {
	if len(samples) == 0 {
		return
	}
	st.pending = append(st.pending, samples...)
	if m.debugDir != "" {
		st.debugAudio = append(st.debugAudio, samples...)
	}
	m.afterAppendLocked(st, len(samples), peakAbs(samples))
}

func (m *DictationManager) afterAppendLocked(st *dictationStream, added, peak int) {
	if st.live != nil {
		if !st.finishSealed {
			select {
			case st.live <- slices.Clone(st.pending):
			default:
				// The recognizer fell far behind; the words are lost rather than the daemon's memory.
			}
		}
		m.clearPendingLocked(st)
		return
	}
	if peak > st.peakSinceCommit {
		st.peakSinceCommit = peak
	}
	if peak >= m.SilencePeakLimit {
		st.heardSpeech = true
		st.trailingSilence = 0
	} else {
		st.trailingSilence += added
	}
	if st.finishRequested {
		return
	}
	// Size budget: commit speech, drop silence-only audio.
	if m.AutoCommit > 0 && len(st.pending) >= samplesFor(m.AutoCommit) {
		if st.peakSinceCommit < m.SilencePeakLimit {
			m.clearPendingLocked(st)
			return
		}
		m.commitLocked(st)
		return
	}
	// Pause after speech: commit early so partial transcripts arrive while the user keeps talking.
	if m.SilenceCommit > 0 && st.heardSpeech && st.trailingSilence >= samplesFor(m.SilenceCommit) && len(st.pending) >= samplesFor(dictationMinSilenceCommitLength) {
		m.commitLocked(st)
	}
}

func (m *DictationManager) clearPendingLocked(st *dictationStream) {
	st.pending = st.pending[:0]
	st.peakSinceCommit = 0
	st.heardSpeech = false
	st.trailingSilence = 0
}

func (m *DictationManager) commitLocked(st *dictationStream) {
	wav := encodeWAV16(st.pending, dictationSampleRate)
	m.clearPendingLocked(st)
	seg := &dictationSegment{}
	st.segments = append(st.segments, seg)
	st.inFlight++
	go m.runSegment(st, seg, wav)
}

func (m *DictationManager) runSegment(st *dictationStream, seg *dictationSegment, wav []byte) {
	ctx, cancel := context.WithTimeout(st.ctx, dictationSegmentTimeout)
	text, err := m.transcribe(ctx, wav, st.site, st.language)
	cancel()

	m.mu.Lock()
	if m.streams[st.id] != st {
		m.mu.Unlock()
		return
	}
	emit := st.emit
	var events []protocol.DictationStreamEvent
	if err != nil {
		events = m.failLocked(st, err.Error(), true)
		m.unlockAndEmit(st, emit, events)
		return
	}
	st.inFlight--
	seg.text = strings.TrimSpace(text)
	seg.final = true
	if st.finishRequested && st.awaitingFinal {
		st.awaitingFinal = false
	}
	events = append(events, protocol.DictationStreamEvent{DictationID: st.id, Kind: protocol.DictationEventPartial, Text: joinFinalPrefix(st.segments)})
	events = append(events, m.sealLocked(st)...)
	events = append(events, m.finalizeLocked(st)...)
	m.unlockAndEmit(st, emit, events)
}

// runLive recognizes a voice call's stream while it arrives.
func (m *DictationManager) runLive(st *dictationStream) {
	text, err := m.recognize(st.ctx, st.live, func(text string) {
		m.mu.Lock()
		if m.streams[st.id] != st {
			m.mu.Unlock()
			return
		}
		m.unlockAndEmitOne(st, st.emit, protocol.DictationStreamEvent{DictationID: st.id, Kind: protocol.DictationEventPartial, Text: text})
	})
	m.mu.Lock()
	if m.streams[st.id] != st {
		m.mu.Unlock()
		return
	}
	var events []protocol.DictationStreamEvent
	if err != nil {
		events = m.failLocked(st, err.Error(), true)
	} else {
		st.segments = []*dictationSegment{{text: text, final: true}}
		st.liveDone, st.awaitingFinal = true, false
		events = m.finalizeLocked(st)
	}
	m.unlockAndEmit(st, st.emit, events)
}

// joinFinalPrefix joins the transcribed segments up to the first one still in flight, so a later segment that finishes first never shows ahead of the audio before it.
func joinFinalPrefix(segs []*dictationSegment) string {
	for i, s := range segs {
		if !s.final {
			return joinSegments(segs[:i])
		}
	}
	return joinSegments(segs)
}

func joinSegments(segs []*dictationSegment) string {
	parts := make([]string, 0, len(segs))
	for _, s := range segs {
		if s.text != "" {
			parts = append(parts, s.text)
		}
	}
	return strings.TrimSpace(strings.Join(parts, " "))
}

// sealLocked commits (or discards, if silent) the tail once every chunk up to finalSeq has arrived.
func (m *DictationManager) sealLocked(st *dictationStream) []protocol.DictationStreamEvent {
	if st.finished || !st.finishRequested || st.finishSealed || st.ackSeq < st.finalSeq {
		return nil
	}
	if st.live != nil {
		close(st.live)
		st.awaitingFinal, st.finishSealed = !st.liveDone, true
		return nil
	}
	if len(st.pending) > 0 {
		if st.peakSinceCommit < m.SilencePeakLimit {
			m.clearPendingLocked(st)
			st.awaitingFinal = false
		} else {
			st.awaitingFinal = true
			m.commitLocked(st)
		}
	} else {
		st.awaitingFinal = false
	}
	st.finishSealed = true
	return nil
}

func (m *DictationManager) finalizeLockedEvent(st *dictationStream) (protocol.DictationStreamEvent, bool) {
	if st.finished || !st.finishRequested || !st.finishSealed || st.ackSeq < st.finalSeq || st.awaitingFinal || st.inFlight > 0 {
		return protocol.DictationStreamEvent{}, false
	}
	for _, seg := range st.segments {
		if !seg.final {
			return protocol.DictationStreamEvent{}, false
		}
	}
	ev := protocol.DictationStreamEvent{DictationID: st.id, Kind: protocol.DictationEventFinal, Text: joinSegments(st.segments)}
	ev.DebugRecordingPath = m.persistDebugLocked(st)
	m.cleanupLocked(st)
	return ev, true
}

func (m *DictationManager) finalizeLocked(st *dictationStream) []protocol.DictationStreamEvent {
	ev, ok := m.finalizeLockedEvent(st)
	if !ok {
		return nil
	}
	return []protocol.DictationStreamEvent{ev}
}

func (m *DictationManager) failLockedEvent(st *dictationStream, msg string, retryable bool) protocol.DictationStreamEvent {
	ev := protocol.DictationStreamEvent{DictationID: st.id, Kind: protocol.DictationEventError, Error: msg, Retryable: retryable}
	ev.DebugRecordingPath = m.persistDebugLocked(st)
	m.cleanupLocked(st)
	return ev
}

func (m *DictationManager) failLocked(st *dictationStream, msg string, retryable bool) []protocol.DictationStreamEvent {
	return []protocol.DictationStreamEvent{m.failLockedEvent(st, msg, retryable)}
}

func (m *DictationManager) timeout(st *dictationStream) {
	m.mu.Lock()
	if m.streams[st.id] != st {
		m.mu.Unlock()
		return
	}
	emit := st.emit
	msg := "Timed out waiting for final transcription"
	if st.finalSeq >= 0 && st.ackSeq < 0 && len(st.received) == 0 {
		msg = fmt.Sprintf("Dictation finished (finalSeq=%d) but no audio chunks were received", st.finalSeq)
	}
	events := m.failLocked(st, msg, true)
	m.unlockAndEmit(st, emit, events)
}

func (m *DictationManager) cleanupLocked(st *dictationStream) {
	st.finished = true
	if st.finalTimer != nil {
		st.finalTimer.Stop()
	}
	st.cancel()
	if st.pendingPtr != nil {
		putPendingPCM(st.pendingPtr, st.pending)
		st.pending = nil
		st.pendingPtr = nil
	}
	if st.scratchResampledPtr != nil {
		putScratchPCM(st.scratchResampledPtr, st.scratchResampled)
		st.scratchResampled = nil
		st.scratchResampledPtr = nil
	}
	if m.streams[st.id] == st {
		delete(m.streams, st.id)
	}
}

// estimateTimeoutLocked scales the finalization budget by pending segments, uncommitted audio, and missing chunks.
func (m *DictationManager) estimateTimeoutLocked(st *dictationStream) time.Duration {
	pendingSegs := 0
	for _, seg := range st.segments {
		if !seg.final {
			pendingSegs++
		}
	}
	pendingAudioSeconds := (len(st.pending) + dictationSampleRate - 1) / dictationSampleRate
	missing := 0
	if st.finalSeq > st.ackSeq {
		missing = st.finalSeq - st.ackSeq
	}
	extra := time.Duration(pendingSegs)*dictationTimeoutPerPendingSeg +
		time.Duration(pendingAudioSeconds)*dictationTimeoutPerAudioSecond +
		time.Duration(missing)*dictationTimeoutPerMissingSeq
	timeout := m.FinalTimeout + extra
	if timeout > dictationFinalTimeoutMax {
		timeout = dictationFinalTimeoutMax
	}
	if timeout < m.FinalTimeout {
		timeout = m.FinalTimeout
	}
	return timeout
}

func (m *DictationManager) persistDebugLocked(st *dictationStream) string {
	if m.debugDir == "" || len(st.debugAudio) == 0 {
		return ""
	}
	if st.debugRecording != "" {
		return st.debugRecording
	}
	if err := os.MkdirAll(m.debugDir, 0o700); err != nil {
		return ""
	}
	name := fmt.Sprintf("%s-%s.wav", time.Now().UTC().Format("20060102T150405"), sanitizeFileComponent(st.id))
	path := filepath.Join(m.debugDir, name)
	if err := os.WriteFile(path, encodeWAV16(st.debugAudio, dictationSampleRate), 0o600); err != nil {
		return ""
	}
	st.debugRecording = path
	return path
}

func sanitizeFileComponent(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	if b.Len() == 0 {
		return "dictation"
	}
	return b.String()
}
