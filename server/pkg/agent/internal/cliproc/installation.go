package cliproc

import (
	"context"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

type installation struct{ id, containers string }
type installationKey struct{}

func launchInstallation(ctx context.Context) installation {
	if ctx == nil {
		return installation{}
	}
	i, _ := ctx.Value(installationKey{}).(installation)
	return i
}
func configureLaunch(ctx context.Context, cmd *exec.Cmd) *processOwner {
	if id := launchInstallation(ctx).id; id != "" {
		cmd.Env = append(cmd.Environ(), "_CLIPROC_INSTALLATION="+id)
	}
	return configureProcess(cmd)
}

// RecoverInstallation runs once under the daemon data-directory lock, before any launches.
func RecoverInstallation(ctx context.Context, id, dataDir, docker string) (context.Context, error) {
	i := installation{id, filepath.Join(dataDir, "cli-containers")}
	if err := os.MkdirAll(i.containers, 0700); err != nil {
		return ctx, err
	}
	recoverProcesses(id)
	records, err := os.ReadDir(i.containers)
	if err != nil {
		return ctx, err
	}
	for _, r := range records {
		if r.IsDir() && strings.HasPrefix(r.Name(), "baton-docker-") {
			cleanupContainerRun(docker, filepath.Join(i.containers, r.Name(), "env"))
		}
	}
	return context.WithValue(ctx, installationKey{}, i), nil
}

func logLegacy(count int) {
	slog.Info("CLI leftovers with unknown installation left running", "processes", count)
}
