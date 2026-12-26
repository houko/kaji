//go:build !js

package providers

import (
	"bytes"
	"context"
	"encoding/base64"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"strings"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// demoPicturesPrompt in a demo prompt makes the demo agent look at a page in a browser, a tool that returns pictures.
const demoPicturesPrompt = "take screenshots of the page"

func (m *MockProvider) runDemoPictures(ctx context.Context, req TurnRequest, sink EventSink) error {
	if !strings.Contains(strings.ToLower(req.Prompt), demoPicturesPrompt) {
		return nil
	}
	callID := "call-" + uuid.NewString()[:8]
	detail := &protocol.ToolCallDetail{Type: protocol.ToolDetailUnknown, RawInput: map[string]any{"fullPage": true}}
	sink.OnToolCallStart(callID, "mcp__browser__take_screenshot", detail)
	if err := m.sleep(ctx, m.StepDelay/4); err != nil {
		return err
	}
	content := []any{map[string]any{"type": "text", "text": "Took 2 screenshots of the page."}}
	for _, size := range []image.Point{{X: 1280, Y: 800}, {X: 390, Y: 844}} {
		data, err := demoScreenshot(size)
		if err != nil {
			return err
		}
		content = append(content, map[string]any{"type": "image", "mimeType": "image/png", "data": base64.StdEncoding.EncodeToString(data)})
	}
	sink.OnToolCallUpdate(callID, protocol.ToolCallCompleted, &protocol.ToolCallDetail{Type: protocol.ToolDetailPlainText, Output: stringifyToolContent(content), Pictures: req.Pictures.keep(content)})
	return nil
}

// demoScreenshot draws a plain page of size pixels: a header, a large picture and lines of text.
func demoScreenshot(size image.Point) ([]byte, error) {
	img := image.NewRGBA(image.Rectangle{Max: size})
	fill := func(x0, y0, x1, y1 int, c color.RGBA) {
		draw.Draw(img, image.Rect(x0, y0, x1, y1), image.NewUniform(c), image.Point{}, draw.Src)
	}
	fill(0, 0, size.X, size.Y, color.RGBA{250, 250, 248, 255})
	fill(0, 0, size.X, 64, color.RGBA{24, 60, 72, 255})
	fill(24, 22, 144, 42, color.RGBA{240, 236, 222, 255})
	fill(24, 96, size.X-24, 96+size.Y/3, color.RGBA{96, 164, 170, 255})
	fill(24, 96+size.Y/4, size.X-24, 96+size.Y/3, color.RGBA{212, 176, 92, 255})
	for i, y := 0, 128+size.Y/3; y+12 < size.Y-24; i, y = i+1, y+28 {
		fill(24, y, size.X-24-(i%4)*size.X/8, y+12, color.RGBA{206, 210, 208, 255})
	}
	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}
