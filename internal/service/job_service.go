package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"time"

	"packforge/internal/domain"
	"packforge/internal/port"
)

type JobService struct {
	repo  port.JobRepository
	queue port.Queue
	arch  port.ArchitectureValidator
	now   func() time.Time
}

func NewJobService(repo port.JobRepository, queue port.Queue, arch port.ArchitectureValidator) *JobService {
	return &JobService{repo: repo, queue: queue, arch: arch, now: time.Now}
}

func (s *JobService) Create(ctx context.Context, request domain.JobRequest) (domain.Job, error) {
	if err := request.Validate(); err != nil {
		return domain.Job{}, err
	}
	if err := s.arch.ValidateArchitecture(request.Arch); err != nil {
		return domain.Job{}, err
	}
	now := s.now()
	job := domain.Job{ID: newID(), Request: request, Status: domain.StatusQueued, CreatedAt: now, UpdatedAt: now}
	if err := s.repo.Create(ctx, job); err != nil {
		return domain.Job{}, err
	}
	if err := s.queue.Enqueue(ctx, job.ID); err != nil {
		return domain.Job{}, err
	}
	return job, nil
}
func (s *JobService) Get(ctx context.Context, id string) (domain.Job, error) {
	return s.repo.Get(ctx, id)
}
func (s *JobService) List(ctx context.Context) ([]domain.Job, error) { return s.repo.List(ctx) }
func (s *JobService) Delete(ctx context.Context, id string) error    { return s.repo.Delete(ctx, id) }
func (s *JobService) RequeueRecovered(ctx context.Context) error {
	jobs, err := s.repo.RecoverInterrupted(ctx, "service restarted while this job was running")
	if err != nil {
		return err
	}
	for _, job := range jobs {
		if err := s.queue.Enqueue(ctx, job.ID); err != nil {
			return err
		}
	}
	return nil
}
func newID() string {
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}
