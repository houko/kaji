package screens

import (
	"encoding/json"
	"testing"
)

func TestDaemonPIDIsAWholeNumber(t *testing.T) {
	for status, want := range map[string]string{
		`{"pid":812}`:     "812",
		`{"pid":1881694}`: "1881694",
		`{"pid":4194303}`: "4194303",
		`{}`:              "—",
	} {
		var st map[string]any
		if err := json.Unmarshal([]byte(status), &st); err != nil {
			t.Fatal(err)
		}
		if got := daemonPID(st); got != want {
			t.Errorf("daemonPID(%s) = %q, want %q", status, got, want)
		}
	}
}
