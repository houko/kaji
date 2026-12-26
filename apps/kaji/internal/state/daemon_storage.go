package state

import (
	"context"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// storageTidyLeast is the unused room in the database from which on tidying is worth a press.
const storageTidyLeast = 1 << 20

// DaemonStorage is what the active host's daemon keeps on the disk, measured each time the dialog opens.
type DaemonStorage struct {
	Open  *core.Signal[bool]
	Usage *core.Signal[protocol.StorageUsage]
	Err   *core.Signal[string]
	// Known is set once Usage was measured, and Tidying while the database is written anew.
	Known   *core.Signal[bool]
	Tidying *core.Signal[bool]
}

func newDaemonStorage(cx *core.Scope) *DaemonStorage {
	return &DaemonStorage{
		Open:    core.NewSignal(cx, false),
		Usage:   core.NewSignalFunc(cx, protocol.StorageUsage{}, nil),
		Err:     core.NewSignal(cx, ""),
		Known:   core.NewSignal(cx, false),
		Tidying: core.NewSignal(cx, false),
	}
}

// CanTidy says whether the database holds enough unused room to give back.
func (st *DaemonStorage) CanTidy() bool {
	return st.Known.Get() && st.Usage.Get().Unused >= storageTidyLeast
}

// OpenDaemonStorage shows what the active host's daemon keeps on the disk.
func (s *AppState) OpenDaemonStorage() {
	st := s.Lifecycle.Storage
	cl := s.Client()
	if cl == nil {
		return
	}
	st.Known.Set(false)
	st.Err.Set("")
	st.Open.Set(true)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		usage, err := cl.StorageUsage(ctx)
		s.Scope.Post(func() {
			if s.Client() != cl {
				return
			}
			if err != nil {
				st.Err.Set(err.Error())
				return
			}
			st.Usage.Set(usage)
			st.Known.Set(true)
		})
	}()
}

// TidyDaemonStorage gives back the room that the active host's database no longer uses.
func (s *AppState) TidyDaemonStorage() {
	st := s.Lifecycle.Storage
	cl := s.Client()
	if cl == nil || st.Tidying.GetUntracked() {
		return
	}
	st.Tidying.Set(true)
	st.Err.Set("")
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Minute)
		defer cancel()
		tidied, err := cl.TidyStorage(ctx)
		s.Scope.Post(func() {
			st.Tidying.Set(false)
			if err != nil {
				if st.Open.GetUntracked() {
					st.Err.Set(err.Error())
				} else {
					s.NotifyError(err.Error())
				}
				return
			}
			s.NotifyInfo(locales.StorageTidied(s.Scope, protocol.FormatBytes(uint64(tidied.Freed))))
			if s.Client() == cl {
				st.Usage.Set(tidied.Usage)
				st.Known.Set(true)
			}
		})
	}()
}
