package stores

import (
	"testing"
	"time"

	"github.com/agscheduler/agscheduler"
	"github.com/agscheduler/agscheduler/internal/adaptertest"
)

func TestMemoryStore(t *testing.T) {
	store := &MemoryStore{}

	adaptertest.RunStore(t, store)
}

func TestMemoryStoreGetNextRunTime(t *testing.T) {
	store := &MemoryStore{}
	earliest := time.Date(2026, time.November, 29, 12, 0, 0, 0, time.UTC)

	for _, nextRunTime := range []time.Time{
		earliest.Add(2 * time.Hour),
		earliest,
		earliest.Add(time.Hour),
	} {
		if err := store.AddJob(agscheduler.Job{NextRunTime: nextRunTime}); err != nil {
			t.Fatal(err)
		}
	}

	got, err := store.GetNextRunTime()
	if err != nil {
		t.Fatal(err)
	}
	if !got.Equal(earliest) {
		t.Fatalf("GetNextRunTime() = %v, want %v", got, earliest)
	}
}
