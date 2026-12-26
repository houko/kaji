//go:build !js

package providers

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/kovidgoyal/imaging"
)

func TestPassingAndRefusedErrorParity(t *testing.T) {
	refStatus := regexp.MustCompile(`(?i)\b(?:status(?: code)?|api error|http(?:/[\d.]+)?|error(?: code)?)\s*[:=(]?\s*([45]\d\d)\b`)
	refPassing := regexp.MustCompile(`(?i)overloaded|high demand|at capacity|temporarily unavailable|service unavailable|bad gateway|gateway time-?out|internal server error|server had an error` +
		`|connection (?:reset|dropped|lost|error|aborted|timed out)|stream (?:disconnected|ended unexpectedly)|socket hang up|fetch failed|request timed out|i/o timeout|tls handshake timeout` +
		`|network is unreachable|no route to host|no such host|could not resolve host|\b(?:econnreset|etimedout|enetdown|enetunreach|ehostunreach|eai_again|enotfound)\b`)
	refRefused := regexp.MustCompile(`(?i)invalid (?:x-)?api[- ]?key|incorrect api key|not logged in|please run /login|log ?in again|sign in again|failed to authenticate|authentication[_ ](?:error|failed)|\bunauthorized\b|permission_error` +
		`|model[^\n]{0,80}(?:not found|not exist|not supported|not available)|unknown model|issue with the selected model`)
	passCodes := []int{408, 429, 500, 502, 503, 504, 529}
	refCodes := []int{401, 402, 403, 404}
	refLastStatus := func(s string) int {
		m := refStatus.FindAllStringSubmatch(s, -1)
		if len(m) == 0 {
			return 0
		}
		c, _ := strconv.Atoi(m[len(m)-1][1])
		return c
	}

	cases := []string{
		"",
		"API Error: 529 Overloaded",
		"API Error: 503 Service unavailable",
		"API Error: 524 Cloudflare timeout",
		"HTTP/1.1 502 Bad Gateway",
		"HTTP/2 429 Too Many Requests",
		"http 401 unauthorized",
		"error code = 500",
		"status(408)",
		"status code: 404",
		"mystatus: 503",
		"status: 5030",
		"status: 503 then status: 401",
		"status: 401 then API Error: 529",
		"Gateway timeout occurred",
		"Gateway time-out occurred",
		"Connection timed out",
		"Connection aborted",
		"Connection lost",
		"Connection reset by peer",
		"Connection refused (ECONNREFUSED)",
		"stream ended unexpectedly",
		"socket hang up",
		"fetch failed",
		"request timed out",
		"i/o timeout",
		"tls handshake timeout",
		"network is unreachable",
		"no route to host",
		"could not resolve host",
		"dial error: EAI_AGAIN",
		"XECONNRESET should not match",
		"ECONNRESET_EXTRA should not match",
		"ENOTFOUND",
		"EHOSTUNREACH",
		"ENETDOWN",
		"ENETUNREACH",
		"ETIMEDOUT",
		"invalid x-api-key",
		"invalid api-key",
		"invalid api key",
		"invalid apikey",
		"incorrect api key",
		"Not logged in",
		"Please run /login",
		"please login again",
		"please log in again",
		"sign in again",
		"failed to authenticate",
		"authentication_error",
		"authentication failed",
		"Unauthorized access",
		"nonunauthorized word",
		"permission_error",
		"model 'claude-9' is not found",
		"model " + strings.Repeat("a", 79) + " not available",
		"model " + strings.Repeat("a", 85) + " not available",
		"model foo\nnot found",
		"model 世界" + strings.Repeat("x", 70) + " not supported",
		"unknown model foo",
		"issue with the selected model",
		"high demand right now",
		"at capacity",
		"temporarily unavailable",
		"internal server error",
		"server had an error",
	}
	for _, tc := range cases {
		tail := tc[max(len(tc)-maxPassingErrorText, 0):]
		wantCode := refLastStatus(tail)
		if gotCode := lastErrorStatus(tail); gotCode != wantCode {
			t.Errorf("lastErrorStatus(%q) = %d, want %d", tc, gotCode, wantCode)
		}
		wantPass := false
		if wantCode != 0 {
			wantPass = slices.Contains(passCodes, wantCode) || (wantCode >= 520 && wantCode <= 527)
		} else {
			wantPass = refPassing.MatchString(tail)
		}
		if gotPass := IsPassingError(tc); gotPass != wantPass {
			t.Errorf("IsPassingError(%q) = %v, want %v", tc, gotPass, wantPass)
		}
		wantRef := false
		if wantCode != 0 {
			wantRef = slices.Contains(refCodes, wantCode)
		} else {
			wantRef = refRefused.MatchString(tail)
		}
		if gotRef := IsRefusedError(tc); gotRef != wantRef {
			t.Errorf("IsRefusedError(%q) = %v, want %v", tc, gotRef, wantRef)
		}
	}
}

func TestClaudeModelNameParity(t *testing.T) {
	refRe := regexp.MustCompile(`^(\d{1,2})(?:-(\d{1,2}))?(?:-\d{8})?$`)
	refName := func(model string) string {
		f, ok := claudeFamilyOf(model)
		if !ok {
			return model
		}
		v := refRe.FindStringSubmatch(strings.TrimPrefix(model, "claude-"+f.alias+"-"))
		switch {
		case v == nil:
			return model
		case v[2] == "":
			return f.label + " " + v[1]
		default:
			return f.label + " " + v[1] + "." + v[2]
		}
	}
	for _, m := range []string{
		"opus", "sonnet[1m]", "claude-haiku-4-5-20251001", "claude-sonnet-4-6",
		"claude-opus-4-20250514", "claude-opus-4", "claude-fable-10-12-20260101",
		"claude-opus-4-5-beta", "claude-opus-4-1234567", "claude-opus-4-123456789",
		"claude-opus-", "claude-opus-123", "custom-model", " claude-haiku-4-5 ",
	} {
		if got, want := claudeModelName(m), refName(m); got != want {
			t.Errorf("claudeModelName(%q) = %q, want %q", m, got, want)
		}
	}
}

func TestReadyPictureAllEXIFOrientations(t *testing.T) {
	// Build an asymmetric 4-quadrant image (w=120, h=80) so every orientation 1..8 is unique.
	quadrants := func(w, h int) *image.NRGBA {
		img := image.NewNRGBA(image.Rect(0, 0, w, h))
		colors := [4]color.NRGBA{
			{R: 230, G: 20, B: 20, A: 255},  // TL: red
			{R: 20, G: 230, B: 20, A: 255},  // TR: green
			{R: 20, G: 20, B: 230, A: 255},  // BL: blue
			{R: 230, G: 230, B: 20, A: 255}, // BR: yellow
		}
		for y := range h {
			for x := range w {
				q := 0
				if x >= w/2 {
					q |= 1
				}
				if y >= h/2 {
					q |= 2
				}
				img.SetNRGBA(x, y, colors[q])
			}
		}
		return img
	}
	src := quadrants(120, 80)
	var rawJPEG bytes.Buffer
	if err := jpeg.Encode(&rawJPEG, src, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
	for orient := 1; orient <= 8; orient++ {
		exif := []byte("Exif\x00\x00MM\x00*\x00\x00\x00\x08\x00\x01\x01\x12\x00\x03\x00\x00\x00\x01\x00\x00\x00\x00\x00\x00\x00\x00")
		exif[25] = byte(orient)
		jpegWithExif := append([]byte{}, rawJPEG.Bytes()[:2]...)
		jpegWithExif = append(jpegWithExif, 0xff, 0xe1)
		jpegWithExif = binary.BigEndian.AppendUint16(jpegWithExif, uint16(len(exif)+2))
		jpegWithExif = append(append(jpegWithExif, exif...), rawJPEG.Bytes()[2:]...)

		if gotOrient := pictureOrientation(jpegWithExif); gotOrient != orient {
			t.Fatalf("orient %d: pictureOrientation = %d", orient, gotOrient)
		}
		if orient == 1 {
			continue
		}
		refImg, err := imaging.Decode(bytes.NewReader(jpegWithExif), imaging.Backends(imaging.GO_IMAGE))
		if err != nil {
			t.Fatalf("orient %d: imaging.Decode: %v", orient, err)
		}
		gotPic, err := readyPicture(jpegWithExif)
		if err != nil {
			t.Fatalf("orient %d: readyPicture: %v", orient, err)
		}
		gotImg, _, err := image.Decode(bytes.NewReader(gotPic.Data))
		if err != nil {
			t.Fatalf("orient %d: decode output: %v", orient, err)
		}
		if gotImg.Bounds() != refImg.Bounds() {
			t.Fatalf("orient %d: bounds = %v, want %v", orient, gotImg.Bounds(), refImg.Bounds())
		}
		w, h := gotImg.Bounds().Dx(), gotImg.Bounds().Dy()
		for _, pt := range [][2]int{{w / 4, h / 4}, {3 * w / 4, h / 4}, {w / 4, 3 * h / 4}, {3 * w / 4, 3 * h / 4}} {
			gr, gg, gb, _ := gotImg.At(pt[0], pt[1]).RGBA()
			rr, rg, rb, _ := refImg.At(pt[0], pt[1]).RGBA()
			diff := func(a, b uint32) uint32 {
				if a > b {
					return a - b
				}
				return b - a
			}
			// Allow small JPEG re-encoding tolerance (~20/255 * 257 = 5140).
			if diff(gr, rr) > 6000 || diff(gg, rg) > 6000 || diff(gb, rb) > 6000 {
				t.Errorf("orient %d at (%d,%d): got RGB(%d,%d,%d), want RGB(%d,%d,%d)",
					orient, pt[0], pt[1], gr>>8, gg>>8, gb>>8, rr>>8, rg>>8, rb>>8)
			}
		}
	}
}
