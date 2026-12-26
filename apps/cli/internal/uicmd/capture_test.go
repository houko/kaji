//go:build !js

package uicmd

import "testing"

func TestPickApp(t *testing.T) {
	release, dev := App{PID: 1, Channel: "release"}, App{PID: 2, Channel: "dev", Home: "/studio"}
	for name, c := range map[string]struct {
		apps    []App
		pid     int
		channel string
		want    int
		fails   bool
	}{
		"the only app":           {apps: []App{dev}, want: 2},
		"several, none chosen":   {apps: []App{release, dev}},
		"none listed":            {},
		"by process":             {apps: []App{release, dev}, pid: 2, want: 2},
		"a process not listed":   {apps: []App{release}, pid: 9},
		"by channel":             {apps: []App{release, dev}, channel: "dev", want: 2},
		"no such channel":        {apps: []App{release}, channel: "dev", fails: true},
		"channel is not enough":  {apps: []App{dev, {PID: 3, Channel: "dev"}}, channel: "dev", fails: true},
		"by channel and process": {apps: []App{dev, {PID: 3, Channel: "dev"}}, channel: "dev", pid: 3, want: 3},
	} {
		got, err := pickApp(c.apps, c.pid, c.channel)
		if (err != nil) != c.fails || (got == nil) != (c.want == 0) || got != nil && got.PID != c.want {
			t.Errorf("%s: %+v, %v", name, got, err)
		}
	}
}
