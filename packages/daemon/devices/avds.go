//go:build !js

package devices

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"gopkg.in/ini.v1"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// avds starts and shuts down Android's virtual devices.
type avds struct {
	adb *adb
	// path finds the emulator program and home the folder of the virtual devices.
	path, home func() string
	// launch starts the emulator and sends once on ended, why, when it ends.
	launch func(emulator, name string) (ended <-chan error, kill func(), err error)
	poll   time.Duration
}

func newAVDs(a *adb) *avds {
	return &avds{adb: a, path: func() string { return findInSDK("emulator", "emulator") }, home: avdHome, launch: launchEmulator, poll: time.Second}
}

// avdHome is where the emulator looks for virtual devices.
func avdHome() string {
	if dir := os.Getenv("ANDROID_AVD_HOME"); dir != "" {
		return dir
	}
	if dir := os.Getenv("ANDROID_USER_HOME"); dir != "" {
		return filepath.Join(dir, "avd")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".android", "avd")
}

func (m *avds) installed(ctx context.Context) []installed {
	if m.path() == "" {
		return nil
	}
	list := readAVDs(m.home())
	if len(list) == 0 {
		return nil
	}
	running := m.running(ctx)
	for i := range list {
		if serial, ok := running[list[i].id]; ok {
			list[i].state, list[i].key = protocol.RemoteSimulatorOn, "adb:"+serial
		}
	}
	return list
}

// readAVDs reads the virtual devices of a folder: NAME.ini points to the device's own folder, whose config.ini describes it.
func readAVDs(home string) []installed {
	files, _ := filepath.Glob(filepath.Join(home, "*.ini"))
	var list []installed
	for _, file := range files {
		name := strings.TrimSuffix(filepath.Base(file), ".ini")
		dir := readINI(file).Key("path").String()
		if info, err := os.Stat(dir); err != nil || !info.IsDir() {
			// The folder was copied from another computer.
			dir = filepath.Join(home, name+".avd")
		}
		config := readINI(filepath.Join(dir, "config.ini"))
		if len(config.Keys()) == 0 {
			continue
		}
		sim := installed{id: name, name: config.Key("avd.ini.displayname").MustString(strings.ReplaceAll(name, "_", " ")), system: "Android", state: protocol.RemoteSimulatorOff}
		// The path of its system image, system-images/android-36/google_apis/arm64-v8a/.
		for part := range strings.FieldsFuncSeq(config.Key("image.sysdir.1").String(), func(r rune) bool { return r == '/' || r == '\\' }) {
			if level, ok := strings.CutPrefix(part, "android-"); ok {
				sim.system = "Android API " + level
			}
		}
		list = append(list, sim)
	}
	slices.SortFunc(list, func(a, b installed) int { return compareConcat(a.name, a.id, b.name, b.id) })
	return list
}

func readINI(path string) *ini.Section {
	// A path on Windows ends with the backslash that would continue the line.
	file, err := ini.LoadSources(ini.LoadOptions{Loose: true, SkipUnrecognizableLines: true, IgnoreContinuation: true, IgnoreInlineComment: true}, path)
	if err != nil {
		file = ini.Empty()
	}
	return file.Section("")
}

// running are the serial numbers of the emulators with a picture, by the name of their virtual device.
func (m *avds) running(ctx context.Context) map[string]string {
	out := map[string]string{}
	path := m.adb.path()
	for _, d := range m.adb.devices() {
		serial := strings.TrimPrefix(d.key(), "adb:")
		if !strings.HasPrefix(serial, "emulator-") {
			continue
		}
		// The emulator's console answers with the name and then OK.
		answer, err := m.adb.run(ctx, path, "-s", serial, "emu", "avd", "name")
		if err != nil {
			continue
		}
		name, _, _ := strings.Cut(string(answer), "\n")
		out[strings.TrimSpace(name)] = serial
	}
	return out
}

func (m *avds) start(ctx context.Context, name string) (bool, error) {
	if m.adb.path() == "" {
		return false, errors.New("adb was not found; install the Android SDK Platform-Tools")
	}
	ended, kill, err := m.launch(m.path(), name)
	if err != nil {
		return false, err
	}
	for {
		select {
		case err := <-ended:
			if err == nil {
				err = errors.New("the emulator closed before it was ready")
			}
			return false, err
		case <-ctx.Done():
			// Without a picture nobody could see that it still runs.
			kill()
			return false, errors.New("the emulator took too long to start")
		case <-time.After(m.poll):
			if _, ok := m.running(ctx)[name]; ok {
				return true, nil
			}
		}
	}
}

// stop has the emulator close as its window's button does, which saves its snapshot.
func (m *avds) stop(ctx context.Context, name string) error {
	serial, ok := m.running(ctx)[name]
	if !ok {
		return nil
	}
	if _, err := m.adb.run(ctx, m.adb.path(), "-s", serial, "emu", "kill"); err != nil {
		return err
	}
	for {
		select {
		case <-ctx.Done():
			return errors.New("the emulator did not shut down")
		case <-time.After(m.poll):
			if _, ok := m.running(ctx)[name]; !ok {
				return nil
			}
		}
	}
}

// launchEmulator runs the emulator without a window or sound of its own. It outlives the daemon, so its output goes to a file rather than a pipe.
func launchEmulator(emulator, name string) (<-chan error, func(), error) {
	log, err := os.CreateTemp("", "kaji-emulator-*.log")
	if err != nil {
		return nil, nil, err
	}
	cmd := exec.Command(emulator, "-avd", name, "-no-window", "-no-audio", "-no-boot-anim")
	cmd.Stdout, cmd.Stderr = log, log
	detach(cmd)
	err = cmd.Start()
	log.Close()
	if err != nil {
		_ = os.Remove(log.Name())
		return nil, nil, err
	}
	ended := make(chan error, 1)
	go func() {
		err := cmd.Wait()
		if said := lastError(log.Name()); err != nil && said != "" {
			err = fmt.Errorf("emulator: %s", said)
		}
		_ = os.Remove(log.Name())
		ended <- err
	}()
	return ended, func() { _ = cmd.Process.Kill() }, nil
}

// lastError is the last error in the emulator's log: "ERROR   | Not enough space to create userdata partition."
func lastError(path string) string {
	file, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer file.Close()
	last := ""
	for lines := bufio.NewScanner(file); lines.Scan(); {
		level, text, ok := strings.Cut(lines.Text(), "|")
		if level = strings.TrimSpace(level); ok && (level == "ERROR" || level == "FATAL") {
			last = strings.TrimSpace(text)
		}
	}
	return last
}
