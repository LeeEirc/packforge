package adapter

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"sync"

	"packforge/internal/domain"
)

var ErrNotFound = errors.New("job not found")

type FileRepository struct {
	root string
	mu   sync.Mutex
}

func NewFileRepository(root string) (*FileRepository, error) {
	if err := os.MkdirAll(filepath.Join(root, "jobs"), 0750); err != nil {
		return nil, err
	}
	return &FileRepository{root: root}, nil
}

func (r *FileRepository) JobDir(id string) string  { return filepath.Join(r.root, "jobs", id) }
func (r *FileRepository) jobPath(id string) string { return filepath.Join(r.JobDir(id), "job.json") }

func (r *FileRepository) Create(_ context.Context, job domain.Job) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := os.MkdirAll(r.JobDir(job.ID), 0750); err != nil {
		return err
	}
	return r.write(job)
}
func (r *FileRepository) Get(_ context.Context, id string) (domain.Job, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.read(id)
}
func (r *FileRepository) Update(_ context.Context, job domain.Job) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.write(job)
}
func (r *FileRepository) Delete(_ context.Context, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	job, err := r.read(id)
	if err != nil {
		return err
	}
	if job.Status == domain.StatusRunning {
		return domain.ErrRunningJob
	}
	return os.RemoveAll(r.JobDir(id))
}
func (r *FileRepository) List(_ context.Context) ([]domain.Job, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	entries, err := os.ReadDir(filepath.Join(r.root, "jobs"))
	if err != nil {
		return nil, err
	}
	jobs := make([]domain.Job, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		j, err := r.read(e.Name())
		if err != nil {
			return nil, err
		}
		jobs = append(jobs, j)
	}
	sort.Slice(jobs, func(i, j int) bool { return jobs[i].CreatedAt.After(jobs[j].CreatedAt) })
	return jobs, nil
}
func (r *FileRepository) RecoverInterrupted(ctx context.Context, reason string) ([]domain.Job, error) {
	jobs, err := r.List(ctx)
	if err != nil {
		return nil, err
	}
	var queued []domain.Job
	for _, j := range jobs {
		if j.Status == domain.StatusRunning {
			_ = j.Fail(j.UpdatedAt, reason)
			if err := r.Update(ctx, j); err != nil {
				return nil, err
			}
		}
		if j.Status == domain.StatusQueued {
			queued = append(queued, j)
		}
	}
	return queued, nil
}
func (r *FileRepository) read(id string) (domain.Job, error) {
	data, err := os.ReadFile(r.jobPath(id))
	if os.IsNotExist(err) {
		return domain.Job{}, ErrNotFound
	}
	if err != nil {
		return domain.Job{}, err
	}
	var job domain.Job
	err = json.Unmarshal(data, &job)
	return job, err
}
func (r *FileRepository) write(job domain.Job) error {
	data, err := json.MarshalIndent(job, "", "  ")
	if err != nil {
		return err
	}
	tmp := r.jobPath(job.ID) + ".tmp"
	if err := os.WriteFile(tmp, data, 0640); err != nil {
		return err
	}
	return os.Rename(tmp, r.jobPath(job.ID))
}
func (r *FileRepository) LogWriter(id string) (io.WriteCloser, error) {
	return os.OpenFile(filepath.Join(r.JobDir(id), "build.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0640)
}
func (r *FileRepository) ArtifactPath(id, name string) string {
	return filepath.Join(r.JobDir(id), filepath.Base(name))
}
func (r *FileRepository) ArtifactReader(id, name string) (io.ReadSeekCloser, error) {
	return os.Open(r.ArtifactPath(id, name))
}
