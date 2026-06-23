package adapter

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"packforge/internal/domain"
	"packforge/internal/port"
)

type CommandExecutor interface {
	Run(context.Context, io.Writer, string, ...string) error
}
type OSCommandExecutor struct{}

func (OSCommandExecutor) Run(ctx context.Context, output io.Writer, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdout, cmd.Stderr = output, output
	return cmd.Run()
}

type NspawnBuilder struct {
	workspace port.Workspace
	executor  CommandExecutor
	now       func() time.Time
	memoryMax string
	cpuQuota  string
}

func NewNspawnBuilder(workspace port.Workspace, executor CommandExecutor) *NspawnBuilder {
	return &NspawnBuilder{workspace: workspace, executor: executor, now: time.Now, memoryMax: "2G", cpuQuota: "100%"}
}

// WithResourceLimits configures the transient systemd unit limits used for every
// nspawn build. Disk space is bounded by the configured data filesystem/quota.
func (b *NspawnBuilder) WithResourceLimits(memoryMax, cpuQuota string) *NspawnBuilder {
	if memoryMax != "" {
		b.memoryMax = memoryMax
	}
	if cpuQuota != "" {
		b.cpuQuota = cpuQuota
	}
	return b
}

func (b *NspawnBuilder) Build(ctx context.Context, job domain.Job) (domain.Artifact, error) {
	log, err := b.workspace.LogWriter(job.ID)
	if err != nil {
		return domain.Artifact{}, err
	}
	defer log.Close()
	work := filepath.Join(b.workspace.JobDir(job.ID), "work")
	rootfs, debs := filepath.Join(work, "rootfs"), filepath.Join(work, "debs")
	if err := os.RemoveAll(work); err != nil {
		return domain.Artifact{}, err
	}
	if err := os.MkdirAll(debs, 0750); err != nil {
		return domain.Artifact{}, err
	}
	rootfsCleaned := false
	cleanupRootfs := func() error {
		if rootfsCleaned {
			return nil
		}
		rootfsCleaned = true
		return os.RemoveAll(rootfs)
	}
	defer cleanupRootfs()
	fmt.Fprintf(log, "Preparing %s/%s rootfs\n", job.Request.Suite, job.Request.Arch)
	args := []string{"--variant=minbase", "--arch=" + job.Request.Arch, job.Request.Suite, rootfs, archiveURL(job.Request.Mirror, "debian")}
	if job.Request.Arch != runtime.GOARCH {
		args = append([]string{"--foreign"}, args...)
	}
	if err := b.executor.Run(ctx, log, "debootstrap", args...); err != nil {
		return domain.Artifact{}, fmt.Errorf("debootstrap: %w", err)
	}
	if err := b.writeContainerFiles(rootfs, job); err != nil {
		return domain.Artifact{}, err
	}
	script := `
if [ -x /debootstrap/debootstrap ]; then /debootstrap/debootstrap --second-stage; fi
apt-get update
export DEBIAN_FRONTEND=noninteractive
# The debootstrap rootfs is only an isolated APT runtime. Do not treat its
# installed base packages as dependencies already available on the target.
# Resolve against an empty dpkg status file so the bundle contains the complete
# mandatory dependency closure for the requested packages.
EMPTY_STATUS=/var/lib/packforge-empty-status/status
mkdir -p "$(dirname "$EMPTY_STATUS")"
: > "$EMPTY_STATUS"
apt_empty() { apt-get -o Dir::State::status="$EMPTY_STATUS" "$@"; }
# Resolve user-entered package names with APT itself. In particular, APT may
# select a provider for a virtual package; no package aliases are hard-coded.
: > /output/install-packages.txt
for requested in "$@"; do
  simulation=$(apt_empty -s --no-install-recommends install "$requested" 2>&1)
  selected=$(printf "%s\n" "$simulation" | grep "^Note, selecting " | head -n1 | cut -d"'" -f2)
  if [ -z "$selected" ]; then selected=${requested%%=*}; fi
  case "$requested" in *=*) selected="$selected=${requested#*=}";; esac
  printf "%s\n" "$selected" >> /output/install-packages.txt
done
sort -u -o /output/install-packages.txt /output/install-packages.txt
# Download only requested packages and their mandatory dependencies. Recommends
# are intentionally excluded to keep offline bundles small and fast to build.
apt_empty -y --no-install-recommends --download-only install "$@"
cp /var/cache/apt/archives/*.deb /output/
`
	pkgArgs := make([]string, 0, len(job.Request.Packages))
	for _, p := range job.Request.Packages {
		pkgArgs = append(pkgArgs, p.String())
	}
	nspawnArgs := []string{"-D", rootfs, "--register=no", "--as-pid2", "--bind=" + debs + ":/output", "/bin/sh", "-ec", script, "--"}
	if b.memoryMax != "" {
		nspawnArgs = append(nspawnArgs[:5], append([]string{"--property=MemoryMax=" + b.memoryMax}, nspawnArgs[5:]...)...)
	}
	if b.cpuQuota != "" {
		nspawnArgs = append(nspawnArgs[:5], append([]string{"--property=CPUQuota=" + b.cpuQuota}, nspawnArgs[5:]...)...)
	}
	if job.Request.Arch != runtime.GOARCH {
		qemu := map[string]string{"amd64": "/usr/bin/qemu-x86_64-static", "arm64": "/usr/bin/qemu-aarch64-static"}[job.Request.Arch]
		nspawnArgs = append(nspawnArgs[:5], append([]string{"--bind-ro=" + qemu + ":" + qemu}, nspawnArgs[5:]...)...)
	}
	nspawnArgs = append(nspawnArgs, pkgArgs...)
	fmt.Fprintln(log, "Resolving and downloading packages in systemd-nspawn")
	runErr := b.executor.Run(ctx, log, "systemd-nspawn", nspawnArgs...)
	if cleanupErr := cleanupRootfs(); cleanupErr != nil {
		return domain.Artifact{}, fmt.Errorf("remove build rootfs: %w", cleanupErr)
	}
	if runErr != nil {
		return domain.Artifact{}, fmt.Errorf("package download: %w", runErr)
	}
	downloaded, err := debNames(debs)
	if err != nil {
		return domain.Artifact{}, err
	}
	manifest := manifest{Suite: job.Request.Suite, Architecture: job.Request.Arch, Mirror: job.Request.Mirror, Requested: job.Request.Packages, Downloaded: downloaded, CreatedAt: b.now()}
	packagesIndex, err := buildPackagesIndex(debs, downloaded)
	if err != nil {
		return domain.Artifact{}, err
	}
	installPackages, err := readPackageList(filepath.Join(debs, "install-packages.txt"))
	if err != nil {
		return domain.Artifact{}, err
	}
	artifactBase := artifactBase(job)
	artifactName := artifactBase + ".tar.gz"
	artifactPath := b.workspace.ArtifactPath(job.ID, artifactName)
	if err := b.createArchive(artifactPath, artifactBase, debs, manifest, packagesIndex, installPackages); err != nil {
		return domain.Artifact{}, err
	}
	info, err := os.Stat(artifactPath)
	if err != nil {
		return domain.Artifact{}, err
	}
	return domain.Artifact{Name: artifactName, CreatedAt: b.now(), Size: info.Size()}, nil
}

func artifactBase(job domain.Job) string {
	return fmt.Sprintf("%s-debian-%s-%s", job.CreatedAt.Format("060102150405"), job.Request.Suite, job.Request.Arch)
}

func archiveURL(mirror, suffix string) string { return strings.TrimRight(mirror, "/") + "/" + suffix }
func (b *NspawnBuilder) writeContainerFiles(rootfs string, job domain.Job) error {
	if err := b.writeDebianSources(rootfs, job.Request.Suite, job.Request.Mirror); err != nil {
		return err
	}
	return writeServicePolicy(rootfs)
}
func (b *NspawnBuilder) writeDebianSources(rootfs, suite, mirror string) error {
	sources := fmt.Sprintf("deb %s %s main\ndeb %s %s-updates main\ndeb %s %s-security main\n", archiveURL(mirror, "debian"), suite, archiveURL(mirror, "debian"), suite, archiveURL(mirror, "debian-security"), suite)
	if err := os.MkdirAll(filepath.Join(rootfs, "etc", "apt", "sources.list.d"), 0755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(rootfs, "etc", "apt", "sources.list"), []byte(sources), 0644); err != nil {
		return err
	}
	return nil
}
func writeServicePolicy(rootfs string) error {
	policy := "#!/bin/sh\nexit 101\n"
	return os.WriteFile(filepath.Join(rootfs, "usr", "sbin", "policy-rc.d"), []byte(policy), 0755)
}

type manifest struct {
	Suite        string               `json:"suite"`
	Architecture string               `json:"architecture"`
	Mirror       string               `json:"mirror"`
	Requested    []domain.PackageSpec `json:"requested"`
	Downloaded   []string             `json:"downloaded"`
	CreatedAt    time.Time            `json:"created_at"`
}

func debNames(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".deb") {
			names = append(names, entry.Name())
		}
	}
	if len(names) == 0 {
		return nil, fmt.Errorf("APT did not produce any .deb files")
	}
	return names, nil
}

func buildPackagesIndex(debs string, names []string) ([]byte, error) {
	var index strings.Builder
	for _, name := range names {
		path := filepath.Join(debs, name)
		control, err := exec.Command("dpkg-deb", "-f", path).Output()
		if err != nil {
			return nil, fmt.Errorf("read package metadata for %s: %w", name, err)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		digest := sha256.Sum256(data)
		index.WriteString(strings.TrimSpace(string(control)))
		fmt.Fprintf(&index, "\nFilename: debs/%s\nSize: %d\nSHA256: %x\n\n", name, len(data), digest)
	}
	return []byte(index.String()), nil
}

func readPackageList(path string) ([]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read APT-resolved package list: %w", err)
	}
	var packages []string
	for _, line := range strings.Split(string(data), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			packages = append(packages, line)
		}
	}
	if len(packages) == 0 {
		return nil, fmt.Errorf("APT resolved no requested packages")
	}
	return packages, nil
}

func (b *NspawnBuilder) createArchive(path, artifactBase, debs string, m manifest, packagesIndex []byte, installPackages []string) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	gz := gzip.NewWriter(f)
	defer gz.Close()
	tw := tar.NewWriter(gz)
	defer tw.Close()
	top := artifactBase
	manifestData, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	if err := addBytes(tw, top+"/manifest.json", manifestData, 0644); err != nil {
		return err
	}
	if err := addBytes(tw, top+"/Packages", packagesIndex, 0644); err != nil {
		return err
	}
	var compressedIndex bytes.Buffer
	indexGzip := gzip.NewWriter(&compressedIndex)
	if _, err := indexGzip.Write(packagesIndex); err != nil {
		return err
	}
	if err := indexGzip.Close(); err != nil {
		return err
	}
	if err := addBytes(tw, top+"/Packages.gz", compressedIndex.Bytes(), 0644); err != nil {
		return err
	}
	if err := addBytes(tw, top+"/install-packages.txt", []byte(strings.Join(installPackages, "\n")+"\n"), 0644); err != nil {
		return err
	}
	if err := addBytes(tw, top+"/install_debs.sh", []byte(installScript), 0755); err != nil {
		return err
	}
	entries, err := os.ReadDir(debs)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".deb") {
			continue
		}
		if err := addFile(tw, top+"/debs/"+entry.Name(), filepath.Join(debs, entry.Name())); err != nil {
			return err
		}
	}
	return nil
}

func addBytes(tw *tar.Writer, name string, data []byte, mode int64) error {
	if err := tw.WriteHeader(&tar.Header{Name: name, Mode: mode, Size: int64(len(data)), ModTime: time.Now()}); err != nil {
		return err
	}
	_, err := tw.Write(data)
	return err
}
func addFile(tw *tar.Writer, name, path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0644, Size: info.Size(), ModTime: info.ModTime()}); err != nil {
		return err
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = io.Copy(tw, f)
	return err
}

const installScript = `#!/bin/sh
set -eu
BASE=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
test "$(id -u)" -eq 0 || { echo "must run as root" >&2; exit 1; }
test -r "$BASE/manifest.json" || { echo "manifest.json is missing" >&2; exit 1; }
test -r "$BASE/Packages.gz" || { echo "local APT index is missing" >&2; exit 1; }
test -r "$BASE/install-packages.txt" || { echo "install package list is missing" >&2; exit 1; }

# Keep all APT configuration, package lists, cache and locks in a temporary root.
# /etc/apt and the host's APT state are neither read nor written by this script.
APT_ROOT=$(mktemp -d "${TMPDIR:-/tmp}/packforge-apt.XXXXXX")
cleanup() {
  rc=$?
  trap - EXIT HUP INT TERM
  rm -rf "$APT_ROOT"
  exit "$rc"
}
trap cleanup EXIT
trap 'exit 129' HUP
trap 'exit 130' INT
trap 'exit 143' TERM

suite=$(sed -n 's/.*"suite": "\([^"]*\)".*/\1/p' "$BASE/manifest.json" | head -n1)
arch=$(sed -n 's/.*"architecture": "\([^"]*\)".*/\1/p' "$BASE/manifest.json" | head -n1)
. /etc/os-release
test "${ID:-}" = "debian" || { echo "requires Debian; found ${ID:-unknown}" >&2; exit 1; }
test "${VERSION_CODENAME:-}" = "$suite" || { echo "requires Debian $suite" >&2; exit 1; }
test "$(dpkg --print-architecture)" = "$arch" || { echo "requires architecture $arch" >&2; exit 1; }
mkdir -p "$APT_ROOT/etc/apt/preferences.d" "$APT_ROOT/state/lists/partial" "$APT_ROOT/cache/archives/partial"
chmod 755 "$APT_ROOT" "$APT_ROOT/etc" "$APT_ROOT/etc/apt" "$APT_ROOT/state" "$APT_ROOT/state/lists" "$APT_ROOT/state/lists/partial" "$APT_ROOT/cache" "$APT_ROOT/cache/archives" "$APT_ROOT/cache/archives/partial"
printf 'deb [trusted=yes] file:%s ./\n' "$BASE" > "$APT_ROOT/etc/apt/sources.list"
apt_local() {
  apt-get \
    -o "Dir::Etc=$APT_ROOT/etc/apt" \
    -o Dir::Etc::main=apt.conf \
    -o Dir::Etc::parts=- \
    -o Dir::Etc::sourcelist=sources.list \
    -o Dir::Etc::sourceparts=- \
    -o "Dir::State=$APT_ROOT/state" \
    -o Dir::State::status=/var/lib/dpkg/status \
    -o "Dir::Cache=$APT_ROOT/cache" \
    -o "Dir::Cache::archives=$APT_ROOT/cache/archives" \
    -o APT::Sandbox::User=root \
    -o Acquire::Languages=none \
    -o Acquire::PDiffs=false \
    "$@"
}
apt_local update
set --
while IFS= read -r package; do test -z "$package" || set -- "$@" "$package"; done < "$BASE/install-packages.txt"
test "$#" -gt 0 || { echo "no installable packages found" >&2; exit 1; }
# The source above is the archive itself, and download is disabled. Only root
# packages are explicit; APT resolves their dependency graph from this bundle.
apt_local -y --allow-downgrades --no-download \
  -o APT::Get::Download=false \
  -o Acquire::Retries=0 \
  install "$@"
`
