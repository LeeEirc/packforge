package service

import (
	"context"
	"fmt"
	"time"

	"packforge/internal/domain"
	"packforge/internal/port"
)

type WorkerService struct {
	repo    port.JobRepository
	queue   port.Queue
	builder port.Builder
	now     func() time.Time
}

func NewWorkerService(repo port.JobRepository, queue port.Queue, builder port.Builder) *WorkerService {
	return &WorkerService{repo: repo, queue: queue, builder: builder, now: time.Now}
}
func (s *WorkerService) Run(ctx context.Context) error {
	for {
		id, err := s.queue.Dequeue(ctx)
		if err != nil {
			return err
		}
		if err := s.process(ctx, id); err != nil { /* state is persisted below; keep worker alive */
		}
	}
}
func (s *WorkerService) process(ctx context.Context, id string) error {
	job, err := s.repo.Get(ctx, id)
	if err != nil {
		return err
	}
	if err := job.Start(s.now()); err != nil {
		return err
	}
	if err := s.repo.Update(ctx, job); err != nil {
		return err
	}
	artifact, err := s.builder.Build(ctx, job)
	if err != nil {
		_ = job.Fail(s.now(), err.Error())
		updateErr := s.repo.Update(ctx, job)
		if updateErr != nil {
			return fmt.Errorf("build failed: %w; recording failure: %v", err, updateErr)
		}
		return err
	}
	if err := job.Succeed(s.now(), artifact); err != nil {
		return err
	}
	return s.repo.Update(ctx, job)
}

var _ = domain.StatusQueued
