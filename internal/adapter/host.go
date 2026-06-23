package adapter

import (
	"fmt"
	"os/exec"
	"runtime"
)

type HostArchitectureValidator struct{}

func (HostArchitectureValidator) ValidateArchitecture(arch string) error {
	if arch == runtime.GOARCH {
		return nil
	}
	qemu := map[string]string{"amd64": "qemu-x86_64-static", "arm64": "qemu-aarch64-static"}[arch]
	if qemu == "" {
		return fmt.Errorf("unsupported architecture %q", arch)
	}
	if _, err := exec.LookPath(qemu); err != nil {
		return fmt.Errorf("cross-architecture jobs require %s", qemu)
	}
	return nil
}
