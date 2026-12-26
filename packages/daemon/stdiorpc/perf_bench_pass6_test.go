package stdiorpc

import (
	"bytes"
	"io"
	"testing"
)

type discardWriteCloser struct{}

func (discardWriteCloser) Write(p []byte) (int, error) { return len(p), nil }
func (discardWriteCloser) Close() error                { return nil }

func BenchmarkStdioRPCReadStream_MSP(b *testing.B) {
	const batch = 256
	var raw bytes.Buffer
	for range batch {
		raw.WriteString(`{"jsonrpc":"2.0","method":"item/delta","params":{"itemId":"it-12345","field":"text","delta":"streaming token chunk from muse host\n"}}` + "\n")
	}
	payload := raw.Bytes()

	b.ReportAllocs()
	b.SetBytes(int64(len(payload)))
	b.ResetTimer()
	for range b.N {
		count := 0
		c := New(discardWriteCloser{}, bytes.NewReader(payload), Options{
			Name: "muse",
			Handle: func(r *Request) {
				if r.Notif && r.Method == "item/delta" {
					count++
				}
			},
		})
		<-c.Drained()
		_ = c.Close()
		if count != batch {
			b.Fatalf("got %d want %d", count, batch)
		}
	}
}

var _ io.WriteCloser = discardWriteCloser{}
