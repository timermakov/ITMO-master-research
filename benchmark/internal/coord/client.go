package coord

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/itmo-vkr/dwss/warmkit"
)

var httpClient = &http.Client{Timeout: 10 * time.Second}

// MirrorConfig sets mirror routing via coordinator (sole ZK writer).
func MirrorConfig(coordURL string, cfg warmkit.MirrorConfig) error {
	b, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	req, err := http.NewRequest(http.MethodPut, coordURL+"/v1/mirror/config", bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer func() {
		_ = resp.Body.Close()
	}()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("mirror config status %d", resp.StatusCode)
	}
	return nil
}

// CurrentMirror reads the mirror configuration currently stored by the coordinator.
func CurrentMirror(coordURL string) (warmkit.MirrorConfig, error) {
	var cfg warmkit.MirrorConfig
	resp, err := httpClient.Get(coordURL + "/v1/mirror/config")
	if err != nil {
		return cfg, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return cfg, fmt.Errorf("mirror config status %d", resp.StatusCode)
	}
	if err := json.NewDecoder(resp.Body).Decode(&cfg); err != nil {
		return cfg, err
	}
	return cfg, nil
}

// BaselineMirror disables mirror and routes all traffic to active.
func BaselineMirror(coordURL, activeID string) error {
	return MirrorConfig(coordURL, warmkit.MirrorConfig{
		Enabled:          false,
		Ratio:            0,
		ActiveInstanceID: activeID,
	})
}

// StartSession creates a dynamic warmup session and returns session id.
func StartSession(coordURL, targetID, activeID string, readyAfter int) (string, error) {
	body, _ := json.Marshal(map[string]any{
		"targetInstanceId": targetID,
		"activeInstanceId": activeID,
		"readyAfter":       readyAfter,
	})
	req, err := http.NewRequest(http.MethodPost, coordURL+"/v1/warmup/sessions", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := httpClient.Do(req)
	if err != nil {
		return "", err
	}
	defer func() {
		_ = resp.Body.Close()
	}()
	if resp.StatusCode != http.StatusCreated {
		return "", fmt.Errorf("session status %d", resp.StatusCode)
	}
	var sess struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&sess); err != nil {
		return "", err
	}
	return sess.ID, nil
}

func pollSessionStatus(coordURL, sessionID string) (string, error) {
	resp, err := httpClient.Get(coordURL + "/v1/warmup/sessions/" + sessionID)
	if err != nil {
		return "", err
	}
	defer func() {
		_ = resp.Body.Close()
	}()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("session status %d", resp.StatusCode)
	}
	var s struct {
		Status string `json:"status"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&s); err != nil {
		return "", err
	}
	if s.Status == "" {
		return "", fmt.Errorf("session %s: empty status", sessionID)
	}
	return s.Status, nil
}

// WaitSessionHolding polls until warmup is ready and mirror is held at ratio=1.
func WaitSessionHolding(coordURL, sessionID string, timeoutSec int) error {
	deadline := time.Now().Add(time.Duration(timeoutSec) * time.Second)
	lastStatus := "unknown"
	for time.Now().Before(deadline) {
		status, err := pollSessionStatus(coordURL, sessionID)
		if err == nil {
			lastStatus = status
			if status == "holding" || status == "ready" {
				return nil
			}
		}
		time.Sleep(500 * time.Millisecond)
	}
	return fmt.Errorf("session %s not holding within %ds (last status: %s)", sessionID, timeoutSec, lastStatus)
}

// WaitSessionCompleted polls until session status is completed.
func WaitSessionCompleted(coordURL, sessionID string, timeoutSec int) error {
	deadline := time.Now().Add(time.Duration(timeoutSec) * time.Second)
	lastStatus := "unknown"
	for time.Now().Before(deadline) {
		status, err := pollSessionStatus(coordURL, sessionID)
		if err == nil {
			lastStatus = status
			if status == "completed" {
				return nil
			}
		}
		time.Sleep(500 * time.Millisecond)
	}
	return fmt.Errorf("session %s not completed within %ds (last status: %s)", sessionID, timeoutSec, lastStatus)
}

// CompleteSession signals the coordinator to promote the warmup instance, disable mirror, and mark session completed.
func CompleteSession(coordURL, sessionID string) error {
	req, err := http.NewRequest(http.MethodPost, coordURL+"/v1/warmup/sessions/"+sessionID+"/complete", nil)
	if err != nil {
		return err
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer func() {
		_ = resp.Body.Close()
	}()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("complete session status %d: %s", resp.StatusCode, string(body))
	}
	return nil
}
