package control

import (
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/eagle23/unifi-tunnel-4to6/internal/config"
	"github.com/eagle23/unifi-tunnel-4to6/internal/ra"
	"github.com/eagle23/unifi-tunnel-4to6/internal/tunnel"
)

type fakeBackend struct {
	reconcileCalls []ReconcileInput
	repairCalls    []RepairInput
	observation    Observation
	probeResult    ProbeResult
	reconcileErr   error
	reconcileErrs  []error
	observeErr     error
	probeErr       error
	repairErr      error
	// resolvedMTU, when set, stands in for the MTU the real backend resolves from the WAN interface.
	resolvedMTU int
}

func (f *fakeBackend) Reconcile(input ReconcileInput) error {
	f.reconcileCalls = append(f.reconcileCalls, input)
	if f.resolvedMTU > 0 && input.Config.Tunnel.MTU == 0 {
		input.Config.Tunnel.MTU = f.resolvedMTU
	}
	callIndex := len(f.reconcileCalls) - 1
	if callIndex < len(f.reconcileErrs) {
		return f.reconcileErrs[callIndex]
	}
	return f.reconcileErr
}

func (f *fakeBackend) Observe(input ObserveInput) (*Observation, error) {
	observation := f.observation
	return &observation, f.observeErr
}

func (f *fakeBackend) Probe(target string) (ProbeResult, error) {
	return f.probeResult, f.probeErr
}

func (f *fakeBackend) Repair(input RepairInput) error {
	f.repairCalls = append(f.repairCalls, input)
	if f.repairErr == nil {
		f.observation.MissingIPv6Addresses = nil
		f.observation.MissingFirewallJumps = nil
	}
	return f.repairErr
}

func TestServiceStartWithBlankConfigKeepsDataplaneDown(t *testing.T) {
	dir := t.TempDir()
	configPath := dir + "/config.json"
	statePath := dir + "/state.json"
	backend := &fakeBackend{observation: Observation{TunnelUp: false}}
	service, err := NewService(ServiceParams{
		ConfigPath: configPath,
		StatePath:  statePath,
		Backend:    backend,
	})
	if err != nil {
		t.Fatalf("NewService() error: %v", err)
	}
	defer service.Stop()
	if err := service.Start(); err != nil {
		t.Fatalf("Start() error: %v", err)
	}
	status, err := service.Status()
	if err != nil {
		t.Fatalf("Status() error: %v", err)
	}
	if status.DesiredEnabled {
		t.Error("DesiredEnabled = true, want false")
	}
	if status.ReconcileState != "down" {
		t.Errorf("ReconcileState = %q, want %q", status.ReconcileState, "down")
	}
	if status.TunnelUp {
		t.Error("TunnelUp = true, want false")
	}
}

func TestServiceUpRejectsInvalidConfig(t *testing.T) {
	dir := t.TempDir()
	configPath := dir + "/config.json"
	statePath := dir + "/state.json"
	if err := config.Save(configPath, config.Defaults()); err != nil {
		t.Fatalf("Save() error: %v", err)
	}
	service, err := NewService(ServiceParams{
		ConfigPath: configPath,
		StatePath:  statePath,
		Backend:    &fakeBackend{},
	})
	if err != nil {
		t.Fatalf("NewService() error: %v", err)
	}
	defer service.Stop()
	if err := service.Up(); err == nil {
		t.Fatal("Up() error = nil, want validation error")
	}
	if service.GetConfig().Tunnel.Enabled {
		t.Error("Tunnel.Enabled = true, want false after failed validation")
	}
}

func TestServiceValidConfigTransitionsToReady(t *testing.T) {
	dir := t.TempDir()
	configPath := dir + "/config.json"
	statePath := dir + "/state.json"
	cfg := config.Defaults()
	cfg.Tunnel.RemoteEndpoint = "216.66.88.98"
	cfg.Tunnel.LocalIPv6 = "2001:470::2/64"
	cfg.Tunnel.Enabled = false
	if err := config.Save(configPath, cfg); err != nil {
		t.Fatalf("Save() error: %v", err)
	}
	backend := &fakeBackend{
		observation: Observation{TunnelUp: true, WANIPv4: "78.36.199.233"},
		probeResult: ProbeResult{PingOK: true, PingMs: 42},
	}
	service, err := NewService(ServiceParams{
		ConfigPath: configPath,
		StatePath:  statePath,
		Backend:    backend,
	})
	if err != nil {
		t.Fatalf("NewService() error: %v", err)
	}
	defer service.Stop()
	if err := service.Start(); err != nil {
		t.Fatalf("Start() error: %v", err)
	}
	if err := service.Up(); err != nil {
		t.Fatalf("Up() error: %v", err)
	}
	status, err := service.Status()
	if err != nil {
		t.Fatalf("Status() error: %v", err)
	}
	if !status.DesiredEnabled {
		t.Error("DesiredEnabled = false, want true")
	}
	if status.ReconcileState != "ready" {
		t.Errorf("ReconcileState = %q, want %q", status.ReconcileState, "ready")
	}
	if !status.PingOK {
		t.Error("PingOK = false, want true")
	}
	if status.LastPingAt.IsZero() {
		t.Error("LastPingAt is zero, want probe timestamp")
	}
	if len(backend.reconcileCalls) == 0 {
		t.Fatal("expected at least one reconcile call")
	}
	if !backend.reconcileCalls[len(backend.reconcileCalls)-1].Config.Tunnel.Enabled {
		t.Error("last reconcile did not enable tunnel")
	}
}

func TestServiceMarksMissingManagedIPv6AddressDegraded(t *testing.T) {
	dir := t.TempDir()
	configPath := dir + "/config.json"
	statePath := dir + "/state.json"
	cfg := config.Defaults()
	cfg.Tunnel.Enabled = true
	cfg.Tunnel.RemoteEndpoint = "216.66.88.98"
	cfg.Tunnel.LocalIPv6 = "2001:470::2/64"
	cfg.Health.Enabled = false
	if err := config.Save(configPath, cfg); err != nil {
		t.Fatalf("Save() error: %v", err)
	}
	backend := &fakeBackend{
		observation: Observation{
			TunnelUp:             true,
			WANIPv4:              "78.36.199.233",
			MissingIPv6Addresses: []string{"br0 missing 2001:470:1f0e:abc::1/64"},
		},
	}
	service, err := NewService(ServiceParams{
		ConfigPath: configPath,
		StatePath:  statePath,
		Backend:    backend,
	})
	if err != nil {
		t.Fatalf("NewService() error: %v", err)
	}
	defer service.Stop()
	if err := service.Start(); err != nil {
		t.Fatalf("Start() error: %v", err)
	}
	status, err := service.Status()
	if err != nil {
		t.Fatalf("Status() error: %v", err)
	}
	expectedReason := "managed IPv6 address missing: br0 missing 2001:470:1f0e:abc::1/64"
	if status.ReconcileState != "degraded" {
		t.Fatalf("ReconcileState = %q, want degraded", status.ReconcileState)
	}
	if !containsString(status.DegradedReasons, expectedReason) {
		t.Fatalf("DegradedReasons = %v, want %q", status.DegradedReasons, expectedReason)
	}
}

func TestServiceHealthRepairsMissingManagedIPv6AddressWhenProbeOK(t *testing.T) {
	dir := t.TempDir()
	configPath := dir + "/config.json"
	statePath := dir + "/state.json"
	cfg := config.Defaults()
	cfg.Tunnel.Enabled = true
	cfg.Tunnel.RemoteEndpoint = "216.66.88.98"
	cfg.Tunnel.LocalIPv6 = "2001:470::2/64"
	cfg.Health.Enabled = true
	cfg.Health.AutoRestart = true
	if err := config.Save(configPath, cfg); err != nil {
		t.Fatalf("Save() error: %v", err)
	}
	backend := &fakeBackend{
		observation: Observation{
			TunnelUp:             true,
			WANIPv4:              "78.36.199.233",
			MissingIPv6Addresses: []string{"sit-6in4 missing 2001:470::2/64"},
		},
		probeResult: ProbeResult{PingOK: true, PingMs: 42},
	}
	service, err := NewService(ServiceParams{
		ConfigPath: configPath,
		StatePath:  statePath,
		Backend:    backend,
	})
	if err != nil {
		t.Fatalf("NewService() error: %v", err)
	}
	defer service.Stop()
	service.state.ReconcileState = "ready"
	baselineReconcile := len(backend.reconcileCalls)
	baselineRepair := len(backend.repairCalls)
	if _, err := service.runHealthCheck(true); err != nil {
		t.Fatalf("runHealthCheck() error: %v", err)
	}
	if gotDelta := len(backend.reconcileCalls) - baselineReconcile; gotDelta != 0 {
		t.Fatalf("reconcileCalls delta = %d, want 0", gotDelta)
	}
	if gotDelta := len(backend.repairCalls) - baselineRepair; gotDelta != 1 {
		t.Fatalf("repairCalls delta = %d, want 1", gotDelta)
	}
	if backend.repairCalls[len(backend.repairCalls)-1].Config == nil {
		t.Fatal("repair call missing Config")
	}
}

func TestServiceHealthFallsBackToReconcileWhenRepairFails(t *testing.T) {
	dir := t.TempDir()
	configPath := dir + "/config.json"
	statePath := dir + "/state.json"
	cfg := config.Defaults()
	cfg.Tunnel.Enabled = true
	cfg.Tunnel.RemoteEndpoint = "216.66.88.98"
	cfg.Tunnel.LocalIPv6 = "2001:470::2/64"
	cfg.Health.Enabled = true
	cfg.Health.AutoRestart = true
	if err := config.Save(configPath, cfg); err != nil {
		t.Fatalf("Save() error: %v", err)
	}
	backend := &fakeBackend{
		observation: Observation{
			TunnelUp:             true,
			WANIPv4:              "78.36.199.233",
			MissingIPv6Addresses: []string{"sit-6in4 missing 2001:470::2/64"},
		},
		probeResult: ProbeResult{PingOK: true, PingMs: 42},
		repairErr:   errors.New("repair boom"),
	}
	service, err := NewService(ServiceParams{
		ConfigPath: configPath,
		StatePath:  statePath,
		Backend:    backend,
	})
	if err != nil {
		t.Fatalf("NewService() error: %v", err)
	}
	defer service.Stop()
	service.state.ReconcileState = "ready"
	baselineReconcile := len(backend.reconcileCalls)
	baselineRepair := len(backend.repairCalls)
	if _, err := service.runHealthCheck(true); err != nil {
		t.Fatalf("runHealthCheck() error: %v", err)
	}
	if gotDelta := len(backend.repairCalls) - baselineRepair; gotDelta != 1 {
		t.Fatalf("repairCalls delta = %d, want 1", gotDelta)
	}
	if gotDelta := len(backend.reconcileCalls) - baselineReconcile; gotDelta != 1 {
		t.Fatalf("reconcileCalls delta = %d, want 1 (fallback)", gotDelta)
	}
}

func TestServiceHealthFullReconcilesWhenProbeFails(t *testing.T) {
	dir := t.TempDir()
	configPath := dir + "/config.json"
	statePath := dir + "/state.json"
	cfg := config.Defaults()
	cfg.Tunnel.Enabled = true
	cfg.Tunnel.RemoteEndpoint = "216.66.88.98"
	cfg.Tunnel.LocalIPv6 = "2001:470::2/64"
	cfg.Health.Enabled = true
	cfg.Health.AutoRestart = true
	cfg.Health.Target = "2001:4860:4860::8888"
	if err := config.Save(configPath, cfg); err != nil {
		t.Fatalf("Save() error: %v", err)
	}
	backend := &fakeBackend{
		observation: Observation{
			TunnelUp: true,
			WANIPv4:  "78.36.199.233",
		},
		probeResult: ProbeResult{PingOK: false},
	}
	service, err := NewService(ServiceParams{
		ConfigPath: configPath,
		StatePath:  statePath,
		Backend:    backend,
	})
	if err != nil {
		t.Fatalf("NewService() error: %v", err)
	}
	defer service.Stop()
	service.state.ReconcileState = "ready"
	baselineReconcile := len(backend.reconcileCalls)
	baselineRepair := len(backend.repairCalls)
	if _, err := service.runHealthCheck(true); err != nil {
		t.Fatalf("runHealthCheck() error: %v", err)
	}
	if gotDelta := len(backend.repairCalls) - baselineRepair; gotDelta != 0 {
		t.Fatalf("repairCalls delta = %d, want 0", gotDelta)
	}
	if gotDelta := len(backend.reconcileCalls) - baselineReconcile; gotDelta != 1 {
		t.Fatalf("reconcileCalls delta = %d, want 1", gotDelta)
	}
}

func TestServiceStatusIncludesActiveProfileMetadata(t *testing.T) {
	dir := t.TempDir()
	configPath := dir + "/config.json"
	statePath := dir + "/state.json"
	document := config.DefaultDocument()
	document.StorageFormat = config.StorageFormatProfiles
	document.TunnelEnabled = true
	document.ActiveProfileID = "he-home"
	document.Profiles = []config.Profile{
		{
			ID:   "he-home",
			Name: "HE Home",
			Config: config.ProfileConfig{
				Tunnel: config.TunnelConfig{
					Broker:         "he",
					RemoteEndpoint: "216.66.88.98",
					LocalIPv6:      "2001:470::2/64",
					RemoteIPv6:     "2001:470::1/64",
					TTL:            255,
					MTU:            0,
				},
				LAN:    config.LANConfig{Enabled: false, DNS: []string{}, Mode: "slaac", Networks: []config.NetworkConfig{}},
				Health: config.HealthConfig{Enabled: true, IntervalSec: 30, Target: "2001:4860:4860::8888", AutoRestart: true},
			},
		},
	}
	if err := config.SaveDocument(configPath, document); err != nil {
		t.Fatalf("SaveDocument() error: %v", err)
	}
	backend := &fakeBackend{
		observation: Observation{TunnelUp: true, WANIPv4: "78.36.199.233"},
		probeResult: ProbeResult{PingOK: true, PingMs: 42},
	}
	service, err := NewService(ServiceParams{
		ConfigPath: configPath,
		StatePath:  statePath,
		Backend:    backend,
	})
	if err != nil {
		t.Fatalf("NewService() error: %v", err)
	}
	defer service.Stop()
	if err := service.Start(); err != nil {
		t.Fatalf("Start() error: %v", err)
	}
	status, err := service.Status()
	if err != nil {
		t.Fatalf("Status() error: %v", err)
	}
	if status.ActiveProfileID != "he-home" {
		t.Errorf("ActiveProfileID = %q, want %q", status.ActiveProfileID, "he-home")
	}
	if status.ActiveProfileName != "HE Home" {
		t.Errorf("ActiveProfileName = %q, want %q", status.ActiveProfileName, "HE Home")
	}
	if status.ActiveBroker != "he" {
		t.Errorf("ActiveBroker = %q, want %q", status.ActiveBroker, "he")
	}
}

func TestServiceUpdateConfigDocumentRejectsInvalidActiveSwitchAtomically(t *testing.T) {
	dir := t.TempDir()
	configPath := dir + "/config.json"
	statePath := dir + "/state.json"
	document := config.DefaultDocument()
	document.StorageFormat = config.StorageFormatProfiles
	document.TunnelEnabled = true
	document.ActiveProfileID = "primary"
	document.Profiles = []config.Profile{
		{
			ID:   "primary",
			Name: "Primary",
			Config: config.ProfileConfig{
				Tunnel: config.TunnelConfig{
					Broker:         "he",
					RemoteEndpoint: "216.66.88.98",
					LocalIPv6:      "2001:470::2/64",
					RemoteIPv6:     "2001:470::1/64",
					TTL:            255,
					MTU:            0,
				},
				LAN:    config.LANConfig{Enabled: false, DNS: []string{}, Mode: "slaac", Networks: []config.NetworkConfig{}},
				Health: config.HealthConfig{Enabled: true, IntervalSec: 30, Target: "2001:4860:4860::8888", AutoRestart: true},
			},
		},
		{
			ID:   "draft",
			Name: "Draft",
			Config: config.ProfileConfig{
				Tunnel: config.TunnelConfig{Broker: "custom", TTL: 255, MTU: 0},
				LAN:    config.LANConfig{Enabled: false, DNS: []string{}, Mode: "slaac", Networks: []config.NetworkConfig{}},
				Health: config.HealthConfig{Enabled: true, IntervalSec: 30, Target: "2001:4860:4860::8888", AutoRestart: true},
			},
		},
	}
	if err := config.SaveDocument(configPath, document); err != nil {
		t.Fatalf("SaveDocument() error: %v", err)
	}
	service, err := NewService(ServiceParams{
		ConfigPath: configPath,
		StatePath:  statePath,
		Backend:    &fakeBackend{},
	})
	if err != nil {
		t.Fatalf("NewService() error: %v", err)
	}
	defer service.Stop()
	nextDocument := document.Clone()
	nextDocument.ActiveProfileID = "draft"
	if err := service.UpdateConfigDocument(nextDocument); err == nil {
		t.Fatal("UpdateConfigDocument() error = nil, want validation error")
	}
	currentDocument := service.GetConfigDocument()
	if currentDocument.ActiveProfileID != "primary" {
		t.Errorf("ActiveProfileID = %q, want %q", currentDocument.ActiveProfileID, "primary")
	}
}

func TestServiceUpdateConfigDocumentKeepsCurrentProfileWhenReconcileFails(t *testing.T) {
	dir := t.TempDir()
	configPath := dir + "/config.json"
	statePath := dir + "/state.json"
	document := config.DefaultDocument()
	document.StorageFormat = config.StorageFormatProfiles
	document.TunnelEnabled = true
	document.ActiveProfileID = "primary"
	document.Profiles = []config.Profile{
		{
			ID:   "primary",
			Name: "Primary",
			Config: config.ProfileConfig{
				Tunnel: config.TunnelConfig{
					Broker:         "he",
					RemoteEndpoint: "216.66.88.98",
					LocalIPv6:      "2001:470::2/64",
					RemoteIPv6:     "2001:470::1/64",
					TTL:            255,
					MTU:            0,
				},
				LAN:    config.LANConfig{Enabled: false, DNS: []string{}, Mode: "slaac", Networks: []config.NetworkConfig{}},
				Health: config.HealthConfig{Enabled: true, IntervalSec: 30, Target: "2001:4860:4860::8888", AutoRestart: true},
			},
		},
		{
			ID:   "backup",
			Name: "Backup",
			Config: config.ProfileConfig{
				Tunnel: config.TunnelConfig{
					Broker:         "custom",
					RemoteEndpoint: "198.51.100.10",
					LocalIPv6:      "2001:db8::2/64",
					RemoteIPv6:     "2001:db8::1/64",
					TTL:            255,
					MTU:            0,
				},
				LAN:    config.LANConfig{Enabled: false, DNS: []string{}, Mode: "slaac", Networks: []config.NetworkConfig{}},
				Health: config.HealthConfig{Enabled: true, IntervalSec: 30, Target: "2001:4860:4860::8888", AutoRestart: true},
			},
		},
	}
	if err := config.SaveDocument(configPath, document); err != nil {
		t.Fatalf("SaveDocument() error: %v", err)
	}
	backend := &fakeBackend{reconcileErr: errors.New("backend boom")}
	service, err := NewService(ServiceParams{
		ConfigPath: configPath,
		StatePath:  statePath,
		Backend:    backend,
	})
	if err != nil {
		t.Fatalf("NewService() error: %v", err)
	}
	defer service.Stop()
	nextDocument := document.Clone()
	nextDocument.ActiveProfileID = "backup"
	err = service.UpdateConfigDocument(nextDocument)
	if err == nil {
		t.Fatal("UpdateConfigDocument() error = nil, want backend error")
	}
	currentDocument := service.GetConfigDocument()
	if currentDocument.ActiveProfileID != "primary" {
		t.Errorf("ActiveProfileID = %q, want %q", currentDocument.ActiveProfileID, "primary")
	}
	persistedDocument, loadErr := config.LoadDocument(configPath)
	if loadErr != nil {
		t.Fatalf("LoadDocument() error: %v", loadErr)
	}
	if persistedDocument.ActiveProfileID != "primary" {
		t.Errorf("persisted ActiveProfileID = %q, want %q", persistedDocument.ActiveProfileID, "primary")
	}
}

func TestServiceRetriesFailedInitialReconcileInBackground(t *testing.T) {
	dir := t.TempDir()
	configPath := dir + "/config.json"
	statePath := dir + "/state.json"
	cfg := config.Defaults()
	cfg.Tunnel.Enabled = true
	cfg.Tunnel.RemoteEndpoint = "216.66.88.98"
	cfg.Tunnel.LocalIPv6 = "2001:470::2/64"
	cfg.Health.Enabled = false
	cfg.Health.IntervalSec = 5
	if err := config.Save(configPath, cfg); err != nil {
		t.Fatalf("Save() error: %v", err)
	}
	backend := &fakeBackend{
		reconcileErrs: []error{errors.New("read WAN IPv4: device not ready"), nil},
		observation:   Observation{TunnelUp: true, WANIPv4: "78.36.199.233"},
	}
	service, err := NewService(ServiceParams{
		ConfigPath: configPath,
		StatePath:  statePath,
		Backend:    backend,
	})
	if err != nil {
		t.Fatalf("NewService() error: %v", err)
	}
	defer service.Stop()
	if err := service.Start(); err == nil {
		t.Fatal("Start() error = nil, want initial reconcile failure")
	}
	if status, _ := service.Status(); status.ReconcileState != "degraded" || !strings.Contains(status.LastError, "device not ready") {
		t.Fatalf("after failed reconcile state = %q, last error = %q, want degraded with the reason", status.ReconcileState, status.LastError)
	}
	deadline := time.Now().Add(7 * time.Second)
	for time.Now().Before(deadline) {
		status, statusErr := service.Status()
		if statusErr != nil {
			t.Fatalf("Status() error: %v", statusErr)
		}
		if status.ReconcileState == "ready" {
			if len(backend.reconcileCalls) < 2 {
				t.Fatalf("reconcileCalls = %d, want at least 2", len(backend.reconcileCalls))
			}
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("service did not recover to ready state, last reconcile state = %q", mustStatusState(t, service))
}

func mustStatusState(t *testing.T, service *Service) string {
	t.Helper()
	status, err := service.Status()
	if err != nil {
		t.Fatalf("Status() error: %v", err)
	}
	return status.ReconcileState
}

func TestResolveRADNSServersUsesConfiguredValues(t *testing.T) {
	cfg := config.Defaults()
	cfg.LAN.DNS = []string{"2001:4860:4860::8888"}
	actualDNS, err := resolveRADNSServers(cfg)
	if err != nil {
		t.Fatalf("resolveRADNSServers() error: %v", err)
	}
	expectedDNS := netip.MustParseAddr("2001:4860:4860::8888")
	if len(actualDNS) != 1 || actualDNS[0] != expectedDNS {
		t.Fatalf("actualDNS = %v, want [%s]", actualDNS, expectedDNS)
	}
}

func TestResolveRADNSServersFallsBackToRouterGatewayAddresses(t *testing.T) {
	cfg := config.Defaults()
	cfg.LAN.Networks = []config.NetworkConfig{
		{Interface: "br0", Prefix: "2001:470:28:1038::/64"},
		{Interface: "br10", Prefix: "2001:470:28:1038::/64"},
		{Interface: "br20", Prefix: "2001:470:28:1039::/64"},
	}
	actualDNS, err := resolveRADNSServers(cfg)
	if err != nil {
		t.Fatalf("resolveRADNSServers() error: %v", err)
	}
	expectedDNS := []netip.Addr{
		netip.MustParseAddr("2001:470:28:1038::1"),
		netip.MustParseAddr("2001:470:28:1039::1"),
	}
	if len(actualDNS) != len(expectedDNS) {
		t.Fatalf("len(actualDNS) = %d, want %d", len(actualDNS), len(expectedDNS))
	}
	for index := range expectedDNS {
		if actualDNS[index] != expectedDNS[index] {
			t.Fatalf("actualDNS[%d] = %s, want %s", index, actualDNS[index], expectedDNS[index])
		}
	}
}

func TestAdvertisedNetworksKeepsOnlyNetworksOfEnabledValidConfig(t *testing.T) {
	cfg := config.Defaults()
	cfg.Tunnel.Enabled = true
	cfg.LAN.Enabled = true
	cfg.LAN.Networks = []config.NetworkConfig{{Interface: "br0", Prefix: "2001:db8:1::/64"}}
	got, err := advertisedNetworks(cfg, nil)
	if err != nil {
		t.Fatalf("advertisedNetworks(enabled) error = %v", err)
	}
	if len(got) != 1 || got[0].Interface != "br0" || got[0].Prefix != netip.MustParsePrefix("2001:db8:1::/64") {
		t.Fatalf("advertisedNetworks(enabled) = %v, want br0 2001:db8:1::/64", got)
	}
	if got, _ := advertisedNetworks(cfg, []string{"invalid"}); got != nil {
		t.Fatalf("advertisedNetworks(invalid) = %v, want nil", got)
	}
	cfg.Tunnel.Enabled = false
	if got, _ := advertisedNetworks(cfg, nil); got != nil {
		t.Fatalf("advertisedNetworks(tunnel down) = %v, want nil", got)
	}
}

func TestServiceHealthRepairsMissingFirewallJump(t *testing.T) {
	dir := t.TempDir()
	configPath := dir + "/config.json"
	statePath := dir + "/state.json"
	cfg := config.Defaults()
	cfg.Tunnel.Enabled = true
	cfg.Tunnel.RemoteEndpoint = "216.66.88.98"
	cfg.Tunnel.LocalIPv6 = "2001:470::2/64"
	cfg.Health.Enabled = true
	cfg.Health.AutoRestart = false
	if err := config.Save(configPath, cfg); err != nil {
		t.Fatalf("Save() error: %v", err)
	}
	backend := &fakeBackend{
		observation: Observation{
			TunnelUp:             true,
			WANIPv4:              "78.36.199.233",
			MissingFirewallJumps: []string{"ip6tables filter INPUT -j IPV6TUNNEL_INPUT6"},
		},
		probeResult: ProbeResult{PingOK: true, PingMs: 42},
	}
	service, err := NewService(ServiceParams{
		ConfigPath: configPath,
		StatePath:  statePath,
		Backend:    backend,
	})
	if err != nil {
		t.Fatalf("NewService() error: %v", err)
	}
	defer service.Stop()
	status, err := service.runHealthCheck(true)
	if err != nil {
		t.Fatalf("runHealthCheck() error: %v", err)
	}
	expectedReason := "firewall jump missing: ip6tables filter INPUT -j IPV6TUNNEL_INPUT6"
	if status.ReconcileState != "degraded" || !containsString(status.DegradedReasons, expectedReason) {
		t.Fatalf("status = %q %v, want degraded with %q", status.ReconcileState, status.DegradedReasons, expectedReason)
	}
	if len(backend.repairCalls) != 0 {
		t.Fatalf("repairCalls = %d with auto-restart off, want 0", len(backend.repairCalls))
	}

	service.mu.Lock()
	service.config.Health.AutoRestart = true
	service.mu.Unlock()
	baselineReconcile := len(backend.reconcileCalls)
	status, err = service.runHealthCheck(true)
	if err != nil {
		t.Fatalf("runHealthCheck() error: %v", err)
	}
	if len(backend.repairCalls) != 1 || len(backend.reconcileCalls) != baselineReconcile {
		t.Fatalf("repairCalls = %d, reconcile delta = %d, want 1 and 0", len(backend.repairCalls), len(backend.reconcileCalls)-baselineReconcile)
	}
	if status.ReconcileState != "ready" || containsString(status.DegradedReasons, expectedReason) {
		t.Fatalf("status after repair = %q %v, want ready without %q", status.ReconcileState, status.DegradedReasons, expectedReason)
	}
}

type advertiserLog struct {
	started []ra.AdvertiserConfig
	stopped [][]ra.NetworkEntry
}

type fakeAdvertiser struct{ log *advertiserLog }

func (f fakeAdvertiser) Stop(keep []ra.NetworkEntry) { f.log.stopped = append(f.log.stopped, keep) }

// stubAdvertisers swaps the RA sender for a fake for the duration of the test.
func stubAdvertisers(t *testing.T) *advertiserLog {
	t.Helper()
	log := &advertiserLog{}
	original := newAdvertiser
	newAdvertiser = func(cfg ra.AdvertiserConfig) (advertiser, error) {
		log.started = append(log.started, cfg)
		return fakeAdvertiser{log: log}, nil
	}
	t.Cleanup(func() { newAdvertiser = original })
	return log
}

func TestServiceRollbackTearsDownAddressesOfFailedUpdate(t *testing.T) {
	stubAdvertisers(t)
	backend := &fakeBackend{
		observation: Observation{TunnelUp: true},
		// initial reconcile succeeds, the update fails after adding its address, the rollback succeeds
		reconcileErrs: []error{nil, errors.New("default route boom"), nil},
	}
	service := newLANService(t, backend)
	if err := service.reconcile(true); err != nil {
		t.Fatalf("reconcile() error: %v", err)
	}
	service.mu.Lock()
	appliedBefore := fmt.Sprint(service.state.Applied)
	service.mu.Unlock()

	next := service.GetConfigDocument().Clone()
	for i := range next.Profiles {
		if next.Profiles[i].ID == next.ActiveProfileID {
			next.Profiles[i].Config.LAN.Networks[0].Prefix = "2001:470:1f0e:b::/64"
		}
	}
	if err := service.UpdateConfigDocument(next); err == nil {
		t.Fatal("UpdateConfigDocument() error = nil, want reconcile error")
	}

	if len(backend.reconcileCalls) != 3 {
		t.Fatalf("reconcile calls = %d, want 3", len(backend.reconcileCalls))
	}
	rollbackTeardown := backend.reconcileCalls[2].Applied.Networks
	for _, prefix := range []string{"2001:470:1f0e:a::/64", "2001:470:1f0e:b::/64"} {
		if !slices.Contains(rollbackTeardown, tunnel.NetworkStatus{Interface: "br0", Prefix: prefix}) {
			t.Fatalf("rollback teardown networks = %v, want %s on br0", rollbackTeardown, prefix)
		}
	}
	if got := service.GetConfig().LAN.Networks[0].Prefix; got != "2001:470:1f0e:a::/64" {
		t.Fatalf("config prefix after rollback = %q, want the old one", got)
	}
	service.mu.Lock()
	appliedAfter := fmt.Sprint(service.state.Applied)
	service.mu.Unlock()
	if appliedAfter != appliedBefore {
		t.Fatalf("applied state after rollback = %s, want %s", appliedAfter, appliedBefore)
	}
}

// newLANService builds a service with the tunnel enabled, auto MTU and one LAN network, 2001:470:1f0e:a::/64 on br0.
func newLANService(t *testing.T, backend *fakeBackend) *Service {
	t.Helper()
	dir := t.TempDir()
	cfg := config.Defaults()
	cfg.Tunnel.Enabled = true
	cfg.Tunnel.RemoteEndpoint = "216.66.88.98"
	cfg.Tunnel.LocalIPv6 = "2001:470::2/64"
	cfg.Tunnel.MTU = 0
	cfg.LAN.Enabled = true
	cfg.LAN.Networks = []config.NetworkConfig{{Interface: "br0", Prefix: "2001:470:1f0e:a::/64"}}
	cfg.Health.Enabled = false
	if err := config.Save(dir+"/config.json", cfg); err != nil {
		t.Fatalf("Save() error: %v", err)
	}
	service, err := NewService(ServiceParams{ConfigPath: dir + "/config.json", StatePath: dir + "/state.json", Backend: backend})
	if err != nil {
		t.Fatalf("NewService() error: %v", err)
	}
	t.Cleanup(service.Stop)
	return service
}

func TestServiceWithdrawsAllNetworksWhenRebuildFails(t *testing.T) {
	log := stubAdvertisers(t)
	backend := &fakeBackend{observation: Observation{TunnelUp: true}, reconcileErrs: []error{nil, errors.New("WAN down")}}
	service := newLANService(t, backend)
	if err := service.reconcile(true); err != nil {
		t.Fatalf("first reconcile() error: %v", err)
	}
	if err := service.reconcile(true); err == nil {
		t.Fatal("second reconcile() error = nil, want backend error")
	}
	if len(log.stopped) != 1 || log.stopped[0] != nil {
		t.Fatalf("Stop keep lists = %v, want one Stop(nil) that withdraws every network", log.stopped)
	}
	if len(log.started) != 1 {
		t.Fatalf("advertisers started = %d, want only the first one", len(log.started))
	}
}

func TestServiceKeepsNetworksWhenRebuildSucceeds(t *testing.T) {
	log := stubAdvertisers(t)
	backend := &fakeBackend{observation: Observation{TunnelUp: true}, resolvedMTU: 1472}
	service := newLANService(t, backend)
	for i := 0; i < 2; i++ {
		if err := service.reconcile(true); err != nil {
			t.Fatalf("reconcile() error: %v", err)
		}
	}
	want := []ra.NetworkEntry{{Interface: "br0", Prefix: netip.MustParsePrefix("2001:470:1f0e:a::/64")}}
	if len(log.stopped) != 1 || !slices.Equal(log.stopped[0], want) {
		t.Fatalf("Stop keep lists = %v, want one Stop(%v)", log.stopped, want)
	}
	if len(log.started) != 2 || log.started[1].TunnelMTU != 1472 {
		t.Fatalf("started advertisers = %+v, want a second one with the resolved MTU 1472", log.started)
	}
}

func TestServiceWithdrawsAllNetworksWhenNewSenderFails(t *testing.T) {
	log := stubAdvertisers(t)
	backend := &fakeBackend{observation: Observation{TunnelUp: true}}
	service := newLANService(t, backend)
	if err := service.reconcile(true); err != nil {
		t.Fatalf("first reconcile() error: %v", err)
	}
	newAdvertiser = func(ra.AdvertiserConfig) (advertiser, error) { return nil, errors.New("no socket") } // restored by stubAdvertisers
	if err := service.reconcile(true); err == nil {
		t.Fatal("second reconcile() error = nil, want advertiser error")
	}
	if len(log.stopped) != 1 || log.stopped[0] != nil {
		t.Fatalf("Stop keep lists = %v, want one Stop(nil): nothing advertises the networks any more", log.stopped)
	}
}

func TestServiceWithdrawsOnlyDroppedNetworksOnPrefixChange(t *testing.T) {
	log := stubAdvertisers(t)
	backend := &fakeBackend{observation: Observation{TunnelUp: true}}
	service := newLANService(t, backend)
	if err := service.reconcile(true); err != nil {
		t.Fatalf("first reconcile() error: %v", err)
	}
	service.mu.Lock()
	service.config.LAN.Networks = append(service.config.LAN.Networks, config.NetworkConfig{Interface: "br1", Prefix: "2001:470:1f0e:b::/64"})
	service.config.LAN.Networks = service.config.LAN.Networks[1:]
	service.mu.Unlock()
	if err := service.reconcile(true); err != nil {
		t.Fatalf("second reconcile() error: %v", err)
	}
	// ra.Advertiser.Stop withdraws every network not in keep, so a keep without the old prefix drops it.
	want := []ra.NetworkEntry{{Interface: "br1", Prefix: netip.MustParsePrefix("2001:470:1f0e:b::/64")}}
	if len(log.stopped) != 1 || !slices.Equal(log.stopped[0], want) {
		t.Fatalf("Stop keep lists = %v, want one Stop(%v)", log.stopped, want)
	}
}

func TestServiceSaveWithoutActiveConfigChangeSkipsReconcile(t *testing.T) {
	stubAdvertisers(t)
	backend := &fakeBackend{observation: Observation{TunnelUp: true}, reconcileErrs: []error{nil, errors.New("WAN down")}}
	service := newLANService(t, backend)
	if err := service.reconcile(true); err != nil {
		t.Fatalf("reconcile() error: %v", err)
	}
	next := service.GetConfigDocument().Clone()
	next.Profiles[0].Name = "Renamed"
	next.Profiles = append(next.Profiles, config.Profile{ID: "draft", Name: "Draft"})
	if err := service.UpdateConfigDocument(next); err != nil {
		t.Fatalf("UpdateConfigDocument() error: %v, want the save to succeed without a reconcile", err)
	}
	if len(backend.reconcileCalls) != 1 {
		t.Fatalf("reconcile calls = %d, want only the initial one", len(backend.reconcileCalls))
	}
	persisted, err := config.LoadDocument(service.configPath)
	if err != nil {
		t.Fatalf("LoadDocument() error: %v", err)
	}
	if persisted.Profiles[0].Name != "Renamed" || len(persisted.Profiles) != 2 {
		t.Fatalf("persisted profiles = %+v, want the rename and the draft", persisted.Profiles)
	}
	status, err := service.Status()
	if err != nil {
		t.Fatalf("Status() error: %v", err)
	}
	if status.ActiveProfileName != "Renamed" || status.ReconcileState != "ready" {
		t.Fatalf("status = %q %q, want Renamed and still ready", status.ActiveProfileName, status.ReconcileState)
	}
}

func TestServiceSaveWithActiveConfigChangeReconciles(t *testing.T) {
	changes := map[string]func(*config.Document){
		"active profile setting": func(d *config.Document) { d.Profiles[0].Config.Health.IntervalSec = 45 },
		"enabled flag":           func(d *config.Document) { d.TunnelEnabled = false },
		"server setting":         func(d *config.Document) { d.Server.AuthToken = "new-token" },
	}
	for name, change := range changes {
		stubAdvertisers(t)
		backend := &fakeBackend{observation: Observation{TunnelUp: true}}
		service := newLANService(t, backend)
		if err := service.reconcile(true); err != nil {
			t.Fatalf("%s: reconcile() error: %v", name, err)
		}
		next := service.GetConfigDocument().Clone()
		change(next)
		if err := service.UpdateConfigDocument(next); err != nil {
			t.Fatalf("%s: UpdateConfigDocument() error: %v", name, err)
		}
		if len(backend.reconcileCalls) != 2 {
			t.Fatalf("%s: reconcile calls = %d, want the change to reconcile", name, len(backend.reconcileCalls))
		}
	}
}

func TestServiceUpReconcilesEvenWhenAlreadyEnabled(t *testing.T) {
	stubAdvertisers(t)
	backend := &fakeBackend{observation: Observation{TunnelUp: true}, reconcileErrs: []error{errors.New("WAN down")}}
	service := newLANService(t, backend)
	_ = service.reconcile(true)
	// An explicit "up" on a degraded tunnel is a request to try again, not a no-op save.
	if err := service.Up(); err != nil {
		t.Fatalf("Up() error: %v", err)
	}
	if len(backend.reconcileCalls) != 2 {
		t.Fatalf("reconcile calls = %d, want Up to retry the reconcile", len(backend.reconcileCalls))
	}
}
