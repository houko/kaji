//go:build darwin && !ios

package appicon

import (
	_ "embed"
	"errors"
	"runtime"
	"sync"

	"github.com/ebitengine/purego/objc"
)

var (
	//go:embed ice.png
	pngIce []byte
	//go:embed mint.png
	pngMint []byte
	//go:embed sunset.png
	pngSunset []byte
	//go:embed iris.png
	pngIris []byte
	//go:embed midnight.png
	pngMidnight []byte
	//go:embed classic.png
	pngClassic []byte
)

const Supported = true

func PNG(value string) []byte {
	switch Name(value) {
	case "mint":
		return pngMint
	case "sunset":
		return pngSunset
	case "iris":
		return pngIris
	case "midnight":
		return pngMidnight
	case "classic":
		return pngClassic
	default:
		return pngIce
	}
}

var (
	objcOnce   sync.Once
	clsNSApp   objc.Class
	clsNSData  objc.Class
	clsNSImage objc.Class
	clsNSThrd  objc.Class
	selShared  objc.SEL
	selAlloc   objc.SEL
	selInitBuf objc.SEL
	selRelease objc.SEL
	selInitDat objc.SEL
	selIsMain  objc.SEL
	selSetIcon objc.SEL
	selPerfOnM objc.SEL

	nsImageMu    sync.Mutex
	nsImageCache = map[string]objc.ID{}
)

func initObjC() {
	objcOnce.Do(func() {
		clsNSApp = objc.GetClass("NSApplication")
		clsNSData = objc.GetClass("NSData")
		clsNSImage = objc.GetClass("NSImage")
		clsNSThrd = objc.GetClass("NSThread")
		selShared = objc.RegisterName("sharedApplication")
		selAlloc = objc.RegisterName("alloc")
		selInitBuf = objc.RegisterName("initWithBytes:length:")
		selRelease = objc.RegisterName("release")
		selInitDat = objc.RegisterName("initWithData:")
		selIsMain = objc.RegisterName("isMainThread")
		selSetIcon = objc.RegisterName("setApplicationIconImage:")
		selPerfOnM = objc.RegisterName("performSelectorOnMainThread:withObject:waitUntilDone:")
	})
}

func cachedNSImage(name string) (objc.ID, error) {
	nsImageMu.Lock()
	if img, ok := nsImageCache[name]; ok {
		nsImageMu.Unlock()
		return img, nil
	}
	nsImageMu.Unlock()

	png := PNG(name)
	data := objc.ID(clsNSData).Send(selAlloc).Send(selInitBuf, &png[0], uintptr(len(png)))
	runtime.KeepAlive(png)
	if data == 0 {
		return 0, errors.New("cannot load Dock image")
	}
	defer data.Send(selRelease)
	image := objc.ID(clsNSImage).Send(selAlloc).Send(selInitDat, data)
	if image == 0 {
		return 0, errors.New("cannot decode Dock image")
	}

	nsImageMu.Lock()
	if existing, ok := nsImageCache[name]; ok {
		nsImageMu.Unlock()
		image.Send(selRelease)
		return existing, nil
	}
	nsImageCache[name] = image
	nsImageMu.Unlock()
	return image, nil
}

// Use AppKit until NSGo supports runtime Dock images: https://github.com/nsgo-dev/nsgo/issues/4900
func Apply(value string) error {
	initObjC()
	if clsNSApp == 0 {
		return nil
	}
	app := objc.ID(clsNSApp).Send(selShared)
	image, err := cachedNSImage(Name(value))
	if err != nil {
		return err
	}
	if objc.Send[bool](objc.ID(clsNSThrd), selIsMain) {
		app.Send(selSetIcon, image)
	} else {
		app.Send(selPerfOnM, selSetIcon, image, false)
	}
	return nil
}
