package domain

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"
)

type JobStatus string

const (
	StatusQueued  JobStatus = "queued"
	StatusRunning JobStatus = "running"
	StatusSuccess JobStatus = "success"
	StatusFailed  JobStatus = "failed"
)

type PackageSpec struct {
	Name    string `json:"name"`
	Version string `json:"version,omitempty"`
}

func (p PackageSpec) String() string {
	if p.Version == "" {
		return p.Name
	}
	return p.Name + "=" + p.Version
}

type JobRequest struct {
	Suite    string        `json:"suite"`
	Arch     string        `json:"arch"`
	Mirror   string        `json:"mirror"`
	Packages []PackageSpec `json:"packages"`
}

type Artifact struct {
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"created_at"`
	Size      int64     `json:"size"`
}

type Job struct {
	ID         string     `json:"id"`
	Request    JobRequest `json:"request"`
	Status     JobStatus  `json:"status"`
	CreatedAt  time.Time  `json:"created_at"`
	UpdatedAt  time.Time  `json:"updated_at"`
	StartedAt  *time.Time `json:"started_at,omitempty"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
	Error      string     `json:"error,omitempty"`
	Artifact   *Artifact  `json:"artifact,omitempty"`
}

var namePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9+.-]*(?::[a-z0-9]+)?$`)
var suitePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]*$`)
var versionPattern = regexp.MustCompile(`^[A-Za-z0-9.+:~_-]+$`)
var ErrRunningJob = errors.New("a running job cannot be deleted")

func (r JobRequest) Validate() error {
	if !suitePattern.MatchString(r.Suite) {
		return errors.New("invalid Debian suite")
	}
	if r.Arch != "amd64" && r.Arch != "arm64" {
		return errors.New("architecture must be amd64 or arm64")
	}
	u, err := url.Parse(r.Mirror)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.RawQuery != "" || u.Fragment != "" {
		return errors.New("mirror must be an HTTPS root URL")
	}
	if len(r.Packages) == 0 {
		return errors.New("at least one package is required")
	}
	for _, p := range r.Packages {
		if !namePattern.MatchString(p.Name) {
			return fmt.Errorf("invalid package name %q", p.Name)
		}
		if p.Version != "" && !versionPattern.MatchString(p.Version) {
			return fmt.Errorf("invalid version for %s", p.Name)
		}
	}
	return nil
}

func ParsePackages(input string) ([]PackageSpec, error) {
	var result []PackageSpec
	seen := map[string]bool{}
	for _, line := range strings.Split(input, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, "=", 2)
		p := PackageSpec{Name: strings.TrimSpace(parts[0])}
		if len(parts) == 2 {
			p.Version = strings.TrimSpace(parts[1])
		}
		key := p.String()
		if !seen[key] {
			result, seen[key] = append(result, p), true
		}
	}
	return result, nil
}

func (j *Job) Start(now time.Time) error {
	if j.Status != StatusQueued {
		return fmt.Errorf("cannot start job in %s", j.Status)
	}
	j.Status, j.StartedAt, j.UpdatedAt = StatusRunning, &now, now
	return nil
}

func (j *Job) Succeed(now time.Time, artifact Artifact) error {
	if j.Status != StatusRunning {
		return fmt.Errorf("cannot finish job in %s", j.Status)
	}
	j.Status, j.Artifact, j.FinishedAt, j.UpdatedAt = StatusSuccess, &artifact, &now, now
	return nil
}

func (j *Job) Fail(now time.Time, reason string) error {
	if j.Status != StatusRunning && j.Status != StatusQueued {
		return fmt.Errorf("cannot fail job in %s", j.Status)
	}
	j.Status, j.Error, j.FinishedAt, j.UpdatedAt = StatusFailed, reason, &now, now
	return nil
}
