//go:build darwin && !ios

package trash

import (
	"errors"
	"io/fs"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

// Supported reports whether Move works on this system.
const Supported = true

var foundation = sync.OnceValue(func() error {
	_, err := purego.Dlopen("/System/Library/Frameworks/Foundation.framework/Foundation", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
	return err
})

// move asks the system, which knows the trash of every volume. A process whose HOME is not the user's own, such as a test, has a trash of its own there.
func move(abs string) (Item, error) {
	if home, own := os.Getenv("HOME"), ""; home != "" {
		if u, err := user.Current(); err == nil {
			own = u.HomeDir
		}
		if own != "" && filepath.Clean(home) != filepath.Clean(own) {
			return moveInto(abs, filepath.Join(home, ".Trash"))
		}
	}
	if err := foundation(); err != nil {
		return Item{}, err
	}
	// The autorelease pool belongs to the thread.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	pool := objc.ID(objc.GetClass("NSAutoreleasePool")).Send(objc.RegisterName("new"))
	defer pool.Send(objc.RegisterName("drain"))

	name := objc.ID(objc.GetClass("NSString")).Send(objc.RegisterName("stringWithUTF8String:"), abs)
	if name == 0 {
		return Item{}, errors.New("the name of the file is not text the system can read")
	}
	url := objc.ID(objc.GetClass("NSURL")).Send(objc.RegisterName("fileURLWithPath:"), name)
	manager := objc.ID(objc.GetClass("NSFileManager")).Send(objc.RegisterName("defaultManager"))
	var now, failure objc.ID
	ok := objc.Send[bool](manager, objc.RegisterName("trashItemAtURL:resultingItemURL:error:"), url, unsafe.Pointer(&now), unsafe.Pointer(&failure))
	if !ok {
		if failure != 0 {
			return Item{}, errors.New(text(failure.Send(objc.RegisterName("localizedDescription"))))
		}
		return Item{}, errors.New("the system did not move it to the trash")
	}
	item := Item{From: abs}
	if now != 0 {
		item.Path = text(now.Send(objc.RegisterName("path")))
	}
	return item, nil
}

func text(s objc.ID) string {
	if s == 0 {
		return ""
	}
	return objc.Send[string](s, objc.RegisterName("UTF8String"))
}

// moveInto moves the entry into the folder dir under a free name, as Finder names a second one: "notes 2.txt".
func moveInto(abs, dir string) (Item, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return Item{}, err
	}
	base := filepath.Base(abs)
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	if stem == "" {
		stem, ext = base, ""
	}
	for n := 1; ; n++ {
		name := base
		if n > 1 {
			name = stem + " " + strconv.Itoa(n) + ext
		}
		to := filepath.Join(dir, name)
		if _, err := os.Lstat(to); err == nil {
			continue
		} else if !errors.Is(err, fs.ErrNotExist) {
			return Item{}, err
		}
		if err := os.Rename(abs, to); err != nil {
			return Item{}, err
		}
		return Item{From: abs, Path: to}, nil
	}
}
