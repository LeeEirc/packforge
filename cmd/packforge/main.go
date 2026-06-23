package main

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"

	"packforge/internal/adapter"
	"packforge/internal/service"
	"packforge/internal/web"
)

func main() {
	dataDir := env("PACKFORGE_DATA_DIR", "./data")
	listen := env("PACKFORGE_LISTEN", "0.0.0.0:8005")
	if err := checkHost(); err != nil {
		log.Fatal(err)
	}
	repo, err := adapter.NewFileRepository(filepath.Clean(dataDir))
	if err != nil {
		log.Fatal(err)
	}
	queue := adapter.NewMemoryQueue(1024)
	jobs := service.NewJobService(repo, queue, adapter.HostArchitectureValidator{})
	builder := adapter.NewNspawnBuilder(repo, adapter.OSCommandExecutor{}).WithResourceLimits(env("PACKFORGE_MEMORY_MAX", "2G"), env("PACKFORGE_CPU_QUOTA", "100%"))
	worker := service.NewWorkerService(repo, queue, builder)
	if err := jobs.RequeueRecovered(context.Background()); err != nil {
		log.Fatal(err)
	}
	ctx := context.Background()
	go func() {
		if err := worker.Run(ctx); err != nil && err != context.Canceled {
			log.Printf("worker stopped: %v", err)
		}
	}()
	server := &http.Server{Addr: listen, Handler: web.NewHandler(jobs, repo).Routes(), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 60 * time.Second}
	log.Printf("PackForge listening on http://%s", listen)
	log.Fatal(server.ListenAndServe())
}
func env(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}
func checkHost() error {
	if os.Getenv("PACKFORGE_SKIP_PREREQ_CHECK") == "1" {
		return nil
	}
	if runtime.GOOS != "linux" {
		return fmt.Errorf("PackForge must run on a Linux Debian systemd host (set PACKFORGE_SKIP_PREREQ_CHECK=1 only for development)")
	}
	if os.Geteuid() != 0 {
		return fmt.Errorf("PackForge must run as root")
	}
	for _, binary := range []string{"systemd-nspawn", "debootstrap", "apt-get", "dpkg-deb", "tar"} {
		if _, err := exec.LookPath(binary); err != nil {
			return fmt.Errorf("required command %s is missing", binary)
		}
	}
	return nil
}
