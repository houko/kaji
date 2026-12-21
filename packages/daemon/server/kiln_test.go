//go:build !js

package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestKilnRPCRoundTrip(t *testing.T) {
	home := t.TempDir()
	outRoot := t.TempDir()

	d, err := Start(Options{HomeDir: home, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	d.kiln.outputRoot = func() (string, error) { return outRoot, nil }
	d.kiln.kilnBinary = func() string { return "" }
	d.kiln.stageBinary = func() string { return "" }

	var mu sync.Mutex
	var progress []protocol.KilnProgressEvent

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	cl := client.New(client.Options{URL: d.WSURL(), AuthToken: d.localCredential}, client.EventHandlers{
		OnKilnProgress: func(ev protocol.KilnProgressEvent) {
			mu.Lock()
			progress = append(progress, ev)
			mu.Unlock()
		},
	})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()

	// 1. Status when binaries are absent.
	st, err := cl.KilnStatus(ctx)
	if err != nil {
		t.Fatalf("KilnStatus: %v", err)
	}
	if st.KilnAvailable || st.StageAvailable {
		t.Fatalf("expected unavailable binaries, got %+v", st)
	}

	// 2. Build when kiln is missing returns structured KilnErrMissing.
	_, err = cl.KilnBuild(ctx, protocol.KilnBuildRequest{Template: "arcade"})
	var ke *protocol.KilnError
	if !errors.As(err, &ke) || ke.Code != protocol.KilnErrMissing {
		t.Fatalf("expected KilnErrMissing, got %v", err)
	}

	// 3. ReadModel round-trip (small file + multi-chunk + >128 MiB error).
	smallPath := filepath.Join(t.TempDir(), "small.glb")
	payload := append([]byte("glTF"), bytes.Repeat([]byte{0x42}, 1024)...)
	if err := os.WriteFile(smallPath, payload, 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := cl.KilnReadModel(ctx, smallPath)
	if err != nil {
		t.Fatalf("KilnReadModel small: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("KilnReadModel mismatch: got %d bytes, want %d", len(got), len(payload))
	}

	// Multi-chunk test: 5 MiB (> DefaultKilnModelChunkBytes = 2 MiB).
	multiPath := filepath.Join(t.TempDir(), "multi.glb")
	multi := bytes.Repeat([]byte{0x19, 0x7a, 0x3c, 0xf1}, (5<<20)/4)
	if err := os.WriteFile(multiPath, multi, 0o644); err != nil {
		t.Fatal(err)
	}
	gotMulti, err := cl.KilnReadModel(ctx, multiPath)
	if err != nil {
		t.Fatalf("KilnReadModel multi: %v", err)
	}
	if !bytes.Equal(gotMulti, multi) {
		t.Fatalf("KilnReadModel multi mismatch: got %d bytes, want %d", len(gotMulti), len(multi))
	}

	// Too-large file returns protocol.ErrKilnModelTooLarge.
	hugePath := filepath.Join(t.TempDir(), "huge.glb")
	if err := os.WriteFile(hugePath, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(hugePath, protocol.MaxKilnModelBytes+1); err != nil {
		t.Fatal(err)
	}
	_, err = cl.KilnReadModel(ctx, hugePath)
	if !errors.Is(err, protocol.ErrKilnModelTooLarge) {
		t.Fatalf("expected ErrKilnModelTooLarge, got %v", err)
	}

	if runtime.GOOS == "windows" {
		return
	}

	// 4. Build + progress push + ExportMovie + progress push using fake executables.
	binDir := t.TempDir()
	fakeKiln := filepath.Join(binDir, "kiln")
	kilnScript := `#!/bin/sh
op="$1"
case "$op" in
  check)
    echo '{"OK":true}'
    ;;
  export)
    printf 'glTF0123456789' > model.glb
    echo '{"OK":true,"File":"model.glb"}'
    ;;
  atlas)
    printf 'glTF0123456789' > orbit.glb
    echo '{"OK":true,"File":"orbit.glb"}'
    ;;
  inspect)
    echo '{"OK":true,"Scene":{"Asset":{"Triangles":120,"Materials":3,"DrawCalls":2}}}'
    ;;
  views)
    printf '\211PNG\r\n\032\nfake' > views.png
    echo '{"OK":true,"File":"views.png"}'
    ;;
  *)
    echo '{"OK":false,"Error":"unknown op"}'
    exit 1
    ;;
esac
`
	if err := os.WriteFile(fakeKiln, []byte(kilnScript), 0o755); err != nil {
		t.Fatal(err)
	}

	fakeStage := filepath.Join(binDir, "kaji-stage")
	stageScript := `#!/bin/sh
echo 25
echo 75
printf 'MP4DATA' > turntable.mp4
printf 'PNGCOVER' > cover.png
echo 100
`
	if err := os.WriteFile(fakeStage, []byte(stageScript), 0o755); err != nil {
		t.Fatal(err)
	}

	d.kiln.kilnBinary = func() string { return fakeKiln }
	d.kiln.stageBinary = func() string { return fakeStage }

	st, err = cl.KilnStatus(ctx)
	if err != nil || !st.KilnAvailable || !st.StageAvailable {
		t.Fatalf("expected both binaries available, got %+v err=%v", st, err)
	}

	buildResp, err := cl.KilnBuild(ctx, protocol.KilnBuildRequest{JobID: "job-build-1", Template: "arcade"})
	if err != nil {
		t.Fatalf("KilnBuild: %v", err)
	}
	if buildResp.Asset.Triangles != 120 || buildResp.Asset.Materials != 3 || buildResp.Asset.DrawCalls != 2 {
		t.Fatalf("unexpected asset metrics: %+v", buildResp.Asset)
	}
	if len(buildResp.SheetData) == 0 || buildResp.Model == "" {
		t.Fatalf("expected sheet data and model path: %+v", buildResp)
	}

	movieResp, err := cl.KilnExportMovie(ctx, protocol.KilnExportMovieRequest{
		JobID: "job-movie-1",
		Dir:   buildResp.Dir,
		Model: buildResp.Model,
	})
	if err != nil {
		t.Fatalf("KilnExportMovie: %v", err)
	}
	if movieResp.Path == "" || string(movieResp.Cover) != "PNGCOVER" {
		t.Fatalf("unexpected movie response: %+v", movieResp)
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(progress)
		mu.Unlock()
		if n >= 4 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	mu.Lock()
	var sawBuild, sawMovie bool
	for _, ev := range progress {
		if ev.JobID == "job-build-1" && ev.Kind == "build" && ev.Stage == "views" {
			sawBuild = true
		}
		if ev.JobID == "job-movie-1" && ev.Kind == "movie" && ev.Percent == 100 {
			sawMovie = true
		}
	}
	mu.Unlock()
	if !sawBuild || !sawMovie {
		t.Fatalf("expected build and movie progress events, got %+v", progress)
	}

	// 5. Cancel an in-flight build via kiln.cancel.
	slowKiln := filepath.Join(binDir, "kiln-slow")
	slowScript := "#!/bin/sh\nsleep 30\n"
	if err := os.WriteFile(slowKiln, []byte(slowScript), 0o755); err != nil {
		t.Fatal(err)
	}
	d.kiln.kilnBinary = func() string { return slowKiln }

	errCh := make(chan error, 1)
	go func() {
		_, berr := cl.KilnBuild(ctx, protocol.KilnBuildRequest{JobID: "job-cancel-1", Template: "arcade"})
		errCh <- berr
	}()
	// Wait until the job is registered on the daemon.
	cancelDeadline := time.Now().Add(3 * time.Second)
	canceled := false
	for time.Now().Before(cancelDeadline) {
		cresp, cerr := cl.KilnCancel(ctx, "job-cancel-1")
		if cerr == nil && cresp.Canceled {
			canceled = true
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !canceled {
		t.Fatal("failed to cancel active kiln job")
	}
	select {
	case berr := <-errCh:
		if !errors.Is(berr, context.Canceled) {
			t.Fatalf("expected canceled build error, got %v", berr)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for canceled kiln build to return")
	}
}

func TestKilnFeaturesAndUpdateGate(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script fixture")
	}
	home := t.TempDir()
	outRoot := t.TempDir()
	binDir := t.TempDir()

	slowKiln := filepath.Join(binDir, "kiln-slow")
	if err := os.WriteFile(slowKiln, []byte("#!/bin/sh\nsleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	d, err := Start(Options{HomeDir: home, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	d.kiln.outputRoot = func() (string, error) { return outRoot, nil }
	d.kiln.kilnBinary = func() string { return slowKiln }
	d.kiln.stageBinary = func() string { return slowKiln }

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	var mu sync.Mutex
	var pushed []protocol.DaemonBusy
	cl := client.New(client.Options{URL: d.WSURL(), AuthToken: d.localCredential}, client.EventHandlers{
		OnEvent: func(sm protocol.SessionMessage) {
			if sm.Type == protocol.MsgDaemonBusyChanged {
				var b protocol.DaemonBusy
				if err := json.Unmarshal(sm.Data, &b); err == nil {
					mu.Lock()
					pushed = append(pushed, b)
					mu.Unlock()
				}
			}
		},
	})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()

	feats := cl.ServerInfo().Features
	if !feats.Kiln || !feats.GoogleWork || !feats.DemoWorkspace {
		t.Fatalf("expected Kiln, GoogleWork, DemoWorkspace features true; got %+v", feats)
	}

	buildDone := make(chan error, 1)
	go func() {
		_, berr := cl.KilnBuild(ctx, protocol.KilnBuildRequest{JobID: "kiln-gate-1", Template: "arcade"})
		buildDone <- berr
	}()

	// Wait for DaemonBusy to report the active Kiln job and push daemon.busy.changed.
	deadline := time.Now().Add(5 * time.Second)
	var b protocol.DaemonBusy
	for time.Now().Before(deadline) {
		b, err = cl.DaemonBusy(ctx)
		if err == nil && b.Busy && b.KilnJobs == 1 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !b.Busy || b.KilnJobs != 1 || len(b.Work) != 1 || b.Work[0].Kind != protocol.BusyWorkKiln || b.Work[0].ID != "kiln-gate-1" {
		t.Fatalf("unexpected busy state during kiln build: %+v", b)
	}
	if len(b.Reasons) != 1 || b.Reasons[0] != "1 kiln job" {
		t.Fatalf("unexpected busy reasons: %v", b.Reasons)
	}

	// prepare_restart waits while the kiln job runs and rejects new kiln builds and movie exports.
	prepDone := make(chan protocol.DaemonPrepareRestartResponse, 1)
	go func() {
		res, perr := cl.PrepareRestart(ctx, time.Now().Add(15*time.Second))
		if perr != nil {
			t.Errorf("PrepareRestart: %v", perr)
		}
		prepDone <- res
	}()

	holdDeadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(holdDeadline) {
		b, err = cl.DaemonBusy(ctx)
		if err == nil && b.PreparingRestart {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !b.PreparingRestart {
		t.Fatalf("expected PreparingRestart=true, got %+v", b)
	}

	if _, err := cl.KilnBuild(ctx, protocol.KilnBuildRequest{Template: "scene"}); err == nil || !errors.Is(err, errRestartHold) && err.Error() != errRestartHold.Error() {
		t.Fatalf("expected restart hold error for new kiln.build, got %v", err)
	}
	if _, err := cl.KilnExportMovie(ctx, protocol.KilnExportMovieRequest{Dir: outRoot, Model: "model.glb"}); err == nil || err.Error() != errRestartHold.Error() {
		t.Fatalf("expected restart hold error for new kiln.export_movie, got %v", err)
	}

	select {
	case res := <-prepDone:
		t.Fatalf("PrepareRestart answered while kiln job was active: %+v", res)
	case <-time.After(200 * time.Millisecond):
	}

	// Canceling the kiln job lets prepare_restart become ready.
	cresp, err := cl.KilnCancel(ctx, "kiln-gate-1")
	if err != nil || !cresp.Canceled {
		t.Fatalf("KilnCancel: %+v err=%v", cresp, err)
	}
	<-buildDone

	select {
	case res := <-prepDone:
		if !res.Ready || res.Busy.Busy || res.Busy.KilnJobs != 0 || !res.Busy.PreparingRestart {
			t.Fatalf("PrepareRestart once kiln job ended = %+v", res)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for PrepareRestart after kiln job ended")
	}

	mu.Lock()
	sawBusyPush := false
	for _, p := range pushed {
		if p.KilnJobs == 1 && p.Busy {
			sawBusyPush = true
			break
		}
	}
	mu.Unlock()
	if !sawBusyPush {
		t.Fatalf("expected daemon.busy.changed push with KilnJobs=1, got %+v", pushed)
	}

	if _, err := cl.CancelPrepareRestart(ctx); err != nil {
		t.Fatal(err)
	}
}
