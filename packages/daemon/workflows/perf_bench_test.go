//go:build !js

package workflows

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/session"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func benchEvalCtx() *evalContext {
	return &evalContext{
		vars: map[string]string{
			"env":     "prod",
			"service": "api-gateway",
			"force":   "false",
			"deploy":  "yes",
		},
		values: map[string]string{
			"env":    "production",
			"region": "us-east-1",
		},
		outputs: map[string]string{
			"build": "build ok",
			"test":  "all 42 tests passed",
		},
		exitCodes: map[string]int{
			"build": 0,
			"test":  0,
		},
		stepOut: map[string]map[string]any{
			"build": {
				"git": map[string]any{"sha": "a1b2c3d4e5f6"},
			},
			"check": {
				"result": map[string]any{"status": "passed", "items": []any{"ok", "clean"}},
			},
		},
		outcomes: map[string]string{
			"build": "ok",
			"test":  "ok",
		},
		attempts: map[string]int{"build": 1, "test": 1},
		gate:     map[string]string{"choice": "approve", "actor": "evan"},
		runID:    "wfrun-12345678",
		subject:  "pr-42",
	}
}

func BenchmarkEvalExprComplex(b *testing.B) {
	ctx := benchEvalCtx()
	expr := `steps.build.exitCode == 0 && (inputs.env == 'prod' || inputs.force == 'true') && (steps.check.outputs.result.status ?? 'unknown') != 'failed' && gate.choice == 'approve'`
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		v, err := evalExpr(expr, ctx)
		if err != nil || !truthy(v) {
			b.Fatalf("v=%v err=%v", v, err)
		}
	}
}

func BenchmarkRenderTemplate(b *testing.B) {
	ctx := benchEvalCtx()
	tpl := `Deploy ${{ inputs.service }} to ${{ values.env }}/${{ values.region }} (run ${{ execution.id }}, commit ${{ steps.build.outputs.git.sha }}, status=${{ steps.check.outputs.result.items.1 ?? 'none' }}, out=${{ steps.build.output }})`
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		out := renderTemplate(tpl, ctx)
		if out == "" {
			b.Fatal("empty")
		}
	}
}

func BenchmarkRenderTemplateNoVars(b *testing.B) {
	ctx := benchEvalCtx()
	tpl := `Run unit tests and check linter output across all Go packages without any template variables.`
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		out := renderTemplate(tpl, ctx)
		if len(out) == 0 {
			b.Fatal("empty")
		}
	}
}

func BenchmarkEvalCondition(b *testing.B) {
	ctx := benchEvalCtx()
	cond := `${{ steps.test.exitCode == 0 && inputs.deploy == 'yes' && steps.build.outcome == 'ok' }}`
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		ok, err := evalCondition(cond, ctx)
		if err != nil || !ok {
			b.Fatalf("ok=%v err=%v", ok, err)
		}
	}
}

func BenchmarkExtractJSONObjectLargeText(b *testing.B) {
	var sb strings.Builder
	for i := range 300 {
		fmt.Fprintf(&sb, "func handler%d(w http.ResponseWriter) { if ok { fmt.Println(\"log line %d\") } }\n", i, i)
	}
	sb.WriteString("\nFinished analysis.\n```json\n{\"outcome\":\"ok\",\"summary\":\"all checks passed\",\"count\":42}\n```\n")
	textWithFence := sb.String()

	var sbNoJSON strings.Builder
	for i := range 300 {
		fmt.Fprintf(&sbNoJSON, "func handler%d(w http.ResponseWriter) { if ok { fmt.Println(\"log line %d\") } }\n", i, i)
	}
	textNoJSON := sbNoJSON.String()

	b.Run("with_fence", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			m := extractJSONObject(textWithFence)
			if m == nil || m["outcome"] != "ok" {
				b.Fatalf("got %v", m)
			}
		}
	})
	b.Run("no_json_braces", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if m := extractJSONObject(textNoJSON); m != nil {
				b.Fatalf("unexpected %v", m)
			}
		}
	})
}

func BenchmarkMachineContext_100Steps(b *testing.B) {
	now := time.Now().UTC()
	run := &protocol.WorkflowRun{
		ID:         "wfrun-bench",
		Variables:  map[string]string{"env": "prod"},
		Values:     map[string]string{"region": "us"},
		LoopCounts: map[string]int{"step": 100},
		Steps:      make([]protocol.WorkflowStepRun, 100),
	}
	for i := range 100 {
		run.Steps[i] = protocol.WorkflowStepRun{
			StepID:     fmt.Sprintf("step_%d", i),
			Output:     "ok",
			ExitCode:   0,
			FinishedAt: &now,
			WorkflowAttemptFields: protocol.WorkflowAttemptFields{
				Outcome: "ok",
				Outputs: map[string]any{"n": i},
			},
		}
	}
	e := &Engine{}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		c := e.machineContext(run)
		if c.resolve("steps.step_99.output") != "ok" {
			b.Fatalf("unexpected resolve")
		}
	}
}

func BenchmarkDispatchHookMiss_50Workflows(b *testing.B) {
	st, err := store.Open(":memory:")
	if err != nil {
		b.Fatal(err)
	}
	am, err := session.NewManager(st, providers.NewRegistry(protocol.DaemonConfig{}))
	if err != nil {
		b.Fatal(err)
	}
	e := NewEngine(st, am, nil)
	b.Cleanup(func() {
		e.Close()
		_ = st.Close()
	})
	for i := range 50 {
		trig := ""
		if i%5 == 0 {
			trig = fmt.Sprintf("hook:event.%d", i)
		} else if i%5 == 1 {
			trig = fmt.Sprintf("cron:%d * * * *", i%60)
		}
		_, err := e.Save(protocol.WorkflowSpec{
			ID:      fmt.Sprintf("wf-%02d", i),
			Name:    fmt.Sprintf("Workflow %d", i),
			Trigger: trig,
			Steps: []protocol.WorkflowStep{
				{ID: "s1", Name: "Step 1", Kind: "shell", Command: "echo ok"},
			},
		})
		if err != nil {
			b.Fatal(err)
		}
	}
	payload := map[string]string{"session_id": "se-1", "status": "idle"}

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		runs := e.DispatchHook("session.idle", "", payload)
		if len(runs) != 0 {
			b.Fatalf("unexpected runs=%d", len(runs))
		}
	}
}

func TestExtractJSONObjectFlatParity(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want map[string]any
	}{
		{
			name: "flat_all_primitives",
			in:   `{"outcome":"ok","count":42,"neg":-3.5,"exp":1e2,"flag":true,"off":false,"empty":null}`,
			want: map[string]any{"outcome": "ok", "count": float64(42), "neg": float64(-3.5), "exp": float64(100), "flag": true, "off": false, "empty": nil},
		},
		{
			name: "empty_object",
			in:   `{}`,
			want: map[string]any{},
		},
		{
			name: "escaped_string_fallback",
			in:   `{"msg":"line1\n\"quoted\""}`,
			want: map[string]any{"msg": "line1\n\"quoted\""},
		},
		{
			name: "nested_fallback",
			in:   `{"outcome":"ok","nested":{"a":[1,2]}}`,
			want: map[string]any{"outcome": "ok"},
		},
		{
			name: "invalid_leading_zero_rejected",
			in:   `{"bad":01}`,
			want: nil,
		},
		{
			name: "fence_at_head_of_long_text",
			in:   "```json\n{\"outcome\":\"ok\"}\n```\n" + strings.Repeat("trailing log line\n", 400),
			want: map[string]any{"outcome": "ok"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := extractJSONObject(tc.in)
			if tc.want == nil {
				if got != nil {
					t.Fatalf("expected nil, got %#v", got)
				}
				return
			}
			if got == nil {
				t.Fatalf("expected non-nil for %s", tc.name)
			}
			for k, wv := range tc.want {
				if got[k] != wv {
					t.Fatalf("key %q = %#v (%T), want %#v (%T)", k, got[k], got[k], wv, wv)
				}
			}
		})
	}
}

func TestMachineContextLazyLookupAndExprLitParity(t *testing.T) {
	now := time.Now().UTC()
	run := &protocol.WorkflowRun{
		ID:        "wfrun-parity",
		Variables: map[string]string{"env": "prod", "num": "0"},
		Steps:     make([]protocol.WorkflowStepRun, 25),
	}
	for i := range 25 {
		run.Steps[i] = protocol.WorkflowStepRun{
			StepID:     fmt.Sprintf("step_%d", i),
			Output:     fmt.Sprintf("out-%d", i),
			ExitCode:   i % 2,
			FinishedAt: &now,
			WorkflowAttemptFields: protocol.WorkflowAttemptFields{
				Outcome: "ok",
				Outputs: map[string]any{"v": i},
			},
		}
	}
	e := &Engine{}
	c := e.machineContext(run)
	// Exercise single lookup, cached repeat lookup, 2nd distinct lookup, and 3rd lookup (builds stepIdx).
	for _, idx := range []int{24, 24, 10, 0, 15, 24} {
		want := fmt.Sprintf("out-%d", idx)
		if got := c.resolve(fmt.Sprintf("steps.step_%d.output", idx)); got != want {
			t.Fatalf("step_%d output = %v, want %q", idx, got, want)
		}
	}
	if got := c.resolve("steps.missing.output"); got != nil {
		t.Fatalf("missing output = %v, want nil", got)
	}
	// Verify specialized literal comparison nodes.
	for _, tc := range []struct {
		expr string
		want bool
	}{
		{`inputs.env == 'prod'`, true},
		{`inputs.env != 'staging'`, true},
		{`inputs.num == 0`, true},
		{`steps.step_0.exitCode == 0`, true},
		{`steps.step_1.exitCode == 0`, false},
		{`steps.missing.outcome ?? 'fallback' == 'fallback'`, true},
	} {
		ok, err := evalCondition(tc.expr, c)
		if err != nil || ok != tc.want {
			t.Fatalf("evalCondition(%q) = (%v, %v), want (%v, nil)", tc.expr, ok, err, tc.want)
		}
	}
}

func BenchmarkNormalizeMachine_20States(b *testing.B) {
	makeSpec := func() protocol.WorkflowSpec {
		states := make(map[string]protocol.WorkflowStep, 20)
		for i := range 20 {
			id := fmt.Sprintf("state_%02d", i)
			st := protocol.WorkflowStep{
				Command: fmt.Sprintf("echo step %d", i),
				On:      map[string]protocol.WorkflowTransition{},
			}
			if i+1 < 20 {
				st.On["ok"] = protocol.WorkflowTransition{Next: fmt.Sprintf("state_%02d", i+1)}
			} else {
				st.On["ok"] = protocol.WorkflowTransition{Terminal: protocol.WorkflowTerminalDone}
			}
			st.On["error"] = protocol.WorkflowTransition{Terminal: protocol.WorkflowTerminalFailed}
			if i == 10 {
				st.MaxLoops = 3
				st.On["retry"] = protocol.WorkflowTransition{Next: "state_05"}
				st.On[protocol.WorkflowOutcomeMaxLoopsExceeded] = protocol.WorkflowTransition{Terminal: protocol.WorkflowTerminalFailed}
			}
			states[id] = st
		}
		return protocol.WorkflowSpec{
			ID:      "wf-bench",
			Name:    "Bench",
			Initial: "state_00",
			States:  states,
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		wf := makeSpec()
		if err := normalizeMachine(&wf); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkResolveInputs(b *testing.B) {
	emptyWF := protocol.WorkflowSpec{ID: "wf-empty"}
	typedWF := protocol.WorkflowSpec{
		ID: "wf-typed",
		Inputs: map[string]protocol.WorkflowInputSpec{
			"env":    {Type: "string", Required: true, Choices: []any{"dev", "staging", "prod"}},
			"count":  {Type: "number", Default: 3},
			"dryRun": {Type: "boolean", Default: false},
		},
	}
	b.Run("empty", func(b *testing.B) {
		vars := map[string]string{"env": "prod"}
		b.ReportAllocs()
		for b.Loop() {
			if err := resolveInputs(emptyWF, vars); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("typed", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			vars := map[string]string{"env": "prod", "count": "5", "dryRun": "true"}
			if err := resolveInputs(typedWF, vars); err != nil {
				b.Fatal(err)
			}
		}
	})
}

func BenchmarkWaitRestartHold_Unheld(b *testing.B) {
	e := &Engine{parked: make(map[string]bool)}
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if !e.waitRestartHold(ctx, "wfrun-12345678") {
			b.Fatal("expected true")
		}
	}
}
