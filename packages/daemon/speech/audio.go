package speech

import (
	"encoding/binary"
	"errors"
	"math"
	"unsafe"
)

var hostLittleEndian = func() bool {
	var v uint16 = 1
	return *(*byte)(unsafe.Pointer(&v)) == 1
}()

// pcm16Resampler converts a 16-bit mono PCM stream between sample rates with linear interpolation, carrying the last input sample across chunk boundaries (port of Paseo's Pcm16MonoResampler).
type pcm16Resampler struct {
	step     float64
	intStep  int
	pos      float64
	carry    int16
	hasCarry bool
}

func newPCM16Resampler(inputRate, outputRate int) *pcm16Resampler {
	r := &pcm16Resampler{step: float64(inputRate) / float64(outputRate)}
	if inputRate > 0 && outputRate > 0 && inputRate%outputRate == 0 {
		r.intStep = inputRate / outputRate
	}
	return r
}

func scalePCM16Sample(s int16) int16 {
	// Exact integer equivalent of int16(math.Round(float64(s) * (32767.0 / 32768.0))) for all int16 values.
	if s > 16384 {
		return s - 1
	}
	if s < -16384 {
		return s + 1
	}
	return s
}

func (r *pcm16Resampler) process(in []int16) []int16 {
	return r.processInto(nil, in)
}

func (r *pcm16Resampler) processInto(dst, in []int16) []int16 {
	out, _ := r.appendWithPeak(dst[:0], in)
	return out
}

// appendWithPeak resamples in, appends the output directly to dst, and returns the peak absolute amplitude of the appended samples.
func (r *pcm16Resampler) appendWithPeak(dst, in []int16) ([]int16, int) {
	if len(in) == 0 {
		return dst, 0
	}
	carry := r.carry
	hasCarry := r.hasCarry
	r.carry, r.hasCarry = in[len(in)-1], true

	totalLen := len(in)
	if hasCarry {
		totalLen++
	}
	if totalLen < 2 {
		return dst, 0
	}

	baseLen := len(dst)
	peak := 0
	if r.intStep > 0 {
		maxPosInt := totalLen - 1
		stepInt := r.intStep
		p := int(r.pos)
		count := 0
		if p < maxPosInt {
			count = (maxPosInt-1-p)/stepInt + 1
		}
		if count == 0 {
			p -= maxPosInt
			if p < 0 {
				p = 0
			}
			r.pos = float64(p)
			return dst, 0
		}
		if cap(dst) < baseLen+count {
			newCap := max(cap(dst)*2, baseLen+count)
			grown := make([]int16, baseLen+count, newCap)
			copy(grown, dst)
			dst = grown
		} else {
			dst = dst[:baseLen+count]
		}
		out := dst[baseLen:]
		outIdx := 0
		if hasCarry {
			if p == 0 {
				v := scalePCM16Sample(carry)
				out[0] = v
				a := int(v)
				if a < 0 {
					a = -a
				}
				if a > peak {
					peak = a
				}
				outIdx = 1
				p += stepInt
			}
			for ; outIdx < count; outIdx++ {
				v := scalePCM16Sample(in[p-1])
				out[outIdx] = v
				a := int(v)
				if a < 0 {
					a = -a
				}
				if a > peak {
					peak = a
				}
				p += stepInt
			}
		} else {
			for ; outIdx < count; outIdx++ {
				v := scalePCM16Sample(in[p])
				out[outIdx] = v
				a := int(v)
				if a < 0 {
					a = -a
				}
				if a > peak {
					peak = a
				}
				p += stepInt
			}
		}
		p -= maxPosInt
		if p < 0 {
			p = 0
		}
		r.pos = float64(p)
		return dst, peak
	}

	maxPos := float64(totalLen - 1)
	need := int(maxPos/r.step) + 2
	if cap(dst) < baseLen+need {
		newCap := max(cap(dst)*2, baseLen+need)
		grown := make([]int16, baseLen, newCap)
		copy(grown, dst)
		dst = grown
	}

	const scale = 32767.0 / 32768.0
	pos := r.pos
	step := r.step

	if hasCarry {
		// Interpolate across the carry -> in[0] boundary while pos < 1.
		c0 := float64(carry)
		in0 := float64(in[0])
		for pos < 1.0 && pos < maxPos {
			v := (c0 + (in0-c0)*pos) * scale
			if v > 32767 {
				v = 32767
			} else if v < -32767 {
				v = -32767
			}
			s := int16(math.Round(v))
			dst = append(dst, s)
			a := int(s)
			if a < 0 {
				a = -a
			}
			if a > peak {
				peak = a
			}
			pos += step
		}
		for pos < maxPos {
			i := int(pos)
			frac := pos - float64(i)
			a0 := float64(in[i-1])
			b0 := float64(in[i])
			v := (a0 + (b0-a0)*frac) * scale
			if v > 32767 {
				v = 32767
			} else if v < -32767 {
				v = -32767
			}
			s := int16(math.Round(v))
			dst = append(dst, s)
			av := int(s)
			if av < 0 {
				av = -av
			}
			if av > peak {
				peak = av
			}
			pos += step
		}
	} else {
		for pos < maxPos {
			i := int(pos)
			frac := pos - float64(i)
			a0 := float64(in[i])
			b0 := float64(in[i+1])
			v := (a0 + (b0-a0)*frac) * scale
			if v > 32767 {
				v = 32767
			} else if v < -32767 {
				v = -32767
			}
			s := int16(math.Round(v))
			dst = append(dst, s)
			av := int(s)
			if av < 0 {
				av = -av
			}
			if av > peak {
				peak = av
			}
			pos += step
		}
	}

	pos -= maxPos
	if pos < 0 {
		pos = 0
	}
	r.pos = pos
	return dst, peak
}

func isRateDelim(b byte) bool {
	return b == ';' || b == ',' || b == ' ' || b == '\t' || b == '\n' || b == '\r' || b == '\f' || b == '\v'
}

func isASCIIWS(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r' || b == '\f' || b == '\v'
}

// parsePCMRate extracts "rate=N" from a dictation format string such as "audio/pcm;rate=16000;bits=16".
func parsePCMRate(format string, fallback int) int {
	n := len(format)
	for i := 0; i+5 <= n; i++ {
		if i > 0 && !isRateDelim(format[i-1]) {
			continue
		}
		if (format[i]|0x20) != 'r' || (format[i+1]|0x20) != 'a' || (format[i+2]|0x20) != 't' || (format[i+3]|0x20) != 'e' {
			continue
		}
		j := i + 4
		for j < n && isASCIIWS(format[j]) {
			j++
		}
		if j >= n || format[j] != '=' {
			continue
		}
		j++
		for j < n && isASCIIWS(format[j]) {
			j++
		}
		valStart := j
		val := 0
		overflow := false
		for j < n && format[j] >= '0' && format[j] <= '9' {
			d := int(format[j] - '0')
			if val > (math.MaxInt-d)/10 {
				overflow = true
			} else {
				val = val*10 + d
			}
			j++
		}
		if j == valStart || (j < n && !isRateDelim(format[j])) {
			continue
		}
		if overflow || val <= 0 {
			return fallback
		}
		return val
	}
	return fallback
}

// decodePCM16LE converts little-endian 16-bit PCM bytes to samples.
func decodePCM16LE(raw []byte) ([]int16, error) {
	return decodePCM16LEInto(nil, raw)
}

func decodePCM16LEInto(dst []int16, raw []byte) ([]int16, error) {
	if len(raw)%2 != 0 {
		return nil, errors.New("PCM16 chunk length must be even")
	}
	n := len(raw) / 2
	if cap(dst) < n {
		dst = make([]int16, n)
	} else {
		dst = dst[:n]
	}
	if n > 0 {
		if hostLittleEndian {
			dstBytes := unsafe.Slice((*byte)(unsafe.Pointer(unsafe.SliceData(dst))), n*2)
			copy(dstBytes, raw)
		} else {
			_ = raw[n*2-1]
			for i := range dst {
				dst[i] = int16(binary.LittleEndian.Uint16(raw[i*2:]))
			}
		}
	}
	return dst, nil
}

func peakAbs(samples []int16) int {
	var minV, maxV int16
	n := len(samples)
	i := 0
	for ; i+3 < n; i += 4 {
		v0, v1, v2, v3 := samples[i], samples[i+1], samples[i+2], samples[i+3]
		if v0 < minV {
			minV = v0
		}
		if v0 > maxV {
			maxV = v0
		}
		if v1 < minV {
			minV = v1
		}
		if v1 > maxV {
			maxV = v1
		}
		if v2 < minV {
			minV = v2
		}
		if v2 > maxV {
			maxV = v2
		}
		if v3 < minV {
			minV = v3
		}
		if v3 > maxV {
			maxV = v3
		}
	}
	for ; i < n; i++ {
		v := samples[i]
		if v < minV {
			minV = v
		}
		if v > maxV {
			maxV = v
		}
	}
	peak := int(maxV)
	if neg := -int(minV); neg > peak {
		peak = neg
	}
	return peak
}

// encodeWAV16 wraps 16-bit mono PCM samples in a RIFF/WAVE container.
func encodeWAV16(samples []int16, sampleRate int) []byte {
	dataSize := len(samples) * 2
	out := make([]byte, 44+dataSize)
	copy(out[0:4], "RIFF")
	binary.LittleEndian.PutUint32(out[4:8], uint32(36+dataSize))
	copy(out[8:16], "WAVEfmt ")
	binary.LittleEndian.PutUint32(out[16:20], 16)
	binary.LittleEndian.PutUint16(out[20:22], 1)
	binary.LittleEndian.PutUint16(out[22:24], 1)
	binary.LittleEndian.PutUint32(out[24:28], uint32(sampleRate))
	binary.LittleEndian.PutUint32(out[28:32], uint32(sampleRate*2))
	binary.LittleEndian.PutUint16(out[32:34], 2)
	binary.LittleEndian.PutUint16(out[34:36], 16)
	copy(out[36:40], "data")
	binary.LittleEndian.PutUint32(out[40:44], uint32(dataSize))
	if len(samples) > 0 {
		pcm := out[44:]
		if hostLittleEndian {
			srcBytes := unsafe.Slice((*byte)(unsafe.Pointer(unsafe.SliceData(samples))), dataSize)
			copy(pcm, srcBytes)
		} else {
			_ = pcm[dataSize-1]
			for i, v := range samples {
				binary.LittleEndian.PutUint16(pcm[i*2:], uint16(v))
			}
		}
	}
	return out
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
	ch := int(channels)
	frames := len(pcm) / (2 * ch)
	out := make([]int16, frames)
	if frames == 0 {
		return out, int(rate), nil
	}
	switch ch {
	case 1:
		if hostLittleEndian {
			dstBytes := unsafe.Slice((*byte)(unsafe.Pointer(unsafe.SliceData(out))), frames*2)
			copy(dstBytes, pcm[:frames*2])
		} else {
			_ = pcm[frames*2-1]
			for i := range out {
				out[i] = int16(binary.LittleEndian.Uint16(pcm[i*2:]))
			}
		}
	case 2:
		if hostLittleEndian && uintptr(unsafe.Pointer(unsafe.SliceData(pcm)))%2 == 0 {
			src := unsafe.Slice((*int16)(unsafe.Pointer(unsafe.SliceData(pcm))), frames*2)
			for i := range out {
				out[i] = int16((int(src[i*2]) + int(src[i*2+1])) / 2)
			}
		} else {
			_ = pcm[frames*4-1]
			for i := range out {
				o := i * 4
				l := int(int16(binary.LittleEndian.Uint16(pcm[o:])))
				r := int(int16(binary.LittleEndian.Uint16(pcm[o+2:])))
				out[i] = int16((l + r) / 2)
			}
		}
	default:
		for i := 0; i < frames; i++ {
			sum := 0
			base := i * ch * 2
			for c := 0; c < ch; c++ {
				sum += int(int16(binary.LittleEndian.Uint16(pcm[base+c*2:])))
			}
			out[i] = int16(sum / ch)
		}
	}
	return out, int(rate), nil
}
