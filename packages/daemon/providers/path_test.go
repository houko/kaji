//go:build !js

package providers

import "testing"

func TestAddPathEntries(t *testing.T) {
	for _, tc := range []struct{ path, stored, want string }{
		{`C:\Windows;C:\Go\bin`, `C:\Go\bin;C:\Users\me\AppData\Local\Programs\Codex`, `C:\Windows;C:\Go\bin;C:\Users\me\AppData\Local\Programs\Codex`},
		{`C:\Windows\;"C:\Program Files\Git\cmd"`, `c:\windows;C:\Program Files\Git\cmd\`, `C:\Windows\;"C:\Program Files\Git\cmd"`},
		{`C:\Windows;`, ` C:\npm ;;C:\npm`, `C:\Windows;C:\npm`},
		{`C:\Windows`, ``, `C:\Windows`},
		{``, `C:\npm`, `C:\npm`},
	} {
		if got := addPathEntries(tc.path, tc.stored); got != tc.want {
			t.Errorf("%q with %q = %q, want %q", tc.path, tc.stored, got, tc.want)
		}
	}
}
