package agent

import (
	"path/filepath"
	"slices"
	"strings"
)

type MountSpec struct {
	HostPath      string
	ContainerPath string
	ReadOnly      bool
}

type ContainerSpec struct {
	DockerBinary     string // defaults to "docker"
	Image            string // e.g. "ubuntu:24.04"
	HostWorkDir      string
	ContainerWorkDir string // e.g. "/workspace"
	Mounts           []MountSpec
	Network          string // optional, e.g. "bridge"
}

// ForRun prepares a copy of ContainerSpec with workdir, session dir, skill paths,
// and adapter-created sidecar mounts, returning the container-visible working directory.
func (c *ContainerSpec) ForRun(workDir, sessionDir string, skillPaths []string, extra ...MountSpec) (*ContainerSpec, string) {
	if c == nil {
		return nil, workDir
	}
	out := *c
	out.Mounts = slices.Clone(c.Mounts)
	if out.HostWorkDir == "" {
		out.HostWorkDir = workDir
	}
	if out.ContainerWorkDir == "" {
		out.ContainerWorkDir = out.HostWorkDir
	}
	effectiveWorkDir := workDir
	if out.HostWorkDir != "" && out.ContainerWorkDir != "" && out.HostWorkDir != out.ContainerWorkDir && workDir != "" {
		if rel, err := filepath.Rel(out.HostWorkDir, workDir); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			if rel == "." {
				effectiveWorkDir = out.ContainerWorkDir
			} else {
				effectiveWorkDir = filepath.Join(out.ContainerWorkDir, rel)
			}
		}
	}

	addMount := func(m MountSpec) {
		if m.HostPath == "" || m.ContainerPath == "" {
			return
		}
		if m.HostPath == out.HostWorkDir && m.ContainerPath == out.ContainerWorkDir {
			return
		}
		for _, existing := range out.Mounts {
			if existing.HostPath == m.HostPath && existing.ContainerPath == m.ContainerPath {
				return
			}
		}
		out.Mounts = append(out.Mounts, m)
	}

	isCoveredBy := func(parent, target string) bool {
		if parent == "" || target == "" {
			return false
		}
		rel, err := filepath.Rel(parent, target)
		return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
	}

	isAlreadyMounted := func(hostPath string) bool {
		if out.HostWorkDir != "" && out.HostWorkDir == out.ContainerWorkDir && isCoveredBy(out.HostWorkDir, hostPath) {
			return true
		}
		for _, existing := range out.Mounts {
			if existing.HostPath == existing.ContainerPath && isCoveredBy(existing.HostPath, hostPath) {
				return true
			}
		}
		return false
	}

	if sessionDir != "" && !isAlreadyMounted(sessionDir) {
		addMount(MountSpec{HostPath: sessionDir, ContainerPath: sessionDir, ReadOnly: false})
	}
	for _, sp := range skillPaths {
		if sp == "" || isAlreadyMounted(sp) {
			continue
		}
		mountTarget := sp
		if filepath.Base(sp) == "SKILL.md" {
			mountTarget = filepath.Dir(sp)
		}
		addMount(MountSpec{HostPath: mountTarget, ContainerPath: mountTarget, ReadOnly: true})
	}
	for _, m := range extra {
		addMount(m)
	}
	return &out, effectiveWorkDir
}
