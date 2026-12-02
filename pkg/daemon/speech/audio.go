package speech

import (
	"bytes"
	"encoding/binary"
	"errors"
	"math"
	"regexp"
	"strconv"
)

// pcm16Resampler converts a 16-bit mono PCM stream between sample rates with linear interpolation, carrying the last input sample across chunk boundaries (port of Paseo's Pcm16MonoResampler).
type pcm16Resampler struct {
	step     float64
	pos      float64
	carry    int16
	hasCarry bool
}

func newPCM16Resampler(inputRate, outputRate int) *pcm16Resampler {
	return &pcm16Resampler{step: float64(inputRate) / float64(outputRate)}
}

func (r *pcm16Resampler) process(in []int16) []int16 {
	if len(in) == 0 {
		return nil
	}
	src := make([]float64, 0, len(in)+1)
	if r.hasCarry {
		src = append(src, float64(r.carry)/32768)
	}
	for _, v := range in {
		src = append(src, float64(v)/32768)
	}
	r.carry, r.hasCarry = in[len(in)-1], true
	if len(src) < 2 {
		return nil
	}
	maxPos := float64(len(src) - 1)
	out := make([]int16, 0, int(maxPos/r.step)+1)
	for r.pos < maxPos {
		i := int(r.pos)
		frac := r.pos - float64(i)
		sample := src[i] + (src[i+1]-src[i])*frac
		sample = math.Max(-1, math.Min(1, sample))
		out = append(out, int16(math.Round(sample*32767)))
		r.pos += r.step
	}
	r.pos -= maxPos
	if r.pos < 0 {
		r.pos = 0
	}
	return out
}

var pcmRatePattern = regexp.MustCompile(`(?i)(?:^|[;,\s])rate\s*=\s*(\d+)(?:$|[;,\s])`)

// parsePCMRate extracts "rate=N" from a dictation format string such as "audio/pcm;rate=16000;bits=16".
func parsePCMRate(format string, fallback int) int {
	m := pcmRatePattern.FindStringSubmatch(format)
	if m == nil {
		return fallback
	}
	n, err := strconv.Atoi(m[1])
	if err != nil || n <= 0 {
		return fallback
	}
	return n
}

// decodePCM16LE converts little-endian 16-bit PCM bytes to samples.
func decodePCM16LE(raw []byte) ([]int16, error) {
	if len(raw)%2 != 0 {
		return nil, errors.New("PCM16 chunk length must be even")
	}
	out := make([]int16, len(raw)/2)
	for i := range out {
		out[i] = int16(binary.LittleEndian.Uint16(raw[i*2:]))
	}
	return out, nil
}

func peakAbs(samples []int16) int {
	peak := 0
	for _, v := range samples {
		a := int(v)
		if a < 0 {
			a = -a
		}
		if a > peak {
			peak = a
		}
	}
	return peak
}

// encodeWAV16 wraps 16-bit mono PCM samples in a RIFF/WAVE container.
func encodeWAV16(samples []int16, sampleRate int) []byte {
	dataSize := len(samples) * 2
	buf := bytes.NewBuffer(make([]byte, 0, 44+dataSize))
	buf.WriteString("RIFF")
	_ = binary.Write(buf, binary.LittleEndian, uint32(36+dataSize))
	buf.WriteString("WAVEfmt ")
	_ = binary.Write(buf, binary.LittleEndian, uint32(16))
	_ = binary.Write(buf, binary.LittleEndian, uint16(1))
	_ = binary.Write(buf, binary.LittleEndian, uint16(1))
	_ = binary.Write(buf, binary.LittleEndian, uint32(sampleRate))
	_ = binary.Write(buf, binary.LittleEndian, uint32(sampleRate*2))
	_ = binary.Write(buf, binary.LittleEndian, uint16(2))
	_ = binary.Write(buf, binary.LittleEndian, uint16(16))
	buf.WriteString("data")
	_ = binary.Write(buf, binary.LittleEndian, uint32(dataSize))
	_ = binary.Write(buf, binary.LittleEndian, samples)
	return buf.Bytes()
}

// DecodeWAVPCM16 parses a 16-bit PCM RIFF/WAVE payload into mono samples (multi-channel input is averaged) and its sample rate.
func DecodeWAVPCM16(data []byte) ([]int16, int, error) {
	if len(data) < 12 || string(data[0:4]) != "RIFF" || string(data[8:12]) != "WAVE" {
		return nil, 0, errors.New("invalid WAV header")
	}
	var format, channels, bits uint16
	var rate uint32
	var pcm []byte
	for off := 12; off+8 <= len(data); {
		id := string(data[off : off+4])
		size := int(binary.LittleEndian.Uint32(data[off+4 : off+8]))
		off += 8
		if size < 0 || off+size > len(data) {
			size = len(data) - off
		}
		chunk := data[off : off+size]
		switch id {
		case "fmt ":
			if len(chunk) >= 16 {
				format = binary.LittleEndian.Uint16(chunk[0:2])
				channels = binary.LittleEndian.Uint16(chunk[2:4])
				rate = binary.LittleEndian.Uint32(chunk[4:8])
				bits = binary.LittleEndian.Uint16(chunk[14:16])
			}
		case "data":
			pcm = chunk
		}
		off += size + size%2
	}
	if format != 1 || bits != 16 || channels == 0 || rate == 0 {
		return nil, 0, errors.New("unsupported WAV format (expected 16-bit PCM)")
	}
	frames := len(pcm) / (2 * int(channels))
	out := make([]int16, frames)
	for i := 0; i < frames; i++ {
		sum := 0
		for ch := 0; ch < int(channels); ch++ {
			o := (i*int(channels) + ch) * 2
			sum += int(int16(binary.LittleEndian.Uint16(pcm[o : o+2])))
		}
		out[i] = int16(sum / int(channels))
	}
	return out, int(rate), nil
}
