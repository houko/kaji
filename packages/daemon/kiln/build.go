//go:build !js

package kiln

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

//go:embed arcade/*
var arcade embed.FS

type Job struct{ Template, Source string }
type Asset struct{ Triangles, Materials, DrawCalls int }
type Result struct {
	Dir, Source, Model, Sheet string
	Asset                     Asset
}
type report struct {
	OK          bool
	Error, File string
	Diagnostics []struct {
		Severity, Message, Fix string
		Line                   int
	}
	Scene json.RawMessage
}

var ErrMissing = errors.New("Kiln not found")
var ErrInput = errors.New("unsupported model")

func Binary() string {
	name := "kiln"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	if p, e := exec.LookPath(name); e == nil && filepath.IsAbs(p) {
		return p
	}
	home, e := os.UserHomeDir()
	if e != nil {
		return ""
	}
	for _, dir := range []string{filepath.Join(home, "go", "bin"), filepath.Join(home, ".local", "bin"), "/opt/homebrew/bin", "/usr/local/bin"} {
		if p, e := exec.LookPath(filepath.Join(dir, name)); e == nil && filepath.IsAbs(p) {
			return p
		}
	}
	return ""
}

func command(ctx context.Context, bin, dir, op string, args ...string) (report, error) {
	var r report
	cmdArgs := make([]string, 2, 2+len(args))
	cmdArgs[0] = op
	cmdArgs[1] = "-json"
	cmdArgs = append(cmdArgs, args...)
	cmd := exec.CommandContext(ctx, bin, cmdArgs...)
	cmd.Dir = dir
	cmd.WaitDelay = 2 * time.Second
	raw, err := cmd.Output()
	if ctx.Err() != nil {
		return r, ctx.Err()
	}
	if json.Unmarshal(raw, &r) != nil {
		return r, fmt.Errorf("kiln %s: invalid JSON response", op)
	}
	if err == nil && r.OK {
		return r, nil
	}
	for _, d := range r.Diagnostics {
		if d.Severity == "error" {
			where := ""
			if d.Line > 0 {
				where = fmt.Sprintf(":%d", d.Line)
			}
			return r, fmt.Errorf("kiln %s%s · %s %s", op, where, d.Message, d.Fix)
		}
	}
	if r.Error == "" {
		r.Error = "no result"
	}
	return r, fmt.Errorf("kiln %s · %s", op, r.Error)
}

type suffixOp struct {
	suffix string
	op     string
}

var buildCommandSuffixes = [...]suffixOp{
	{".scene.yaml", "export"},
	{".cad.yaml", "cad"},
	{".sculpt.yaml", "sculpt"},
	{".assembly.yaml", "assemble"},
	{".glb", "inspect"},
	{".gltf", "inspect"},
	{".obj", "inspect"},
	{".stl", "inspect"},
}

func hasFoldSuffix(s, suffix string) bool {
	if len(s) < len(suffix) {
		return false
	}
	return strings.EqualFold(s[len(s)-len(suffix):], suffix)
}

func buildCommand(source string) string {
	for _, entry := range buildCommandSuffixes {
		if hasFoldSuffix(source, entry.suffix) {
			return entry.op
		}
	}
	return ""
}
func output(dir, path string) (string, error) {
	if !filepath.IsAbs(path) {
		path = filepath.Join(dir, path)
	}
	rel, err := filepath.Rel(dir, path)
	if err != nil || !filepath.IsLocal(rel) {
		return "", ErrInput
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
		return "", ErrInput
	}
	return path, nil
}

func Build(ctx context.Context, bin, root string, j Job, progress func(string)) (Result, error) {
	var res Result
	if bin == "" {
		return res, ErrMissing
	}
	if !filepath.IsAbs(root) {
		return res, ErrInput
	}
	switch j.Template {
	case "arcade", "character", "scene":
	case "":
		if !filepath.IsAbs(j.Source) || buildCommand(j.Source) == "" {
			return res, ErrInput
		}
	default:
		return res, ErrInput
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		return res, err
	}
	dir, err := os.MkdirTemp(root, time.Now().Format("20060102-150405-"))
	if err != nil {
		return res, err
	}
	res.Dir = dir
	run := func(op string, args ...string) (report, error) {
		if progress != nil {
			progress(op)
		}
		return command(ctx, bin, dir, op, args...)
	}
	source := j.Source
	if j.Template == "arcade" {
		if progress != nil {
			progress("init")
		}
		if err = os.CopyFS(dir, arcade); err != nil {
			return res, err
		}
		source = filepath.Join(dir, "arcade", "orbit.scene.yaml")
	} else if j.Template != "" {
		r, e := run("init", "-template", j.Template, "source")
		if e != nil {
			return res, e
		}
		if e = json.Unmarshal(r.Scene, &source); e != nil {
			return res, e
		}
		if source, e = output(dir, source); e != nil {
			return res, e
		}
	}
	res.Source = source
	op := buildCommand(source)
	if op == "" {
		return res, ErrInput
	}
	if _, err = run("check", source); err != nil {
		return res, err
	}
	model := source
	if op != "inspect" {
		args := []string{"-o", "model.glb"}
		if j.Template == "character" {
			args = append(args, "-anim", "idle=source/idle.cutscene.yaml", "-anim", "walk=source/walk.cutscene.yaml")
		}
		r, e := run(op, append(args, source)...)
		if e != nil {
			return res, e
		}
		model, e = output(dir, r.File)
		if e != nil {
			return res, e
		}
		if j.Template == "arcade" {
			r, e = run("atlas", "-size", "512", "-o", "orbit.glb", model)
			if e != nil {
				return res, e
			}
			model, e = output(dir, r.File)
			if e != nil {
				return res, e
			}
		}
		args = []string{model}
		if j.Template == "arcade" {
			args = []string{"-budget", "desktop", model}
		}
		if _, e = run("check", args...); e != nil {
			return res, e
		}
	}
	res.Model = model
	r, err := run("inspect", model)
	if err != nil {
		return res, err
	}
	var meta struct{ Asset Asset }
	if err = json.Unmarshal(r.Scene, &meta); err != nil {
		return res, err
	}
	res.Asset = meta.Asset
	r, err = run("views", "-device", "cpu", "-size", "384x384", "-o", "views.png", model)
	if err != nil {
		return res, err
	}
	res.Sheet, err = output(dir, r.File)
	return res, err
}
