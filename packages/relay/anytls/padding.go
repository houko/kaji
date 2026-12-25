//go:build !js

package anytls

import (
	"crypto/md5"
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
	packets map[int][]piece
}

func parsePadding(text string) (*padding, error) {
	bad := errors.New("invalid padding scheme")
	sum := md5.Sum([]byte(text))
	p := &padding{sum: hex.EncodeToString(sum[:]), stop: -1, packets: map[int][]piece{}}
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
		if err != nil {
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
		p.packets[packet] = steps
	}
	if p.stop < 0 {
		return nil, bad
	}
	return p, nil
}

// authPadding is the number of filler bytes sent with the password, packet 0.
func (p *padding) authPadding() int {
	if p.stop > 0 {
		for _, s := range p.packets[0] {
			if !s.check {
				return s.size()
			}
		}
	}
	return 0
}

// zeroPadding is a read-only zero buffer shared by waste padding frames to avoid per-packet allocations.
var zeroPadding [maxPiece]byte

// split cuts the frames of packet number n into the writes the scheme asks for.
func (p *padding) split(n int, data []byte) [][]byte {
	return p.splitInto(n, data, nil)
}

func (p *padding) splitInto(n int, data []byte, out [][]byte) [][]byte {
	if n < p.stop {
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
			w := data[:len(data):len(data)]
			if fill := size - len(data) - headerSize; fill >= 0 {
				w = appendFrame(w, cmdWaste, 0, zeroPadding[:fill])
			}
			if len(w) > 0 {
				out = append(out, w)
			}
			data = nil
		}
	}
	if len(data) > 0 {
		out = append(out, data)
	}
	return out
}
