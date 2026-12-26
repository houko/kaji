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

// skillNameRe leaves out a dot at the end, which Windows drops from the name of a folder.
var skillNameRe = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9._-]{0,62}[A-Za-z0-9_-])?$`)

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
	return slices.DeleteFunc(slices.Clone(entries), func(e fs.DirEntry) bool {
		return !e.IsDir() && !e.Type().IsRegular() || e.Name() == managedManifestName
	}), err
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
	if info.Size() > limit {
		return nil, errTooLarge
	}
	b, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err == nil && int64(len(b)) > limit {
		return nil, errTooLarge
	}
	return b, err
}

// foldPath is what two paths have in common that are one on a disk that ignores case, as those of macOS and Windows usually do.
func foldPath(p string) string {
	return norm.NFC.String(cases.Fold().String(norm.NFC.String(p)))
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
	seen := map[string]bool{}
	// The folders of two names that differ in case only are one on most disks.
	same := func(name string) func(string) bool {
		return func(other string) bool { return strings.EqualFold(name, other) }
	}
	out := make([]protocol.SkillUnderReview, 0, len(paths))
	room := int64(maxShownReview)
	for _, p := range paths {
		s, err := readRepositorySkill(files, repo, p, &room)
		if err != nil {
			return nil, err
		}
		if s.Problem == "" {
			i := slices.IndexFunc(installed, func(r protocol.RepositorySkill) bool { return strings.EqualFold(r.Name, s.Name) })
			switch {
			case seen[strings.ToLower(s.Name)]:
				s.Problem = protocol.SkillProblemTwice
			case slices.ContainsFunc(bundled, same(s.Name)):
				s.Problem = protocol.SkillProblemBundled
			case i >= 0 && installed[i].Name == s.Name && installed[i].Repository == repo && installed[i].Path == p:
				s.InstalledCommit = installed[i].Commit
				want, err := hashBundleSkill(files, p)
				if err != nil {
					return nil, err
				}
				if skillEdited(roots, s.Name) || replacesAddedFile(roots, s.Name, want) {
					s.Problem = protocol.SkillProblemEdited
				} else {
					s.Changes = skillChanges(want, s.Files, roots, s.Name)
				}
			case i >= 0 || skillPresent(roots, s.Name):
				s.Problem = protocol.SkillProblemTaken
			}
		}
		seen[strings.ToLower(s.Name)] = true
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
	if !skillNameRe.MatchString(s.Name) || !filepath.IsLocal(s.Name) || s.Path != p {
		s.Problem = protocol.SkillProblemName
	}
	s.Name, s.Description = visibleLine(s.Name), visibleLine(s.Description)
	var total int64
	// written holds the files and folders so far by what a disk that ignores case makes of their paths.
	written := map[string]string{}
	clash := func(rel string) bool {
		for ; rel != "."; rel = path.Dir(rel) {
			if other, ok := written[foldPath(rel)]; ok && other != rel {
				return true
			}
			written[foldPath(rel)] = rel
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
			b, err := readBounded(files, name, f.Size)
			if err != nil {
				return err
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

func writeOut(text string, oneLine bool) string {
	var b strings.Builder
	for i, r := range text {
		hidden := unicode.In(r, unicode.Cc, unicode.Cf, unicode.Zl, unicode.Zp, unicode.Other_Default_Ignorable_Code_Point, unicode.Variation_Selector) || r >= 0xE0000 && r <= 0xE0FFF
		switch r {
		case '\u200d', '\ufe0e', '\ufe0f':
			hidden = false
		case '\n', '\t':
			hidden = oneLine
		case '\r':
			hidden = oneLine || !strings.HasPrefix(text[i+1:], "\n")
		}
		if hidden {
			fmt.Fprintf(&b, "<U+%04X>", r)
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// skillPresent reports whether something has the name of a skill in any root.
func skillPresent(roots []string, name string) bool {
	return slices.ContainsFunc(roots, func(root string) bool {
		_, err := os.Lstat(filepath.Join(root, name))
		return err == nil
	})
}

// skillEdited reports whether a file that Kaji installed for the skill was changed or deleted since. Files somebody added do not count.
func skillEdited(roots []string, name string) bool {
	return slices.ContainsFunc(roots, func(root string) bool {
		dir := filepath.Join(root, name)
		disk, err := hashInstalledSkill(dir)
		if err != nil {
			return true
		}
		if disk == nil {
			return false
		}
		record := readManagedManifest(dir)
		return record == nil || !bundleMatches(record.Files, disk)
	})
}

// replacesAddedFile reports whether installing want would write over a file that somebody added to the skill and that has other content.
func replacesAddedFile(roots []string, name string, want skillFiles) bool {
	coming := make(map[string]bool, len(want))
	for rel := range want {
		coming[foldPath(rel)] = true
	}
	return slices.ContainsFunc(roots, func(root string) bool {
		dir := filepath.Join(root, name)
		disk, err := hashInstalledSkill(dir)
		if err != nil {
			return true
		}
		record := readManagedManifest(dir)
		for rel, sum := range disk {
			if record != nil {
				if _, ours := record.Files[rel]; ours {
					continue
				}
			}
			if want[rel] != sum && coming[foldPath(rel)] {
				return true
			}
		}
		return false
	})
}

// skillChanges compares files, whose hashes are want, with the installed skill.
func skillChanges(want skillFiles, files []protocol.SkillFile, roots []string, name string) []string {
	have, dir := skillFiles{}, ""
	for _, root := range roots {
		if record := readManagedManifest(filepath.Join(root, name)); record != nil {
			have, dir = record.Files, filepath.Join(root, name)
			break
		}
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
	b, err := os.ReadFile(filepath.Join(m.stateDir, repositorySkillsFileName))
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
	return config.WriteFileAtomic(filepath.Join(m.stateDir, repositorySkillsFileName), append(b, '\n'), 0o600)
}
