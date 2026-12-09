package scripts_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestInstallScriptCreatesExecutableRcLocalWhenMissing(t *testing.T) {
	tempDir := t.TempDir()
	installDir := filepath.Join(tempDir, "data", "ipv6-tunnel")
	rcLocalPath := filepath.Join(tempDir, "etc", "rc.local")
	uploadDir := filepath.Join(tempDir, "upload")
	if err := os.MkdirAll(uploadDir, 0o755); err != nil {
		t.Fatalf("MkdirAll(uploadDir) error: %v", err)
	}
	writeExecutableFile(t, filepath.Join(uploadDir, "ipv6-tunnel-server"), "#!/bin/sh\nexit 0\n")
	writeExecutableFile(t, filepath.Join(uploadDir, "tunnel.sh"), "#!/bin/sh\nexit 0\n")
	writeExecutableFile(t, filepath.Join(uploadDir, "rc-local-fragment.sh"), "# --- ipv6-tunnel ---\n/data/ipv6-tunnel/tunnel.sh boot\n# --- /ipv6-tunnel ---\n")
	command := exec.Command("bash", "scripts/install.sh")
	command.Dir = filepath.Join("..")
	command.Env = append(os.Environ(),
		"IPV6_TUNNEL_INSTALL_DIR="+installDir,
		"IPV6_TUNNEL_RC_LOCAL="+rcLocalPath,
		"IPV6_TUNNEL_TEMP_DIR="+uploadDir,
	)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("install.sh error: %v\n%s", err, string(output))
	}
	rcLocalContent, err := os.ReadFile(rcLocalPath)
	if err != nil {
		t.Fatalf("ReadFile(rcLocalPath) error: %v", err)
	}
	actualContent := string(rcLocalContent)
	if !strings.HasPrefix(actualContent, "#!/bin/sh") {
		t.Fatalf("rc.local missing shebang:\n%s", actualContent)
	}
	if !strings.Contains(actualContent, installDir+"/tunnel.sh boot") {
		t.Fatalf("rc.local missing boot command:\n%s", actualContent)
	}
	if !strings.Contains(actualContent, "\nexit 0\n") {
		t.Fatalf("rc.local missing exit 0:\n%s", actualContent)
	}
	info, err := os.Stat(rcLocalPath)
	if err != nil {
		t.Fatalf("Stat(rcLocalPath) error: %v", err)
	}
	if info.Mode().Perm()&0o111 == 0 {
		t.Fatalf("rc.local is not executable: mode=%o", info.Mode().Perm())
	}
}

func TestInstallScriptRepairsExistingRcLocalFragmentOnlyFile(t *testing.T) {
	tempDir := t.TempDir()
	installDir := filepath.Join(tempDir, "data", "ipv6-tunnel")
	rcLocalPath := filepath.Join(tempDir, "etc", "rc.local")
	uploadDir := filepath.Join(tempDir, "upload")
	if err := os.MkdirAll(uploadDir, 0o755); err != nil {
		t.Fatalf("MkdirAll(uploadDir) error: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(rcLocalPath), 0o755); err != nil {
		t.Fatalf("MkdirAll(rcLocalDir) error: %v", err)
	}
	writeExecutableFile(t, filepath.Join(uploadDir, "ipv6-tunnel-server"), "#!/bin/sh\nexit 0\n")
	writeExecutableFile(t, filepath.Join(uploadDir, "tunnel.sh"), "#!/bin/sh\nexit 0\n")
	writeExecutableFile(t, filepath.Join(uploadDir, "rc-local-fragment.sh"), "# --- ipv6-tunnel ---\n/data/ipv6-tunnel/tunnel.sh boot\n# --- /ipv6-tunnel ---\n")
	if err := os.WriteFile(rcLocalPath, []byte("# --- ipv6-tunnel ---\n/data/ipv6-tunnel/tunnel.sh boot\n# --- /ipv6-tunnel ---\n"), 0o644); err != nil {
		t.Fatalf("WriteFile(rcLocalPath) error: %v", err)
	}
	command := exec.Command("bash", "scripts/install.sh")
	command.Dir = filepath.Join("..")
	command.Env = append(os.Environ(),
		"IPV6_TUNNEL_INSTALL_DIR="+installDir,
		"IPV6_TUNNEL_RC_LOCAL="+rcLocalPath,
		"IPV6_TUNNEL_TEMP_DIR="+uploadDir,
	)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("install.sh error: %v\n%s", err, string(output))
	}
	rcLocalContent, err := os.ReadFile(rcLocalPath)
	if err != nil {
		t.Fatalf("ReadFile(rcLocalPath) error: %v", err)
	}
	actualContent := string(rcLocalContent)
	if !strings.HasPrefix(actualContent, "#!/bin/sh") {
		t.Fatalf("rc.local missing shebang:\n%s", actualContent)
	}
	if strings.Count(actualContent, "# --- ipv6-tunnel ---") != 1 {
		t.Fatalf("rc.local duplicated boot fragment:\n%s", actualContent)
	}
	if !strings.Contains(actualContent, "\nexit 0\n") {
		t.Fatalf("rc.local missing exit 0:\n%s", actualContent)
	}
}

func writeExecutableFile(t *testing.T, path string, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
		t.Fatalf("WriteFile(%s) error: %v", path, err)
	}
}

// installInto runs install.sh against installDir with freshly uploaded files and returns its output.
func installInto(t *testing.T, installDir string) string {
	t.Helper()
	uploadDir := t.TempDir()
	writeExecutableFile(t, filepath.Join(uploadDir, "ipv6-tunnel-server"), "#!/bin/sh\nexit 0\n")
	writeExecutableFile(t, filepath.Join(uploadDir, "tunnel.sh"), "#!/bin/sh\nexit 0\n")
	writeExecutableFile(t, filepath.Join(uploadDir, "rc-local-fragment.sh"), "")
	command := exec.Command("bash", "scripts/install.sh")
	command.Dir = filepath.Join("..")
	command.Env = append(os.Environ(),
		"IPV6_TUNNEL_INSTALL_DIR="+installDir,
		"IPV6_TUNNEL_RC_LOCAL="+filepath.Join(t.TempDir(), "rc.local"),
		"IPV6_TUNNEL_TEMP_DIR="+uploadDir,
	)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("install.sh error: %v\n%s", err, string(output))
	}
	return string(output)
}

func readAuthToken(t *testing.T, installDir string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(installDir, "config.json"))
	if err != nil {
		t.Fatalf("ReadFile(config.json) error: %v", err)
	}
	var document struct {
		Server struct {
			AuthToken string `json:"auth_token"`
		} `json:"server"`
	}
	if err := json.Unmarshal(raw, &document); err != nil {
		t.Fatalf("config.json is not valid JSON: %v\n%s", err, raw)
	}
	return document.Server.AuthToken
}

func TestInstallScriptGeneratesRandomAuthTokenOnFirstInstall(t *testing.T) {
	firstDir := filepath.Join(t.TempDir(), "ipv6-tunnel")
	secondDir := filepath.Join(t.TempDir(), "ipv6-tunnel")
	output := installInto(t, firstDir)
	installInto(t, secondDir)
	firstToken := readAuthToken(t, firstDir)
	if len(firstToken) < 32 {
		t.Fatalf("auth token = %q, want at least 32 characters", firstToken)
	}
	if secondToken := readAuthToken(t, secondDir); secondToken == firstToken {
		t.Fatalf("two installs produced the same token %q", firstToken)
	}
	if !strings.Contains(output, firstToken) {
		t.Fatalf("install output does not show the token:\n%s", output)
	}
}

func TestInstallScriptKeepsTokenOfExistingConfig(t *testing.T) {
	installDir := filepath.Join(t.TempDir(), "ipv6-tunnel")
	installInto(t, installDir)
	token := readAuthToken(t, installDir)
	output := installInto(t, installDir)
	if got := readAuthToken(t, installDir); got != token {
		t.Fatalf("re-install changed token from %q to %q", token, got)
	}
	if strings.Contains(output, token) {
		t.Fatalf("re-install printed the existing token:\n%s", output)
	}
}
