package agscheduler

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand"
	"slices"
	"sort"
	"sync"
	"time"
)

// When using a Broker, job scheduling is done in queue and no longer directly via API calls.
type Broker struct {
	// Job queues.
	// def: map[<queue>]QueuePkg
	Queues map[string]QueuePkg

	// Bind to each other and the Scheduler.
	scheduler *Scheduler

	workerCtx    context.Context
	workerCancel context.CancelFunc
	workersM     sync.Mutex

	workersRunning  bool
	workersStopping bool
	workerStop      chan struct{}
	workerDone      chan struct{}
}

type QueuePkg struct {
	Queue Queue
	// Number of workers.
	// Default: `2`
	Workers int
}

type namedQueue struct {
	name  string
	queue Queue
}

// Initialization functions for each broker,
// called when the scheduler run `SetBroker`.
func (b *Broker) init(ctx context.Context) error {
	slog.Info("Broker init...")

	workerCtx, cancel := context.WithCancel(ctx)
	b.workerCtx = workerCtx

	names := make([]string, 0, len(b.Queues))
	for name := range b.Queues {
		names = append(names, name)
	}
	sort.Strings(names)

	attempted := make([]namedQueue, 0, len(names))
	for _, name := range names {
		qPkg := b.Queues[name]
		attempted = append(attempted, namedQueue{name: name, queue: qPkg.Queue})
		if err := qPkg.Queue.Init(workerCtx); err != nil {
			cancel()
			b.workerCtx = nil
			b.workerCancel = nil

			errs := []error{fmt.Errorf("initialize queue `%s`: %w", name, err)}
			if closeErr := closeQueues(attempted); closeErr != nil {
				errs = append(errs, closeErr)
			}
			return errors.Join(errs...)
		}
		if qPkg.Workers <= 0 {
			qPkg.Workers = 2
		}
		b.Queues[name] = qPkg
	}

	b.workerCancel = cancel
	context.AfterFunc(workerCtx, func() {
		if err := closeQueues(attempted); err != nil {
			slog.Error(fmt.Sprintf("Broker close queues error: %s", err))
		}
	})
	return nil
}

func closeQueues(queues []namedQueue) error {
	var errs []error
	for i := len(queues) - 1; i >= 0; i-- {
		queue := queues[i]
		closer, ok := queue.queue.(QueueCloser)
		if !ok {
			continue
		}
		if err := closer.Close(); err != nil {
			errs = append(errs, fmt.Errorf("close queue `%s`: %w", queue.name, err))
		}
	}
	return errors.Join(errs...)
}

func (b *Broker) startWorkers() {
	b.workersM.Lock()
	defer b.workersM.Unlock()

	if b.workersRunning {
		return
	}

	slog.Info("Broker worker start.")
	ctx := b.workerCtx
	if ctx == nil {
		ctx = context.Background()
	}
	stop := make(chan struct{})
	done := make(chan struct{})
	b.workersRunning = true
	b.workersStopping = false
	b.workerStop = stop
	b.workerDone = done

	wg := &sync.WaitGroup{}
	for _, qPkg := range b.Queues {
		for range qPkg.Workers {
			wg.Add(1)
			go func(q Queue) {
				defer wg.Done()
				b.worker(ctx, stop, q)
			}(qPkg.Queue)
		}
	}

	go func() {
		wg.Wait()
		b.workersM.Lock()
		b.workersRunning = false
		close(done)
		b.workersM.Unlock()
	}()
}

func (b *Broker) stopWorkers() {
	b.workersM.Lock()
	defer b.workersM.Unlock()

	if !b.workersRunning || b.workersStopping {
		return
	}
	b.workersStopping = true
	close(b.workerStop)
}

func (b *Broker) waitWorkers() {
	b.workersM.Lock()
	done := b.workerDone
	b.workersM.Unlock()

	if done != nil {
		<-done
	}
}

// Job worker, receiving jobs from the queue.
func (b *Broker) worker(ctx context.Context, stop <-chan struct{}, q Queue) {
	for {
		select {
		case <-stop:
			return
		case <-ctx.Done():
			return
		default:
		}

		select {
		case <-stop:
			return
		case <-ctx.Done():
			return
		case msg, ok := <-q.PullJob():
			if !ok {
				return
			}
			j, err := JobUnmarshal(msg.Body)
			if err != nil {
				slog.Error(fmt.Sprintf("Job `%s` JobUnmarshal error: `%s`", msg.Body, err))
				b.ackMessage(msg)
				continue
			}
			if err := j.prepareForRun(); err != nil {
				slog.Error(fmt.Sprintf("Job `%s` validation error: `%s`", j.FullName(), err))
				b.scheduler.dispatchEvent(EventPkg{EVENT_JOB_ERROR, j.Id, err})
				b.ackMessage(msg)
				continue
			}

			jobCtx := b.scheduler.jobParentContext()
			b.scheduler._runJobWithContext(jobCtx, j)
			if jobCtx.Err() != nil {
				b.nackMessage(msg)
			} else {
				b.ackMessage(msg)
			}
		}
	}
}

func (b *Broker) ackMessage(msg QueueMessage) {
	if msg.Ack == nil {
		return
	}
	if err := msg.Ack(); err != nil {
		slog.Error(fmt.Sprintf("Broker acknowledge queue message error: %s", err))
	}
}

func (b *Broker) nackMessage(msg QueueMessage) {
	if msg.Nack == nil {
		return
	}
	if err := msg.Nack(); err != nil {
		slog.Error(fmt.Sprintf("Broker reject queue message error: %s", err))
	}
}

// Randomly select a queue from the broker's Queues,
// if you specify a queue, filter by queue.
func (b *Broker) choiceQueue(queues []string) (string, error) {
	bqs := []string{}
	for q := range b.Queues {
		if len(queues) != 0 && !slices.Contains(queues, q) {
			continue
		}
		bqs = append(bqs, q)
	}

	bqsCount := len(bqs)
	if bqsCount != 0 {
		rand.New(rand.NewSource(time.Now().UnixNano()))
		i := rand.Intn(bqsCount)
		return bqs[i], nil
	}

	return "", fmt.Errorf("queue not found")
}

func (b *Broker) pushJob(queue string, bJ []byte) error {
	return b.Queues[queue].Queue.PushJob(bJ)
}

// func (b *Broker) pullJob(queue string) <-chan QueueMessage {
// 	return b.Queues[queue].Queue.PullJob()
// }

func (b *Broker) CountJobs(queue string) (int, error) {
	return b.Queues[queue].Queue.CountJobs()
}

func (b *Broker) Clear(queue string) error {
	return b.Queues[queue].Queue.Clear()
}

func (b *Broker) GetQueues() []map[string]any {
	queues := []map[string]any{}
	for qName, qPkg := range b.Queues {
		count, err := qPkg.Queue.CountJobs()
		if err != nil {
			slog.Warn(fmt.Sprintf("Broker count `%s` jobs error: %s", qName, err))
		}
		queues = append(queues, map[string]any{
			"name":    qName,
			"type":    qPkg.Queue.Name(),
			"count":   count,
			"workers": qPkg.Workers,
		})
	}

	return queues
}
