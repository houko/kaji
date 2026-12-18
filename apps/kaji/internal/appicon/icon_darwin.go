//go:build darwin && !ios

package appicon

import (
	"embed"
	"errors"
	"github.com/ebitengine/purego/objc"
	"runtime"
)

//go:embed *.png
var images embed.FS

const Supported = true

func PNG(value string) []byte {
	data, err := images.ReadFile(Name(value) + ".png")
	if err != nil {
		panic(err)
	}
	return data
}

// Use AppKit until NSGo supports runtime Dock images: https://github.com/nsgo-dev/nsgo/issues/4900
func Apply(value string) error {
	class := objc.ID(objc.GetClass("NSApplication"))
	if class == 0 {
		return nil
	}
	sel := objc.RegisterName
	app := class.Send(sel("sharedApplication"))
	png := PNG(value)
	data := objc.ID(objc.GetClass("NSData")).Send(sel("alloc")).Send(sel("initWithBytes:length:"), &png[0], uintptr(len(png)))
	runtime.KeepAlive(png)
	if data == 0 {
		return errors.New("cannot load Dock image")
	}
	defer data.Send(sel("release"))
	image := objc.ID(objc.GetClass("NSImage")).Send(sel("alloc")).Send(sel("initWithData:"), data)
	if image == 0 {
		return errors.New("cannot decode Dock image")
	}
	defer image.Send(sel("release"))
	if objc.Send[bool](objc.ID(objc.GetClass("NSThread")), sel("isMainThread")) {
		app.Send(sel("setApplicationIconImage:"), image)
	} else {
		app.Send(sel("performSelectorOnMainThread:withObject:waitUntilDone:"), sel("setApplicationIconImage:"), image, false)
	}
	return nil
}
