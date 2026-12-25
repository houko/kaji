//go:build !js && !windows && !ios && !android

package shellenv

import (
	"bytes"
	"fmt"
	"os/user"
	"testing"
)

func makeShellOutput(n int) ([]byte, string) {
	mark := "KAJIENV0123456789ab"
	var buf bytes.Buffer
	buf.WriteString("Last login: Wed Dec 25 10:00:00 on ttys001\nWelcome to zsh!\n")
	buf.WriteString(mark)
	buf.WriteString("PATH=/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin\x00")
	buf.WriteString("HOME=/Users/developer\x00")
	buf.WriteString("SHELL=/bin/zsh\x00")
	for i := 0; i < n; i++ {
		fmt.Fprintf(&buf, "KAJI_VAR_%03d=value_number_%03d_with_some_path=/opt/tools/bin/%03d\x00", i, i, i)
	}
	buf.WriteString(mark)
	buf.WriteString("logout\n")
	return buf.Bytes(), mark
}

func BenchmarkParse(b *testing.B) {
	out, mark := makeShellOutput(80)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		env, err := parse(out, mark)
		if err != nil || len(env) < 80 {
			b.Fatal(err)
		}
	}
}

func BenchmarkLoginShellOf(b *testing.B) {
	u, err := user.Current()
	if err != nil {
		b.Skip(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = loginShellOf(u.Username)
	}
}
