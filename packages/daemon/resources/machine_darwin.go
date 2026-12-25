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

	fnIOPSCopyPowerSourcesInfo        func() uintptr
	fnIOPSGetProvidingPowerSourceType func(snapshot uintptr) uintptr
	fnIOServiceMatching               func(name string) uintptr
	fnIOServiceGetMatchingService     func(mainPort uint32, matching uintptr) uint32
	fnIORegistryEntryCreateCFProperty func(entry uint32, key, allocator uintptr, options uint32) uintptr
	fnIOObjectRelease                 func(object uint32) int32

	fnCFRelease                 func(cf uintptr)
	fnCFGetTypeID               func(cf uintptr) uint64
	fnCFNumberGetTypeID         func() uint64
	fnCFDataGetTypeID           func() uint64
	fnCFNumberGetValue          func(num uintptr, theType int64, valuePtr unsafe.Pointer) bool
	fnCFDataGetLength           func(theData uintptr) int64
	fnCFDataGetBytePtr          func(theData uintptr) unsafe.Pointer
	fnCFStringCreateWithCString func(alloc uintptr, cStr string, encoding uint32) uintptr
	fnCFStringGetCString        func(theString uintptr, buffer *byte, bufferSize int64, encoding uint32) bool

	cfNumberTypeID uint64
	cfDataTypeID   uint64
	cfHIDIdleKey   uintptr
)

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
		purego.RegisterLibFunc(&fnIOPSCopyPowerSourcesInfo, ioLib, "IOPSCopyPowerSourcesInfo")
		purego.RegisterLibFunc(&fnIOPSGetProvidingPowerSourceType, ioLib, "IOPSGetProvidingPowerSourceType")
		purego.RegisterLibFunc(&fnIOServiceMatching, ioLib, "IOServiceMatching")
		purego.RegisterLibFunc(&fnIOServiceGetMatchingService, ioLib, "IOServiceGetMatchingService")
		purego.RegisterLibFunc(&fnIORegistryEntryCreateCFProperty, ioLib, "IORegistryEntryCreateCFProperty")
		purego.RegisterLibFunc(&fnIOObjectRelease, ioLib, "IOObjectRelease")

		purego.RegisterLibFunc(&fnCFRelease, cfLib, "CFRelease")
		purego.RegisterLibFunc(&fnCFGetTypeID, cfLib, "CFGetTypeID")
		purego.RegisterLibFunc(&fnCFNumberGetTypeID, cfLib, "CFNumberGetTypeID")
		purego.RegisterLibFunc(&fnCFDataGetTypeID, cfLib, "CFDataGetTypeID")
		purego.RegisterLibFunc(&fnCFNumberGetValue, cfLib, "CFNumberGetValue")
		purego.RegisterLibFunc(&fnCFDataGetLength, cfLib, "CFDataGetLength")
		purego.RegisterLibFunc(&fnCFDataGetBytePtr, cfLib, "CFDataGetBytePtr")
		purego.RegisterLibFunc(&fnCFStringCreateWithCString, cfLib, "CFStringCreateWithCString")
		purego.RegisterLibFunc(&fnCFStringGetCString, cfLib, "CFStringGetCString")

		cfNumberTypeID = fnCFNumberGetTypeID()
		cfDataTypeID = fnCFDataGetTypeID()
		cfHIDIdleKey = fnCFStringCreateWithCString(0, "HIDIdleTime", kCFStringEncodingUTF8)
		darwinPowerReady = cfHIDIdleKey != 0
	})
}

// readOnBattery queries IOKit power sources directly via IOPSCopyPowerSourcesInfo / IOPSGetProvidingPowerSourceType, falling back to pmset if IOKit cannot be loaded.
func readOnBattery(ctx context.Context) (bool, bool) {
	initDarwinPower()
	if darwinPowerReady {
		blob := fnIOPSCopyPowerSourcesInfo()
		if blob != 0 {
			defer fnCFRelease(blob)
			src := fnIOPSGetProvidingPowerSourceType(blob)
			if src != 0 {
				var buf [64]byte
				if fnCFStringGetCString(src, &buf[0], int64(len(buf)), kCFStringEncodingUTF8) {
					n := 0
					for n < len(buf) && buf[n] != 0 {
						n++
					}
					switch string(buf[:n]) {
					case "Battery Power":
						return true, true
					case "AC Power", "UPS Power":
						return false, true
					}
				}
			}
		}
		return false, false
	}
	out, err := runTool(ctx, "pmset", "-g", "batt")
	if err != nil {
		return false, false
	}
	return parsePmsetOnBattery(out)
}

// readIdleSeconds reads HIDIdleTime directly from IOHIDSystem via IOKit, falling back to ioreg if IOKit cannot be loaded.
func readIdleSeconds(ctx context.Context) (int64, bool) {
	initDarwinPower()
	if darwinPowerReady {
		matching := fnIOServiceMatching("IOHIDSystem")
		if matching == 0 {
			return 0, false
		}
		service := fnIOServiceGetMatchingService(0, matching)
		if service == 0 {
			return 0, false
		}
		defer fnIOObjectRelease(service)
		prop := fnIORegistryEntryCreateCFProperty(service, cfHIDIdleKey, 0, 0)
		if prop == 0 {
			return 0, false
		}
		defer fnCFRelease(prop)
		switch fnCFGetTypeID(prop) {
		case cfNumberTypeID:
			var ns int64
			if fnCFNumberGetValue(prop, kCFNumberSInt64Type, unsafe.Pointer(&ns)) && ns >= 0 {
				return ns / int64(time.Second), true
			}
		case cfDataTypeID:
			if fnCFDataGetLength(prop) == 8 {
				ptr := fnCFDataGetBytePtr(prop)
				if ptr != nil {
					ns := int64(binary.LittleEndian.Uint64(unsafe.Slice((*byte)(ptr), 8)))
					if ns >= 0 {
						return ns / int64(time.Second), true
					}
				}
			}
		}
		return 0, false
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
