package port

import (
	"context"
	"io"

	"packforge/internal/domain"
)

type JobRepository interface {
	Create(context.Context, domain.Job) error
	Get(context.Context, string) (domain.Job, error)
	List(context.Context) ([]domain.Job, error)
	Update(context.Context, domain.Job) error
	Delete(context.Context, string) error
	RecoverInterrupted(context.Context, string) ([]domain.Job, error)
}

type Queue interface {
	Enqueue(context.Context, string) error
	Dequeue(context.Context) (string, error)
}

type Workspace interface {
	JobDir(string) string
	LogWriter(string) (io.WriteCloser, error)
	ArtifactPath(jobID, name string) string
	ArtifactReader(jobID, name string) (io.ReadSeekCloser, error)
}

type Builder interface {
	Build(context.Context, domain.Job) (domain.Artifact, error)
}

type ArchitectureValidator interface{ ValidateArchitecture(string) error }
