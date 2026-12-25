//go:build !js

package server

import (
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestParseDotEnvFileDotenvRules(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".env")
	body := "# comment\nexport API_URL=https://api.example.com # trailing comment\nGREETING=\"hello\\nworld\"\nCERT=\"-----BEGIN-----\nabc\n-----END-----\"\nLITERAL='keep \\n and $API_URL'\nHASH=a#b\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"API_URL":  "https://api.example.com",
		"GREETING": "hello\nworld",
		"CERT":     "-----BEGIN-----\nabc\n-----END-----",
		"LITERAL":  `keep \n and $API_URL`,
		"HASH":     "a#b",
	}
	if got := parseDotEnvFile(path); !maps.Equal(got, want) {
		t.Fatalf("got %#v\nwant %#v", got, want)
	}
	if got := parseDotEnvFile(filepath.Join(t.TempDir(), "missing")); got != nil {
		t.Fatalf("missing file = %#v", got)
	}
}

func TestWriteDotEnvFileRoundTrips(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".env")
	env := map[string]string{
		"PORT":    "8080",
		"PIN":     "007",
		"SIGNED":  "+1",
		"SPACED":  "two words",
		"QUOTES":  `say "hi" it's`,
		"DOLLAR":  "$HOME/x",
		"NEWLINE": "a\nb",
		"BACKSL":  `C:\new\path`,
		"EMPTY":   "",
		"DIR":     `C:\tools\`,
		"QUOTED":  `"a"`,
		"PW":      `ab"`,
		"MIXED":   `it's "x"`,
		"REF":     `\$HOME\`,
		"HASH":    "a #b",
		"PADDED":  " x ",
		"CRLF":    "a\r\nb",
	}
	if err := writeDotEnvFile(path, env); err != nil {
		t.Fatal(err)
	}
	if got := parseDotEnvFile(path); !maps.Equal(got, env) {
		t.Fatalf("got %#v\nwant %#v", got, env)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v %v", info.Mode(), err)
	}
}

func TestEditDotEnvTouchesOnlyWhatChanged(t *testing.T) {
	const file = "# header\nexport HOST=db # the server\nURL=http://${HOST}:5/$MISSING/x\nPW='ab\"'\n\nDIR=C:\\tools\\\nCERT=\"one\ntwo\"\nA=\"1\" B=2 # both\nTWICE=1\nlast: 'x'\nTWICE=2"
	parse := func(src string) map[string]string {
		t.Helper()
		path := filepath.Join(t.TempDir(), ".env")
		if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
		env, err := readDotEnvFile(path)
		if err != nil {
			t.Fatalf("%v in %q", err, src)
		}
		return env
	}
	for _, tc := range []struct {
		name string
		edit func(env map[string]string)
		from []string // pairs of old and new text
	}{
		{"nothing", func(map[string]string) {}, nil},
		{"add", func(env map[string]string) { env["X"] = "1" }, []string{"TWICE=2", "TWICE=2\nX=1\n"}},
		{"replace", func(env map[string]string) { env["HOST"] = "two words" }, []string{"HOST=db", `HOST="two words"`}},
		{"replace several lines", func(env map[string]string) { env["CERT"] = "3" }, []string{"\"one\ntwo\"", "3"}},
		{"replace beside another", func(env map[string]string) { env["A"] = "5" }, []string{`A="1"`, "A='5'"}},
		{"replace the assignment that counts", func(env map[string]string) { env["TWICE"] = "3" }, []string{"TWICE=2", "TWICE=3"}},
		{"remove", func(env map[string]string) { delete(env, "HOST") }, []string{"export HOST=db # the server\n", ""}},
		{"remove several lines", func(env map[string]string) { delete(env, "CERT") }, []string{"CERT=\"one\ntwo\"\n", ""}},
		{"remove beside another", func(env map[string]string) { delete(env, "A") }, []string{`A="1" `, ""}},
		{"remove every assignment", func(env map[string]string) { delete(env, "TWICE") }, []string{"TWICE=1\n", "", "TWICE=2", ""}},
		{"remove a yaml line", func(env map[string]string) { delete(env, "last") }, []string{"last: 'x'\n", ""}},
	} {
		env := parse(file)
		tc.edit(env)
		got, err := editDotEnv([]byte(file), env)
		if want := strings.NewReplacer(tc.from...).Replace(file); err != nil || string(got) != want {
			t.Errorf("%s: %v\n got %q\nwant %q", tc.name, err, got, want)
		}
	}

	crlf := "A=1\r\nB=2\r\n"
	if got, err := editDotEnv([]byte(crlf), map[string]string{"B": "", "C": "3"}); err != nil || string(got) != "B=\"\"\r\nC=3\r\n" {
		t.Errorf("file with CRLF = %q, %v", got, err)
	}
	// godotenv has no way to write a value with both kinds of quotes at its ends.
	if got, err := editDotEnv([]byte("A=1\n"), map[string]string{"A": "1", "B": `"it's"`}); err == nil || !strings.Contains(err.Error(), "B") || strings.Contains(err.Error(), "it's") {
		t.Errorf("a value that cannot be written = %q, %v", got, err)
	}
}

func TestWriteDotEnvFileKeepsModeAndLink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs file modes and links")
	}
	real, link := filepath.Join(t.TempDir(), "shared.env"), filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(real, []byte("A=1\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	if err := writeDotEnvFile(link, map[string]string{"A": "2"}); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Lstat(link); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Errorf("the link was replaced: %v %v", info, err)
	}
	info, err := os.Stat(real)
	if b, _ := os.ReadFile(real); err != nil || string(b) != "A=2\n" || info.Mode().Perm() != 0o640 {
		t.Errorf("file = %q %v %v", b, info.Mode(), err)
	}
}

func TestReadDotEnvFileRefusesALastLineWithoutAValue(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".env")
	for _, body := range []string{"A=1\nfoo", "A=1\nexport FOO", "A=1\nfoo\n"} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if env, err := readDotEnvFile(path); err == nil || !strings.Contains(err.Error(), "not NAME=value") {
			t.Errorf("%q gives %v, %v", body, env, err)
		}
	}
	for _, body := range []string{"", "\n", "A=1\n# note", "A=1\n  "} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := readDotEnvFile(path); err != nil {
			t.Errorf("%q: %v", body, err)
		}
	}
}

func TestWriteDotEnvFileCreatesWhatALinkNames(t *testing.T) {
	dir, shared := t.TempDir(), t.TempDir()
	real, link := filepath.Join(shared, "none.env"), filepath.Join(dir, ".env")
	if err := os.Symlink(real, link); err != nil {
		t.Skip(err)
	}
	if err := writeDotEnvFile(link, map[string]string{"B": "2"}); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Lstat(link); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Errorf("the link was replaced: %v %v", info, err)
	}
	if b, err := os.ReadFile(real); err != nil || string(b) != "B=2\n" {
		t.Errorf("the linked file = %q %v", b, err)
	}

	// No folder is made up for it.
	missing := filepath.Join(shared, "nosuch", ".env")
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(missing, link); err != nil {
		t.Fatal(err)
	}
	if err := writeDotEnvFile(link, map[string]string{"B": "2"}); err == nil {
		t.Error("a link into a folder that does not exist was written")
	}
	if _, err := os.Stat(filepath.Dir(missing)); err == nil {
		t.Error("the folder of the linked file was created")
	}
}
