package httpsconfig

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

func writeTestFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestZLMPortsPreferPersistentConfiguration(t *testing.T) {
	for _, platform := range []string{"linux", "windows"} {
		t.Run(platform, func(t *testing.T) {
			m := fixture(t)
			m.platform = platform
			writeTestFile(t, filepath.Join(m.root, "config/zlm.ini"), []byte("[http]\r\nsslport=53007\r\n[rtc]\r\nsignalingSslPort=53010\r\n"))
			if got, err := m.zlmPorts(); err != nil || !reflect.DeepEqual(got, []int{53007, 53010}) {
				t.Fatalf("probed template instead of running configuration: %v %v", got, err)
			}
		})
	}
}

func TestZLMPortsFallbackUsesActiveRelease(t *testing.T) {
	m := fixture(t)
	release := t.TempDir()
	writeTestFile(t, filepath.Join(release, "vendor/zlm/config.ini"), []byte("[http]\nsslport=54007\n[rtc]\nsignalingSslPort=0\n"))
	if err := os.Symlink(release, filepath.Join(m.root, "current")); err != nil {
		t.Fatal(err)
	}
	if got, err := m.zlmPorts(); err != nil || !reflect.DeepEqual(got, []int{54007}) {
		t.Fatalf("wrong fallback release: %v %v", got, err)
	}
}

func TestZLMPortsDoNotFallbackFromInvalidPersistentConfiguration(t *testing.T) {
	for _, invalid := range []string{"broken", "70000", "-1"} {
		t.Run(invalid, func(t *testing.T) {
			m := fixture(t)
			writeTestFile(t, filepath.Join(m.root, "config/zlm.ini"), []byte("[http]\nsslport="+invalid+"\n[rtc]\nsignalingSslPort=53010\n"))
			if got, err := m.zlmPorts(); err == nil || len(got) != 0 {
				t.Fatalf("invalid running configuration silently replaced by template: %v %v", got, err)
			}
		})
	}
}

func TestZLMPortsRejectIncompletePersistentConfiguration(t *testing.T) {
	for _, config := range []string{"[http]\nsslport=53007\n", "[rtc]\nsignalingSslPort=53010\n"} {
		m := fixture(t)
		writeTestFile(t, filepath.Join(m.root, "config/zlm.ini"), []byte(config))
		if ports, err := m.zlmPorts(); err == nil {
			t.Fatalf("missing listener configuration accepted as fully checked: %v", ports)
		}
	}
}

func TestZLMPortsDoNotFallbackFromUnreadablePersistentConfiguration(t *testing.T) {
	m := fixture(t)
	if err := os.MkdirAll(filepath.Join(m.root, "config/zlm.ini"), 0700); err != nil {
		t.Fatal(err)
	}
	if ports, err := m.zlmPorts(); err == nil {
		t.Fatalf("unreadable running configuration replaced by template: %v", ports)
	}
}

func serveTestCertificate(t *testing.T, crt, key []byte) int {
	t.Helper()
	pair, err := tls.X509KeyPair(crt, key)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-UVP-HTTPS-Mode", "https")
		w.WriteHeader(http.StatusNoContent)
	}))
	server.TLS = &tls.Config{Certificates: []tls.Certificate{pair}, MinVersion: tls.VersionTLS12}
	server.StartTLS()
	t.Cleanup(server.Close)
	return server.Listener.Addr().(*net.TCPAddr).Port
}

func TestZLMStatusChecksAllListenersAgainstZLMPEM(t *testing.T) {
	for _, mismatch := range []bool{false, true} {
		t.Run(fmt.Sprintf("second_certificate_mismatch_%v", mismatch), func(t *testing.T) {
			m := fixture(t)
			writeTestFile(t, m.nginx(), []byte("fixture"))
			crt, key := material(t, time.Now().Add(time.Hour))
			writeTestFile(t, m.zlmPEM(), append(append([]byte{}, key...), crt...))
			first := serveTestCertificate(t, crt, key)
			secondCrt, secondKey := crt, key
			if mismatch {
				secondCrt, secondKey = material(t, time.Now().Add(time.Hour))
			}
			second := serveTestCertificate(t, secondCrt, secondKey)
			writeTestFile(t, filepath.Join(m.root, "config/zlm.ini"), []byte(fmt.Sprintf("[http]\nsslport=%d\n[rtc]\nsignalingSslPort=%d\n", first, second)))
			data, err := json.Marshal(m.Status())
			if err != nil {
				t.Fatal(err)
			}
			var status struct {
				NginxHealthy bool `json:"nginxHealthy"`
				ZLMHealthy   bool `json:"zlmHealthy"`
				ZLMEndpoints []struct {
					Port        int    `json:"port"`
					Healthy     bool   `json:"healthy"`
					Fingerprint string `json:"fingerprint"`
					Error       string `json:"error"`
				} `json:"zlmEndpoints"`
			}
			if err := json.Unmarshal(data, &status); err != nil {
				t.Fatal(err)
			}
			if !status.NginxHealthy || len(status.ZLMEndpoints) != 2 || status.ZLMHealthy == mismatch {
				t.Fatalf("missing independent endpoint health: %s", data)
			}
			if !status.ZLMEndpoints[0].Healthy || status.ZLMEndpoints[0].Port != first || status.ZLMEndpoints[1].Port != second || status.ZLMEndpoints[1].Healthy == mismatch {
				t.Fatalf("incorrect endpoint state: %s", data)
			}
			if mismatch && status.ZLMEndpoints[1].Error == "" {
				t.Fatalf("missing mismatch reason: %s", data)
			}
		})
	}
}

func prepareZLMRecovery(t *testing.T) *Manager {
	t.Helper()
	m := fixture(t)
	writeTestFile(t, m.nginx(), []byte("fixture"))
	writeTestFile(t, filepath.Join(m.root, "config/zlm.ini"), []byte("[http]\nsslport=53007\n[rtc]\nsignalingSslPort=53010\n"))
	if err := writeJSON(m.operationPath(), Result{ID: "previous", State: "recovery_required", Nginx: "applied", ZLM: "recovery_required"}); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, m.recoveryPath(), []byte("private recovery material"))
	return m
}

func TestZLMRecoveryAllowsRetryOnlyAfterEveryCurrentListenerIsVerified(t *testing.T) {
	m := prepareZLMRecovery(t)
	var verified []int
	var nginxVerified bool
	crt, key := mustRead(t, m.certPath()), mustRead(t, m.keyPath())
	info, err := ValidateCertificate(crt, key)
	if err != nil {
		t.Fatal(err)
	}
	m.probe = func(_ context.Context, port int, fingerprint string, secure bool) error {
		if !secure || fingerprint != info.Fingerprint {
			return errors.New("wrong recovery certificate")
		}
		verified = append(verified, port)
		return nil
	}
	m.nginxProbe = func(context.Context, int, string, bool) error { nginxVerified = true; return nil }
	result, err := m.Start(Request{Settings: Settings{false, 51000}})
	if err != nil {
		t.Fatalf("healthy installation cannot retry: %v", err)
	}
	for i := 0; i < 200; i++ {
		m.mu.Lock()
		done, terminal := !m.busy, m.last
		m.mu.Unlock()
		if done {
			if terminal == nil || terminal.ID != result.ID || terminal.State != "succeeded" || !nginxVerified || !reflect.DeepEqual(verified, []int{53007, 53010}) {
				t.Fatalf("retry did not verify both real ports: result=%+v ports=%v nginx=%v", terminal, verified, nginxVerified)
			}
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("retry did not finish")
}

func TestZLMRecoveryPreservesBackupWhenVerificationIsIncomplete(t *testing.T) {
	for _, failure := range []string{"nginx", "second zlm", "configuration", "interrupted", "nginx recovery", "missing operation", "malformed operation"} {
		t.Run(failure, func(t *testing.T) {
			m := prepareZLMRecovery(t)
			switch failure {
			case "nginx":
				m.nginxProbe = func(context.Context, int, string, bool) error { return errors.New("unreachable") }
			case "second zlm":
				m.probe = func(_ context.Context, port int, _ string, _ bool) error {
					if port == 53010 {
						return errors.New("wrong certificate")
					}
					return nil
				}
			case "configuration":
				writeTestFile(t, filepath.Join(m.root, "config/zlm.ini"), []byte("[http]\nsslport=invalid\n"))
			case "interrupted":
				writeTestFile(t, m.operationPath(), []byte(`{"state":"running","nginx":"applied","zlm":"recovery_required"}`))
			case "nginx recovery":
				writeTestFile(t, m.operationPath(), []byte(`{"state":"recovery_required","nginx":"recovery_required","zlm":"recovery_required"}`))
			case "missing operation":
				if err := os.Remove(m.operationPath()); err != nil {
					t.Fatal(err)
				}
			case "malformed operation":
				writeTestFile(t, m.operationPath(), []byte("broken"))
			}
			previous, _ := os.ReadFile(m.operationPath())
			if _, err := m.Start(Request{Settings: Settings{false, 51000}}); err == nil {
				t.Fatal("unverified recovery accepted")
			}
			current, _ := os.ReadFile(m.operationPath())
			if string(mustRead(t, m.recoveryPath())) != "private recovery material" || string(current) != string(previous) {
				t.Fatal("unverified recovery materials changed")
			}
		})
	}
}

func TestZLMRecoveryKeepsBackupForInvalidNewRequest(t *testing.T) {
	m := prepareZLMRecovery(t)
	previous := mustRead(t, m.operationPath())
	if _, err := m.Start(Request{Settings: Settings{false, 51000}, Certificate: []byte("invalid"), PrivateKey: []byte("invalid")}); err == nil {
		t.Fatal("invalid new certificate accepted")
	}
	if string(mustRead(t, m.recoveryPath())) != "private recovery material" || string(mustRead(t, m.operationPath())) != string(previous) {
		t.Fatal("invalid request cleared recovery materials")
	}
}

func TestZLMRecoveryVerifiesRealTLSListenersWithIndependentCertificates(t *testing.T) {
	m := prepareZLMRecovery(t)
	nginxCrt, nginxKey := mustRead(t, m.certPath()), mustRead(t, m.keyPath())
	nginxPort := serveTestCertificate(t, nginxCrt, nginxKey)
	zlmCrt, zlmKey := material(t, time.Now().Add(time.Hour))
	writeTestFile(t, m.zlmPEM(), append(append([]byte{}, zlmKey...), zlmCrt...))
	first, second := serveTestCertificate(t, zlmCrt, zlmKey), serveTestCertificate(t, zlmCrt, zlmKey)
	writeTestFile(t, filepath.Join(m.root, "config/zlm.ini"), []byte(fmt.Sprintf("[http]\nsslport=%d\n[rtc]\nsignalingSslPort=%d\n", first, second)))
	settings := Settings{Enabled: true, Port: nginxPort}
	if err := writeJSON(m.settingsPath(), settings); err != nil {
		t.Fatal(err)
	}
	m.probe, m.nginxProbe = m.waitProbe, m.waitNginx
	result, err := m.Start(Request{Settings: settings})
	if err != nil {
		t.Fatalf("healthy independent certificates blocked retry: %v", err)
	}
	for i := 0; i < 200; i++ {
		m.mu.Lock()
		done, terminal := !m.busy, m.last
		m.mu.Unlock()
		if done {
			if terminal == nil || terminal.ID != result.ID || terminal.State != "succeeded" {
				t.Fatalf("real TLS recovery retry failed: %+v", terminal)
			}
			if _, err := os.Stat(m.recoveryPath()); !os.IsNotExist(err) {
				t.Fatalf("completed retry retained recovery file: %v", err)
			}
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("real TLS recovery retry did not finish")
}

func TestApplyProbesPersistentZLMPortsForNewCertificateAndRollback(t *testing.T) {
	for _, failNew := range []bool{false, true} {
		t.Run(fmt.Sprintf("rollback_%v", failNew), func(t *testing.T) {
			m := fixture(t)
			writeTestFile(t, filepath.Join(m.root, "config/zlm.ini"), []byte("[http]\nsslport=53007\n[rtc]\nsignalingSslPort=53010\n"))
			crt, key := material(t, time.Now().Add(time.Hour))
			info, err := ValidateCertificate(crt, key)
			if err != nil {
				t.Fatal(err)
			}
			var newPorts, restoredPorts []int
			m.probe = func(_ context.Context, port int, fingerprint string, _ bool) error {
				if fingerprint == info.Fingerprint {
					newPorts = append(newPorts, port)
					if failNew && port == 53010 {
						return errors.New("new certificate not served")
					}
				} else {
					restoredPorts = append(restoredPorts, port)
				}
				return nil
			}
			result := m.apply(context.Background(), Request{Settings: Settings{false, 51000}, Certificate: crt, PrivateKey: key, SyncZLM: true})
			if !reflect.DeepEqual(newPorts, []int{53007, 53010}) {
				t.Fatalf("new certificate probed wrong ports: %v", newPorts)
			}
			if failNew {
				if result.State != "partial" || result.ZLM != "restored" || !reflect.DeepEqual(restoredPorts, []int{53007, 53010}) {
					t.Fatalf("rollback probed wrong ports: %+v %v", result, restoredPorts)
				}
			} else if result.State != "succeeded" || result.ZLM != "applied" {
				t.Fatalf("new certificate not applied: %+v", result)
			}
		})
	}
}

func TestTLSProbeFailureIdentifiesPortAndFingerprintMismatch(t *testing.T) {
	crt, key := material(t, time.Now().Add(time.Hour))
	port := serveTestCertificate(t, crt, key)
	m := New(t.TempDir(), "linux")
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()
	err := m.waitProbe(ctx, port, "wrong fingerprint", true)
	if err == nil || !strings.Contains(err.Error(), strconv.Itoa(port)) || !strings.Contains(err.Error(), "指纹") {
		t.Fatalf("probe failure is not actionable: %v", err)
	}
}
