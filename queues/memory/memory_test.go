package queues

import (
	"context"
	"testing"

	"github.com/agscheduler/agscheduler"
	"github.com/agscheduler/agscheduler/internal/adaptertest"
)

func TestMemoryQueueClearKeepsChannelWritable(t *testing.T) {
	queue := &MemoryQueue{}
	if err := queue.Init(context.Background()); err != nil {
		t.Fatal(err)
	}

	if err := queue.PushJob([]byte("before-clear")); err != nil {
		t.Fatal(err)
	}
	if err := queue.Clear(); err != nil {
		t.Fatal(err)
	}
	if err := queue.Clear(); err != nil {
		t.Fatalf("second Clear() failed: %v", err)
	}
	if count, err := queue.CountJobs(); err != nil || count != 0 {
		t.Fatalf("CountJobs() = %d, %v; want 0, nil", count, err)
	}

	if err := queue.PushJob([]byte("after-clear")); err != nil {
		t.Fatal(err)
	}
	select {
	case delivery := <-queue.PullJob():
		if string(delivery.Body) != "after-clear" {
			t.Fatalf("delivery body = %q; want %q", delivery.Body, "after-clear")
		}
	default:
		t.Fatal("queue did not accept a job after Clear")
	}
}

func TestMemoryQueue(t *testing.T) {
	mq := &MemoryQueue{}
	broker := &agscheduler.Broker{
		Queues: map[string]agscheduler.QueuePkg{
			testQueue: {
				Queue:   mq,
				Workers: 2,
			},
		},
	}

	adaptertest.RunQueue(t, broker)
}
