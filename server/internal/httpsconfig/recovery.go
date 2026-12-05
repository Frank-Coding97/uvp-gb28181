package httpsconfig

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"
)

// checkPreviousOperation only reconciles a completed ZLM rollback whose probes
// failed. Interrupted operations and unresolved Nginx rollbacks stay blocked.
// The caller holds m.mu and removes the backup only after request validation.
func (m *Manager) checkPreviousOperation() (bool, error) {
	_, err := os.Stat(m.recoveryPath())
	hasBackup := err == nil
	if err != nil && !os.IsNotExist(err) {
		return false, err
	}
	pending := errors.New("上次 HTTPS 操作存在待检查的恢复材料或操作记录，请先检查 data/https 及服务入口")
	b, err := os.ReadFile(m.operationPath())
	if os.IsNotExist(err) {
		if hasBackup {
			return false, pending
		}
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var previous Result
	if json.Unmarshal(b, &previous) != nil || previous.State == "running" {
		return false, pending
	}
	if previous.State != "recovery_required" {
		if hasBackup {
			return false, pending
		}
		return false, nil
	}
	if previous.Nginx != "applied" || previous.ZLM != "recovery_required" {
		return false, pending
	}
	if err := m.verifyCurrentServices(); err != nil {
		return false, fmt.Errorf("上次 ZLM 恢复尚未确认，保留恢复材料及操作记录: %w", err)
	}
	return hasBackup, nil
}

func (m *Manager) verifyCurrentServices() error {
	settings, err := m.Settings()
	if err != nil {
		return err
	}
	port, fingerprint := m.httpPort(), ""
	if settings.Enabled {
		crt, err := os.ReadFile(m.certPath())
		if err != nil {
			return errors.New("无法读取 Nginx 当前证书")
		}
		key, err := os.ReadFile(m.keyPath())
		if err != nil {
			return errors.New("无法读取 Nginx 当前私钥")
		}
		info, err := parseCertificate(crt, key, false)
		if err != nil {
			return fmt.Errorf("Nginx 当前证书无法校验: %w", err)
		}
		port, fingerprint = settings.Port, info.Fingerprint
	}
	ports, err := m.zlmPorts()
	if err != nil {
		return err
	}
	pem, err := os.ReadFile(m.zlmPEM())
	if err != nil {
		return errors.New("无法读取 ZLM 当前证书")
	}
	info, err := parseCertificate(pem, pem, false)
	if err != nil {
		return fmt.Errorf("ZLM 当前证书无法校验: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := m.nginxProbe(ctx, port, fingerprint, settings.Enabled); err != nil {
		return fmt.Errorf("Nginx 当前入口未通过复核: %w", err)
	}
	for _, port := range ports {
		if err := m.probe(ctx, port, info.Fingerprint, true); err != nil {
			return fmt.Errorf("ZLM 端口 %d 未通过复核: %w", port, err)
		}
	}
	return nil
}
