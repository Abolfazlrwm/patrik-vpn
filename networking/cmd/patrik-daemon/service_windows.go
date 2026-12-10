//go:build windows

package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

const serviceName = "PatrikVPN"

func defaultDir() string {
	return filepath.Join(os.Getenv("ProgramData"), "PatrikVPN")
}

type service struct{}

// Execute implements svc.Handler.
func (service) Execute(_ []string, r <-chan svc.ChangeRequest, s chan<- svc.Status) (bool, uint32) {
	s <- svc.Status{State: svc.StartPending}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- serve(ctx, "native", defaultDir(), defaultListen, "") }()
	s <- svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
	for {
		select {
		case c := <-r:
			switch c.Cmd {
			case svc.Interrogate:
				s <- c.CurrentStatus
			case svc.Stop, svc.Shutdown:
				s <- svc.Status{State: svc.StopPending}
				cancel()
				<-done
				return false, 0
			}
		case err := <-done:
			cancel()
			if err != nil {
				return true, 1
			}
			return false, 0
		}
	}
}

// runAsService runs under the service control manager when started by it.
func runAsService() bool {
	is, err := svc.IsWindowsService()
	if err != nil || !is {
		return false
	}
	ensureRecoveryActions()
	_ = svc.Run(serviceName, service{})
	return true
}

// ensureRecoveryActions applies restart-on-failure to this service at every
// start, so MSI installs (whose WiX failure-action rows fail validation) get
// the same crash recovery as `patrik-daemon install`.
func ensureRecoveryActions() {
	m, err := mgr.Connect()
	if err != nil {
		return
	}
	defer m.Disconnect()
	s, err := m.OpenService(serviceName)
	if err != nil {
		return
	}
	defer s.Close()
	_ = s.SetRecoveryActions(recoveryActions, 60)
}

// recoveryActions restart the service at once after a crash: WFP filters of
// the kill switch live in a dynamic session that ends with the process, so
// every second before Recover re-applies them is a fail-open window.
var recoveryActions = []mgr.RecoveryAction{
	{Type: mgr.ServiceRestart, Delay: 0},
	{Type: mgr.ServiceRestart, Delay: 2 * time.Second},
	{Type: mgr.ServiceRestart, Delay: 5 * time.Second},
}

func serviceConfig() mgr.Config {
	return mgr.Config{
		DisplayName: "PATRIK VPN Service",
		Description: "Manages PATRIK VPN tunnels, firewall (kill switch) and DNS.",
		StartType:   mgr.StartAutomatic,
		// The WFP kill switch permits this service by its unrestricted service SID.
		SidType: windows.SERVICE_SID_TYPE_UNRESTRICTED,
	}
}

// install registers and starts the service. It is idempotent so installer
// upgrades and repairs work: an existing service is pointed at this binary,
// its configuration refreshed and (re)started.
func install() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	m, err := mgr.Connect()
	if err != nil {
		return fmt.Errorf("connect to service manager (run as Administrator): %w", err)
	}
	defer m.Disconnect()
	if s, err := m.OpenService(serviceName); err == nil {
		defer s.Close()
		cur, err := s.Config()
		if err != nil {
			return err
		}
		want := serviceConfig()
		cur.BinaryPathName = syscall.EscapeArg(exe)
		cur.DisplayName, cur.Description, cur.StartType, cur.SidType = want.DisplayName, want.Description, want.StartType, want.SidType
		if err := s.UpdateConfig(cur); err != nil {
			return fmt.Errorf("update service: %w", err)
		}
		_ = s.SetRecoveryActions(recoveryActions, 60)
		if err := stopAndWait(s, 30*time.Second); err != nil {
			return err
		}
		return s.Start()
	}
	s, err := m.CreateService(serviceName, exe, serviceConfig())
	if err != nil {
		return err
	}
	defer s.Close()
	_ = s.SetRecoveryActions(recoveryActions, 60)
	return s.Start()
}

// stopAndWait stops a running service and waits until it has stopped.
func stopAndWait(s *mgr.Service, timeout time.Duration) error {
	st, err := s.Query()
	if err != nil {
		return err
	}
	if st.State == svc.Stopped {
		return nil
	}
	if st.State != svc.StopPending {
		if _, err := s.Control(svc.Stop); err != nil {
			return fmt.Errorf("stop service: %w", err)
		}
	}
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if st, err = s.Query(); err == nil && st.State == svc.Stopped {
			return nil
		}
		time.Sleep(300 * time.Millisecond)
	}
	return fmt.Errorf("service did not stop within %s", timeout)
}

func uninstall() error {
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	s, err := m.OpenService(serviceName)
	if err != nil {
		return err
	}
	defer s.Close()
	if err := stopAndWait(s, 30*time.Second); err != nil {
		return err
	}
	return s.Delete()
}
