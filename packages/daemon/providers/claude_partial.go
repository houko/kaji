//go:build !js

package providers

import (
	"log"
	"slices"
	"strings"
)

// claudePartialFlag makes Claude Code send a reply while the model writes it, as stream_event frames, ahead of the complete assistant frame of each block.
const claudePartialFlag = "--include-partial-messages"

func claudeCommand(bin string, prefix []string) string {
	return strings.Join(append([]string{bin}, prefix...), "\x00")
}

// refusedPartial reports whether the exited process is a release that does not know claudePartialFlag, and remembers it for the next sessions. Such a release exits before it says anything; one that worked may have carried out the prompt, so its turn must not be started again whatever its last words are.
func (s *claudeSession) refusedPartial() bool {
	if s.spoke || !strings.Contains(s.stderr.String(), claudePartialFlag) {
		return false
	}
	store := &s.provider.sessions
	store.mu.Lock()
	defer store.mu.Unlock()
	if store.noPartial == nil {
		store.noPartial = make(map[string]bool)
	}
	store.noPartial[s.command] = true
	return true
}

// claudeLiveMessage is the main thread's message as far as its stream_event frames told it.
type claudeLiveMessage struct {
	id string
	// blocks are the text and thinking blocks whose complete frame has not come, oldest first.
	blocks []*claudeLiveBlock
	// cutOff is set when text that is already shown broke off, as when Claude Code asks the model again.
	cutOff bool
}

type claudeLiveBlock struct {
	index int
	kind  string // "text" or "thinking"
	text  strings.Builder
}

// handlePartial shows what the model adds to the main thread's reply. A subagent's timeline takes complete frames only, and the summary a compaction writes is no reply.
func (s *claudeSession) handlePartial(ev map[string]any) {
	if parent, _ := ev["parent_tool_use_id"].(string); parent != "" {
		return
	}
	event, _ := ev["event"].(map[string]any)
	index, _ := event["index"].(float64)
	switch event["type"] {
	case "message_start":
		msg, _ := event["message"].(map[string]any)
		id, _ := msg["id"].(string)
		s.live.start(id)
	case "content_block_start":
		block, _ := event["content_block"].(map[string]any)
		kind, _ := block["type"].(string)
		if kind != "text" && kind != "thinking" {
			return
		}
		// Without a turn to show it, the block is left to its complete frame.
		if turn := s.activeTurn(); turn == nil || turn.compacting {
			return
		}
		s.live.blocks = append(s.live.blocks, &claudeLiveBlock{index: int(index), kind: kind})
	case "content_block_delta":
		delta, _ := event["delta"].(map[string]any)
		b := s.live.block(int(index))
		turn := s.currentTurn()
		if b == nil || turn == nil {
			return
		}
		text, _ := delta[b.kind].(string)
		if text == "" {
			return
		}
		writeBuilderString2x(&b.text, text)
		if b.kind == "thinking" {
			turn.sink.OnReasoningDelta(text)
			return
		}
		turn.sink.OnAssistantDelta(s.live.separate(text))
	}
}

func (l *claudeLiveMessage) start(id string) {
	l.breakOff()
	l.id, l.blocks = id, nil
}

// breakOff notes the shown text that never got its complete frame.
func (l *claudeLiveMessage) breakOff() {
	if slices.ContainsFunc(l.blocks, func(b *claudeLiveBlock) bool { return b.shown("text") }) {
		l.cutOff = true
	}
}

// separate keeps text apart from a reply that broke off before it.
func (l *claudeLiveMessage) separate(text string) string {
	if l.cutOff {
		l.cutOff = false
		return "\n\n" + text
	}
	return text
}

func (l *claudeLiveMessage) block(index int) *claudeLiveBlock {
	for _, b := range l.blocks {
		if b.index == index {
			return b
		}
	}
	return nil
}

// rest returns what is still to be shown of a complete block of message id. The frame does not say which block it is, so it goes to the oldest one it continues; one that continues none replaces the oldest of its message.
func (l *claudeLiveMessage) rest(id, kind, full string) string {
	for i, b := range l.blocks {
		if more, ok := b.missing(kind, full); ok {
			l.blocks = slices.Delete(l.blocks, i, i+1)
			return more
		}
	}
	if id != l.id {
		l.breakOff()
	} else if i := slices.IndexFunc(l.blocks, func(b *claudeLiveBlock) bool { return b.shown(kind) }); i >= 0 {
		l.blocks = slices.Delete(l.blocks, i, i+1)
		log.Printf("claude: a %s block of message %s differs from what was streamed; showing the complete one", kind, id)
		return "\n\n" + full
	}
	if kind == "text" {
		return l.separate(full)
	}
	return full
}

func (b *claudeLiveBlock) shown(kind string) bool {
	return b.kind == kind && b.text.Len() > 0 && strings.TrimSpace(b.text.String()) != ""
}

// missing returns the end of full that was not streamed, and whether full is this block at all. Claude Code can trim a complete block, and a stopped one can be shorter than what was streamed.
func (b *claudeLiveBlock) missing(kind, full string) (string, bool) {
	if !b.shown(kind) {
		return "", false
	}
	streamed := b.text.String()
	if more, ok := strings.CutPrefix(full, streamed); ok {
		return more, true
	}
	return "", strings.HasPrefix(strings.TrimSpace(streamed), strings.TrimSpace(full))
}

const (
	claudeEvNone uint8 = iota
	claudeEvMessageStart
	claudeEvBlockStart
	claudeEvBlockDelta
)

// tryHandleFastStreamEvent parses high-frequency Claude `stream_event` frames
// (`content_block_delta`, `content_block_start`, `message_start`) directly from JSON bytes
// without allocating intermediate maps, returning false for any non-matching or complex frame.
func (s *claudeSession) tryHandleFastStreamEvent(raw []byte) bool {
	i := skipJSONWS(raw, 0)
	if i >= len(raw) || raw[i] != '{' {
		return false
	}
	i = skipJSONWS(raw, i+1)

	var (
		isStreamEvent bool
		sidStart      int
		sidEnd        int
		sidAllocated  string
		hasSID        bool
		hasParent     bool
		eventKind     uint8
		blockIndex    int
		hasEvent      bool
		msgID         string
		blockKind     string
		deltaText     string
		deltaThinking string
	)
	for i < len(raw) && raw[i] != '}' {
		kStart, kEnd, next, ok := scanSimpleJSONString(raw, i)
		if !ok {
			return false
		}
		i = skipJSONWS(raw, next)
		if i >= len(raw) || raw[i] != ':' {
			return false
		}
		i = skipJSONWS(raw, i+1)
		switch string(raw[kStart:kEnd]) {
		case "type":
			vStart, vEnd, vnext, vok := scanSimpleJSONString(raw, i)
			if !vok || string(raw[vStart:vEnd]) != "stream_event" {
				return false
			}
			isStreamEvent = true
			i = vnext
		case "session_id":
			if i+4 <= len(raw) && string(raw[i:i+4]) == "null" {
				i += 4
			} else if ss, se, vnext, vok := scanSimpleJSONString(raw, i); vok {
				sidStart, sidEnd = ss, se
				hasSID = se > ss
				i = vnext
			} else {
				sid, vnext, vok := readFastJSONString(raw, i)
				if !vok {
					return false
				}
				sidAllocated = sid
				hasSID = sid != ""
				i = vnext
			}
		case "parent_tool_use_id":
			if i+4 <= len(raw) && string(raw[i:i+4]) == "null" {
				i += 4
			} else if ps, pe, vnext, vok := scanSimpleJSONString(raw, i); vok {
				if pe > ps {
					hasParent = true
				}
				i = vnext
			} else {
				pid, vnext, vok := readFastJSONString(raw, i)
				if !vok {
					return false
				}
				if pid != "" {
					hasParent = true
				}
				i = vnext
			}
		case "event":
			if hasEvent || i >= len(raw) || raw[i] != '{' {
				return false
			}
			hasEvent = true
			i = skipJSONWS(raw, i+1)
			for i < len(raw) && raw[i] != '}' {
				ekStart, ekEnd, enext, eok := scanSimpleJSONString(raw, i)
				if !eok {
					return false
				}
				i = skipJSONWS(raw, enext)
				if i >= len(raw) || raw[i] != ':' {
					return false
				}
				i = skipJSONWS(raw, i+1)
				switch string(raw[ekStart:ekEnd]) {
				case "type":
					vStart, vEnd, vnext, vok := scanSimpleJSONString(raw, i)
					if !vok {
						return false
					}
					switch string(raw[vStart:vEnd]) {
					case "content_block_delta":
						eventKind = claudeEvBlockDelta
					case "content_block_start":
						eventKind = claudeEvBlockStart
					case "message_start":
						eventKind = claudeEvMessageStart
					default:
						return false
					}
					i = vnext
				case "index":
					v, vnext, vok := scanFastJSONNumber(raw, i)
					if !vok {
						return false
					}
					blockIndex = int(v)
					i = vnext
				case "delta":
					if i >= len(raw) || raw[i] != '{' {
						return false
					}
					i = skipJSONWS(raw, i+1)
					for i < len(raw) && raw[i] != '}' {
						dkStart, dkEnd, dnext, dok := scanSimpleJSONString(raw, i)
						if !dok {
							return false
						}
						i = skipJSONWS(raw, dnext)
						if i >= len(raw) || raw[i] != ':' {
							return false
						}
						i = skipJSONWS(raw, i+1)
						switch string(raw[dkStart:dkEnd]) {
						case "text":
							t, tnext, tok := readFastJSONString(raw, i)
							if !tok {
								return false
							}
							deltaText = t
							i = tnext
						case "thinking":
							t, tnext, tok := readFastJSONString(raw, i)
							if !tok {
								return false
							}
							deltaThinking = t
							i = tnext
						default:
							var sok bool
							i, sok = skipJSONValue(raw, i, 0)
							if !sok {
								return false
							}
						}
						i = skipJSONWS(raw, i)
						if i < len(raw) && raw[i] == ',' {
							i = skipJSONWS(raw, i+1)
							if i >= len(raw) || raw[i] == '}' {
								return false
							}
						} else if i >= len(raw) || raw[i] != '}' {
							return false
						}
					}
					if i >= len(raw) || raw[i] != '}' {
						return false
					}
					i++
				case "content_block":
					if i >= len(raw) || raw[i] != '{' {
						return false
					}
					i = skipJSONWS(raw, i+1)
					for i < len(raw) && raw[i] != '}' {
						bkStart, bkEnd, bnext, bok := scanSimpleJSONString(raw, i)
						if !bok {
							return false
						}
						i = skipJSONWS(raw, bnext)
						if i >= len(raw) || raw[i] != ':' {
							return false
						}
						i = skipJSONWS(raw, i+1)
						if string(raw[bkStart:bkEnd]) == "type" {
							t, tnext, tok := readFastJSONString(raw, i)
							if !tok {
								return false
							}
							blockKind = t
							i = tnext
						} else {
							var sok bool
							i, sok = skipJSONValue(raw, i, 0)
							if !sok {
								return false
							}
						}
						i = skipJSONWS(raw, i)
						if i < len(raw) && raw[i] == ',' {
							i = skipJSONWS(raw, i+1)
							if i >= len(raw) || raw[i] == '}' {
								return false
							}
						} else if i >= len(raw) || raw[i] != '}' {
							return false
						}
					}
					if i >= len(raw) || raw[i] != '}' {
						return false
					}
					i++
				case "message":
					if i >= len(raw) || raw[i] != '{' {
						return false
					}
					i = skipJSONWS(raw, i+1)
					for i < len(raw) && raw[i] != '}' {
						mkStart, mkEnd, mnext, mok := scanSimpleJSONString(raw, i)
						if !mok {
							return false
						}
						i = skipJSONWS(raw, mnext)
						if i >= len(raw) || raw[i] != ':' {
							return false
						}
						i = skipJSONWS(raw, i+1)
						if string(raw[mkStart:mkEnd]) == "id" {
							t, tnext, tok := readFastJSONString(raw, i)
							if !tok {
								return false
							}
							msgID = t
							i = tnext
						} else {
							var sok bool
							i, sok = skipJSONValue(raw, i, 0)
							if !sok {
								return false
							}
						}
						i = skipJSONWS(raw, i)
						if i < len(raw) && raw[i] == ',' {
							i = skipJSONWS(raw, i+1)
							if i >= len(raw) || raw[i] == '}' {
								return false
							}
						} else if i >= len(raw) || raw[i] != '}' {
							return false
						}
					}
					if i >= len(raw) || raw[i] != '}' {
						return false
					}
					i++
				default:
					var sok bool
					i, sok = skipJSONValue(raw, i, 0)
					if !sok {
						return false
					}
				}
				i = skipJSONWS(raw, i)
				if i < len(raw) && raw[i] == ',' {
					i = skipJSONWS(raw, i+1)
					if i >= len(raw) || raw[i] == '}' {
						return false
					}
				} else if i >= len(raw) || raw[i] != '}' {
					return false
				}
			}
			if i >= len(raw) || raw[i] != '}' {
				return false
			}
			i++
		default:
			var sok bool
			i, sok = skipJSONValue(raw, i, 0)
			if !sok {
				return false
			}
		}
		i = skipJSONWS(raw, i)
		if i < len(raw) && raw[i] == ',' {
			i = skipJSONWS(raw, i+1)
			if i >= len(raw) || raw[i] == '}' {
				return false
			}
		} else if i >= len(raw) || raw[i] != '}' {
			return false
		}
	}
	if i >= len(raw) || raw[i] != '}' {
		return false
	}
	if skipJSONWS(raw, i+1) != len(raw) || !isStreamEvent || !hasEvent || eventKind == claudeEvNone {
		return false
	}

	s.spoke = true
	if hasSID {
		if sidAllocated != "" {
			if s.lastSessionID != sidAllocated {
				s.lastSessionID = sidAllocated
				s.mu.Lock()
				s.providerSessionID = sidAllocated
				s.mu.Unlock()
			}
		} else if string(raw[sidStart:sidEnd]) != s.lastSessionID {
			sid := string(raw[sidStart:sidEnd])
			s.lastSessionID = sid
			s.mu.Lock()
			s.providerSessionID = sid
			s.mu.Unlock()
		}
	}
	if hasParent {
		return true
	}
	switch eventKind {
	case claudeEvMessageStart:
		s.live.start(msgID)
	case claudeEvBlockStart:
		if blockKind != "text" && blockKind != "thinking" {
			return true
		}
		if turn := s.activeTurn(); turn == nil || turn.compacting {
			return true
		}
		s.live.blocks = append(s.live.blocks, &claudeLiveBlock{index: blockIndex, kind: blockKind})
	case claudeEvBlockDelta:
		b := s.live.block(blockIndex)
		turn := s.currentTurn()
		if b == nil || turn == nil {
			return true
		}
		var text string
		if b.kind == "text" {
			text = deltaText
		} else if b.kind == "thinking" {
			text = deltaThinking
		}
		if text == "" {
			return true
		}
		writeBuilderString2x(&b.text, text)
		if b.kind == "thinking" {
			turn.sink.OnReasoningDelta(text)
			return true
		}
		turn.sink.OnAssistantDelta(s.live.separate(text))
	}
	return true
}
