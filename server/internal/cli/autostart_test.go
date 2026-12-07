package cli

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"baton/server/pkg/agent"
)

func TestDaemonAutostartDarwinLifecycleAndOwnershipRefusal(t *testing.T) {
	userHome := t.TempDir()
	t.Setenv("HOME", userHome)
	cfgPath := testHome(t)
	batonHome := filepath.Dir(cfgPath)
	t.Setenv("PATH", "/opt/homebrew/bin:/usr/local/bin:/tmp/a&b")

	writeTestConfig(t, cfgPath, Config{
		ServerURL:   "https://baton.example.test",
		Token:       testToken,
		WorkspaceID: workspaceID,
	})

	fakeExe := filepath.Join(t.TempDir(), "baton")
	if err := os.WriteFile(fakeExe, []byte("#!/bin/sh\n"), 0700); err != nil {
		t.Fatal(err)
	}
	deps := Deps{
		goos:       "darwin",
		Executable: func() (string, error) { return fakeExe, nil },
	}

	// Initially disabled.
	statusJSONOut, _, err := runSplitCLI(t.Context(), deps, "", "daemon", "autostart", "status", "--output", "json")
	if err != nil {
		t.Fatalf("autostart status json: %v", err)
	}
	var st autostartStatusJSON
	if err := json.Unmarshal([]byte(statusJSONOut), &st); err != nil {
		t.Fatal(err)
	}
	if st.Status != "disabled" || st.Platform != "darwin" || !strings.Contains(st.ServiceFile, filepath.Join(userHome, "Library", "LaunchAgents", "dev.baton.daemon.")) {
		t.Fatalf("unexpected initial darwin autostart status: %+v", st)
	}

	// Disable when already disabled is a clean no-op.
	disOut, _, err := runSplitCLI(t.Context(), deps, "", "daemon", "autostart", "disable")
	if err != nil || strings.TrimSpace(disOut) != "Autostart is already disabled" {
		t.Fatalf("disable when absent = %q, %v", disOut, err)
	}

	// Enable with custom flags and XML-escaped values.
	engine := agent.Engines()[0]
	enableOut, _, err := runSplitCLI(
		t.Context(),
		deps,
		"",
		"daemon", "autostart", "enable",
		"--machine-name=mac<dev>&box",
		"--max-concurrency=4",
		"--clis="+engine.Kind,
	)
	if err != nil || !strings.Contains(enableOut, "Enabled autostart (") {
		t.Fatalf("autostart enable = %q, %v", enableOut, err)
	}

	plistBytes, err := os.ReadFile(st.ServiceFile)
	if err != nil {
		t.Fatalf("read plist: %v", err)
	}
	plistText := string(plistBytes)
	for _, want := range []string{
		"<!-- Managed by baton daemon autostart -->",
		"<key>Label</key>",
		"<key>ProgramArguments</key>",
		"<key>RunAtLoad</key>",
		"<key>KeepAlive</key>",
		"<key>BATON_HOME</key>",
		xmlEscapeString(batonHome),
		xmlEscapeString("/opt/homebrew/bin:/usr/local/bin:/tmp/a&b"),
		xmlEscapeString("mac<dev>&box"),
		"<key>StandardOutPath</key>",
		"<key>StandardErrorPath</key>",
	} {
		if !strings.Contains(plistText, want) {
			t.Errorf("plist missing %q:\n%s", want, plistText)
		}
	}

	// Validate well-formed XML.
	decoder := xml.NewDecoder(bytes.NewReader(plistBytes))
	for {
		_, xmlErr := decoder.Token()
		if xmlErr == io.EOF {
			break
		}
		if xmlErr != nil {
			t.Fatalf("plist is not valid XML: %v\n%s", xmlErr, plistText)
		}
	}

	// Status reports enabled in table and json.
	tableOut, _, err := runSplitCLI(t.Context(), deps, "", "daemon", "autostart", "status")
	if err != nil || !strings.Contains(tableOut, "enabled") || !strings.Contains(tableOut, "darwin") {
		t.Fatalf("autostart status table = %q, %v", tableOut, err)
	}

	// Disable removes plist.
	disOut, _, err = runSplitCLI(t.Context(), deps, "", "daemon", "autostart", "disable")
	if err != nil || !strings.Contains(disOut, "Disabled autostart (") {
		t.Fatalf("autostart disable = %q, %v", disOut, err)
	}
	if _, err := os.Stat(st.ServiceFile); !os.IsNotExist(err) {
		t.Fatalf("plist still present after disable: %v", err)
	}

	// Refuses to overwrite or delete an unmanaged plist at target path.
	unmanagedContent := "<?xml version=\"1.0\"?><plist><dict><key>Custom</key><true/></dict></plist>\n"
	if err := os.WriteFile(st.ServiceFile, []byte(unmanagedContent), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := runCLI(t.Context(), deps, "", "daemon", "autostart", "enable"); err == nil || !strings.Contains(err.Error(), st.ServiceFile) {
		t.Fatalf("expected enable refusal naming %s, got %v", st.ServiceFile, err)
	}
	if _, err := runCLI(t.Context(), deps, "", "daemon", "autostart", "disable"); err == nil || !strings.Contains(err.Error(), st.ServiceFile) {
		t.Fatalf("expected disable refusal naming %s, got %v", st.ServiceFile, err)
	}
	preserved, err := os.ReadFile(st.ServiceFile)
	if err != nil || string(preserved) != unmanagedContent {
		t.Fatal("unmanaged plist was altered")
	}
}

func TestDaemonAutostartLinuxLifecycleAndDefaultHome(t *testing.T) {
	userHome := t.TempDir()
	t.Setenv("HOME", userHome)
	t.Setenv("BATON_HOME", "")
	t.Setenv("BATON_TOKEN", "")
	t.Setenv("PATH", "/usr/local/bin:/usr/bin:/bin")

	defaultCfgPath := filepath.Join(userHome, ".baton", "config.json")
	if err := os.MkdirAll(filepath.Dir(defaultCfgPath), 0700); err != nil {
		t.Fatal(err)
	}
	writeTestConfig(t, defaultCfgPath, Config{
		ServerURL:   "https://baton.example.test",
		Token:       testToken,
		WorkspaceID: workspaceID,
	})

	fakeExe := filepath.Join(t.TempDir(), "baton")
	if err := os.WriteFile(fakeExe, []byte("#!/bin/sh\n"), 0700); err != nil {
		t.Fatal(err)
	}
	deps := Deps{
		goos:       "linux",
		Executable: func() (string, error) { return fakeExe, nil },
	}

	enableOut, _, err := runSplitCLI(t.Context(), deps, "", "daemon", "autostart", "enable", "--machine-name=linux-runner")
	if err != nil {
		t.Fatalf("linux autostart enable: %v", err)
	}
	for _, want := range []string{"Enabled autostart (", "systemctl --user daemon-reload", "loginctl enable-linger $USER"} {
		if !strings.Contains(enableOut, want) {
			t.Errorf("linux enable output = %q, missing %q", enableOut, want)
		}
	}

	unitPath := filepath.Join(userHome, ".config", "systemd", "user", "baton-daemon.service")
	wantsPath := filepath.Join(userHome, ".config", "systemd", "user", "default.target.wants", "baton-daemon.service")

	unitBytes, err := os.ReadFile(unitPath)
	if err != nil {
		t.Fatalf("read systemd unit: %v", err)
	}
	unitText := string(unitBytes)
	for _, want := range []string{
		"# Managed by baton daemon autostart",
		"[Unit]",
		"Description=Baton Execution Daemon",
		"[Service]",
		"ExecStart=",
		`Environment="PATH=/usr/local/bin:/usr/bin:/bin"`,
		"Restart=on-failure",
		"RestartSec=5",
		"[Install]",
		"WantedBy=default.target",
	} {
		if !strings.Contains(unitText, want) {
			t.Errorf("systemd unit missing %q:\n%s", want, unitText)
		}
	}
	if strings.Contains(unitText, "BATON_HOME=") {
		t.Errorf("empty BATON_HOME should not emit BATON_HOME env line:\n%s", unitText)
	}

	linkTarget, err := os.Readlink(wantsPath)
	if err != nil || linkTarget != unitPath {
		t.Fatalf("wants symlink = %q (%v), want %q", linkTarget, err, unitPath)
	}

	statusJSONOut, _, err := runSplitCLI(t.Context(), deps, "", "daemon", "autostart", "status", "--output", "json")
	if err != nil {
		t.Fatal(err)
	}
	var st autostartStatusJSON
	if err := json.Unmarshal([]byte(statusJSONOut), &st); err != nil || st.Status != "enabled" || st.Platform != "linux" || st.ServiceFile != unitPath {
		t.Fatalf("linux status json = %q, %+v, %v", statusJSONOut, st, err)
	}

	// Disable removes both unit and wants symlink.
	if _, err := runCLI(t.Context(), deps, "", "daemon", "autostart", "disable"); err != nil {
		t.Fatalf("linux autostart disable: %v", err)
	}
	if _, err := os.Lstat(unitPath); !os.IsNotExist(err) {
		t.Fatalf("unit file still exists: %v", err)
	}
	if _, err := os.Lstat(wantsPath); !os.IsNotExist(err) {
		t.Fatalf("wants symlink still exists: %v", err)
	}

	// Unmanaged unit file is refused.
	if err := os.WriteFile(unitPath, []byte("[Unit]\nDescription=User custom unit\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := runCLI(t.Context(), deps, "", "daemon", "autostart", "enable"); err == nil || !strings.Contains(err.Error(), unitPath) {
		t.Fatalf("expected unmanaged unit refusal naming %s, got %v", unitPath, err)
	}
}

func TestDaemonAutostartPinsConcurrencyAtInstall(t *testing.T) {
	userHome := t.TempDir()
	t.Setenv("HOME", userHome)
	t.Setenv("BATON_HOME", "")
	t.Setenv("BATON_TOKEN", "")
	t.Setenv("PATH", "/usr/local/bin:/usr/bin:/bin")
	defaultCfgPath := filepath.Join(userHome, ".baton", "config.json")
	if err := os.MkdirAll(filepath.Dir(defaultCfgPath), 0700); err != nil {
		t.Fatal(err)
	}
	writeTestConfig(t, defaultCfgPath, Config{ServerURL: "https://baton.example.test", Token: testToken, WorkspaceID: workspaceID})
	fakeExe := filepath.Join(t.TempDir(), "baton")
	if err := os.WriteFile(fakeExe, []byte("#!/bin/sh\n"), 0700); err != nil {
		t.Fatal(err)
	}
	deps := Deps{goos: "linux", Executable: func() (string, error) { return fakeExe, nil }}
	unitPath := filepath.Join(userHome, ".config", "systemd", "user", "baton-daemon.service")

	// The service file carries the value it was installed with, so a later change of the default never reaches it.
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"--max-concurrency=2"}, `"--max-concurrency" "2"`},
		{nil, `"--max-concurrency" "6"`},
	} {
		args := append([]string{"daemon", "autostart", "enable"}, tc.args...)
		if _, _, err := runSplitCLI(t.Context(), deps, "", args...); err != nil {
			t.Fatalf("autostart enable %v: %v", tc.args, err)
		}
		unit, err := os.ReadFile(unitPath)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(unit), tc.want) {
			t.Errorf("unit for %v missing %s:\n%s", tc.args, tc.want, unit)
		}
	}
}
