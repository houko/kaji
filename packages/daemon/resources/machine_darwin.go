//go:build darwin && !ios

package resources

import (
	"context"
	"encoding/binary"
	"os/exec"
	"sync"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
)

const (
	kCFStringEncodingUTF8 = 0x08000100
	kCFNumberSInt64Type   = 4
)

var (
	darwinPowerOnce  sync.Once
	darwinPowerReady bool

	symIOPSCopyPowerSourcesInfo        uintptr
	symIOPSGetProvidingPowerSourceType uintptr
	symIOServiceMatching               uintptr
	symIOServiceGetMatchingService     uintptr
	symIORegistryEntryCreateCFProperty uintptr
	symIOObjectRelease                 uintptr

	symCFRelease                 uintptr
	symCFEqual                   uintptr
	symCFGetTypeID               uintptr
	symCFNumberGetTypeID         uintptr
	symCFDataGetTypeID           uintptr
	symCFNumberGetValue          uintptr
	symCFDataGetLength           uintptr
	fnCFDataGetBytePtr           func(theData uintptr) unsafe.Pointer
	symCFStringCreateWithCString uintptr

	cfNumberTypeID uint64
	cfDataTypeID   uint64
	cfHIDIdleKey   uintptr
	cfBatteryPower uintptr
	cfACPower      uintptr
	cfUPSPower     uintptr

	darwinHIDMu      sync.RWMutex
	darwinHIDService uint32

	cstrIOHIDSystem   = []byte("IOHIDSystem\x00")
	cstrHIDIdleTime   = []byte("HIDIdleTime\x00")
	cstrBatteryPower  = []byte("Battery Power\x00")
	cstrACPower       = []byte("AC Power\x00")
	cstrUPSPower      = []byte("UPS Power\x00")
)

type darwinPowerScratch struct {
	ns    int64
	args1 [1]uintptr
	args2 [2]uintptr
	args3 [3]uintptr
	args4 [4]uintptr
}

var darwinPowerPool = sync.Pool{
	New: func() any {
		return &darwinPowerScratch{}
	},
}

func makeCFString(cstr []byte) uintptr {
	r1, _, _ := purego.SyscallN(symCFStringCreateWithCString, 0, uintptr(unsafe.Pointer(&cstr[0])), kCFStringEncodingUTF8)
	return r1
}

func lookupHIDService() uint32 {
	matching, _, _ := purego.SyscallN(symIOServiceMatching, uintptr(unsafe.Pointer(&cstrIOHIDSystem[0])))
	if matching == 0 {
		return 0
	}
	svc, _, _ := purego.SyscallN(symIOServiceGetMatchingService, 0, matching)
	return uint32(svc)
}

func initDarwinPower() {
	darwinPowerOnce.Do(func() {
		ioLib, err := purego.Dlopen("/System/Library/Frameworks/IOKit.framework/IOKit", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
		if err != nil {
			return
		}
		cfLib, err := purego.Dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
		if err != nil {
			return
		}
		dlsym := func(lib uintptr, name string, dst *uintptr) bool {
			s, err := purego.Dlsym(lib, name)
			if err != nil || s == 0 {
				return false
			}
			*dst = s
			return true
		}
		ok := dlsym(ioLib, "IOPSCopyPowerSourcesInfo", &symIOPSCopyPowerSourcesInfo) &&
			dlsym(ioLib, "IOPSGetProvidingPowerSourceType", &symIOPSGetProvidingPowerSourceType) &&
			dlsym(ioLib, "IOServiceMatching", &symIOServiceMatching) &&
			dlsym(ioLib, "IOServiceGetMatchingService", &symIOServiceGetMatchingService) &&
			dlsym(ioLib, "IORegistryEntryCreateCFProperty", &symIORegistryEntryCreateCFProperty) &&
			dlsym(ioLib, "IOObjectRelease", &symIOObjectRelease) &&
			dlsym(cfLib, "CFRelease", &symCFRelease) &&
			dlsym(cfLib, "CFEqual", &symCFEqual) &&
			dlsym(cfLib, "CFGetTypeID", &symCFGetTypeID) &&
			dlsym(cfLib, "CFNumberGetTypeID", &symCFNumberGetTypeID) &&
			dlsym(cfLib, "CFDataGetTypeID", &symCFDataGetTypeID) &&
			dlsym(cfLib, "CFNumberGetValue", &symCFNumberGetValue) &&
			dlsym(cfLib, "CFDataGetLength", &symCFDataGetLength) &&
			dlsym(cfLib, "CFStringCreateWithCString", &symCFStringCreateWithCString)
		if !ok {
			return
		}
		purego.RegisterLibFunc(&fnCFDataGetBytePtr, cfLib, "CFDataGetBytePtr")
		rNum, _, _ := purego.SyscallN(symCFNumberGetTypeID)
		rData, _, _ := purego.SyscallN(symCFDataGetTypeID)
		cfNumberTypeID = uint64(rNum)
		cfDataTypeID = uint64(rData)
		cfHIDIdleKey = makeCFString(cstrHIDIdleTime)
		cfBatteryPower = makeCFString(cstrBatteryPower)
		cfACPower = makeCFString(cstrACPower)
		cfUPSPower = makeCFString(cstrUPSPower)
		if cfHIDIdleKey == 0 || cfBatteryPower == 0 || cfACPower == 0 || cfUPSPower == 0 {
			return
		}
		darwinHIDService = lookupHIDService()
		darwinPowerReady = true
	})
}

func cfEqual(sc *darwinPowerScratch, a, b uintptr) bool {
	sc.args2[0] = a
	sc.args2[1] = b
	r, _, _ := purego.SyscallN(symCFEqual, sc.args2[:]...)
	return byte(r) != 0
}

// readPowerConcurrent reports whether readOnBattery and readIdleSeconds would spawn slow external tools.
// When IOKit is loaded (the normal macOS path), both calls run in-process without needing a goroutine.
func readPowerConcurrent() bool {
	initDarwinPower()
	return !darwinPowerReady
}

// readOnBattery queries IOKit power sources directly via IOPSCopyPowerSourcesInfo / IOPSGetProvidingPowerSourceType, falling back to pmset if IOKit cannot be loaded.
func readOnBattery(ctx context.Context) (bool, bool) {
	initDarwinPower()
	if darwinPowerReady {
		sc := darwinPowerPool.Get().(*darwinPowerScratch)
		blob, _, _ := purego.SyscallN(symIOPSCopyPowerSourcesInfo)
		if blob == 0 {
			darwinPowerPool.Put(sc)
			return false, false
		}
		sc.args1[0] = blob
		src, _, _ := purego.SyscallN(symIOPSGetProvidingPowerSourceType, sc.args1[:]...)
		var onBatt, known bool
		if src != 0 {
			switch {
			case src == cfBatteryPower || cfEqual(sc, src, cfBatteryPower):
				onBatt, known = true, true
			case src == cfACPower || cfEqual(sc, src, cfACPower):
				onBatt, known = false, true
			case src == cfUPSPower || cfEqual(sc, src, cfUPSPower):
				onBatt, known = false, true
			}
		}
		sc.args1[0] = blob
		purego.SyscallN(symCFRelease, sc.args1[:]...)
		darwinPowerPool.Put(sc)
		return onBatt, known
	}
	out, err := runTool(ctx, "pmset", "-g", "batt")
	if err != nil {
		return false, false
	}
	return parsePmsetOnBattery(out)
}

func getHIDIdleProp(sc *darwinPowerScratch) uintptr {
	darwinHIDMu.RLock()
	svc := darwinHIDService
	darwinHIDMu.RUnlock()
	if svc != 0 {
		sc.args4[0] = uintptr(svc)
		sc.args4[1] = cfHIDIdleKey
		sc.args4[2] = 0
		sc.args4[3] = 0
		prop, _, _ := purego.SyscallN(symIORegistryEntryCreateCFProperty, sc.args4[:]...)
		if prop != 0 {
			return prop
		}
	}
	// Re-acquire cached IOHIDSystem handle on first failure (e.g., if service restarted).
	darwinHIDMu.Lock()
	if darwinHIDService != 0 {
		sc.args1[0] = uintptr(darwinHIDService)
		purego.SyscallN(symIOObjectRelease, sc.args1[:]...)
	}
	darwinHIDService = lookupHIDService()
	svc = darwinHIDService
	darwinHIDMu.Unlock()
	if svc == 0 {
		return 0
	}
	sc.args4[0] = uintptr(svc)
	sc.args4[1] = cfHIDIdleKey
	sc.args4[2] = 0
	sc.args4[3] = 0
	prop, _, _ := purego.SyscallN(symIORegistryEntryCreateCFProperty, sc.args4[:]...)
	return prop
}

// readIdleSeconds reads HIDIdleTime directly from IOHIDSystem via IOKit, falling back to ioreg if IOKit cannot be loaded.
func readIdleSeconds(ctx context.Context) (int64, bool) {
	initDarwinPower()
	if darwinPowerReady {
		sc := darwinPowerPool.Get().(*darwinPowerScratch)
		prop := getHIDIdleProp(sc)
		if prop == 0 {
			darwinPowerPool.Put(sc)
			return 0, false
		}
		sc.args1[0] = prop
		typeID, _, _ := purego.SyscallN(symCFGetTypeID, sc.args1[:]...)
		var secs int64
		var ok bool
		switch uint64(typeID) {
		case cfNumberTypeID:
			sc.ns = 0
			sc.args3[0] = prop
			sc.args3[1] = kCFNumberSInt64Type
			sc.args3[2] = uintptr(unsafe.Pointer(&sc.ns))
			r, _, _ := purego.SyscallN(symCFNumberGetValue, sc.args3[:]...)
			if byte(r) != 0 && sc.ns >= 0 {
				secs, ok = sc.ns/int64(time.Second), true
			}
		case cfDataTypeID:
			sc.args1[0] = prop
			length, _, _ := purego.SyscallN(symCFDataGetLength, sc.args1[:]...)
			if int64(length) == 8 {
				ptr := fnCFDataGetBytePtr(prop)
				if ptr != nil {
					ns := int64(binary.LittleEndian.Uint64(unsafe.Slice((*byte)(ptr), 8)))
					if ns >= 0 {
						secs, ok = ns/int64(time.Second), true
					}
				}
			}
		}
		sc.args1[0] = prop
		purego.SyscallN(symCFRelease, sc.args1[:]...)
		darwinPowerPool.Put(sc)
		return secs, ok
	}
	out, err := runTool(ctx, "ioreg", "-c", "IOHIDSystem", "-d", "4")
	if err != nil {
		return 0, false
	}
	return parseIoregIdleSeconds(out)
}

// runTool runs a short external command and returns its standard output.
func runTool(ctx context.Context, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, toolTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, name, args...).Output()
	return string(out), err
}
