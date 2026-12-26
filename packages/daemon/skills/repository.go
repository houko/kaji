//go:build !js

package skills

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/frontmatter"
	"github.com/yldm-ai/kaji/packages/daemon/git"
	"github.com/yldm-ai/kaji/packages/protocol"
	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
	"mvdan.cc/sh/v3/shell"
)

const (
	repositorySkillsFileName = "repository-skills.json"
	skillFileName            = "SKILL.md"

	maxReviewedSkills = 300
	maxSkillFiles     = 500
	maxSkillBytes     = 20 << 20
	// maxInstructions bounds a SKILL.md, which is read to list the skill at all.
	maxInstructions = 1 << 20
	// maxShownFile and maxShownReview bound the texts in a review.
	maxShownFile   = 64 << 10
	maxShownReview = 4 << 20
)

// validSkillName matches ^[A-Za-z0-9](?:[A-Za-z0-9._-]{0,62}[A-Za-z0-9_-])?$,
// leaving out a trailing dot which Windows drops from folder names.
func validSkillName(name string) bool {
	n := len(name)
	if n == 0 || n > 64 {
		return false
	}
	c0 := name[0]
	if !((c0 >= 'A' && c0 <= 'Z') || (c0 >= 'a' && c0 <= 'z') || (c0 >= '0' && c0 <= '9')) {
		return false
	}
	if n == 1 {
		return true
	}
	last := name[n-1]
	if !((last >= 'A' && last <= 'Z') || (last >= 'a' && last <= 'z') || (last >= '0' && last <= '9') || last == '_' || last == '-') {
		return false
	}
	for i := 1; i < n-1; i++ {
		c := name[i]
		if !((c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '.' || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

type repositorySkillsFile struct {
	Skills []protocol.RepositorySkill `json:"skills"`
}

// RepositorySkills lists the skills that were installed from repositories.
func (m *Manager) RepositorySkills() ([]protocol.RepositorySkill, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	roots, err := m.readyRoots()
	if err != nil {
		return nil, err
	}
	return m.repositorySkills(roots)
}

// ReviewRepository reads what the skills of a repository consist of. It installs and runs nothing.
func (m *Manager) ReviewRepository(ctx context.Context, req protocol.RepositorySkillReviewRequest) (protocol.RepositorySkillReview, error) {
	source, names := pastedSkills(req.Source)
	repo, folder, ref, err := parseSkillSource(source)
	if err != nil {
		return protocol.RepositorySkillReview{}, err
	}
	snap, err := m.snapshot(ctx, repo, cmp.Or(strings.TrimSpace(req.Ref), ref))
	if err != nil {
		return protocol.RepositorySkillReview{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	roots, err := m.readyRoots()
	if err != nil {
		return protocol.RepositorySkillReview{}, err
	}
	found, err := m.review(roots, repo, folder, snap)
	if err != nil {
		return protocol.RepositorySkillReview{}, err
	}
	if len(names) > 0 {
		found = slices.DeleteFunc(found, func(s protocol.SkillUnderReview) bool {
			return !slices.ContainsFunc(names, func(name string) bool {
				return strings.EqualFold(name, s.Name) || strings.EqualFold(name, path.Base(s.Path))
			})
		})
		if len(found) == 0 {
			return protocol.RepositorySkillReview{}, fmt.Errorf("the repository has no skill named %s", strings.Join(names, " or "))
		}
	}
	return protocol.RepositorySkillReview{Repository: repo, Folder: folder, Ref: cmp.Or(strings.TrimSpace(req.Ref), ref), Commit: snap.Commit, CommittedAt: snap.CommittedAt, Skills: found}, nil
}

// AddFromRepository installs skills at the commit a review showed, all of them or none.
func (m *Manager) AddFromRepository(ctx context.Context, req protocol.RepositorySkillAddRequest) ([]protocol.RepositorySkill, error) {
	if len(req.Commit) < 40 || len(req.Paths) == 0 {
		return nil, errors.New("name the reviewed commit and the skills to install")
	}
	snap, err := m.snapshot(ctx, req.Repository, req.Commit)
	if err != nil {
		return nil, err
	}
	if snap.Commit != req.Commit {
		return nil, fmt.Errorf("the repository has %s where %s was reviewed", snap.Commit, req.Commit)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	roots, err := m.readyRoots()
	if err != nil {
		return nil, err
	}
	found, err := m.review(roots, req.Repository, req.Folder, snap)
	if err != nil {
		return nil, err
	}
	var picked []protocol.SkillUnderReview
	var names []string
	for _, p := range req.Paths {
		i := slices.IndexFunc(found, func(s protocol.SkillUnderReview) bool { return s.Path == p })
		if i < 0 {
			return nil, fmt.Errorf("the repository has no skill in %s", p)
		}
		if found[i].Problem != "" {
			return nil, fmt.Errorf("%s cannot be installed: %s", found[i].Name, problemText(found[i].Problem))
		}
		if !slices.Contains(names, found[i].Name) {
			picked, names = append(picked, found[i]), append(names, found[i].Name)
		}
	}
	installed, err := m.loadRepositorySkills()
	if err != nil {
		return nil, err
	}
	txn, err := beginTransaction(m.stateDir, roots, names)
	if err != nil {
		return nil, err
	}
	files := regularFiles{snap.Files}
	now := time.Now().UTC()
	for _, s := range picked {
		for _, root := range roots {
			if err := syncSkill(files, s.Path, filepath.Join(root, s.Name), true); err != nil {
				return nil, errors.Join(fmt.Errorf("install %s into %s: %w", s.Name, root, err), txn.rollback())
			}
		}
		installed = slices.DeleteFunc(installed, func(r protocol.RepositorySkill) bool { return r.Name == s.Name })
		installed = append(installed, protocol.RepositorySkill{
			Name: s.Name, Description: s.Description, Repository: req.Repository, Path: s.Path, Ref: req.Ref,
			Commit: snap.Commit, CommittedAt: snap.CommittedAt, InstalledAt: now,
		})
	}
	if err := m.storeRepositorySkills(installed); err != nil {
		return nil, errors.Join(err, txn.rollback())
	}
	// The folders and the list are as they should be; a backup that stays is dealt with by the next operation.
	_ = txn.commit()
	return m.repositorySkills(roots)
}

// RemoveRepositorySkill deletes the folders of a skill that was installed from a repository.
func (m *Manager) RemoveRepositorySkill(name string) ([]protocol.RepositorySkill, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	roots, err := m.readyRoots()
	if err != nil {
		return nil, err
	}
	installed, err := m.loadRepositorySkills()
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(installed, func(r protocol.RepositorySkill) bool { return r.Name == name })
	if i < 0 {
		return nil, fmt.Errorf("no skill named %s was installed from a repository", name)
	}
	if err := removeSkill(name, roots); err != nil {
		return nil, err
	}
	if err := m.storeRepositorySkills(slices.Delete(installed, i, i+1)); err != nil {
		return nil, err
	}
	return m.repositorySkills(roots)
}

func (m *Manager) snapshot(ctx context.Context, repo, ref string) (git.Snapshot, error) {
	if m.Snapshot == nil {
		return git.Snapshot{}, errors.New("this host cannot read repositories")
	}
	ctx, cancel := context.WithTimeout(ctx, protocol.RepositorySkillTimeout)
	defer cancel()
	return m.Snapshot(ctx, repo, ref)
}

// readyRoots returns the install roots after what an interrupted change left was put back.
func (m *Manager) readyRoots() ([]string, error) {
	roots, err := m.roots()
	if err != nil {
		return nil, err
	}
	return roots, recoverTransactionsAt(m.txnDir)
}

// skillNamedRe is how skills.sh and its command name one skill of a repository on GitHub.
var skillNamedRe = regexp.MustCompile(`^(?:https://(?:www\.)?skills\.sh/)?([\w.-]+/[\w.-]+)[/@]([\w.-]+)/?$`)

// pastedSkills takes what people copy from skills.sh, the page of a skill or the command there that installs it, and returns the repository and the names of the skills. Everything else is returned as it is.
func pastedSkills(source string) (string, []string) {
	source = strings.TrimSpace(source)
	var names []string
	if words, err := shell.Fields(strings.TrimPrefix(source, "$ "), func(string) string { return "" }); err == nil && len(words) > 2 {
		i := slices.Index(words, "add")
		if i < 1 || i+1 == len(words) || words[i-1] != "skills" && !strings.HasPrefix(words[i-1], "skills@") {
			return source, nil
		}
		source = words[i+1]
		named := false
		for _, w := range words[i+2:] {
			switch name, set := strings.CutPrefix(w, "--skill="); {
			case set:
				names = append(names, name)
			case strings.HasPrefix(w, "-"):
				named = w == "--skill" || w == "-s"
			case named && w != "*":
				names = append(names, w)
			}
		}
	}
	page := strings.HasPrefix(source, "https://skills.sh/") || strings.HasPrefix(source, "https://www.skills.sh/")
	if m := skillNamedRe.FindStringSubmatch(source); m != nil && (page || strings.Contains(source, "@")) {
		return m[1], append(names, m[2])
	}
	if page {
		_, source, _ = strings.Cut(source, "skills.sh/")
	}
	return source, names
}

// parseSkillSource takes apart what names a repository: owner/repo[/folder] on GitHub, the page of a folder or file there, or an address of git.
func parseSkillSource(source string) (repo, folder, ref string, err error) {
	source = strings.TrimSpace(source)
	if source == "" {
		return "", "", "", errors.New("name a repository, such as owner/repo")
	}
	if strings.HasPrefix(source, "github.com/") {
		source = "https://" + source
	}
	if u, err := url.Parse(source); err == nil && u.Host != "" {
		parts := strings.Split(strings.Trim(u.Path, "/"), "/")
		if u.Scheme == "https" && strings.EqualFold(u.Host, "github.com") && u.User == nil && len(parts) >= 2 {
			repo = "https://github.com/" + parts[0] + "/" + strings.TrimSuffix(parts[1], ".git")
			if len(parts) > 3 && (parts[2] == "tree" || parts[2] == "blob") {
				ref, folder = parts[3], strings.Join(parts[4:], "/")
			}
			return cleanSkillSource(repo, folder, ref)
		}
		return source, "", "", nil
	}
	if filepath.IsAbs(source) || strings.Contains(source, ":") {
		return source, "", "", nil
	}
	if parts := strings.SplitN(strings.Trim(source, "/"), "/", 3); len(parts) >= 2 && !strings.ContainsAny(source, `\~`) && !strings.HasPrefix(source, ".") {
		repo = "https://github.com/" + parts[0] + "/" + strings.TrimSuffix(parts[1], ".git")
		if len(parts) == 3 {
			folder = parts[2]
		}
		return cleanSkillSource(repo, folder, "")
	}
	return "", "", "", fmt.Errorf("%q is not a repository; write it as owner/repo or as its address", source)
}

func cleanSkillSource(repo, folder, ref string) (string, string, string, error) {
	folder = strings.TrimSuffix(strings.Trim(folder, "/"), skillFileName)
	folder = strings.Trim(folder, "/")
	if folder != "" && !fs.ValidPath(folder) {
		return "", "", "", fmt.Errorf("%q is not a folder of a repository", folder)
	}
	return repo, folder, ref, nil
}

// regularFiles hides links and other special entries of a repository, which are not followed, and Kaji's own record of installed files.
type regularFiles struct{ fs.FS }

func (f regularFiles) ReadDir(name string) ([]fs.DirEntry, error) {
	entries, err := fs.ReadDir(f.FS, name)
	if len(entries) == 0 {
		return entries, err
	}
	needsFilter := false
	for _, e := range entries {
		if !e.IsDir() && !e.Type().IsRegular() || e.Name() == managedManifestName {
			needsFilter = true
			break
		}
	}
	if !needsFilter {
		return entries, err
	}
	out := make([]fs.DirEntry, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() && !e.Type().IsRegular() || e.Name() == managedManifestName {
			continue
		}
		out = append(out, e)
	}
	return out, err
}

// ReadFile refuses a file that is larger than a whole skill may be. A few packed bytes can stand for gigabytes, so the size is looked at first and no more than that is read.
func (f regularFiles) ReadFile(name string) ([]byte, error) {
	return readBounded(f.FS, name, maxSkillBytes)
}

var errTooLarge = errors.New("the file is too large")

func readBounded(files fs.FS, name string, limit int64) ([]byte, error) {
	file, err := files.Open(name)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	size := info.Size()
	if size > limit {
		return nil, errTooLarge
	}
	// Pre-size buffer from Stat when positive (capping at limit+1) while still enforcing limit
	// against files whose reported Size is smaller than their actual stream.
	initCap := 512
	if size > 0 {
		initCap = int(size) + 1
	}
	buf := make([]byte, 0, initCap)
	for {
		if len(buf) == cap(buf) {
			if int64(len(buf)) > limit {
				return nil, errTooLarge
			}
			nextCap := min(max(cap(buf)*2, 512), int(limit)+1)
			nb := make([]byte, len(buf), nextCap)
			copy(nb, buf)
			buf = nb
		}
		maxRead := int(limit) + 1 - len(buf)
		end := min(len(buf)+maxRead, cap(buf))
		n, rerr := file.Read(buf[len(buf):end])
		buf = buf[:len(buf)+n]
		if int64(len(buf)) > limit {
			return nil, errTooLarge
		}
		if rerr != nil {
			if errors.Is(rerr, io.EOF) {
				return buf, nil
			}
			return nil, rerr
		}
	}
}

// foldPath is what two paths have in common that are one on a disk that ignores case, as those of macOS and Windows usually do.
func foldPath(p string) string {
	hasUpper := false
	for i := 0; i < len(p); i++ {
		c := p[i]
		if c >= utf8.RuneSelf {
			return norm.NFC.String(cases.Fold().String(norm.NFC.String(p)))
		}
		if c >= 'A' && c <= 'Z' {
			hasUpper = true
		}
	}
	if !hasUpper {
		return p
	}
	var stackBuf [128]byte
	var b []byte
	if len(p) <= len(stackBuf) {
		b = stackBuf[:len(p)]
	} else {
		b = make([]byte, len(p))
	}
	for i := 0; i < len(p); i++ {
		c := p[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		b[i] = c
	}
	return string(b)
}

func asciiLower(s string) string {
	hasUpper := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= utf8.RuneSelf {
			return strings.ToLower(s)
		}
		if c >= 'A' && c <= 'Z' {
			hasUpper = true
		}
	}
	if !hasUpper {
		return s
	}
	var stackBuf [64]byte
	var b []byte
	if len(s) <= len(stackBuf) {
		b = stackBuf[:len(s)]
	} else {
		b = make([]byte, len(s))
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		b[i] = c
	}
	return string(b)
}

// review lists the skills of snap below folder. The caller holds m.mu.
func (m *Manager) review(roots []string, repo, folder string, snap git.Snapshot) ([]protocol.SkillUnderReview, error) {
	files := regularFiles{snap.Files}
	var paths []string
	err := fs.WalkDir(files, cmp.Or(folder, "."), func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && d.Name() == skillFileName {
			paths = append(paths, path.Dir(p))
		}
		return nil
	})
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("the repository has no folder %s", folder)
	}
	if err != nil {
		return nil, err
	}
	if len(paths) == 0 {
		return nil, fmt.Errorf("no folder with a %s was found there", skillFileName)
	}
	if len(paths) > maxReviewedSkills {
		return nil, fmt.Errorf("the repository has %d skills, more than the %d that are read at once; name a folder of it", len(paths), maxReviewedSkills)
	}
	slices.Sort(paths)
	installed, err := m.loadRepositorySkills()
	if err != nil {
		return nil, err
	}
	bundled := listBundled(m.bundle)
	bundledLower := make(map[string]struct{}, len(bundled))
	for _, b := range bundled {
		bundledLower[asciiLower(b)] = struct{}{}
	}
	installedByLower := make(map[string]int, len(installed))
	for i, r := range installed {
		lower := asciiLower(r.Name)
		if _, exists := installedByLower[lower]; !exists {
			installedByLower[lower] = i
		}
	}
	seen := make(map[string]bool, len(paths))
	out := make([]protocol.SkillUnderReview, 0, len(paths))
	room := int64(maxShownReview)
	for _, p := range paths {
		s, err := readRepositorySkill(files, repo, p, &room)
		if err != nil {
			return nil, err
		}
		lowerName := asciiLower(s.Name)
		if s.Problem == "" {
			i, hasInstalled := installedByLower[lowerName]
			if !hasInstalled {
				i = -1
			}
			_, isBundled := bundledLower[lowerName]
			switch {
			case seen[lowerName]:
				s.Problem = protocol.SkillProblemTwice
			case isBundled:
				s.Problem = protocol.SkillProblemBundled
			case i >= 0 && installed[i].Name == s.Name && installed[i].Repository == repo && installed[i].Path == p:
				s.InstalledCommit = installed[i].Commit
				want, err := hashBundleSkill(files, p)
				if err != nil {
					return nil, err
				}
				edited, firstManifest, firstDir := inspectInstalledUpdate(roots, s.Name, want)
				if edited {
					s.Problem = protocol.SkillProblemEdited
				} else {
					s.Changes = skillChangesWithManifest(want, s.Files, firstManifest, firstDir)
				}
			case i >= 0 || skillPresent(roots, s.Name):
				s.Problem = protocol.SkillProblemTaken
			}
		}
		seen[lowerName] = true
		out = append(out, s)
	}
	return out, nil
}

// readRepositorySkill reads the skill in folder p. room is what is left of maxShownReview.
func readRepositorySkill(files fs.FS, repo, p string, room *int64) (protocol.SkillUnderReview, error) {
	// The review is shown, so what the repository names is in it as a reader can see it. A name that this changes is refused and not needed any more.
	s := protocol.SkillUnderReview{Path: visibleLine(p)}
	head, err := readBounded(files, path.Join(p, skillFileName), maxInstructions)
	if errors.Is(err, errTooLarge) {
		s.Problem = protocol.SkillProblemTooLarge
		head = nil
	} else if err != nil {
		return s, err
	}
	// A file whose front matter cannot be read still has the name of its folder.
	fields, _, _ := frontmatter.Fields(head)
	s.Name, s.Description = strings.TrimSpace(fields["name"]), strings.TrimSpace(fields["description"])
	if s.Name == "" {
		s.Name = path.Base(p)
		if p == "." {
			s.Name = strings.TrimSuffix(path.Base(repo), ".git")
		}
	}
	if !validSkillName(s.Name) || !filepath.IsLocal(s.Name) || s.Path != p {
		s.Problem = protocol.SkillProblemName
	}
	s.Name, s.Description = visibleLine(s.Name), visibleLine(s.Description)
	var total int64
	// written holds the files and folders so far by what a disk that ignores case makes of their paths.
	written := map[string]string{}
	clash := func(rel string) bool {
		for ; rel != "."; rel = path.Dir(rel) {
			folded := foldPath(rel)
			if other, ok := written[folded]; ok {
				return other != rel
			}
			written[folded] = rel
		}
		return false
	}
	err = fs.WalkDir(files, p, func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		rel := name
		if p != "." {
			rel = strings.TrimPrefix(name, p+"/")
		}
		f := protocol.SkillFile{Path: visibleLine(rel), Size: info.Size(), Executable: info.Mode()&0o111 != 0}
		if total += f.Size; total > maxSkillBytes || len(s.Files) >= maxSkillFiles {
			s.Problem = protocol.SkillProblemTooLarge
			return fs.SkipAll
		}
		if !filepath.IsLocal(filepath.FromSlash(rel)) || f.Path != rel || clash(rel) {
			s.Problem = protocol.SkillProblemName
		}
		if f.Omitted = f.Size > 0; f.Omitted && f.Size <= min(maxShownFile, *room) {
			var b []byte
			if rel == skillFileName && head != nil && int64(len(head)) == f.Size {
				b = head
			} else {
				b, err = readBounded(files, name, f.Size)
				if err != nil {
					return err
				}
			}
			if utf8.Valid(b) && !slices.Contains(b, 0) {
				f.Text, f.Omitted = visible(string(b)), false
				*room -= f.Size
			}
		}
		s.Files = append(s.Files, f)
		return nil
	})
	return s, err
}

// visible writes out what a reader would not see but a model or a terminal would follow: control and format characters, those that Unicode wants left unseen, and the tags and variation selectors that can spell hidden text. Line breaks and tabs stay, as do the joiner and the two selectors that emoji are made with. A carriage return stays only as part of a line break, since a terminal goes back to the start of the line for any other.
func visible(text string) string { return writeOut(text, false) }

// visibleLine is visible for a text that is one line, such as a name, where line breaks and tabs have no place.
func visibleLine(text string) string { return writeOut(text, true) }

const upperHex = "0123456789ABCDEF"

func writeHiddenRune(b *strings.Builder, r rune) {
	var buf [12]byte
	buf[0], buf[1], buf[2] = '<', 'U', '+'
	v := uint32(r)
	if v <= 0xFFFF {
		buf[3] = upperHex[(v>>12)&0xf]
		buf[4] = upperHex[(v>>8)&0xf]
		buf[5] = upperHex[(v>>4)&0xf]
		buf[6] = upperHex[v&0xf]
		buf[7] = '>'
		b.Write(buf[:8])
		return
	}
	var digits [8]byte
	n := 0
	for v > 0 {
		digits[n] = upperHex[v&0xf]
		v >>= 4
		n++
	}
	for i := 0; i < n; i++ {
		buf[3+i] = digits[n-1-i]
	}
	buf[3+n] = '>'
	b.Write(buf[:4+n])
}

func writeOut(text string, oneLine bool) string {
	// Fast scan: return text with zero allocations when all bytes are visible ASCII.
	n := len(text)
	i := 0
	for i < n {
		c := text[i]
		if c >= 0x20 && c < 0x7f {
			i++
			continue
		}
		if !oneLine {
			if c == '\n' || c == '\t' {
				i++
				continue
			}
			if c == '\r' && i+1 < n && text[i+1] == '\n' {
				i += 2
				continue
			}
		}
		break
	}
	if i == n {
		return text
	}

	var b strings.Builder
	last := 0
	for i < n {
		c := text[i]
		if c >= 0x20 && c < 0x7f {
			i++
			continue
		}
		if c < utf8.RuneSelf {
			hidden := true
			if !oneLine {
				if c == '\n' || c == '\t' {
					hidden = false
				} else if c == '\r' && i+1 < n && text[i+1] == '\n' {
					hidden = false
				}
			}
			if hidden {
				if b.Cap() == 0 {
					b.Grow(n + 16)
				}
				if i > last {
					b.WriteString(text[last:i])
				}
				writeHiddenRune(&b, rune(c))
				last = i + 1
			}
			i++
			continue
		}
		r, sz := utf8.DecodeRuneInString(text[i:])
		if r == utf8.RuneError && sz == 1 {
			if b.Cap() == 0 {
				b.Grow(n + 16)
			}
			if i > last {
				b.WriteString(text[last:i])
			}
			b.WriteRune(utf8.RuneError)
			last = i + 1
			i++
			continue
		}
		hidden := false
		if r != '\u200d' && r != '\ufe0e' && r != '\ufe0f' {
			hidden = unicode.In(r, unicode.Cc, unicode.Cf, unicode.Zl, unicode.Zp, unicode.Other_Default_Ignorable_Code_Point, unicode.Variation_Selector) || (r >= 0xE0000 && r <= 0xE0FFF)
		}
		if hidden {
			if b.Cap() == 0 {
				b.Grow(n + 16)
			}
			if i > last {
				b.WriteString(text[last:i])
			}
			writeHiddenRune(&b, r)
			last = i + sz
		}
		i += sz
	}
	if b.Cap() == 0 {
		return text
	}
	if last < n {
		b.WriteString(text[last:])
	}
	return b.String()
}

// skillPresent reports whether something has the name of a skill in any root.
func skillPresent(roots []string, name string) bool {
	for _, root := range roots {
		if lstatFast(filepath.Join(root, name)).exists {
			return true
		}
	}
	return false
}

// skillEdited reports whether a file that Kaji installed for the skill was changed or deleted since. Files somebody added do not count.
func skillEdited(roots []string, name string) bool {
	for _, root := range roots {
		dir := filepath.Join(root, name)
		disk, err := hashInstalledSkill(dir)
		if err != nil {
			return true
		}
		if disk == nil {
			continue
		}
		record := readManagedManifest(dir)
		if record == nil || !bundleMatches(record.Files, disk) {
			return true
		}
	}
	return false
}

// inspectInstalledUpdate checks in one pass over roots whether the installed skill was edited or
// whether installing want would overwrite a user-added file, returning the first managed manifest found.
func inspectInstalledUpdate(roots []string, name string, want skillFiles) (edited bool, firstManifest *managedManifest, firstDir string) {
	var coming map[string]bool
	for _, root := range roots {
		dir := filepath.Join(root, name)
		disk, err := hashInstalledSkill(dir)
		if err != nil {
			return true, nil, ""
		}
		record := readManagedManifest(dir)
		if firstManifest == nil && record != nil {
			firstManifest, firstDir = record, dir
		}
		if disk == nil {
			continue
		}
		if record == nil || !bundleMatches(record.Files, disk) {
			return true, nil, ""
		}
		for rel, sum := range disk {
			if _, ours := record.Files[rel]; ours {
				continue
			}
			if want[rel] == sum {
				continue
			}
			if coming == nil {
				coming = make(map[string]bool, len(want))
				for wrel := range want {
					coming[foldPath(wrel)] = true
				}
			}
			if coming[foldPath(rel)] {
				return true, nil, ""
			}
		}
	}
	return false, firstManifest, firstDir
}

// skillChangesWithManifest compares files, whose hashes are want, with the installed skill manifest.
func skillChangesWithManifest(want skillFiles, files []protocol.SkillFile, record *managedManifest, dir string) []string {
	var have skillFiles
	if record != nil {
		have = record.Files
	} else {
		have = skillFiles{}
	}
	var out []string
	for _, f := range files {
		was, ok := have[f.Path]
		switch {
		case !ok:
			out = append(out, "+"+f.Path)
		case was != want[f.Path]:
			out = append(out, "~"+f.Path)
		case runtime.GOOS != "windows":
			// Whether it can be run is all that may differ.
			if info, err := os.Stat(filepath.Join(dir, filepath.FromSlash(f.Path))); err == nil && f.Executable != (info.Mode()&0o111 != 0) {
				out = append(out, "~"+f.Path)
			}
		}
	}
	for rel := range have {
		if _, ok := want[rel]; !ok {
			out = append(out, "-"+rel)
		}
	}
	slices.SortFunc(out, func(a, b string) int { return cmp.Or(strings.Compare(a[1:], b[1:]), strings.Compare(a, b)) })
	return out
}

func problemText(problem string) string {
	switch problem {
	case protocol.SkillProblemName:
		return "its name, or that of a file in it, cannot be used for a folder"
	case protocol.SkillProblemBundled:
		return "Kaji comes with a skill of that name"
	case protocol.SkillProblemTaken:
		return "another skill of that name is installed"
	case protocol.SkillProblemEdited:
		return "it was changed on this host, or has a file of yours where the repository has one, which installing would undo; remove it first"
	case protocol.SkillProblemTwice:
		return "another skill of the repository has the same name"
	case protocol.SkillProblemTooLarge:
		return "it has too many or too large files"
	}
	return problem
}

// repositorySkills is the saved list with what was changed on the host. The caller holds m.mu.
func (m *Manager) repositorySkills(roots []string) ([]protocol.RepositorySkill, error) {
	list, err := m.loadRepositorySkills()
	for i := range list {
		list[i].Edited = skillEdited(roots, list[i].Name)
	}
	return list, err
}

func (m *Manager) loadRepositorySkills() ([]protocol.RepositorySkill, error) {
	p := m.repoSkillsPath
	if p == "" {
		p = filepath.Join(m.stateDir, repositorySkillsFileName)
	}
	st := statFast(p)
	if !st.exists {
		m.repoSkillsCached = true
		m.repoSkillsExists = false
		m.repoSkillsValue = nil
		return []protocol.RepositorySkill{}, nil
	}
	if m.repoSkillsCached && m.repoSkillsExists && m.repoSkillsSize == st.size && m.repoSkillsModNano == st.modNano {
		if len(m.repoSkillsValue) == 0 {
			return []protocol.RepositorySkill{}, nil
		}
		return slices.Clone(m.repoSkillsValue), nil
	}
	b, err := os.ReadFile(p)
	if errors.Is(err, fs.ErrNotExist) {
		return []protocol.RepositorySkill{}, nil
	}
	if err != nil {
		return nil, err
	}
	f := repositorySkillsFile{Skills: []protocol.RepositorySkill{}}
	if err := json.Unmarshal(b, &f); err != nil {
		return nil, fmt.Errorf("read the list of skills from repositories: %w", err)
	}
	m.repoSkillsCached = true
	m.repoSkillsExists = true
	m.repoSkillsSize = st.size
	m.repoSkillsModNano = st.modNano
	m.repoSkillsValue = slices.Clone(f.Skills)
	return f.Skills, nil
}

func (m *Manager) storeRepositorySkills(list []protocol.RepositorySkill) error {
	for i := range list {
		list[i].Edited = false
	}
	slices.SortFunc(list, func(a, b protocol.RepositorySkill) int { return strings.Compare(a.Name, b.Name) })
	b, err := json.MarshalIndent(repositorySkillsFile{Skills: list}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(m.stateDir, 0o700); err != nil {
		return err
	}
	p := m.repoSkillsPath
	if p == "" {
		p = filepath.Join(m.stateDir, repositorySkillsFileName)
	}
	if err := config.WriteFileAtomic(p, append(b, '\n'), 0o600); err != nil {
		return err
	}
	m.repoSkillsCached = false
	return nil
}
