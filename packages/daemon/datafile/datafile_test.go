//go:build !js

package datafile

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"filippo.io/age"
	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/secrets"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const password = "a long password"

// home is a daemon's home directory with one project, one session that has work ahead, and settings of its own, all named after name.
func home(t *testing.T, name string) *config.Manager {
	t.Helper()
	mgr, err := config.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for key, value := range map[string]any{"listen_addr": "127.0.0.1:1" + name, "default_model": "model-" + name, "turn_max_minutes": 7} {
		if _, err := mgr.SetConfigValue(key, value); err != nil {
			t.Fatal(key, err)
		}
	}
	st, err := store.Open(mgr.HomeDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	_, err = st.SaveProject(protocol.Project{ID: "p" + name, Name: "project-" + name, Path: filepath.Join(t.TempDir(), name)})
	must(t, err)
	at := time.Now().Add(time.Hour)
	_, err = st.SaveSession(protocol.SessionSnapshot{
		ID: "s" + name, Cwd: "/work", Status: protocol.SessionStatusIdle, Labels: map[string]string{"resume_on_startup": "true", "kept": "yes"},
		LaterMessages:  []protocol.LaterMessage{{ID: "l", Text: "later", SendAt: at}},
		QueuedMessages: []protocol.QueuedMessage{{ID: "q", Text: "queued"}, {ID: "r", Text: "queued too"}},
		Goal:           &protocol.SessionGoal{Objective: "finish", Status: protocol.GoalActive},
		UsageLimit:     &protocol.SessionUsageLimit{AutoResume: true, ResetAt: &at},
	})
	must(t, err)
	_, err = st.SaveSchedule(protocol.Schedule{ID: "c" + name, Name: "nightly", Cron: "0 3 * * *", Prompt: "check"})
	must(t, err)
	_, err = st.SaveBot(protocol.Bot{ID: "b" + name, Handle: "bot" + name, Name: "Bot"})
	must(t, err)
	_, err = st.SaveBoard(protocol.Board{ID: "d" + name, ProjectID: "p" + name, Name: "Board", AutoRun: protocol.BoardAutoRun{Enabled: true, Concurrency: 3}})
	must(t, err)
	_, err = st.SaveConnectedHost(protocol.ConnectedHost{ID: "h" + name, Name: "host-" + name, URL: "ws://192.0.2.1:1", AuthToken: "token-of-" + name})
	must(t, err)
	vault := secrets.NewService(st, mgr.HomeDir())
	must(t, vault.SetInternal("cloud.credentials.cloud"+name, "cloud-key-"+name))
	must(t, vault.SetInternal("proxy.url", "http://proxy-"+name))
	must(t, vault.SetInternal("shared", "shared-"+name))
	must(t, os.MkdirAll(filepath.Join(mgr.HomeDir(), "bots", "bot"+name), 0o700))
	must(t, os.WriteFile(filepath.Join(mgr.HomeDir(), "bots", "bot"+name, "SOUL.md"), []byte("soul-"+name), 0o600))
	return mgr
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func export(t *testing.T, mgr *config.Manager, version string) []byte {
	t.Helper()
	var buf bytes.Buffer
	if _, err := Export(t.Context(), &buf, mgr, version, password); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// leftovers are unpacked files an export or import forgot.
func leftovers(t *testing.T, dir string) {
	t.Helper()
	for _, pattern := range []string{".export-*", ".import-*"} {
		if found, _ := filepath.Glob(filepath.Join(dir, pattern)); len(found) > 0 {
			t.Errorf("left behind: %v", found)
		}
	}
}

func apply(t *testing.T, data []byte, to *config.Manager, goOn bool) Result {
	t.Helper()
	f, err := Open(t.Context(), bytes.NewReader(data), to.HomeDir(), "1.2.3.4", password)
	must(t, err)
	res, err := f.Apply(to, goOn)
	must(t, errors.Join(err, f.Close()))
	leftovers(t, to.HomeDir())
	return res
}

func TestMoveToAnotherComputer(t *testing.T) {
	from, to := home(t, "1"), home(t, "2")
	data := export(t, from, "1.2.3.4")
	leftovers(t, from.HomeDir())
	id := to.ServerID()
	res := apply(t, data, to, false)
	if res.Stopped == nil || *res.Stopped != (store.Stopped{Schedules: 1, Bots: 1, Boards: 1, Goals: 1, Messages: 3}) {
		t.Errorf("stopped = %+v", res.Stopped)
	}
	if len(res.MissingProjects) != 1 {
		t.Errorf("missing projects = %v", res.MissingProjects)
	}

	mgr, err := config.Open(to.HomeDir())
	must(t, err)
	cfg := mgr.Config()
	if cfg.ListenAddr != "127.0.0.1:12" || cfg.DefaultModel != "model-1" || cfg.TurnMaxMinutes != 7 || mgr.ServerID() != id {
		t.Errorf("settings = %q %q %d, server %q", cfg.ListenAddr, cfg.DefaultModel, cfg.TurnMaxMinutes, mgr.ServerID())
	}
	st, err := store.Open(to.HomeDir())
	must(t, err)
	defer st.Close()
	if projects, err := st.ListProjects(); err != nil || len(projects) != 1 || projects[0].ID != "p1" {
		t.Errorf("projects = %+v, %v", projects, err)
	}
	s, _, err := st.GetSession("s1")
	must(t, err)
	if len(s.LaterMessages)+len(s.QueuedMessages) != 0 || s.Goal.Status != protocol.GoalPaused || s.UsageLimit.AutoResume || s.Labels["resume_on_startup"] != "" || s.Labels["kept"] != "yes" {
		t.Errorf("session = %+v", s)
	}
	schedule, _, err := st.GetSchedule("c1")
	must(t, err)
	bot, _, err := st.GetBot("b1")
	must(t, err)
	board, _, err := st.GetBoard("d1")
	must(t, err)
	if !schedule.Paused || !bot.Paused || board.AutoRun.Enabled || board.AutoRun.Concurrency != 3 {
		t.Errorf("still at work: %+v %+v %+v", schedule.Paused, bot.Paused, board.AutoRun)
	}
	if hosts, err := st.ListConnectedHosts(); err != nil || len(hosts) != 1 || hosts[0].ID != "h2" {
		t.Errorf("connected hosts = %+v, %v", hosts, err)
	}
	vault := secrets.NewService(st, to.HomeDir())
	for name, want := range map[string]string{"shared": "shared-1", "proxy.url": "http://proxy-2", "cloud.credentials.cloud1": "cloud-key-1", "cloud.credentials.cloud2": "cloud-key-2"} {
		if got, _, err := vault.GetInternal(name); err != nil || got != want {
			t.Errorf("%s = %q, %v, want %q", name, got, err, want)
		}
	}
	if b, err := os.ReadFile(filepath.Join(to.HomeDir(), "bots", "bot1", "SOUL.md")); err != nil || string(b) != "soul-1" {
		t.Errorf("bot file = %q, %v", b, err)
	}
	if _, err := os.Stat(filepath.Join(to.HomeDir(), "bots", "bot2")); err == nil {
		t.Error("the bot folder of before is still there")
	}
}

func TestMoveGoesOn(t *testing.T) {
	from, to := home(t, "1"), home(t, "2")
	if res := apply(t, export(t, from, "1.2.3.4"), to, true); res.Stopped != nil {
		t.Errorf("stopped = %+v", res.Stopped)
	}
	st, err := store.Open(to.HomeDir())
	must(t, err)
	defer st.Close()
	s, _, err := st.GetSession("s1")
	must(t, err)
	if schedule, _, err := st.GetSchedule("c1"); err != nil || schedule.Paused || len(s.QueuedMessages) != 2 {
		t.Errorf("stopped: %+v, %d queued, %v", schedule.Paused, len(s.QueuedMessages), err)
	}
}

func TestUndo(t *testing.T) {
	from, to := home(t, "1"), home(t, "2")
	if _, err := Undo(to.HomeDir()); err == nil {
		t.Error("undid an import that never was")
	}
	model := func() string {
		mgr, err := config.Open(to.HomeDir())
		must(t, err)
		return mgr.Config().DefaultModel
	}
	apply(t, export(t, from, "1.2.3.4"), to, false)
	for _, want := range []string{"model-2", "model-1"} {
		if _, err := Undo(to.HomeDir()); err != nil {
			t.Fatal(err)
		}
		if got := model(); got != want {
			t.Errorf("after undo: %q, want %q", got, want)
		}
	}
	if kept, _ := filepath.Glob(filepath.Join(to.HomeDir(), "backups", keptPrefix+"*")); len(kept) != 1 {
		t.Errorf("kept folders = %v", kept)
	}
}

// What belongs to the computer must not leave it, and nothing in the file may be readable.
func TestFileContent(t *testing.T) {
	from := home(t, "1")
	must(t, from.SetPassword("daemon password"))
	data := export(t, from, "1.2.3.4")
	if bytes.Contains(data, []byte("project-1")) {
		t.Error("the file is readable")
	}
	identity, err := age.NewScryptIdentity(password)
	must(t, err)
	plain, err := age.Decrypt(bytes.NewReader(data), identity)
	must(t, err)
	zr, err := gzip.NewReader(plain)
	must(t, err)
	var all bytes.Buffer
	var names []string
	for tr := tar.NewReader(zr); ; {
		h, err := tr.Next()
		if err != nil {
			break
		}
		names = append(names, h.Name)
		_, err = all.ReadFrom(tr)
		must(t, err)
	}
	if got := strings.Join(names, " "); got != "manifest.json config.yaml kaji.db secrets.key bots/bot1/SOUL.md" {
		t.Errorf("entries = %s", got)
	}
	for _, secret := range []string{"token-of-1", "password_hash", "127.0.0.1:11"} {
		if bytes.Contains(all.Bytes(), []byte(secret)) {
			t.Errorf("the file holds %s", secret)
		}
	}
	if !bytes.Contains(all.Bytes(), []byte("project-1")) {
		t.Error("the project is missing")
	}
}

func TestRefusedFiles(t *testing.T) {
	from, to := home(t, "1"), home(t, "2")
	good := export(t, from, "1.2.3.4")
	pack := func(names ...string) []byte {
		var buf bytes.Buffer
		recipient, err := age.NewScryptRecipient(password)
		must(t, err)
		recipient.SetWorkFactor(10)
		sealed, err := age.Encrypt(&buf, recipient)
		must(t, err)
		zw := gzip.NewWriter(sealed)
		tw := tar.NewWriter(zw)
		must(t, addBytes(tw, manifestName, []byte(`{"format":1,"version":"1.2.3.4"}`)))
		for _, name := range names {
			must(t, addBytes(tw, name, []byte("x")))
		}
		must(t, errors.Join(tw.Close(), zw.Close(), sealed.Close()))
		return buf.Bytes()
	}
	for name, c := range map[string]struct {
		data     []byte
		password string
		want     string
	}{
		"wrong password":  {good, "another password", ErrPassword.Error()},
		"cut off":         {good[:len(good)-20], password, "damaged"},
		"other file":      {[]byte("PK\x03\x04"), password, "not a data file"},
		"newer Kaji":      {export(t, from, "1.2.4.0"), password, "newer"},
		"outside":         {pack("../server-id"), password, "does not belong"},
		"through a bot":   {pack("bots/../../server-id"), password, "damaged"},
		"identity":        {pack("server-id"), password, "does not belong"},
		"no database":     {pack("config.yaml"), password, "not complete"},
		"broken database": {pack("config.yaml", "kaji.db"), password, "database"},
	} {
		f, err := Open(t.Context(), bytes.NewReader(c.data), to.HomeDir(), "1.2.3.4", c.password)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", name, err, c.want)
		}
		if f != nil {
			_ = f.Close()
		}
		leftovers(t, to.HomeDir())
	}
	if _, err := Export(t.Context(), &bytes.Buffer{}, from, "1.2.3.4", "short"); err == nil {
		t.Error("a short password was taken")
	}
}

type afterBytes struct {
	n    int
	then func()
}

func (a *afterBytes) Write(p []byte) (int, error) {
	if a.n -= len(p); a.n < 0 {
		a.then()
	}
	return len(p), nil
}

func TestStoppedHalfWay(t *testing.T) {
	from, to := home(t, "1"), home(t, "2")
	data := export(t, from, "1.2.3.4")
	ctx, stop := context.WithCancel(t.Context())
	if _, err := Export(ctx, &afterBytes{n: 100, then: stop}, from, "1.2.3.4", password); !errors.Is(err, context.Canceled) {
		t.Errorf("a stopped export: %v", err)
	}
	leftovers(t, from.HomeDir())
	if _, err := Open(ctx, bytes.NewReader(data), to.HomeDir(), "1.2.3.4", password); !errors.Is(err, context.Canceled) {
		t.Errorf("a stopped import: %v", err)
	}
	leftovers(t, to.HomeDir())
}

// A process that is killed cannot remove what it unpacked.
func TestLeftoversOfAKilledProcess(t *testing.T) {
	from, to := home(t, "1"), home(t, "2")
	left := func(mgr *config.Manager, name string, age time.Duration) string {
		dir := filepath.Join(mgr.HomeDir(), name)
		must(t, os.Mkdir(dir, 0o700))
		must(t, os.WriteFile(filepath.Join(dir, "secrets.key"), []byte("x"), 0o600))
		at := time.Now().Add(-age)
		must(t, os.Chtimes(dir, at, at))
		return dir
	}
	left(from, ".export-old", 48*time.Hour)
	running := left(from, ".export-now", time.Minute)
	data := export(t, from, "1.2.3.4")
	if _, err := os.Stat(running); err != nil {
		t.Errorf("an export took the folder of another one: %v", err)
	}
	must(t, os.RemoveAll(running))
	leftovers(t, from.HomeDir())
	left(to, ".import-old", time.Minute)
	apply(t, data, to, false)
}

func TestScriptsOfABotStayExecutable(t *testing.T) {
	from, to := home(t, "1"), home(t, "2")
	must(t, os.WriteFile(filepath.Join(from.HomeDir(), "bots", "bot1", "check.sh"), []byte("#!/bin/sh\n"), 0o755))
	apply(t, export(t, from, "1.2.3.4"), to, false)
	for name, want := range map[string]os.FileMode{"check.sh": 0o700, "SOUL.md": 0o600} {
		info, err := os.Stat(filepath.Join(to.HomeDir(), "bots", "bot1", name))
		must(t, err)
		if got := info.Mode().Perm(); got != want && runtime.GOOS != "windows" {
			t.Errorf("%s has the permissions %v, want %v", name, got, want)
		}
	}
}

func TestFailedImportPutsEverythingBack(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("needs a folder that cannot be moved")
	}
	from, to := home(t, "1"), home(t, "2")
	f, err := Open(t.Context(), bytes.NewReader(export(t, from, "1.2.3.4")), to.HomeDir(), "1.2.3.4", password)
	must(t, err)
	// The folder of the bots comes after the database, the settings and the key, which have moved by then.
	bots := filepath.Join(to.HomeDir(), "bots")
	must(t, os.Chmod(bots, 0o500))
	_, err = f.Apply(to, false)
	must(t, os.Chmod(bots, 0o700))
	if err == nil {
		t.Fatal("the import did not fail")
	}
	must(t, f.Close())
	leftovers(t, to.HomeDir())
	st, err := store.Open(to.HomeDir())
	must(t, err)
	defer st.Close()
	projects, err := st.ListProjects()
	must(t, err)
	if len(projects) != 1 || projects[0].Name != "project-2" {
		t.Errorf("projects after a failed import = %+v", projects)
	}
	if soul, err := os.ReadFile(filepath.Join(bots, "bot2", "SOUL.md")); err != nil || string(soul) != "soul-2" {
		t.Errorf("the bot after a failed import = %q %v", soul, err)
	}
	if kept, _ := os.ReadDir(filepath.Join(to.HomeDir(), "backups")); len(kept) > 0 {
		t.Errorf("a failed import kept %v", kept)
	}
}
