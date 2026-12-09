package main

import (
	"os"
	"path/filepath"
	"testing"
)

// The daemon has no shutdown path that removes its socket, so a restart must cope with the stale file.
func TestListenUnixSocketReplacesStaleSocketFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "daemon.sock")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatalf("WriteFile() error: %v", err)
	}
	listener, err := listenUnixSocket(path)
	if err != nil {
		t.Fatalf("listenUnixSocket() with stale file error: %v", err)
	}
	defer listener.Close()
	info, err := os.Stat(path)
	if err != nil || info.Mode()&os.ModeSocket == 0 || info.Mode().Perm() != 0600 {
		t.Fatalf("socket = %v, %v, want a 0600 unix socket", info, err)
	}
}
