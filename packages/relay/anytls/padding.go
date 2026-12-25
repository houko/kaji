//go:build !js

package anytls

import (
	"crypto/md5"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"math/rand/v2"
	"strconv"
	"strings"
)

// initialPadding is the scheme the protocol prescribes for a client that no server has sent one yet. Servers compare its MD5.
const initialPadding = `stop=8
0=30-30
1=100-400
2=400-500,c,500-1000,c,500-1000,c,500-1000,c,500-1000
3=9-9,500-1000
4=500-1000
5=500-1000
6=500-1000
7=500-1000`

// maxPiece bounds the sizes a server can ask for: one frame carries at most 64 KiB.
const maxPiece = 1<<16 - 1

// piece is one step of a packet's schedule: a write of min to max bytes, or, when check is set, the point to stop at once no data is left.
type piece struct {
	min, max int
	check    bool
}

func (p piece) size() int { return p.min + rand.IntN(p.max-p.min+1) }

// padding says how the first packets of a session are split and filled up.
type padding struct {
	sum     string // MD5 of the scheme's text
	stop    int
	packets [][]piece
}

var defaultPadding = func() *padding {
	p, err := parsePadding(initialPadding)
	if err != nil {
		panic(err)
	}
	return p
}()

func parsePadding(text string) (*padding, error) {
	bad := errors.New("invalid padding scheme")
	sum := md5.Sum([]byte(text))
	p := &padding{sum: hex.EncodeToString(sum[:]), stop: -1, packets: make([][]piece, 0, 8)}
	for line := range strings.Lines(text) {
		key, value, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok {
			continue
		}
		if key == "stop" {
			n, err := strconv.Atoi(value)
			if err != nil || n < 0 {
				return nil, bad
			}
			p.stop = n
			continue
		}
		packet, err := strconv.Atoi(key)
		if err != nil || packet < 0 {
			continue
		}
		var steps []piece
		for step := range strings.SplitSeq(value, ",") {
			if step == "c" {
				steps = append(steps, piece{check: true})
				continue
			}
			low, high, _ := strings.Cut(step, "-")
			a, err1 := strconv.Atoi(low)
			b, err2 := strconv.Atoi(high)
			if a > b {
				a, b = b, a
			}
			if err1 != nil || err2 != nil || a < 0 || b > maxPiece {
				return nil, bad
			}
			steps = append(steps, piece{min: a, max: b})
		}
		if packet >= len(p.packets) {
			if packet < cap(p.packets) {
				p.packets = p.packets[:packet+1]
			} else {
				grown := make([][]piece, packet+1, max(packet+1, cap(p.packets)*2))
				copy(grown, p.packets)
				p.packets = grown
			}
		}
		p.packets[packet] = steps
	}
	if p.stop < 0 {
		return nil, bad
	}
	return p, nil
}

// authPadding is the number of filler bytes sent with the password, packet 0.
func (p *padding) authPadding() int {
	if p.stop > 0 && len(p.packets) > 0 {
		for _, s := range p.packets[0] {
			if !s.check {
				return s.size()
			}
		}
	}
	return 0
}

// writeSplit cuts the frames of packet number n according to the padding scheme and writes each
// piece to w, reusing *scratch for any waste-padded piece to avoid per-write heap allocations.
func (p *padding) writeSplit(n int, data []byte, scratch *[]byte, write func([]byte) error) error {
	if n < p.stop && n >= 0 && n < len(p.packets) {
		for _, s := range p.packets[n] {
			if s.check {
				if len(data) == 0 {
					return nil
				}
				continue
			}
			size := s.size()
			if len(data) >= size {
				if size > 0 {
					if err := write(data[:size:size]); err != nil {
						return err
					}
					data = data[size:]
				}
				continue
			}
			if fill := size - len(data) - headerSize; fill >= 0 {
				need := len(data) + headerSize + fill
				buf := *scratch
				if cap(buf) < need {
					buf = make([]byte, need)
					*scratch = buf
				} else {
					buf = buf[:need]
					clear(buf[len(data)+headerSize:])
				}
				copy(buf, data)
				hdr := buf[len(data):]
				hdr[0] = cmdWaste
				hdr[1], hdr[2], hdr[3], hdr[4] = 0, 0, 0, 0
				binary.BigEndian.PutUint16(hdr[5:7], uint16(fill))
				if err := write(buf); err != nil {
					return err
				}
			} else if len(data) > 0 {
				if err := write(data[:len(data):len(data)]); err != nil {
					return err
				}
			}
			data = nil
		}
	}
	if len(data) > 0 {
		return write(data)
	}
	return nil
}
func (p *padding) split(n int, data []byte) [][]byte {
	return p.splitInto(n, data, nil)
}

func (p *padding) splitInto(n int, data []byte, out [][]byte) [][]byte {
	if n < p.stop && n >= 0 && n < len(p.packets) {
		for _, s := range p.packets[n] {
			if s.check {
				if len(data) == 0 {
					return out
				}
				continue
			}
			size := s.size()
			if len(data) >= size {
				if size > 0 {
					out = append(out, data[:size:size])
					data = data[size:]
				}
				continue
			}
			// Too little data left: a waste frame fills the write up, when there is room for its header.
			if fill := size - len(data) - headerSize; fill >= 0 {
				w := make([]byte, len(data)+headerSize+fill)
				copy(w, data)
				hdr := w[len(data):]
				hdr[0] = cmdWaste
				binary.BigEndian.PutUint16(hdr[5:7], uint16(fill))
				out = append(out, w)
			} else if len(data) > 0 {
				out = append(out, data[:len(data):len(data)])
			}
			data = nil
		}
	}
	if len(data) > 0 {
		out = append(out, data)
	}
	return out
}
