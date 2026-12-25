//go:build !js

package git

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os/exec"
	"strconv"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

type batchedBlob struct {
	found        bool
	content      string
	headerSample string
	size         int64
	tooLarge     bool
}

const (
	diffBatchChunkSize     = 32
	diffBatchMaxLineChange = 8000
	generatedHeaderSniff   = 4096
)

// batchReadBlobs reads multiple git blobs in a single `git cat-file --batch` subprocess.
// Blobs larger than fileContentMaxBytes are streamed and discarded after sniffing their leading
// bytes (for generated-header detection) so memory stays bounded.
func batchReadBlobs(ctx context.Context, cwd string, specs []string, headerOnly map[string]bool) map[string]batchedBlob {
	if len(specs) == 0 {
		return nil
	}
	unique := make([]string, 0, len(specs))
	seen := make(map[string]struct{}, len(specs))
	for _, sp := range specs {
		if sp == "" || strings.ContainsAny(sp, "\n\r") {
			continue
		}
		if _, dup := seen[sp]; dup {
			continue
		}
		seen[sp] = struct{}{}
		unique = append(unique, sp)
	}
	if len(unique) == 0 {
		return nil
	}
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, gitTimeout)
		defer cancel()
	}
	cmd := exec.CommandContext(ctx, "git", "--no-optional-locks", "cat-file", "--batch")
	cmd.Dir = cwd
	cmd.Env = gitEnv()
	cmd.WaitDelay = gitGrace
	stopWithChildren(cmd)

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil
	}
	if err := cmd.Start(); err != nil {
		return nil
	}

	writeDone := make(chan struct{})
	go func() {
		defer close(writeDone)
		bw := bufio.NewWriterSize(stdin, 16*1024)
		for _, sp := range unique {
			_, _ = bw.WriteString(sp)
			_ = bw.WriteByte('\n')
		}
		_ = bw.Flush()
		_ = stdin.Close()
	}()

	res := make(map[string]batchedBlob, len(unique))
	br := bufio.NewReaderSize(stdout, 64*1024)
	readOK := true
	for _, sp := range unique {
		line, rerr := br.ReadString('\n')
		if rerr != nil {
			readOK = false
			break
		}
		line = strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")
		if strings.HasSuffix(line, " missing") || strings.HasSuffix(line, " ambiguous") {
			res[sp] = batchedBlob{found: false}
			continue
		}
		// Expected: "<oid> <type> <size>"
		i1 := strings.IndexByte(line, ' ')
		if i1 < 0 {
			readOK = false
			break
		}
		rest := line[i1+1:]
		i2 := strings.IndexByte(rest, ' ')
		if i2 < 0 {
			readOK = false
			break
		}
		objType := rest[:i2]
		size, perr := strconv.ParseInt(rest[i2+1:], 10, 64)
		if perr != nil || size < 0 {
			readOK = false
			break
		}
		if objType != "blob" {
			if _, derr := io.CopyN(io.Discard, br, size+1); derr != nil {
				readOK = false
				break
			}
			res[sp] = batchedBlob{found: false}
			continue
		}
		if size <= fileContentMaxBytes && !headerOnly[sp] {
			buf := make([]byte, size)
			if _, rerr := io.ReadFull(br, buf); rerr != nil {
				readOK = false
				break
			}
			if _, rerr := br.ReadByte(); rerr != nil {
				readOK = false
				break
			}
			res[sp] = batchedBlob{found: true, content: string(buf), size: size}
		} else {
			sampleLen := min(size, int64(generatedHeaderSniff))
			buf := make([]byte, sampleLen)
			if sampleLen > 0 {
				if _, rerr := io.ReadFull(br, buf); rerr != nil {
					readOK = false
					break
				}
			}
			if _, derr := io.CopyN(io.Discard, br, size-sampleLen+1); derr != nil {
				readOK = false
				break
			}
			res[sp] = batchedBlob{
				found:        true,
				headerSample: string(buf),
				size:         size,
				tooLarge:     size > fileContentMaxBytes,
			}
		}
	}
	if !readOK {
		_, _ = io.Copy(io.Discard, br)
	}
	<-writeDone
	waitErr := cmd.Wait()
	if !readOK || (waitErr != nil && !errors.Is(waitErr, exec.ErrWaitDelay)) {
		return nil
	}
	return res
}

// canBatchDiffPath reports whether p is simple printable ASCII that git never C-quotes in `diff --git` headers.
func canBatchDiffPath(p string) bool {
	if p == "" {
		return false
	}
	for i := 0; i < len(p); i++ {
		c := p[i]
		if c < 0x20 || c > 0x7e || c == '"' || c == '\\' {
			return false
		}
	}
	return true
}

// batchReadPatches fetches unified patches for a chunk of files in a single `git diff` subprocess
// and maps each section back to its file path. Any file that cannot be unambiguously matched is
// omitted from the returned map so the caller falls back to a single-file `git diff`.
func batchReadPatches(ctx context.Context, cwd string, spec diffSpec, ignoreWhitespace bool, files []protocol.CheckoutDiffFile) map[string]string {
	if len(files) <= 1 {
		return nil
	}
	args := make([]string, 0, len(spec.args)+len(files)*2+4)
	args = append(args, "--no-optional-locks")
	args = append(args, spec.args...)
	if ignoreWhitespace {
		args = append(args, "-w")
	}
	args = append(args, "-M", "--")

	// Map expected `diff --git ...` header lines to destination paths.
	headerToPath := make(map[string]string, len(files)*2)
	for _, f := range files {
		oldP := f.Path
		if f.OldPath != "" {
			oldP = f.OldPath
			args = append(args, rootPath(f.OldPath))
		}
		args = append(args, rootPath(f.Path))
		if canBatchDiffPath(oldP) && canBatchDiffPath(f.Path) {
			headerToPath["diff --git a/"+oldP+" b/"+f.Path] = f.Path
			headerToPath["diff --git "+oldP+" "+f.Path] = f.Path
		}
	}
	out, err := runGit(ctx, cwd, args...)
	if err != nil || out == "" {
		return nil
	}
	return splitUnifiedPatches(out, headerToPath)
}

// splitUnifiedPatches splits a multi-file `git diff` output at `diff --git ` boundaries
// (which can never appear inside hunks, since hunk lines start with ' ', '+', '-', or '\').
func splitUnifiedPatches(out string, headerToPath map[string]string) map[string]string {
	patches := make(map[string]string, len(headerToPath)/2)
	const marker = "\ndiff --git "
	pos := 0
	if !strings.HasPrefix(out, "diff --git ") {
		idx := strings.Index(out, marker)
		if idx < 0 {
			return patches
		}
		pos = idx + 1
	}
	for pos < len(out) {
		next := strings.Index(out[pos:], marker)
		var sec string
		if next < 0 {
			sec = out[pos:]
			pos = len(out)
		} else {
			sec = out[pos : pos+next+1]
			pos = pos + next + 1
		}
		firstLine, _, _ := strings.Cut(sec, "\n")
		firstLine = strings.TrimSuffix(firstLine, "\r")
		if p, ok := headerToPath[firstLine]; ok {
			patches[p] = sec
		}
	}
	return patches
}
