package admin

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/anthropics/kiro-api-go/internal/config"
	"github.com/anthropics/kiro-api-go/internal/service/credential"
	"github.com/anthropics/kiro-api-go/internal/service/provider"
)

func TestAdminBulkOperateDisable(t *testing.T) {
	tm := credential.NewTokenManager(config.DefaultConfig(), []credential.Credential{
		{ID: 1, Email: "a@example.com"},
		{ID: 2, Email: "b@example.com"},
	}, "", true)

	state := NewState("test-admin-key", tm, nil)
	mux := http.NewServeMux()
	BuildRoutes(mux, state)

	req := httptest.NewRequest(http.MethodPost, "/api/admin/credentials/bulk", strings.NewReader(`{
		"action": "disable",
		"ids": [1, 2, 999, 2]
	}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-api-key", "test-admin-key")

	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body=%s", rr.Code, rr.Body.String())
	}

	var resp adminBulkResponse
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}

	if resp.Action != "disable" {
		t.Fatalf("action = %q, want disable", resp.Action)
	}
	if resp.Requested != 3 {
		t.Fatalf("requested = %d, want 3", resp.Requested)
	}
	if resp.Completed != 2 || resp.Failed != 1 {
		t.Fatalf("completed=%d failed=%d, want 2/1", resp.Completed, resp.Failed)
	}
	if len(resp.Results) != 3 {
		t.Fatalf("results len = %d, want 3", len(resp.Results))
	}

	cred1, ok := tm.GetCredentialByID(1)
	if !ok || !cred1.Disabled {
		t.Fatalf("credential #1 should be disabled, got ok=%v disabled=%v", ok, cred1.Disabled)
	}
	cred2, ok := tm.GetCredentialByID(2)
	if !ok || !cred2.Disabled {
		t.Fatalf("credential #2 should be disabled, got ok=%v disabled=%v", ok, cred2.Disabled)
	}
}

func TestAdminRecoverSuspendedRoute(t *testing.T) {
	tm := credential.NewTokenManager(config.DefaultConfig(), []credential.Credential{}, "", true)
	p := provider.NewProvider(config.DefaultConfig(), tm)
	state := NewState("test-admin-key", tm, p)
	mux := http.NewServeMux()
	BuildRoutes(mux, state)

	req := httptest.NewRequest(http.MethodPost, "/api/admin/credentials/recover-suspended", nil)
	req.Header.Set("x-api-key", "test-admin-key")

	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body=%s", rr.Code, rr.Body.String())
	}

	var resp provider.SuspendedRecoveryResult
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp.Checked != 0 || resp.Recovered != 0 || resp.Failed != 0 {
		t.Fatalf("unexpected response: %+v", resp)
	}
}

func TestAdminProbeRoute(t *testing.T) {
	tm := credential.NewTokenManager(config.DefaultConfig(), []credential.Credential{}, "", true)
	p := provider.NewProvider(config.DefaultConfig(), tm)
	state := NewState("test-admin-key", tm, p)
	mux := http.NewServeMux()
	BuildRoutes(mux, state)

	req := httptest.NewRequest(http.MethodPost, "/api/admin/credentials/probe", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-api-key", "test-admin-key")

	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body=%s", rr.Code, rr.Body.String())
	}

	var resp provider.CredentialProbeResult
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp.Checked != 0 || len(resp.Items) != 0 {
		t.Fatalf("unexpected response: %+v", resp)
	}
}
