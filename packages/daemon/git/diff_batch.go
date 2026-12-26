//go:build !js

package git

import (
	"bufio"
	"bytes"
	"compress/zlib"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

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
	maxCombinedDiffBytes   = 4 << 20
)

// runGitBounded runs git and captures stdout up to maxBytes. If stdout exceeds maxBytes,
// the subprocess is stopped immediately and truncated=true is returned so callers can fall back.
func runGitBounded(ctx context.Context, cwd string, maxBytes int, args ...string) (out string, truncated bool, err error) {
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, gitTimeout)
		defer cancel()
	}
	for attempt := 1; ; attempt++ {
		out, truncated, gerr := execGitBounded(ctx, cwd, gitEnv(), maxBytes, args...)
		if gerr == nil || truncated {
			return out, truncated, nil
		}
		if strings.Contains(gerr.stderr, "index.lock") && waitForOtherGit(ctx, attempt) {
			continue
		}
		return out, false, gerr
	}
}

func execGitBounded(ctx context.Context, cwd string, env []string, maxBytes int, args ...string) (string, bool, *gitCmdError) {
	cmdCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := exec.CommandContext(cmdCtx, "git", args...)
	cmd.Dir = cwd
	cmd.Env = env
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	cmd.WaitDelay = gitGrace
	stopWithChildren(cmd)
	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		return "", false, &gitCmdError{args: args, err: err}
	}
	if err := cmd.Start(); err != nil {
		return "", false, &gitCmdError{args: args, err: err}
	}
	var buf bytes.Buffer
	limited := io.LimitReader(stdoutPipe, int64(maxBytes)+1)
	_, readErr := buf.ReadFrom(limited)
	if buf.Len() > maxBytes {
		cancel()
		killChildren(cmd)
		_ = stdoutPipe.Close()
		_ = cmd.Wait()
		return "", true, nil
	}
	waitErr := cmd.Wait()
	if readErr == nil && (waitErr == nil || errors.Is(waitErr, exec.ErrWaitDelay)) {
		return buf.String(), false, nil
	}
	if waitErr == nil {
		waitErr = readErr
	}
	if ctx.Err() != nil {
		killChildren(cmd)
		waitErr = ctx.Err()
	}
	return buf.String(), false, &gitCmdError{args: args, stdout: buf.String(), stderr: stderr.String(), err: waitErr}
}

var (
	looseZlibPool   sync.Pool
	looseBufioPool  = sync.Pool{New: func() any { return bufio.NewReaderSize(nil, 8*1024) }}
)

// readLooseBlob reads an uncompressed git blob directly from <commonDir>/objects/xx/yyyy...
// avoiding a `git cat-file --batch` subprocess when the object is stored loose.
func readLooseBlob(commonDir, oid string, headerOnly bool) (batchedBlob, bool) {
	if commonDir == "" || !isHexOID(oid) {
		return batchedBlob{}, false
	}
	oid = strings.ToLower(oid)
	f, err := os.Open(filepath.Join(commonDir, "objects", oid[:2], oid[2:]))
	if err != nil {
		return batchedBlob{}, false
	}
	defer f.Close()
	var zr io.ReadCloser
	if pooled := looseZlibPool.Get(); pooled != nil {
		zr = pooled.(io.ReadCloser)
		if err := zr.(zlib.Resetter).Reset(f, nil); err != nil {
			zr, err = zlib.NewReader(f)
			if err != nil {
				return batchedBlob{}, false
			}
		}
	} else {
		zr, err = zlib.NewReader(f)
		if err != nil {
			return batchedBlob{}, false
		}
	}
	defer func() {
		_ = zr.Close()
		looseZlibPool.Put(zr)
	}()
	br := looseBufioPool.Get().(*bufio.Reader)
	br.Reset(zr)
	defer func() {
		br.Reset(nil)
		looseBufioPool.Put(br)
	}()
	hdr, err := br.ReadBytes(0)
	if err != nil || len(hdr) < 7 || !bytes.HasPrefix(hdr, []byte("blob ")) {
		return batchedBlob{}, false
	}
	size, perr := strconv.ParseInt(string(hdr[5:len(hdr)-1]), 10, 64)
	if perr != nil || size < 0 {
		return batchedBlob{}, false
	}
	if size <= fileContentMaxBytes && !headerOnly {
		buf := make([]byte, size)
		if _, err := io.ReadFull(br, buf); err != nil {
			return batchedBlob{}, false
		}
		return batchedBlob{found: true, content: string(buf), size: size}, true
	}
	sampleLen := min(size, int64(generatedHeaderSniff))
	buf := make([]byte, sampleLen)
	if sampleLen > 0 {
		if _, err := io.ReadFull(br, buf); err != nil {
			return batchedBlob{}, false
		}
	}
	return batchedBlob{
		found:        true,
		headerSample: string(buf),
		size:         size,
		tooLarge:     size > fileContentMaxBytes,
	}, true
}

// batchReadBlobs reads multiple git blobs in a single `git cat-file --batch` subprocess.
// Blobs larger than fileContentMaxBytes are streamed and discarded after sniffing their leading
// bytes (for generated-header detection) so memory stays bounded.
func batchReadBlobs(ctx context.Context, cwd string, specs []string, headerOnly map[string]bool) map[string]batchedBlob {
	return batchReadBlobsWithCache(ctx, cwd, "", nil, specs, headerOnly)
}

func batchReadBlobsWithCache(ctx context.Context, cwd, commonDir string, cache *blobObjectCache, specs []string, headerOnly map[string]bool) map[string]batchedBlob {
	if len(specs) == 0 {
		return nil
	}
	res := make(map[string]batchedBlob, len(specs))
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
		wantHeaderOnly := headerOnly[sp]
		if cache != nil && !wantHeaderOnly && isHexOID(sp) {
			if b, ok := cache.get(commonDir, sp); ok {
				res[sp] = b
				continue
			}
		}
		if commonDir != "" && isHexOID(sp) {
			if b, ok := readLooseBlob(commonDir, sp, wantHeaderOnly); ok {
				res[sp] = b
				if cache != nil && !wantHeaderOnly {
					cache.set(commonDir, sp, b)
				}
				continue
			}
		}
		unique = append(unique, sp)
	}
	if len(unique) == 0 {
		return res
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
			b := batchedBlob{found: true, content: string(buf), size: size}
			res[sp] = b
			if cache != nil && isHexOID(sp) {
				cache.set(commonDir, sp, b)
			}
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
			b := batchedBlob{
				found:        true,
				headerSample: string(buf),
				size:         size,
				tooLarge:     size > fileContentMaxBytes,
			}
			res[sp] = b
			if cache != nil && !headerOnly[sp] && isHexOID(sp) {
				cache.set(commonDir, sp, b)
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
	args = append(append(args, patchFlags...), "-M", "--")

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
		// The note about a conflicted file stands between the patches and belongs to none.
		if i := strings.Index(sec, "\n* Unmerged path "); i >= 0 {
			sec = sec[:i+1]
		}
		firstLine, _, _ := strings.Cut(sec, "\n")
		firstLine = strings.TrimSuffix(firstLine, "\r")
		if p, ok := headerToPath[firstLine]; ok {
			patches[p] = sec
		}
	}
	return patches
}
