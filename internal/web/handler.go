package web

import (
	"errors"
	"fmt"
	"html/template"
	"io"
	"net/http"
	"strings"

	"packforge/internal/adapter"
	"packforge/internal/domain"
	"packforge/internal/port"
	"packforge/internal/service"
)

type Handler struct {
	jobs      *service.JobService
	workspace port.Workspace
	templates *template.Template
}

func NewHandler(jobs *service.JobService, workspace port.Workspace) *Handler {
	return &Handler{jobs: jobs, workspace: workspace, templates: template.Must(template.New("pages").Funcs(template.FuncMap{"humanBytes": humanBytes}).Parse(pageTemplates))}
}
func (h *Handler) Routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/jobs", http.StatusSeeOther) })
	mux.HandleFunc("GET /jobs", h.list)
	mux.HandleFunc("GET /jobs/new", h.newForm)
	mux.HandleFunc("POST /jobs", h.create)
	mux.HandleFunc("GET /jobs/{id}", h.detail)
	mux.HandleFunc("GET /jobs/{id}/download", h.download)
	mux.HandleFunc("POST /jobs/{id}/delete", h.delete)
	return mux
}
func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	jobs, err := h.jobs.List(r.Context())
	if err != nil {
		h.serverError(w, err)
		return
	}
	h.render(w, "list", map[string]any{"Jobs": jobs})
}
func (h *Handler) newForm(w http.ResponseWriter, r *http.Request) {
	h.render(w, "new", formData{Suite: "trixie", Arch: "amd64", Mirror: domain.DefaultMirror, Mirrors: domain.MirrorOptions()})
}
func (h *Handler) create(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		h.badRequest(w, err)
		return
	}
	packages, _ := domain.ParsePackages(r.FormValue("packages"))
	req := domain.JobRequest{Suite: strings.TrimSpace(r.FormValue("suite")), Arch: r.FormValue("arch"), Mirror: strings.TrimRight(strings.TrimSpace(r.FormValue("mirror")), "/"), Packages: packages}
	job, err := h.jobs.Create(r.Context(), req)
	if err != nil {
		h.render(w, "new", formData{Suite: req.Suite, Arch: req.Arch, Mirror: req.Mirror, Packages: r.FormValue("packages"), Error: err.Error(), Mirrors: domain.MirrorOptions()})
		return
	}
	http.Redirect(w, r, "/jobs/"+job.ID, http.StatusSeeOther)
}
func (h *Handler) detail(w http.ResponseWriter, r *http.Request) {
	job, err := h.jobs.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		h.notFound(w, err)
		return
	}
	log := readLog(h.workspace.JobDir(job.ID))
	h.render(w, "detail", map[string]any{"Job": job, "Log": log})
}
func (h *Handler) download(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	job, err := h.jobs.Get(r.Context(), id)
	if err != nil || job.Artifact == nil {
		h.notFound(w, err)
		return
	}
	f, err := h.workspace.ArtifactReader(id, job.Artifact.Name)
	if err != nil {
		h.notFound(w, err)
		return
	}
	defer f.Close()
	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", job.Artifact.Name))
	http.ServeContent(w, r, job.Artifact.Name, job.Artifact.CreatedAt, f)
}
func (h *Handler) delete(w http.ResponseWriter, r *http.Request) {
	err := h.jobs.Delete(r.Context(), r.PathValue("id"))
	if errors.Is(err, domain.ErrRunningJob) {
		http.Error(w, "running jobs cannot be deleted", http.StatusConflict)
		return
	}
	if err != nil {
		h.notFound(w, err)
		return
	}
	http.Redirect(w, r, "/jobs", http.StatusSeeOther)
}
func (h *Handler) render(w http.ResponseWriter, name string, data any) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := h.templates.ExecuteTemplate(w, name, data); err != nil {
		h.serverError(w, err)
	}
}
func (h *Handler) badRequest(w http.ResponseWriter, err error) {
	http.Error(w, err.Error(), http.StatusBadRequest)
}
func (h *Handler) notFound(w http.ResponseWriter, err error) {
	if !errors.Is(err, adapter.ErrNotFound) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	http.Error(w, "not found", http.StatusNotFound)
}
func (h *Handler) serverError(w http.ResponseWriter, err error) {
	http.Error(w, "internal server error", http.StatusInternalServerError)
}

type formData struct {
	Suite, Arch, Mirror, Packages, Error string
	Mirrors                              []domain.MirrorOption
}

func readLog(dir string) string {
	f, err := http.Dir(dir).Open("build.log")
	if err != nil {
		return ""
	}
	defer f.Close()
	data, _ := io.ReadAll(io.LimitReader(f, 256*1024))
	return string(data)
}

func humanBytes(size int64) string {
	const mib = 1024 * 1024
	const gib = 1024 * mib
	if size >= gib {
		return fmt.Sprintf("%.1fG", float64(size)/gib)
	}
	if size >= mib {
		return fmt.Sprintf("%.1fM", float64(size)/mib)
	}
	if size >= 1024 {
		return fmt.Sprintf("%.1fK", float64(size)/1024)
	}
	return fmt.Sprintf("%dB", size)
}
