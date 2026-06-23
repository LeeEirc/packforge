package adapter

import "context"

type MemoryQueue struct{ jobs chan string }

func NewMemoryQueue(size int) *MemoryQueue { return &MemoryQueue{jobs: make(chan string, size)} }
func (q *MemoryQueue) Enqueue(ctx context.Context, id string) error {
	select {
	case q.jobs <- id:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
func (q *MemoryQueue) Dequeue(ctx context.Context) (string, error) {
	select {
	case id := <-q.jobs:
		return id, nil
	case <-ctx.Done():
		return "", ctx.Err()
	}
}
