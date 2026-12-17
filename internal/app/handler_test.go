package app

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"database/sql"
	"database/sql/driver"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/shalei-pm/erzhuang-project/internal/assetmigration"
	"github.com/shalei-pm/erzhuang-project/internal/designplan"
	"github.com/shalei-pm/erzhuang-project/internal/resourceview"
	"github.com/shalei-pm/erzhuang-project/internal/storespace"
)

func TestHealth(t *testing.T) {
	request := httptest.NewRequest(http.MethodGet, "/health", nil)
	recorder := httptest.NewRecorder()

	NewHandler().ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, recorder.Code)
	}

	var response HealthResponse
	if err := json.NewDecoder(recorder.Body).Decode(&response); err != nil {
		t.Fatalf("decode response: %v", err)
	}

	if response.Status != "ok" {
		t.Fatalf("expected status ok, got %q", response.Status)
	}
	if recorder.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("health cache control = %q", recorder.Header().Get("Cache-Control"))
	}
	for header, want := range map[string]string{
		"Content-Security-Policy": "base-uri 'self'; frame-ancestors 'self'; object-src 'none'",
		"Permissions-Policy":      "camera=(), geolocation=(), microphone=()",
		"Referrer-Policy":         "strict-origin-when-cross-origin",
		"X-Content-Type-Options":  "nosniff",
		"X-Frame-Options":         "SAMEORIGIN",
	} {
		if got := recorder.Header().Get(header); got != want {
			t.Fatalf("header %s = %q, want %q", header, got, want)
		}
	}
}

func TestHealthDegradedWhenStorePingFails(t *testing.T) {
	request := httptest.NewRequest(http.MethodGet, "/health", nil)
	recorder := httptest.NewRecorder()

	NewHandlerWithStore(failingStore{}).ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, recorder.Code)
	}

	var response HealthResponse
	if err := json.NewDecoder(recorder.Body).Decode(&response); err != nil {
		t.Fatalf("decode response: %v", err)
	}

	if response.Status != "degraded" {
		t.Fatalf("expected status degraded, got %q", response.Status)
	}
}

func TestHealthUnderConfiguredBasePath(t *testing.T) {
	t.Setenv("APP_BASE_PATH", "/erzhuang-project")
	request := httptest.NewRequest(http.MethodGet, "/erzhuang-project/health", nil)
	recorder := httptest.NewRecorder()

	NewHandler().ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, recorder.Code)
	}

	var response HealthResponse
	if err := json.NewDecoder(recorder.Body).Decode(&response); err != nil {
		t.Fatalf("decode response: %v", err)
	}

	if response.Status != "ok" {
		t.Fatalf("expected status ok, got %q", response.Status)
	}
}

func TestTasks(t *testing.T) {
	request := httptest.NewRequest(http.MethodGet, "/api/tasks", nil)
	recorder := httptest.NewRecorder()

	NewHandler().ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, recorder.Code)
	}

	var response []Task
	if err := json.NewDecoder(recorder.Body).Decode(&response); err != nil {
		t.Fatalf("decode response: %v", err)
	}

	if len(response) == 0 {
		t.Fatal("expected at least one task")
	}
}

func TestTasksUnderErzhuangAPIPrefix(t *testing.T) {
	request := httptest.NewRequest(http.MethodGet, "/erzhuang/api/tasks", nil)
	recorder := httptest.NewRecorder()

	NewHandler().ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, recorder.Code)
	}

	var response []Task
	if err := json.NewDecoder(recorder.Body).Decode(&response); err != nil {
		t.Fatalf("decode response: %v", err)
	}

	if len(response) == 0 {
		t.Fatal("expected at least one task")
	}
}

func TestTasksUnderConfiguredBasePath(t *testing.T) {
	t.Setenv("APP_BASE_PATH", "/erzhuang-project")
	request := httptest.NewRequest(http.MethodGet, "/erzhuang-project/api/tasks", nil)
	recorder := httptest.NewRecorder()

	NewHandler().ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, recorder.Code)
	}

	var response []Task
	if err := json.NewDecoder(recorder.Body).Decode(&response); err != nil {
		t.Fatalf("decode response: %v", err)
	}

	if len(response) == 0 {
		t.Fatal("expected at least one task")
	}
}

func TestFrontendEntryRevalidatesWithoutChangingAssetCache(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("FRONTEND_DIR", dir)
	t.Setenv("APP_BASE_PATH", "/erzhuang-project")
	for _, file := range []string{"index.html", "main-fingerprint.js"} {
		if err := os.WriteFile(filepath.Join(dir, file), []byte("sample"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	h := NewHandler()
	for _, path := range []string{"/erzhuang/", "/erzhuang-project", "/erzhuang-project/", "/erzhuang-project/h5/orgs/12/monitor", "/erzhuang-project/h5/orgs/12/monitor/cameras/34?tab=playback"} {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusOK || w.Header().Get("Cache-Control") != "no-cache" || w.Header().Get("Last-Modified") == "" {
			t.Errorf("%s: status %d, cache %q, modified %q", path, w.Code, w.Header().Get("Cache-Control"), w.Header().Get("Last-Modified"))
		}
		r.Header.Set("If-Modified-Since", w.Header().Get("Last-Modified"))
		w = httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusNotModified || w.Header().Get("Cache-Control") != "no-cache" {
			t.Errorf("%s: conditional status %d, cache %q", path, w.Code, w.Header().Get("Cache-Control"))
		}
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/erzhuang-project/main-fingerprint.js", nil))
	if w.Code != http.StatusOK || w.Header().Get("Cache-Control") != "" {
		t.Fatalf("static asset: status %d, cache %q", w.Code, w.Header().Get("Cache-Control"))
	}
}

func TestServesFrontendIndexUnderErzhuang(t *testing.T) {
	frontendDir := t.TempDir()
	t.Setenv("FRONTEND_DIR", frontendDir)
	if err := os.WriteFile(frontendDir+string(os.PathSeparator)+"index.html", []byte("<html>container frontend</html>"), 0o644); err != nil {
		t.Fatalf("write index: %v", err)
	}

	request := httptest.NewRequest(http.MethodGet, "/erzhuang/", nil)
	recorder := httptest.NewRecorder()

	NewHandler().ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, recorder.Code)
	}
	if !strings.Contains(recorder.Body.String(), "container frontend") {
		t.Fatalf("expected frontend index body, got %q", recorder.Body.String())
	}
}

func TestServesFrontendIndexUnderConfiguredBasePath(t *testing.T) {
	frontendDir := t.TempDir()
	t.Setenv("FRONTEND_DIR", frontendDir)
	t.Setenv("APP_BASE_PATH", "/erzhuang-project")
	if err := os.WriteFile(frontendDir+string(os.PathSeparator)+"index.html", []byte("<html>project frontend</html>"), 0o644); err != nil {
		t.Fatalf("write index: %v", err)
	}

	request := httptest.NewRequest(http.MethodGet, "/erzhuang-project", nil)
	recorder := httptest.NewRecorder()

	NewHandler().ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, recorder.Code)
	}
	if !strings.Contains(recorder.Body.String(), "project frontend") {
		t.Fatalf("expected frontend index body, got %q", recorder.Body.String())
	}
}

func TestServesFrontendIndexForNestedRouteUnderConfiguredBasePath(t *testing.T) {
	frontendDir := t.TempDir()
	t.Setenv("FRONTEND_DIR", frontendDir)
	t.Setenv("APP_BASE_PATH", "/erzhuang-project")
	if err := os.WriteFile(frontendDir+string(os.PathSeparator)+"index.html", []byte("<html>project nested frontend</html>"), 0o644); err != nil {
		t.Fatalf("write index: %v", err)
	}

	request := httptest.NewRequest(http.MethodGet, "/erzhuang-project/h5/orgs/10030/monitor", nil)
	recorder := httptest.NewRecorder()

	NewHandler().ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, recorder.Code)
	}
	if !strings.Contains(recorder.Body.String(), "project nested frontend") {
		t.Fatalf("expected frontend index body, got %q", recorder.Body.String())
	}
}

func TestServesFrontendAssetUnderErzhuang(t *testing.T) {
	frontendDir := t.TempDir()
	t.Setenv("FRONTEND_DIR", frontendDir)
	assetsDir := frontendDir + string(os.PathSeparator) + "assets"
	if err := os.MkdirAll(assetsDir, 0o755); err != nil {
		t.Fatalf("create assets dir: %v", err)
	}
	if err := os.WriteFile(assetsDir+string(os.PathSeparator)+"app.js", []byte("console.log('container asset')"), 0o644); err != nil {
		t.Fatalf("write asset: %v", err)
	}

	request := httptest.NewRequest(http.MethodGet, "/erzhuang/assets/app.js", nil)
	recorder := httptest.NewRecorder()

	NewHandler().ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, recorder.Code)
	}
	if !strings.Contains(recorder.Body.String(), "container asset") {
		t.Fatalf("expected frontend asset body, got %q", recorder.Body.String())
	}
}

func TestAISettingsToggle(t *testing.T) {
	handler := NewHandler()

	getRecorder := httptest.NewRecorder()
	handler.ServeHTTP(getRecorder, httptest.NewRequest(http.MethodGet, "/api/ai-settings", nil))
	if getRecorder.Code != http.StatusOK {
		t.Fatalf("expected get status %d, got %d", http.StatusOK, getRecorder.Code)
	}
	var initial AISettings
	if err := json.NewDecoder(getRecorder.Body).Decode(&initial); err != nil {
		t.Fatalf("decode initial settings: %v", err)
	}
	if initial.Provider != "openai" {
		t.Fatalf("expected default openai provider, got %#v", initial)
	}

	toggleRecorder := httptest.NewRecorder()
	handler.ServeHTTP(toggleRecorder, httptest.NewRequest(http.MethodPost, "/api/ai-settings/toggle", nil))
	if toggleRecorder.Code != http.StatusOK {
		t.Fatalf("expected toggle status %d, got %d", http.StatusOK, toggleRecorder.Code)
	}
	var toggled AISettings
	if err := json.NewDecoder(toggleRecorder.Body).Decode(&toggled); err != nil {
		t.Fatalf("decode toggled settings: %v", err)
	}
	if toggled.Provider != "minimax" {
		t.Fatalf("expected minimax provider after toggle, got %#v", toggled)
	}

	secondToggleRecorder := httptest.NewRecorder()
	handler.ServeHTTP(secondToggleRecorder, httptest.NewRequest(http.MethodPost, "/api/ai-settings/toggle", nil))
	if secondToggleRecorder.Code != http.StatusOK {
		t.Fatalf("expected second toggle status %d, got %d", http.StatusOK, secondToggleRecorder.Code)
	}
	var secondToggled AISettings
	if err := json.NewDecoder(secondToggleRecorder.Body).Decode(&secondToggled); err != nil {
		t.Fatalf("decode second toggled settings: %v", err)
	}
	if secondToggled.Provider != "openai" {
		t.Fatalf("expected openai provider after second toggle, got %#v", secondToggled)
	}
}

func TestAuthMeDisabledByDefaultAllowsExistingAdmin(t *testing.T) {
	request := httptest.NewRequest(http.MethodGet, "/api/auth/me", nil)
	recorder := httptest.NewRecorder()

	NewHandler().ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, recorder.Code)
	}
	var response map[string]any
	if err := json.NewDecoder(recorder.Body).Decode(&response); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if response["enabled"] != false {
		t.Fatalf("expected disabled auth, got %#v", response)
	}
	if response["authenticated"] != true {
		t.Fatalf("expected existing admin to pass while sso disabled, got %#v", response)
	}
}

func TestAuthMePrefersValidAPISIXSSOJWTWhenCompatibilityModeIsDisabled(t *testing.T) {
	privateKey := newTestRSAKey(t)
	t.Setenv("SSO_JWT_PUBLIC_KEY", publicKeyPEM(t, &privateKey.PublicKey))

	request := httptest.NewRequest(http.MethodGet, "/api/auth/me", nil)
	request.AddCookie(&http.Cookie{Name: "sy_sso_token", Value: signAPISIXSSOToken(t, privateKey, map[string]any{
		"data": map[string]any{
			"display":  "沙磊",
			"mail":     "shalei@soyoung.com",
			"phone":    "13800138000",
			"username": "shalei",
		},
		"exp": time.Now().Add(time.Hour).Unix(),
		"sub": "lite.sy.soyoung.com",
	})})
	recorder := httptest.NewRecorder()

	NewHandler().ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, recorder.Code)
	}
	var response AuthResponse
	if err := json.NewDecoder(recorder.Body).Decode(&response); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if response.User == nil {
		t.Fatalf("expected sso user, got %#v", response)
	}
	if response.User.Email != "shalei@soyoung.com" || response.User.DisplayName != "沙磊" {
		t.Fatalf("expected real sso user instead of local admin, got %#v", response.User)
	}
}

func TestAuthMeRequiresLoginWhenSSOEnabled(t *testing.T) {
	t.Setenv("SSO_ENABLED", "true")

	request := httptest.NewRequest(http.MethodGet, "/api/auth/me", nil)
	recorder := httptest.NewRecorder()

	NewHandler().ServeHTTP(recorder, request)

	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("expected status %d, got %d", http.StatusUnauthorized, recorder.Code)
	}
	var response map[string]any
	if err := json.NewDecoder(recorder.Body).Decode(&response); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if response["enabled"] != true || response["authenticated"] != false {
		t.Fatalf("unexpected auth response: %#v", response)
	}
	if response["login_url"] != "/erzhuang-project/_/auth/callback" {
		t.Fatalf("unexpected login url: %#v", response["login_url"])
	}
}

func TestAuthMeAcceptsValidAPISIXSSOJWT(t *testing.T) {
	privateKey := newTestRSAKey(t)
	t.Setenv("SSO_ENABLED", "true")
	t.Setenv("SSO_JWT_PUBLIC_KEY", publicKeyPEM(t, &privateKey.PublicKey))
	t.Setenv("SSO_EXPECTED_SUB", "lite.sy.soyoung.com")

	request := httptest.NewRequest(http.MethodGet, "/api/auth/me", nil)
	request.AddCookie(&http.Cookie{Name: "sy_sso_token", Value: signAPISIXSSOToken(t, privateKey, map[string]any{
		"data": map[string]any{
			"display":   "四喜（测试）",
			"mail":      "shalei@soyoung.com",
			"open_id":   "ou_test_open_id",
			"user_id":   "feishu_user_id",
			"phone":     "13800112233",
			"username":  "shalei",
			"login_way": "lark",
		},
		"exp": time.Now().Add(time.Hour).Unix(),
		"sub": "lite.sy.soyoung.com",
	})})
	recorder := httptest.NewRecorder()

	handler := NewHandler()
	request.AddCookie(loginTestSession(t, handler, request))
	handler.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, recorder.Code)
	}
	var response AuthResponse
	if err := json.NewDecoder(recorder.Body).Decode(&response); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if !response.Authenticated || response.User == nil {
		t.Fatalf("expected authenticated response, got %#v", response)
	}
	if response.User.Email != "shalei@soyoung.com" || response.User.Username != "shalei" || response.User.DisplayName != "四喜（测试）" {
		t.Fatalf("unexpected user: %#v", response.User)
	}
	if response.User.OpenID != "ou_test_open_id" || response.User.FeishuUserID != "feishu_user_id" || response.User.Phone != "13800112233" || response.User.LoginWay != "lark" {
		t.Fatalf("unexpected sso fields: %#v", response.User)
	}
}

func TestAuthMeUsesProvisionedAdminUserFromSSOMail(t *testing.T) {
	privateKey := newTestRSAKey(t)
	t.Setenv("SSO_ENABLED", "true")
	t.Setenv("SSO_JWT_PUBLIC_KEY", publicKeyPEM(t, &privateKey.PublicKey))

	request := httptest.NewRequest(http.MethodGet, "/api/auth/me", nil)
	request.AddCookie(&http.Cookie{Name: "sy_sso_token", Value: signAPISIXSSOToken(t, privateKey, map[string]any{
		"data": map[string]any{
			"display":   "沙磊",
			"mail":      "shalei@soyoung.com",
			"phone":     "13800138000",
			"username":  "shalei",
			"login_way": "lark",
		},
		"exp": time.Now().Add(time.Hour).Unix(),
		"sub": "lite.sy.soyoung.com",
	})})
	recorder := httptest.NewRecorder()

	handler := NewHandler()
	request.AddCookie(loginTestSession(t, handler, request))
	handler.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, recorder.Code)
	}
	var response AuthResponse
	if err := json.NewDecoder(recorder.Body).Decode(&response); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if response.User == nil {
		t.Fatalf("expected auth user, got %#v", response)
	}
	if response.User.Email != "shalei@soyoung.com" || response.User.DisplayName != "沙磊" || response.User.Phone != "13800138000" {
		t.Fatalf("expected sso profile to update provisioned user, got %#v", response.User)
	}
	if response.User.Role != "admin" || !containsString(response.Permissions, "admin") {
		t.Fatalf("expected provisioned admin permissions, got user=%#v permissions=%#v", response.User, response.Permissions)
	}
}

func TestAuthUserPermissionsForAdminEditorViewer(t *testing.T) {
	tests := []struct {
		role string
		want []string
	}{
		{role: "admin", want: []string{"admin", "store:read", "store:write", PermissionStoreExport, "user:manage", PermissionAuditView}},
		{role: "editor", want: []string{"editor", "store:read", "store:write"}},
		{role: "viewer", want: []string{"viewer", "store:read"}},
		{role: "", want: []string{"viewer", "store:read"}},
	}

	for _, tt := range tests {
		t.Run(tt.role, func(t *testing.T) {
			record := AuthUserRecord{Role: tt.role, Enabled: true}
			if got := record.permissions(); !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("permissions()=%v, want %v", got, tt.want)
			}
		})
	}
}

func TestResourceViewRoutesReturnNotConfiguredWhenServiceMissing(t *testing.T) {
	request := httptest.NewRequest(http.MethodGet, "/api/store-space-resource-view/stores", nil)
	recorder := httptest.NewRecorder()

	NewHandler().ServeHTTP(recorder, request)

	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503; body=%s", recorder.Code, recorder.Body.String())
	}
	if !strings.Contains(recorder.Body.String(), "resource_view_not_configured") {
		t.Fatalf("body = %s, want resource_view_not_configured", recorder.Body.String())
	}
}

func TestResourceViewRoutesExposeConfiguredServiceAndMonitorAccess(t *testing.T) {
	store := NewMemoryStore()
	if err := store.setAuthUserForTest(AuthUserRecord{
		ID:      77,
		Email:   "viewer@soyoung.com",
		Role:    RoleViewer,
		Enabled: true,
	}); err != nil {
		t.Fatalf("set viewer: %v", err)
	}
	privateKey := newTestRSAKey(t)
	t.Setenv("SSO_ENABLED", "true")
	t.Setenv("SSO_JWT_PUBLIC_KEY", publicKeyPEM(t, &privateKey.PublicKey))
	handler := NewHandlerWithServicesAndH5MonitorAndResourceView(
		store,
		designplan.NewService(designplan.NewMemoryStore()),
		storespace.NewService(storespace.NewMemoryStore()),
		nil,
		resourceview.NewService(fakeAppResourceRepository{records: []resourceview.StoreRecords{
			{
				Tenant: resourceview.BusinessTenant{ID: 10019, Name: "上海陆家嘴店", Status: 1, CityID: 9},
				Devices: []resourceview.BusinessDevice{
					{ID: 1, TenantID: 10019, Category: "edge", Status: 1, OnlineStatus: 1},
					{ID: 2, TenantID: 10019, Category: "camera", Status: 1, OnlineStatus: 1},
				},
			},
		}}),
	)
	request := httptest.NewRequest(http.MethodGet, "/api/store-space-resource-view/stores?page=1&page_size=20", nil)
	request.AddCookie(&http.Cookie{Name: "sy_sso_token", Value: signAPISIXSSOToken(t, privateKey, map[string]any{
		"data": map[string]any{"mail": "viewer@soyoung.com", "username": "viewer"},
		"exp":  time.Now().Add(time.Hour).Unix(),
	})})
	recorder := httptest.NewRecorder()

	request.AddCookie(loginTestSession(t, handler, request))
	handler.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", recorder.Code, recorder.Body.String())
	}
	var response resourceview.StoreListResult
	if err := json.NewDecoder(recorder.Body).Decode(&response); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if len(response.Items) != 1 || response.Items[0].TenantID != 10019 {
		t.Fatalf("items = %#v, want resource view item", response.Items)
	}
	if response.Items[0].CanViewMonitor || response.Items[0].MonitorURL != "" {
		t.Fatalf("monitor access = %#v, want hidden monitor entry for viewer without scope", response.Items[0])
	}
}

func TestSetMySQLUserRoleSeedsKnownRolesBeforeAssignment(t *testing.T) {
	recorder := newRecordingSQLDriver(t)
	db, err := sql.Open(recorder.driverName, "")
	if err != nil {
		t.Fatalf("open recording db: %v", err)
	}
	defer db.Close()
	tx, err := db.BeginTx(context.Background(), nil)
	if err != nil {
		t.Fatalf("begin tx: %v", err)
	}
	defer tx.Rollback()

	if err := setMySQLUserRole(context.Background(), tx, 42, RoleEditor); err != nil {
		t.Fatalf("set role: %v", err)
	}

	queries := recorder.queries()
	if len(queries) < 3 {
		t.Fatalf("expected role seed, delete, and assignment queries, got %#v", queries)
	}
	seedQuery := queries[0]
	if !strings.Contains(seedQuery, "insert ignore into tb_roles") ||
		!strings.Contains(seedQuery, "'admin'") ||
		!strings.Contains(seedQuery, "'editor'") ||
		!strings.Contains(seedQuery, "'viewer'") {
		t.Fatalf("expected first query to seed admin/editor/viewer roles, got %q", seedQuery)
	}
	if !strings.Contains(queries[1], "delete from tb_user_roles") {
		t.Fatalf("expected second query to clear current roles, got %q", queries[1])
	}
	if !strings.Contains(queries[2], "insert ignore into tb_user_roles") {
		t.Fatalf("expected third query to assign requested role, got %q", queries[2])
	}
}

func TestMySQLGovernanceSchemaDefinesUserResourceScopes(t *testing.T) {
	content, err := os.ReadFile(filepath.Join("..", "..", "db", "mysql_governance_schema_tb.sql"))
	if err != nil {
		t.Fatalf("read schema: %v", err)
	}
	text := string(content)
	for _, want := range []string{
		"create table if not exists tb_user_resource_scopes",
		"resource_type varchar(32) not null",
		"external_key varchar(128) not null",
		"scope varchar(64) not null",
		"unique key uk_user_resource_scope",
		"key idx_user_scope",
		"key idx_resource_external_scope",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("schema missing %q", want)
		}
	}
}

func TestMySQLStoreEnsuresUserResourceScopesTable(t *testing.T) {
	recorder := newRecordingSQLDriver(t)
	db, err := sql.Open(recorder.driverName, "")
	if err != nil {
		t.Fatalf("open recording db: %v", err)
	}
	defer db.Close()

	store := NewMySQLStore(db)
	if err := store.ensureUserResourceScopesTable(context.Background()); err != nil {
		t.Fatalf("ensure table: %v", err)
	}

	queries := recorder.queries()
	if len(queries) != 1 {
		t.Fatalf("expected one ensure query, got %#v", queries)
	}
	query := queries[0]
	for _, want := range []string{
		"create table if not exists tb_user_resource_scopes",
		"constraint fk_user_resource_scopes_user",
		"unique key uk_user_resource_scope",
		"key idx_user_scope",
		"key idx_resource_external_scope",
	} {
		if !strings.Contains(query, want) {
			t.Fatalf("ensure query missing %q: %s", want, query)
		}
	}
}

func TestListAuthUsersRequiresAdmin(t *testing.T) {
	privateKey := newTestRSAKey(t)
	t.Setenv("SSO_ENABLED", "true")
	t.Setenv("SSO_JWT_PUBLIC_KEY", publicKeyPEM(t, &privateKey.PublicKey))

	request := httptest.NewRequest(http.MethodGet, "/api/users", nil)
	request.AddCookie(&http.Cookie{Name: "sy_sso_token", Value: signAPISIXSSOToken(t, privateKey, map[string]any{
		"data": map[string]any{
			"display":  "编辑用户",
			"mail":     "changwenxia@soyoung.com",
			"username": "changwenxia",
		},
		"exp": time.Now().Add(time.Hour).Unix(),
		"sub": "lite.sy.soyoung.com",
	})})
	recorder := httptest.NewRecorder()

	handler := NewHandler()
	request.AddCookie(loginTestSession(t, handler, request))
	handler.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusForbidden {
		t.Fatalf("expected status %d, got %d", http.StatusForbidden, recorder.Code)
	}
}

func TestListAuthUsersUsesSSOTokenWhileSSODisabled(t *testing.T) {
	privateKey := newTestRSAKey(t)
	t.Setenv("SSO_ENABLED", "false")
	t.Setenv("SSO_JWT_PUBLIC_KEY", publicKeyPEM(t, &privateKey.PublicKey))

	request := httptest.NewRequest(http.MethodGet, "/api/users", nil)
	request.AddCookie(&http.Cookie{Name: "sy_sso_token", Value: signAPISIXSSOToken(t, privateKey, map[string]any{
		"data": map[string]any{
			"display":  "编辑用户",
			"mail":     "wangxiaofan@soyoung.com",
			"username": "wangxiaofan",
		},
		"exp": time.Now().Add(time.Hour).Unix(),
		"sub": "lite.sy.soyoung.com",
	})})
	recorder := httptest.NewRecorder()

	NewHandler().ServeHTTP(recorder, request)

	if recorder.Code != http.StatusForbidden {
		t.Fatalf("expected status %d, got %d", http.StatusForbidden, recorder.Code)
	}
}

func TestListAuthUsersReturnsSeededUsersForAdmin(t *testing.T) {
	privateKey := newTestRSAKey(t)
	t.Setenv("SSO_ENABLED", "true")
	t.Setenv("SSO_JWT_PUBLIC_KEY", publicKeyPEM(t, &privateKey.PublicKey))

	request := httptest.NewRequest(http.MethodGet, "/api/users", nil)
	request.AddCookie(&http.Cookie{Name: "sy_sso_token", Value: signAPISIXSSOToken(t, privateKey, map[string]any{
		"data": map[string]any{
			"display":  "沙磊",
			"mail":     "shalei@soyoung.com",
			"username": "shalei",
		},
		"exp": time.Now().Add(time.Hour).Unix(),
		"sub": "lite.sy.soyoung.com",
	})})
	recorder := httptest.NewRecorder()

	handler := NewHandler()
	request.AddCookie(loginTestSession(t, handler, request))
	handler.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d body=%s", http.StatusOK, recorder.Code, recorder.Body.String())
	}
	var response struct {
		Users []AuthUserRecord `json:"users"`
	}
	if err := json.NewDecoder(recorder.Body).Decode(&response); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if len(response.Users) < 4 {
		t.Fatalf("expected seeded users, got %#v", response.Users)
	}
	if !authUsersContain(response.Users, "maming@soyoung.com", RoleAdmin) {
		t.Fatalf("expected maming admin in %#v", response.Users)
	}
	if !authUsersContain(response.Users, "changwenxia@soyoung.com", RoleEditor) {
		t.Fatalf("expected changwenxia editor in %#v", response.Users)
	}
}

func TestUserMutationReturnsMonitorStoreScopes(t *testing.T) {
	privateKey := newTestRSAKey(t)
	t.Setenv("SSO_ENABLED", "true")
	t.Setenv("SSO_JWT_PUBLIC_KEY", publicKeyPEM(t, &privateKey.PublicKey))

	store := NewMemoryStore()
	handler := NewHandlerWithServices(store, nil, nil)
	body := strings.NewReader(`{"email":"viewer@example.com","username":"viewer","display_name":"Viewer","role":"viewer","enabled":true,"monitor_institution_ids":[10030]}`)
	request := httptest.NewRequest(http.MethodPost, "/api/users", body)
	request.AddCookie(&http.Cookie{Name: "sy_sso_token", Value: signAPISIXSSOToken(t, privateKey, map[string]any{
		"data": map[string]any{
			"display":  "沙磊",
			"mail":     "shalei@soyoung.com",
			"username": "shalei",
		},
		"exp": time.Now().Add(time.Hour).Unix(),
		"sub": "lite.sy.soyoung.com",
	})})
	recorder := httptest.NewRecorder()

	request.AddCookie(loginTestSession(t, handler, request))
	handler.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusCreated {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	var response authUserItemResponse
	if err := json.NewDecoder(recorder.Body).Decode(&response); err != nil {
		t.Fatal(err)
	}
	if response.MonitorStoreScopeCount != 1 || len(response.MonitorStoreScopes) != 1 || response.MonitorStoreScopes[0].ExternalOrgID != "10030" {
		t.Fatalf("unexpected scopes: %+v", response)
	}
}

func TestStoreSpaceWriteRequiresStoreWritePermission(t *testing.T) {
	privateKey := newTestRSAKey(t)
	t.Setenv("SSO_ENABLED", "true")
	t.Setenv("SSO_JWT_PUBLIC_KEY", publicKeyPEM(t, &privateKey.PublicKey))
	store := NewMemoryStore()
	if err := store.setAuthUserForTest(AuthUserRecord{
		ID:       10,
		Email:    "viewer@example.com",
		Username: "viewer",
		Role:     RoleViewer,
		Enabled:  true,
	}); err != nil {
		t.Fatal(err)
	}

	request := httptest.NewRequest(http.MethodPost, "/api/store-space/stores", strings.NewReader(`{}`))
	request.AddCookie(&http.Cookie{Name: "sy_sso_token", Value: signAPISIXSSOToken(t, privateKey, map[string]any{
		"data": map[string]any{
			"display":  "只读用户",
			"mail":     "viewer@example.com",
			"username": "viewer",
		},
		"exp": time.Now().Add(time.Hour).Unix(),
		"sub": "lite.sy.soyoung.com",
	})})
	recorder := httptest.NewRecorder()

	handler := NewHandlerWithStore(store)
	request.AddCookie(loginTestSession(t, handler, request))
	handler.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusForbidden {
		t.Fatalf("expected status %d, got %d body=%s", http.StatusForbidden, recorder.Code, recorder.Body.String())
	}
}

func TestStoreSpaceLegacyReadAndExportRequireManagementPermission(t *testing.T) {
	privateKey := newTestRSAKey(t)
	t.Setenv("SSO_ENABLED", "true")
	t.Setenv("SSO_JWT_PUBLIC_KEY", publicKeyPEM(t, &privateKey.PublicKey))
	store := NewMemoryStore()
	if err := store.setAuthUserForTest(AuthUserRecord{ID: 11, Email: "legacy-viewer@example.com", Role: RoleViewer, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	token := signAPISIXSSOToken(t, privateKey, map[string]any{
		"data": map[string]any{"mail": "legacy-viewer@example.com", "display": "普通查看用户"},
		"exp":  time.Now().Add(time.Hour).Unix(),
		"sub":  "lite.sy.soyoung.com",
	})
	handler := NewHandlerWithStore(store)
	loginRequest := httptest.NewRequest(http.MethodGet, "/_/auth/callback", nil)
	loginRequest.AddCookie(&http.Cookie{Name: "sy_sso_token", Value: token})
	localCookie := loginTestSession(t, handler, loginRequest)
	for _, path := range []string{
		"/api/store-space/stores",
		"/api/store-space/stores/1",
		"/api/store-space/stores/1/design-plan-data",
		"/api/store-space/stores/1/channel-data",
		"/api/store-space/stores/1/channel-mappings/export.xlsx",
		"/api/store-space/channel-snapshots/example.jpg",
	} {
		t.Run(path, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, path, nil)
			request.AddCookie(&http.Cookie{Name: "sy_sso_token", Value: token})
			request.AddCookie(localCookie)
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, request)
			if recorder.Code != http.StatusForbidden {
				t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
			}
		})
	}
}

func TestStoreSpaceExportRequiresAdminAndWritesAudit(t *testing.T) {
	privateKey := newTestRSAKey(t)
	t.Setenv("SSO_ENABLED", "true")
	t.Setenv("SSO_JWT_PUBLIC_KEY", publicKeyPEM(t, &privateKey.PublicKey))
	store := NewMemoryStore()
	if err := store.setAuthUserForTest(AuthUserRecord{ID: 12, Email: "export-admin@example.com", DisplayName: "导出管理员", Role: RoleAdmin, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, "/api/store-space/stores/1/channel-mappings/export.xlsx", nil)
	request.AddCookie(&http.Cookie{Name: "sy_sso_token", Value: signAPISIXSSOToken(t, privateKey, map[string]any{
		"data": map[string]any{"mail": "export-admin@example.com", "display": "导出管理员"},
		"exp":  time.Now().Add(time.Hour).Unix(),
		"sub":  "lite.sy.soyoung.com",
	})})
	recorder := httptest.NewRecorder()

	handler := NewHandlerWithStore(store)
	request.AddCookie(loginTestSession(t, handler, request))
	handler.ServeHTTP(recorder, request)
	if recorder.Code == http.StatusForbidden || recorder.Code == http.StatusUnauthorized || recorder.Code == http.StatusServiceUnavailable {
		t.Fatalf("export should pass the authorization and audit guards, got %d body=%s", recorder.Code, recorder.Body.String())
	}
	logs, err := store.ListAuditLogs(context.Background(), AuditLogFilter{
		Action:   "store_space.channel_mapping.export",
		StartAt:  time.Now().Add(-time.Hour),
		EndAt:    time.Now().Add(time.Hour),
		Page:     1,
		PageSize: 20,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(logs.Items) != 1 || logs.Items[0].Action != "store_space.channel_mapping.export" {
		t.Fatalf("export audit logs = %#v", logs.Items)
	}
}

func TestRemovedEzvizDiagnosticRouteReturnsNotFound(t *testing.T) {
	request := httptest.NewRequest(http.MethodPost, "/api/store-space/diagnostics/ezviz/live-address", nil)
	recorder := httptest.NewRecorder()

	NewHandler().ServeHTTP(recorder, request)
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
}

func TestStoreSpaceWriteAllowsEditorPastPermissionGuard(t *testing.T) {
	privateKey := newTestRSAKey(t)
	t.Setenv("SSO_ENABLED", "true")
	t.Setenv("SSO_JWT_PUBLIC_KEY", publicKeyPEM(t, &privateKey.PublicKey))

	request := httptest.NewRequest(http.MethodPost, "/api/store-space/stores", strings.NewReader(`{}`))
	request.AddCookie(&http.Cookie{Name: "sy_sso_token", Value: signAPISIXSSOToken(t, privateKey, map[string]any{
		"data": map[string]any{
			"display":  "编辑用户",
			"mail":     "changwenxia@soyoung.com",
			"username": "changwenxia",
		},
		"exp": time.Now().Add(time.Hour).Unix(),
		"sub": "lite.sy.soyoung.com",
	})})
	recorder := httptest.NewRecorder()

	handler := NewHandler()
	request.AddCookie(loginTestSession(t, handler, request))
	handler.ServeHTTP(recorder, request)

	if recorder.Code == http.StatusForbidden || recorder.Code == http.StatusUnauthorized {
		t.Fatalf("expected editor to pass permission guard, got %d body=%s", recorder.Code, recorder.Body.String())
	}
}

func TestAISettingsToggleRequiresAdminPermission(t *testing.T) {
	privateKey := newTestRSAKey(t)
	t.Setenv("SSO_ENABLED", "true")
	t.Setenv("SSO_JWT_PUBLIC_KEY", publicKeyPEM(t, &privateKey.PublicKey))

	request := httptest.NewRequest(http.MethodPost, "/api/ai-settings/toggle", nil)
	request.AddCookie(&http.Cookie{Name: "sy_sso_token", Value: signAPISIXSSOToken(t, privateKey, map[string]any{
		"data": map[string]any{
			"display":  "编辑用户",
			"mail":     "wangxiaofan@soyoung.com",
			"username": "wangxiaofan",
		},
		"exp": time.Now().Add(time.Hour).Unix(),
		"sub": "lite.sy.soyoung.com",
	})})
	recorder := httptest.NewRecorder()

	handler := NewHandler()
	request.AddCookie(loginTestSession(t, handler, request))
	handler.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusForbidden {
		t.Fatalf("expected status %d, got %d body=%s", http.StatusForbidden, recorder.Code, recorder.Body.String())
	}
}

func TestOSSSmokeEndpointHiddenUnlessOpsEnabled(t *testing.T) {
	called := false
	restore := setOSSSmokeRunnerForTest(func(ctx context.Context) (*ossSmokeResult, error) {
		called = true
		return &ossSmokeResult{Key: "smoke-tests/test.txt", ContentType: "text/plain", Bytes: 12}, nil
	})
	defer restore()

	request := httptest.NewRequest(http.MethodPost, "/api/admin/ops/oss-smoke", nil)
	recorder := httptest.NewRecorder()

	NewHandler().ServeHTTP(recorder, request)

	if recorder.Code != http.StatusNotFound {
		t.Fatalf("expected status %d, got %d body=%s", http.StatusNotFound, recorder.Code, recorder.Body.String())
	}
	if called {
		t.Fatal("expected disabled ops endpoint not to call smoke runner")
	}
}

func TestOSSSmokeEndpointRunsWhenOpsEnabledForAdmin(t *testing.T) {
	t.Setenv("OPS_ENABLED", "true")
	restore := setOSSSmokeRunnerForTest(func(ctx context.Context) (*ossSmokeResult, error) {
		return &ossSmokeResult{Key: "smoke-tests/test.txt", ContentType: "text/plain; charset=utf-8", Bytes: 24}, nil
	})
	defer restore()

	request := httptest.NewRequest(http.MethodPost, "/api/admin/ops/oss-smoke", nil)
	recorder := httptest.NewRecorder()

	NewHandler().ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d body=%s", http.StatusOK, recorder.Code, recorder.Body.String())
	}
	var response map[string]any
	if err := json.NewDecoder(recorder.Body).Decode(&response); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if response["ok"] != true || response["key"] != "smoke-tests/test.txt" || response["bytes"] != float64(24) {
		t.Fatalf("unexpected smoke response: %#v", response)
	}
}

func TestOSSSmokeEndpointAcceptsK8SSecretOpsEnabled(t *testing.T) {
	t.Setenv("K8S_SECRET_OPS_ENABLED", "true")
	restore := setOSSSmokeRunnerForTest(func(ctx context.Context) (*ossSmokeResult, error) {
		return &ossSmokeResult{Key: "smoke-tests/k8s.txt", ContentType: "text/plain; charset=utf-8", Bytes: 32}, nil
	})
	defer restore()

	request := httptest.NewRequest(http.MethodPost, "/api/admin/ops/oss-smoke", nil)
	recorder := httptest.NewRecorder()

	NewHandler().ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d body=%s", http.StatusOK, recorder.Code, recorder.Body.String())
	}
}

func TestOSSSmokeEndpointPrefersK8SSecretAssetStoreOverRuntimeAssetStore(t *testing.T) {
	t.Setenv("ASSET_STORE", "supabase")
	t.Setenv("K8S_SECRET_ASSET_STORE", "oss")

	if got := opsAssetStoreMode(); got != "oss" {
		t.Fatalf("opsAssetStoreMode()=%q, want oss", got)
	}
}

func TestOpsEnvCheckReturnsSanitizedRuntimeConfig(t *testing.T) {
	t.Setenv("K8S_SECRET_OPS_ENABLED", "true")
	t.Setenv("K8S_SECRET_ASSET_STORE", "oss")
	t.Setenv("K8S_SECRET_OSS_BUCKET", "secret-bucket")
	t.Setenv("K8S_SECRET_OSS_ENDPOINT", "secret-endpoint")
	t.Setenv("K8S_SECRET_OSS_ACCESS_KEY_ID", "secret-id")
	t.Setenv("K8S_SECRET_OSS_ACCESS_KEY_SECRET", "secret-key")

	request := httptest.NewRequest(http.MethodGet, "/api/admin/ops/env-check", nil)
	recorder := httptest.NewRecorder()

	NewHandler().ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d body=%s", http.StatusOK, recorder.Code, recorder.Body.String())
	}
	body := recorder.Body.String()
	for _, secret := range []string{"secret-bucket", "secret-endpoint", "secret-id", "secret-key"} {
		if strings.Contains(body, secret) {
			t.Fatalf("expected env check to hide %q, got %s", secret, body)
		}
	}
	var response map[string]any
	if err := json.NewDecoder(recorder.Body).Decode(&response); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if response["ops_enabled"] != true || response["asset_store"] != "oss" {
		t.Fatalf("unexpected env check response: %#v", response)
	}
	if response["has_oss_bucket"] != true || response["has_oss_endpoint"] != true || response["has_oss_access_key_id"] != true || response["has_oss_access_key_secret"] != true {
		t.Fatalf("expected oss vars to be present, got %#v", response)
	}
}

func TestMySQLCanaryImportEndpointHiddenUnlessOpsEnabled(t *testing.T) {
	called := false
	restore := setMySQLCanaryImportRunnerForTest(func(ctx context.Context, request mysqlCanaryImportRunRequest) (*mysqlCanaryImportRunResult, error) {
		called = true
		return &mysqlCanaryImportRunResult{}, nil
	})
	defer restore()

	request := httptest.NewRequest(http.MethodPost, "/api/admin/ops/mysql-canary-import", strings.NewReader(`{"import_sql":"-- Scope external_org_id: 10030"}`))
	recorder := httptest.NewRecorder()

	NewHandler().ServeHTTP(recorder, request)

	if recorder.Code != http.StatusNotFound {
		t.Fatalf("expected status %d, got %d body=%s", http.StatusNotFound, recorder.Code, recorder.Body.String())
	}
	if called {
		t.Fatal("expected disabled ops endpoint not to call runner")
	}
}

func TestMySQLCanaryImportEndpointRunsDryRunForAdmin(t *testing.T) {
	t.Setenv("OPS_ENABLED", "true")
	restore := setMySQLCanaryImportRunnerForTest(func(ctx context.Context, request mysqlCanaryImportRunRequest) (*mysqlCanaryImportRunResult, error) {
		if request.Apply {
			t.Fatal("expected dry-run request")
		}
		if request.ExternalOrgID != "10030" || !strings.Contains(request.ImportSQL, "insert into `tb_stores`") {
			t.Fatalf("unexpected request: %#v", request)
		}
		return &mysqlCanaryImportRunResult{
			Summary: mysqlCanaryImportSummary{
				StoreCount:    1,
				RecorderCount: 1,
				ChannelCount:  4,
				SnapshotCount: 4,
			},
			Warnings: []string{"dry-run did not execute import sql"},
		}, nil
	})
	defer restore()

	body := `{"import_sql":"-- Scope external_org_id: 10030\ninsert into ` + "`tb_stores`" + ` (` + "`external_org_id`" + `) values ('10030');"}`
	request := httptest.NewRequest(http.MethodPost, "/api/admin/ops/mysql-canary-import", strings.NewReader(body))
	recorder := httptest.NewRecorder()

	NewHandler().ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d body=%s", http.StatusOK, recorder.Code, recorder.Body.String())
	}
	var response mysqlCanaryImportResponse
	if err := json.NewDecoder(recorder.Body).Decode(&response); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if !response.OK || response.Apply || response.Summary.ChannelCount != 4 {
		t.Fatalf("unexpected response: %#v", response)
	}
}

func TestMySQLCanaryImportEndpointRejectsNonCanaryScope(t *testing.T) {
	t.Setenv("OPS_ENABLED", "true")
	restore := setMySQLCanaryImportRunnerForTest(func(ctx context.Context, request mysqlCanaryImportRunRequest) (*mysqlCanaryImportRunResult, error) {
		t.Fatal("invalid import request should not call runner")
		return nil, nil
	})
	defer restore()

	request := httptest.NewRequest(http.MethodPost, "/api/admin/ops/mysql-canary-import", strings.NewReader(`{"external_org_id":"10047","import_sql":"-- Scope external_org_id: 10047"}`))
	recorder := httptest.NewRecorder()

	NewHandler().ServeHTTP(recorder, request)

	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("expected status %d, got %d body=%s", http.StatusBadRequest, recorder.Code, recorder.Body.String())
	}
}

func TestMySQLCanaryImportEndpointRejectsOtherStoreExternalOrgID(t *testing.T) {
	t.Setenv("OPS_ENABLED", "true")
	restore := setMySQLCanaryImportRunnerForTest(func(ctx context.Context, request mysqlCanaryImportRunRequest) (*mysqlCanaryImportRunResult, error) {
		t.Fatal("invalid import request should not call runner")
		return nil, nil
	})
	defer restore()

	body := `{"import_sql":"-- Scope external_org_id: 10030\ninsert into ` + "`tb_stores`" + ` (` + "`external_org_id`" + `) values ('10047');"}`
	request := httptest.NewRequest(http.MethodPost, "/api/admin/ops/mysql-canary-import", strings.NewReader(body))
	recorder := httptest.NewRecorder()

	NewHandler().ServeHTTP(recorder, request)

	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("expected status %d, got %d body=%s", http.StatusBadRequest, recorder.Code, recorder.Body.String())
	}
}

func TestMySQLCanaryValidateEndpointRunsReadOnlySummaryForAdmin(t *testing.T) {
	t.Setenv("OPS_ENABLED", "true")
	restore := setMySQLCanaryValidateRunnerForTest(func(ctx context.Context, externalOrgID string) (*mysqlCanaryValidateResult, error) {
		if externalOrgID != "10030" {
			t.Fatalf("unexpected external org id %q", externalOrgID)
		}
		return &mysqlCanaryValidateResult{
			Summary: mysqlCanaryImportSummary{
				StoreCount:        1,
				RecorderCount:     1,
				ChannelCount:      4,
				SnapshotCount:     4,
				OperationLogCount: 6,
				UserCount:         6,
			},
			Warnings: []string{"read-only validation"},
		}, nil
	})
	defer restore()

	request := httptest.NewRequest(http.MethodGet, "/api/admin/ops/mysql-canary-validate?external_org_id=10030", nil)
	recorder := httptest.NewRecorder()

	NewHandler().ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d body=%s", http.StatusOK, recorder.Code, recorder.Body.String())
	}
	var response mysqlCanaryValidateResponse
	if err := json.NewDecoder(recorder.Body).Decode(&response); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if !response.OK || response.ExternalOrgID != "10030" || response.Summary.ChannelCount != 4 {
		t.Fatalf("unexpected response: %#v", response)
	}
}

func TestMySQLCanaryValidateEndpointRejectsNonCanaryScope(t *testing.T) {
	t.Setenv("OPS_ENABLED", "true")
	restore := setMySQLCanaryValidateRunnerForTest(func(ctx context.Context, externalOrgID string) (*mysqlCanaryValidateResult, error) {
		t.Fatal("invalid validate request should not call runner")
		return nil, nil
	})
	defer restore()

	request := httptest.NewRequest(http.MethodGet, "/api/admin/ops/mysql-canary-validate?external_org_id=10047", nil)
	recorder := httptest.NewRecorder()

	NewHandler().ServeHTTP(recorder, request)

	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("expected status %d, got %d body=%s", http.StatusBadRequest, recorder.Code, recorder.Body.String())
	}
}

func TestMySQLCanaryValidateEndpointAllowsConfiguredScope(t *testing.T) {
	t.Setenv("OPS_ENABLED", "true")
	t.Setenv("OPS_MIGRATION_ALLOWED_EXTERNAL_ORG_IDS", "10030,10047")
	restore := setMySQLCanaryValidateRunnerForTest(func(ctx context.Context, externalOrgID string) (*mysqlCanaryValidateResult, error) {
		if externalOrgID != "10047" {
			t.Fatalf("unexpected external org id: %s", externalOrgID)
		}
		return &mysqlCanaryValidateResult{
			Summary: mysqlCanaryImportSummary{StoreCount: 1},
		}, nil
	})
	defer restore()

	request := httptest.NewRequest(http.MethodGet, "/api/admin/ops/mysql-canary-validate?external_org_id=10047", nil)
	recorder := httptest.NewRecorder()

	NewHandler().ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d body=%s", http.StatusOK, recorder.Code, recorder.Body.String())
	}
}

func TestMySQLAssetInventoryEndpointReturnsManifestCSV(t *testing.T) {
	t.Setenv("OPS_ENABLED", "true")
	restore := setMySQLAssetInventoryRunnerForTest(func(ctx context.Context, request mysqlAssetInventoryRunRequest) (*mysqlAssetInventoryRunResult, error) {
		if request.ExternalOrgID != "10030" {
			t.Fatalf("unexpected request: %#v", request)
		}
		return &mysqlAssetInventoryRunResult{
			Summary:     mysqlAssetInventorySummary{Total: 2, Pending: 1, Skipped: 1, Sensitive: 1, SnapshotRows: 2},
			ManifestCSV: "logical_key,target_oss_key,suggested_migration_status\nchannel-snapshots/a.jpg,channel-snapshots/a.jpg,pending\n",
			Warnings:    []string{"read-only inventory"},
		}, nil
	})
	defer restore()

	request := httptest.NewRequest(http.MethodGet, "/api/admin/ops/mysql-asset-inventory?external_org_id=10030", nil)
	recorder := httptest.NewRecorder()

	NewHandler().ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d body=%s", http.StatusOK, recorder.Code, recorder.Body.String())
	}
	var response mysqlAssetInventoryResponse
	if err := json.NewDecoder(recorder.Body).Decode(&response); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if !response.OK || response.Summary.Pending != 1 || !strings.Contains(response.ManifestCSV, "channel-snapshots/a.jpg") {
		t.Fatalf("unexpected response: %#v", response)
	}
}

func TestMySQLAssetInventoryEndpointRejectsNonCanaryApplyScope(t *testing.T) {
	t.Setenv("OPS_ENABLED", "true")
	restore := setMySQLAssetInventoryRunnerForTest(func(ctx context.Context, request mysqlAssetInventoryRunRequest) (*mysqlAssetInventoryRunResult, error) {
		t.Fatal("invalid inventory request should not call runner")
		return nil, nil
	})
	defer restore()

	request := httptest.NewRequest(http.MethodGet, "/api/admin/ops/mysql-asset-inventory?external_org_id=10047", nil)
	recorder := httptest.NewRecorder()

	NewHandler().ServeHTTP(recorder, request)

	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("expected status %d, got %d body=%s", http.StatusBadRequest, recorder.Code, recorder.Body.String())
	}
}

func TestMySQLAssetInventoryEndpointAllowsConfiguredScope(t *testing.T) {
	t.Setenv("OPS_ENABLED", "true")
	t.Setenv("OPS_MIGRATION_ALLOWED_EXTERNAL_ORG_IDS", "10030,10047")
	restore := setMySQLAssetInventoryRunnerForTest(func(ctx context.Context, request mysqlAssetInventoryRunRequest) (*mysqlAssetInventoryRunResult, error) {
		if request.ExternalOrgID != "10047" {
			t.Fatalf("unexpected request: %#v", request)
		}
		return &mysqlAssetInventoryRunResult{
			Summary: mysqlAssetInventorySummary{Total: 1, Pending: 1},
		}, nil
	})
	defer restore()

	request := httptest.NewRequest(http.MethodGet, "/api/admin/ops/mysql-asset-inventory?external_org_id=10047", nil)
	recorder := httptest.NewRecorder()

	NewHandler().ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d body=%s", http.StatusOK, recorder.Code, recorder.Body.String())
	}
}

func TestBuildMySQLAssetInventoryUsesLatestSnapshotPerChannel(t *testing.T) {
	rows := []mysqlAssetInventoryRawRow{
		{SourceTable: "tb_channel_snapshots", SourceID: "1", SourceColumn: "thumbnail_path", AssetRole: "snapshot_thumbnail", ExternalOrgID: "10030", ChannelID: "1540", OldPath: "/api/store-space/channel-snapshots/old-1.jpg", SourceKey: "/api/store-space/channel-snapshots/old-1.jpg", ExpectedContentType: "image/jpeg", Sensitivity: "sensitive"},
		{SourceTable: "tb_channel_snapshots", SourceID: "1", SourceColumn: "full_image_path", AssetRole: "snapshot_full_image", ExternalOrgID: "10030", ChannelID: "1540", OldPath: "/api/store-space/channel-snapshots/old-1.jpg", SourceKey: "/api/store-space/channel-snapshots/old-1.jpg", ExpectedContentType: "image/jpeg", Sensitivity: "sensitive"},
		{SourceTable: "tb_channel_snapshots", SourceID: "2", SourceColumn: "thumbnail_path", AssetRole: "snapshot_thumbnail", ExternalOrgID: "10030", ChannelID: "1540", OldPath: "/api/store-space/channel-snapshots/new-1.jpg", SourceKey: "/api/store-space/channel-snapshots/new-1.jpg", ExpectedContentType: "image/jpeg", Sensitivity: "sensitive"},
		{SourceTable: "tb_channel_snapshots", SourceID: "2", SourceColumn: "full_image_path", AssetRole: "snapshot_full_image", ExternalOrgID: "10030", ChannelID: "1540", OldPath: "/api/store-space/channel-snapshots/new-1.jpg", SourceKey: "/api/store-space/channel-snapshots/new-1.jpg", ExpectedContentType: "image/jpeg", Sensitivity: "sensitive"},
		{SourceTable: "tb_channel_snapshots", SourceID: "3", SourceColumn: "thumbnail_path", AssetRole: "snapshot_thumbnail", ExternalOrgID: "10030", ChannelID: "1541", OldPath: "/api/store-space/channel-snapshots/old-2.jpg", SourceKey: "/api/store-space/channel-snapshots/old-2.jpg", ExpectedContentType: "image/jpeg", Sensitivity: "sensitive"},
		{SourceTable: "tb_channel_snapshots", SourceID: "3", SourceColumn: "full_image_path", AssetRole: "snapshot_full_image", ExternalOrgID: "10030", ChannelID: "1541", OldPath: "/api/store-space/channel-snapshots/old-2.jpg", SourceKey: "/api/store-space/channel-snapshots/old-2.jpg", ExpectedContentType: "image/jpeg", Sensitivity: "sensitive"},
		{SourceTable: "tb_channel_snapshots", SourceID: "4", SourceColumn: "thumbnail_path", AssetRole: "snapshot_thumbnail", ExternalOrgID: "10030", ChannelID: "1541", OldPath: "/api/store-space/channel-snapshots/new-2.jpg", SourceKey: "/api/store-space/channel-snapshots/new-2.jpg", ExpectedContentType: "image/jpeg", Sensitivity: "sensitive"},
		{SourceTable: "tb_channel_snapshots", SourceID: "4", SourceColumn: "full_image_path", AssetRole: "snapshot_full_image", ExternalOrgID: "10030", ChannelID: "1541", OldPath: "/api/store-space/channel-snapshots/new-2.jpg", SourceKey: "/api/store-space/channel-snapshots/new-2.jpg", ExpectedContentType: "image/jpeg", Sensitivity: "sensitive"},
	}
	result, err := buildMySQLAssetInventory(rows, nil)
	if err != nil {
		t.Fatalf("buildMySQLAssetInventory: %v", err)
	}
	if result.Summary.Total != 4 || result.Summary.SnapshotRows != 4 || result.Summary.Pending != 4 {
		t.Fatalf("unexpected summary: %#v", result.Summary)
	}
	if strings.Contains(result.ManifestCSV, "old-1.jpg") || strings.Contains(result.ManifestCSV, "old-2.jpg") {
		t.Fatalf("manifest should not include stale snapshots:\n%s", result.ManifestCSV)
	}
	if !strings.Contains(result.ManifestCSV, "new-1.jpg") || !strings.Contains(result.ManifestCSV, "new-2.jpg") {
		t.Fatalf("manifest should include latest snapshots:\n%s", result.ManifestCSV)
	}
}

func TestBuildMySQLAssetInventorySkipsAlreadyMigratedAssets(t *testing.T) {
	rows := []mysqlAssetInventoryRawRow{
		{SourceTable: "tb_channel_snapshots", SourceID: "1", SourceColumn: "thumbnail_path", AssetRole: "snapshot_thumbnail", ExternalOrgID: "10030", OldPath: "/api/store-space/channel-snapshots/a.jpg", SourceKey: "/api/store-space/channel-snapshots/a.jpg", ExpectedContentType: "image/jpeg", Sensitivity: "sensitive"},
		{SourceTable: "tb_channel_snapshots", SourceID: "1", SourceColumn: "full_image_path", AssetRole: "snapshot_full_image", ExternalOrgID: "10030", OldPath: "/api/store-space/channel-snapshots/a.jpg", SourceKey: "/api/store-space/channel-snapshots/a.jpg", ExpectedContentType: "image/jpeg", Sensitivity: "sensitive"},
	}
	result, err := buildMySQLAssetInventory(rows, map[string]mysqlAssetState{
		"channel-snapshots/a.jpg": {
			MigrationStatus: "migrated",
			StorageProvider: "oss",
			Bucket:          "sy-camera-erzhuang-project",
			StorageKey:      "channel-snapshots/a.jpg",
		},
	})
	if err != nil {
		t.Fatalf("buildMySQLAssetInventory: %v", err)
	}
	if result.Summary.Total != 2 || result.Summary.Pending != 0 || result.Summary.Skipped != 2 {
		t.Fatalf("unexpected summary: %#v", result.Summary)
	}
	if strings.Contains(result.ManifestCSV, ",pending,") {
		t.Fatalf("already migrated manifest rows should not remain pending:\n%s", result.ManifestCSV)
	}
	if !strings.Contains(result.ManifestCSV, "already_migrated") {
		t.Fatalf("manifest should explain migrated skip reason:\n%s", result.ManifestCSV)
	}
}

func TestBuildMySQLAssetInventoryNormalizesSnapshotProxyPathsAndDuplicates(t *testing.T) {
	rows := []mysqlAssetInventoryRawRow{
		{SourceTable: "tb_channel_snapshots", SourceID: "1", SourceColumn: "thumbnail_path", AssetRole: "snapshot_thumbnail", ExternalOrgID: "10030", OldPath: "/api/store-space/channel-snapshots/a.jpg", SourceKey: "/api/store-space/channel-snapshots/a.jpg", ExpectedContentType: "image/jpeg", Sensitivity: "sensitive"},
		{SourceTable: "tb_channel_snapshots", SourceID: "1", SourceColumn: "full_image_path", AssetRole: "snapshot_full_image", ExternalOrgID: "10030", OldPath: "/api/store-space/channel-snapshots/a.jpg", SourceKey: "/api/store-space/channel-snapshots/a.jpg", ExpectedContentType: "image/jpeg", Sensitivity: "sensitive"},
		{SourceTable: "tb_channel_snapshots", SourceID: "2", SourceColumn: "thumbnail_path", AssetRole: "snapshot_thumbnail", ExternalOrgID: "10030", OldPath: "https://example.com/signed.jpg", SourceKey: "https://example.com/signed.jpg", ExpectedContentType: "image/jpeg", Sensitivity: "sensitive"},
	}
	result, err := buildMySQLAssetInventory(rows, nil)
	if err != nil {
		t.Fatalf("buildMySQLAssetInventory: %v", err)
	}
	if result.Summary.Total != 3 || result.Summary.Pending != 2 || result.Summary.Skipped != 1 || result.Summary.DuplicateRefs != 2 {
		t.Fatalf("unexpected summary: %#v", result.Summary)
	}
	if !strings.Contains(result.ManifestCSV, "channel-snapshots/a.jpg") || !strings.Contains(result.ManifestCSV, "remote_http_url") {
		t.Fatalf("unexpected manifest csv:\n%s", result.ManifestCSV)
	}
}

func TestNormalizeOpsExportOrgIDs(t *testing.T) {
	got := normalizeOpsExportOrgIDs("10047, 10030,10047,,")
	want := []string{"10047", "10030"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("normalizeOpsExportOrgIDs()=%v, want %v", got, want)
	}
}

func TestOSSSmokeEndpointRequiresAdminPermission(t *testing.T) {
	privateKey := newTestRSAKey(t)
	t.Setenv("OPS_ENABLED", "true")
	t.Setenv("SSO_ENABLED", "true")
	t.Setenv("SSO_JWT_PUBLIC_KEY", publicKeyPEM(t, &privateKey.PublicKey))
	restore := setOSSSmokeRunnerForTest(func(ctx context.Context) (*ossSmokeResult, error) {
		t.Fatal("viewer should not call smoke runner")
		return nil, nil
	})
	defer restore()
	store := NewMemoryStore()
	if err := store.setAuthUserForTest(AuthUserRecord{
		ID:      99,
		Email:   "viewer@example.com",
		Role:    RoleViewer,
		Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}

	request := httptest.NewRequest(http.MethodPost, "/api/admin/ops/oss-smoke", nil)
	request.AddCookie(&http.Cookie{Name: "sy_sso_token", Value: signAPISIXSSOToken(t, privateKey, map[string]any{
		"data": map[string]any{
			"display": "只读用户",
			"mail":    "viewer@example.com",
		},
		"exp": time.Now().Add(time.Hour).Unix(),
		"sub": "lite.sy.soyoung.com",
	})})
	recorder := httptest.NewRecorder()

	handler := NewHandlerWithStore(store)
	request.AddCookie(loginTestSession(t, handler, request))
	handler.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusForbidden {
		t.Fatalf("expected status %d, got %d body=%s", http.StatusForbidden, recorder.Code, recorder.Body.String())
	}
}

func TestOSSSmokeEndpointSanitizesFailureDetails(t *testing.T) {
	t.Setenv("OPS_ENABLED", "true")
	restore := setOSSSmokeRunnerForTest(func(ctx context.Context) (*ossSmokeResult, error) {
		return nil, errors.New("Authorization=abc OSS_ACCESS_KEY_SECRET=very-secret Signature=bad StringToSign=hidden endpoint failed")
	})
	defer restore()

	request := httptest.NewRequest(http.MethodPost, "/api/admin/ops/oss-smoke", nil)
	recorder := httptest.NewRecorder()

	NewHandler().ServeHTTP(recorder, request)

	if recorder.Code != http.StatusBadGateway {
		t.Fatalf("expected status %d, got %d body=%s", http.StatusBadGateway, recorder.Code, recorder.Body.String())
	}
	body := recorder.Body.String()
	for _, sensitive := range []string{"Authorization", "OSS_ACCESS_KEY_SECRET", "very-secret", "Signature", "StringToSign"} {
		if strings.Contains(body, sensitive) {
			t.Fatalf("expected response to redact %q, got %s", sensitive, body)
		}
	}
	if !strings.Contains(body, "oss smoke failed") {
		t.Fatalf("expected generic smoke failure body, got %s", body)
	}
}

func TestAssetMigrationEndpointHiddenUnlessOpsEnabled(t *testing.T) {
	called := false
	restore := setAssetMigrationRunnerForTest(func(ctx context.Context, request assetMigrationRunRequest) (*assetMigrationRunResult, error) {
		called = true
		return &assetMigrationRunResult{}, nil
	})
	defer restore()

	request := httptest.NewRequest(http.MethodPost, "/api/admin/ops/asset-migrate", strings.NewReader(`{"manifest_csv":"x"}`))
	recorder := httptest.NewRecorder()

	NewHandler().ServeHTTP(recorder, request)

	if recorder.Code != http.StatusNotFound {
		t.Fatalf("expected status %d, got %d body=%s", http.StatusNotFound, recorder.Code, recorder.Body.String())
	}
	if called {
		t.Fatal("expected disabled ops endpoint not to call migration runner")
	}
}

func TestAssetMigrationEndpointRunsDryRunForAdmin(t *testing.T) {
	t.Setenv("OPS_ENABLED", "true")
	restore := setAssetMigrationRunnerForTest(func(ctx context.Context, request assetMigrationRunRequest) (*assetMigrationRunResult, error) {
		if request.Apply {
			t.Fatal("expected dry-run request")
		}
		if request.ExternalOrgID != "10030" || request.MaxRows != defaultOpsMigrationMaxRows {
			t.Fatalf("unexpected request defaults: %#v", request)
		}
		return &assetMigrationRunResult{
			Summary: assetmigration.Summary{Total: 2, WouldCopy: 1, Skipped: 1},
			Results: []assetmigration.RowResult{
				{
					Action: "would_copy",
					Row: assetmigration.ManifestRow{
						ExternalOrgID: "10030",
						LogicalKey:    "channel-snapshots/sample.jpg",
						TargetOSSKey:  "channel-snapshots/sample.jpg",
					},
				},
				{
					Action: "skipped",
					Error:  "duplicate_logical_key",
					Row: assetmigration.ManifestRow{
						ExternalOrgID:  "10030",
						LogicalKey:     "channel-snapshots/sample.jpg",
						TargetOSSKey:   "channel-snapshots/sample.jpg",
						LogicalKeyRank: 2,
					},
				},
			},
			ResultCSV: "action,external_org_id,logical_key,target_oss_key,bytes,content_type,error\nwould_copy,10030,channel-snapshots/sample.jpg,channel-snapshots/sample.jpg,0,,\n",
			Warnings:  []string{"check pending rows"},
		}, nil
	})
	defer restore()

	request := httptest.NewRequest(http.MethodPost, "/api/admin/ops/asset-migrate", strings.NewReader(`{"manifest_csv":"logical_key,target_oss_key,suggested_migration_status\nchannel-snapshots/sample.jpg,channel-snapshots/sample.jpg,pending\n"}`))
	recorder := httptest.NewRecorder()

	NewHandler().ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d body=%s", http.StatusOK, recorder.Code, recorder.Body.String())
	}
	var response assetMigrationResponse
	if err := json.NewDecoder(recorder.Body).Decode(&response); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if !response.OK || response.Apply || response.Summary.WouldCopy != 1 || len(response.Results) != 2 {
		t.Fatalf("unexpected migration response: %#v", response)
	}
	if response.ResultSQL != "" {
		t.Fatalf("dry-run should not return result SQL: %s", response.ResultSQL)
	}
}

func TestAssetMigrationEndpointLimitsApplyScope(t *testing.T) {
	t.Setenv("OPS_ENABLED", "true")
	restore := setAssetMigrationRunnerForTest(func(ctx context.Context, request assetMigrationRunRequest) (*assetMigrationRunResult, error) {
		t.Fatal("invalid apply request should not call runner")
		return nil, nil
	})
	defer restore()

	request := httptest.NewRequest(http.MethodPost, "/api/admin/ops/asset-migrate", strings.NewReader(`{"manifest_csv":"logical_key,target_oss_key,suggested_migration_status\nx,x,pending\n","external_org_id":"10047","apply":true}`))
	recorder := httptest.NewRecorder()

	NewHandler().ServeHTTP(recorder, request)

	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("expected status %d, got %d body=%s", http.StatusBadRequest, recorder.Code, recorder.Body.String())
	}
}

func TestAssetMigrationEndpointAllowsConfiguredApplyScope(t *testing.T) {
	t.Setenv("OPS_ENABLED", "true")
	t.Setenv("OPS_MIGRATION_ALLOWED_EXTERNAL_ORG_IDS", "10030,10047")
	restore := setAssetMigrationRunnerForTest(func(ctx context.Context, request assetMigrationRunRequest) (*assetMigrationRunResult, error) {
		if request.ExternalOrgID != "10047" || !request.Apply {
			t.Fatalf("unexpected request: %#v", request)
		}
		return &assetMigrationRunResult{
			Summary:   assetmigration.Summary{Total: 1, Copied: 1},
			ResultCSV: "action,external_org_id,logical_key,target_oss_key,bytes,content_type,error\ncopied,10047,x,x,1,image/jpeg,\n",
		}, nil
	})
	defer restore()

	request := httptest.NewRequest(http.MethodPost, "/api/admin/ops/asset-migrate", strings.NewReader(`{"manifest_csv":"logical_key,target_oss_key,suggested_migration_status\nx,x,pending\n","external_org_id":"10047","apply":true}`))
	recorder := httptest.NewRecorder()

	NewHandler().ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d body=%s", http.StatusOK, recorder.Code, recorder.Body.String())
	}
}

func TestAssetMigrationEndpointReturnsSanitizedApplySQL(t *testing.T) {
	t.Setenv("OPS_ENABLED", "true")
	restore := setAssetMigrationRunnerForTest(func(ctx context.Context, request assetMigrationRunRequest) (*assetMigrationRunResult, error) {
		if !request.Apply || request.BatchID != "stage-a-test" {
			t.Fatalf("unexpected apply request: %#v", request)
		}
		return &assetMigrationRunResult{
			Summary: assetmigration.Summary{Total: 1, Copied: 1},
			Results: []assetmigration.RowResult{
				{
					Action:      "copied",
					Bytes:       12,
					ContentType: "image/jpeg",
					Row: assetmigration.ManifestRow{
						ExternalOrgID: "10030",
						LogicalKey:    "channel-snapshots/sample.jpg",
						TargetOSSKey:  "channel-snapshots/sample.jpg",
					},
				},
			},
			ResultCSV: "action,external_org_id,logical_key,target_oss_key,bytes,content_type,error\ncopied,10030,channel-snapshots/sample.jpg,channel-snapshots/sample.jpg,12,image/jpeg,\n",
			ResultSQL: "update tb_asset_objects set storage_provider = 'oss' where logical_key_hash = sha2('channel-snapshots/sample.jpg', 256);\n",
		}, nil
	})
	defer restore()

	body := fmt.Sprintf(`{"manifest_csv":%q,"apply":true,"batch_id":"stage-a-test"}`, "logical_key,target_oss_key,suggested_migration_status\nchannel-snapshots/sample.jpg,channel-snapshots/sample.jpg,pending\n")
	request := httptest.NewRequest(http.MethodPost, "/api/admin/ops/asset-migrate", strings.NewReader(body))
	recorder := httptest.NewRecorder()

	NewHandler().ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d body=%s", http.StatusOK, recorder.Code, recorder.Body.String())
	}
	responseBody := recorder.Body.String()
	for _, sensitive := range []string{"Authorization", "OSS_ACCESS_KEY_SECRET", "very-secret", "Signature", "StringToSign"} {
		if strings.Contains(responseBody, sensitive) {
			t.Fatalf("expected response to redact %q, got %s", sensitive, responseBody)
		}
	}
	if !strings.Contains(responseBody, "update tb_asset_objects") {
		t.Fatalf("expected result SQL in response, got %s", responseBody)
	}
}

func TestAssetStateBackfillEndpointUpsertsCopiedRows(t *testing.T) {
	t.Setenv("OPS_ENABLED", "true")
	restore := setAssetStateBackfillRunnerForTest(func(ctx context.Context, request assetStateBackfillRunRequest) (*assetStateBackfillRunResult, error) {
		if request.ExternalOrgID != "10030" || request.BatchID != "canary-test" {
			t.Fatalf("unexpected request: %#v", request)
		}
		if !strings.Contains(request.ManifestCSV, "channel-snapshots/sample.jpg") || !strings.Contains(request.ResultCSV, "copied") {
			t.Fatalf("unexpected payload: %#v", request)
		}
		return &assetStateBackfillRunResult{
			Summary:  assetStateBackfillSummary{Total: 1, Migrated: 1, Upserted: 1},
			Warnings: []string{"idempotent backfill"},
		}, nil
	})
	defer restore()

	body := `{
		"external_org_id":"10030",
		"batch_id":"canary-test",
		"manifest_csv":"logical_key,target_oss_key,suggested_migration_status,logical_key_rank\nchannel-snapshots/sample.jpg,channel-snapshots/sample.jpg,pending,1\n",
		"result_csv":"action,external_org_id,logical_key,target_oss_key,bytes,content_type,error\ncopied,10030,channel-snapshots/sample.jpg,channel-snapshots/sample.jpg,12,image/jpeg,\n"
	}`
	request := httptest.NewRequest(http.MethodPost, "/api/admin/ops/asset-state-backfill", strings.NewReader(body))
	recorder := httptest.NewRecorder()

	NewHandler().ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d body=%s", http.StatusOK, recorder.Code, recorder.Body.String())
	}
	var response assetStateBackfillResponse
	if err := json.NewDecoder(recorder.Body).Decode(&response); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if !response.OK || response.Summary.Migrated != 1 || response.Summary.Upserted != 1 {
		t.Fatalf("unexpected response: %#v", response)
	}
}

func TestAssetStateBackfillEndpointLimitsScope(t *testing.T) {
	t.Setenv("OPS_ENABLED", "true")
	restore := setAssetStateBackfillRunnerForTest(func(ctx context.Context, request assetStateBackfillRunRequest) (*assetStateBackfillRunResult, error) {
		t.Fatal("invalid backfill request should not call runner")
		return nil, nil
	})
	defer restore()

	request := httptest.NewRequest(http.MethodPost, "/api/admin/ops/asset-state-backfill", strings.NewReader(`{"external_org_id":"10047","manifest_csv":"x","result_csv":"x"}`))
	recorder := httptest.NewRecorder()

	NewHandler().ServeHTTP(recorder, request)

	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("expected status %d, got %d body=%s", http.StatusBadRequest, recorder.Code, recorder.Body.String())
	}
}

func TestAssetStateBackfillEndpointAllowsConfiguredScope(t *testing.T) {
	t.Setenv("OPS_ENABLED", "true")
	t.Setenv("OPS_MIGRATION_ALLOWED_EXTERNAL_ORG_IDS", "10030,10047")
	restore := setAssetStateBackfillRunnerForTest(func(ctx context.Context, request assetStateBackfillRunRequest) (*assetStateBackfillRunResult, error) {
		if request.ExternalOrgID != "10047" {
			t.Fatalf("unexpected request: %#v", request)
		}
		return &assetStateBackfillRunResult{
			Summary: assetStateBackfillSummary{Total: 1, Migrated: 1, Upserted: 1},
		}, nil
	})
	defer restore()

	request := httptest.NewRequest(http.MethodPost, "/api/admin/ops/asset-state-backfill", strings.NewReader(`{"external_org_id":"10047","manifest_csv":"logical_key,target_oss_key,suggested_migration_status,logical_key_rank\nx,x,pending,1\n","result_csv":"action,external_org_id,logical_key,target_oss_key,bytes,content_type,error\ncopied,10047,x,x,1,image/jpeg,\n"}`))
	recorder := httptest.NewRecorder()

	NewHandler().ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d body=%s", http.StatusOK, recorder.Code, recorder.Body.String())
	}
}

func TestStageASourceSampleEndpointHiddenUnlessOpsEnabled(t *testing.T) {
	called := false
	restore := setStageASourceSampleRunnerForTest(func(ctx context.Context, action string) (*stageASourceSampleResult, error) {
		called = true
		return &stageASourceSampleResult{}, nil
	})
	defer restore()

	request := httptest.NewRequest(http.MethodPost, "/api/admin/ops/stage-a-source-sample", strings.NewReader(`{"action":"seed"}`))
	recorder := httptest.NewRecorder()

	NewHandler().ServeHTTP(recorder, request)

	if recorder.Code != http.StatusNotFound {
		t.Fatalf("expected status %d, got %d body=%s", http.StatusNotFound, recorder.Code, recorder.Body.String())
	}
	if called {
		t.Fatal("expected disabled ops endpoint not to call source sample runner")
	}
}

func TestStageASourceSampleEndpointSeedsFixedSampleForAdmin(t *testing.T) {
	t.Setenv("OPS_ENABLED", "true")
	restore := setStageASourceSampleRunnerForTest(func(ctx context.Context, action string) (*stageASourceSampleResult, error) {
		if action != "seed" {
			t.Fatalf("unexpected action %q", action)
		}
		return &stageASourceSampleResult{
			Key:         "channel-snapshots/stage-a-10030-channel-1.jpg",
			Action:      "seeded",
			Bytes:       128,
			ContentType: "image/jpeg",
		}, nil
	})
	defer restore()

	request := httptest.NewRequest(http.MethodPost, "/api/admin/ops/stage-a-source-sample", strings.NewReader(`{"action":"seed"}`))
	recorder := httptest.NewRecorder()

	NewHandler().ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d body=%s", http.StatusOK, recorder.Code, recorder.Body.String())
	}
	var response stageASourceSampleResponse
	if err := json.NewDecoder(recorder.Body).Decode(&response); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if !response.OK || response.Action != "seeded" || response.Key != "channel-snapshots/stage-a-10030-channel-1.jpg" || response.Bytes != 128 {
		t.Fatalf("unexpected response: %#v", response)
	}
}

func TestStageASourceSampleEndpointCleansFixedSampleForAdmin(t *testing.T) {
	t.Setenv("OPS_ENABLED", "true")
	restore := setStageASourceSampleRunnerForTest(func(ctx context.Context, action string) (*stageASourceSampleResult, error) {
		if action != "cleanup" {
			t.Fatalf("unexpected action %q", action)
		}
		return &stageASourceSampleResult{
			Key:    "channel-snapshots/stage-a-10030-channel-1.jpg",
			Action: "cleaned",
		}, nil
	})
	defer restore()

	request := httptest.NewRequest(http.MethodPost, "/api/admin/ops/stage-a-source-sample", strings.NewReader(`{"action":"cleanup"}`))
	recorder := httptest.NewRecorder()

	NewHandler().ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d body=%s", http.StatusOK, recorder.Code, recorder.Body.String())
	}
	var response stageASourceSampleResponse
	if err := json.NewDecoder(recorder.Body).Decode(&response); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if !response.OK || response.Action != "cleaned" || response.Key != "channel-snapshots/stage-a-10030-channel-1.jpg" {
		t.Fatalf("unexpected response: %#v", response)
	}
}

func TestStageASourceSampleEndpointRejectsUnknownAction(t *testing.T) {
	t.Setenv("OPS_ENABLED", "true")
	restore := setStageASourceSampleRunnerForTest(func(ctx context.Context, action string) (*stageASourceSampleResult, error) {
		t.Fatal("invalid action should not call runner")
		return nil, nil
	})
	defer restore()

	request := httptest.NewRequest(http.MethodPost, "/api/admin/ops/stage-a-source-sample", strings.NewReader(`{"action":"full-migrate"}`))
	recorder := httptest.NewRecorder()

	NewHandler().ServeHTTP(recorder, request)

	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("expected status %d, got %d body=%s", http.StatusBadRequest, recorder.Code, recorder.Body.String())
	}
}

func TestStageATargetSampleEndpointHiddenUnlessOpsEnabled(t *testing.T) {
	called := false
	restore := setStageATargetSampleRunnerForTest(func(ctx context.Context) (*stageATargetSampleResult, error) {
		called = true
		return &stageATargetSampleResult{}, nil
	})
	defer restore()

	request := httptest.NewRequest(http.MethodPost, "/api/admin/ops/stage-a-target-sample", strings.NewReader(`{"action":"cleanup"}`))
	recorder := httptest.NewRecorder()

	NewHandler().ServeHTTP(recorder, request)

	if recorder.Code != http.StatusNotFound {
		t.Fatalf("expected status %d, got %d body=%s", http.StatusNotFound, recorder.Code, recorder.Body.String())
	}
	if called {
		t.Fatal("expected disabled ops endpoint not to call target sample runner")
	}
}

func TestStageATargetSampleEndpointCleansFixedOSSSampleForAdmin(t *testing.T) {
	t.Setenv("OPS_ENABLED", "true")
	restore := setStageATargetSampleRunnerForTest(func(ctx context.Context) (*stageATargetSampleResult, error) {
		return &stageATargetSampleResult{
			Action: "cleaned",
			Key:    "channel-snapshots/stage-a-10030-channel-1.jpg",
		}, nil
	})
	defer restore()

	request := httptest.NewRequest(http.MethodPost, "/api/admin/ops/stage-a-target-sample", strings.NewReader(`{"action":"cleanup"}`))
	recorder := httptest.NewRecorder()

	NewHandler().ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d body=%s", http.StatusOK, recorder.Code, recorder.Body.String())
	}
	var response stageATargetSampleResponse
	if err := json.NewDecoder(recorder.Body).Decode(&response); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if !response.OK || response.Action != "cleaned" || response.Key != "channel-snapshots/stage-a-10030-channel-1.jpg" {
		t.Fatalf("unexpected response: %#v", response)
	}
}

func TestStageATargetSampleEndpointRejectsUnknownAction(t *testing.T) {
	t.Setenv("OPS_ENABLED", "true")
	restore := setStageATargetSampleRunnerForTest(func(ctx context.Context) (*stageATargetSampleResult, error) {
		t.Fatal("invalid action should not call runner")
		return nil, nil
	})
	defer restore()

	request := httptest.NewRequest(http.MethodPost, "/api/admin/ops/stage-a-target-sample", strings.NewReader(`{"action":"seed"}`))
	recorder := httptest.NewRecorder()

	NewHandler().ServeHTTP(recorder, request)

	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("expected status %d, got %d body=%s", http.StatusBadRequest, recorder.Code, recorder.Body.String())
	}
}

func TestAuthMeRejectsUnprovisionedSSOUser(t *testing.T) {
	privateKey := newTestRSAKey(t)
	t.Setenv("SSO_ENABLED", "true")
	t.Setenv("SSO_JWT_PUBLIC_KEY", publicKeyPEM(t, &privateKey.PublicKey))

	request := httptest.NewRequest(http.MethodGet, "/api/auth/me", nil)
	request.AddCookie(&http.Cookie{Name: "sy_sso_token", Value: signAPISIXSSOToken(t, privateKey, map[string]any{
		"data": map[string]any{
			"display":  "未授权用户",
			"mail":     "unknown@soyoung.com",
			"username": "unknown",
		},
		"exp": time.Now().Add(time.Hour).Unix(),
		"sub": "lite.sy.soyoung.com",
	})})
	recorder := httptest.NewRecorder()

	NewHandler().ServeHTTP(recorder, request)

	if recorder.Code != http.StatusForbidden {
		t.Fatalf("expected status %d, got %d", http.StatusForbidden, recorder.Code)
	}
	var response AuthResponse
	if err := json.NewDecoder(recorder.Body).Decode(&response); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if response.Authenticated || response.User != nil {
		t.Fatalf("expected rejected auth response, got %#v", response)
	}
}

func TestAuthMeRejectsInvalidAPISIXSSOSignature(t *testing.T) {
	privateKey := newTestRSAKey(t)
	otherKey := newTestRSAKey(t)
	t.Setenv("SSO_ENABLED", "true")
	t.Setenv("SSO_JWT_PUBLIC_KEY", publicKeyPEM(t, &privateKey.PublicKey))

	request := httptest.NewRequest(http.MethodGet, "/api/auth/me", nil)
	request.AddCookie(&http.Cookie{Name: "sy_sso_token", Value: signAPISIXSSOToken(t, otherKey, map[string]any{
		"data": map[string]any{"mail": "sixi@soyoung.com"},
		"exp":  time.Now().Add(time.Hour).Unix(),
		"sub":  "lite.sy.soyoung.com",
	})})
	recorder := httptest.NewRecorder()

	NewHandler().ServeHTTP(recorder, request)

	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("expected status %d, got %d", http.StatusUnauthorized, recorder.Code)
	}
}

func TestAuthMeRejectsExpiredAPISIXSSOJWT(t *testing.T) {
	privateKey := newTestRSAKey(t)
	t.Setenv("SSO_ENABLED", "true")
	t.Setenv("SSO_JWT_PUBLIC_KEY", publicKeyPEM(t, &privateKey.PublicKey))

	request := httptest.NewRequest(http.MethodGet, "/api/auth/me", nil)
	request.AddCookie(&http.Cookie{Name: "sy_sso_token", Value: signAPISIXSSOToken(t, privateKey, map[string]any{
		"data": map[string]any{"mail": "sixi@soyoung.com"},
		"exp":  time.Now().Add(-time.Minute).Unix(),
		"sub":  "lite.sy.soyoung.com",
	})})
	recorder := httptest.NewRecorder()

	NewHandler().ServeHTTP(recorder, request)

	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("expected status %d, got %d", http.StatusUnauthorized, recorder.Code)
	}
}

func TestAuthMeRejectsAPISIXSSOJWTWithoutMail(t *testing.T) {
	privateKey := newTestRSAKey(t)
	t.Setenv("SSO_ENABLED", "true")
	t.Setenv("SSO_JWT_PUBLIC_KEY", publicKeyPEM(t, &privateKey.PublicKey))

	request := httptest.NewRequest(http.MethodGet, "/api/auth/me", nil)
	request.AddCookie(&http.Cookie{Name: "sy_sso_token", Value: signAPISIXSSOToken(t, privateKey, map[string]any{
		"data": map[string]any{"username": "sixi"},
		"exp":  time.Now().Add(time.Hour).Unix(),
		"sub":  "lite.sy.soyoung.com",
	})})
	recorder := httptest.NewRecorder()

	NewHandler().ServeHTTP(recorder, request)

	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("expected status %d, got %d", http.StatusUnauthorized, recorder.Code)
	}
}

func TestAPISIXSSOCallbackUnderConfiguredBasePathRequiresSSO(t *testing.T) {
	t.Setenv("APP_BASE_PATH", "/erzhuang-project")
	t.Setenv("SSO_ENABLED", "true")

	request := httptest.NewRequest(http.MethodGet, "/erzhuang-project/_/auth/callback", nil)
	recorder := httptest.NewRecorder()

	NewHandler().ServeHTTP(recorder, request)

	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("expected status %d, got %d", http.StatusUnauthorized, recorder.Code)
	}
	if recorder.Header().Get("Location") != "" {
		t.Fatalf("unexpected redirect location: %s", recorder.Header().Get("Location"))
	}
	if hasCookie(recorder.Result().Cookies(), authSessionCookieName) {
		t.Fatal("callback without SSO issued a local session")
	}
}

func TestAPISIXSSOLogoutGetUnderConfiguredBasePathRedirectsHome(t *testing.T) {
	t.Setenv("APP_BASE_PATH", "/erzhuang-project")
	t.Setenv("SSO_ENABLED", "true")

	request := httptest.NewRequest(http.MethodGet, "https://lite.sy.soyoung.com/erzhuang-project/logout", nil)
	request.AddCookie(&http.Cookie{Name: "sy_sso_token", Value: "token-value"})
	recorder := httptest.NewRecorder()

	NewHandler().ServeHTTP(recorder, request)

	if recorder.Code != http.StatusFound {
		t.Fatalf("expected status %d, got %d", http.StatusFound, recorder.Code)
	}
	if recorder.Header().Get("Location") != "/erzhuang-project/" {
		t.Fatalf("unexpected redirect location: %s", recorder.Header().Get("Location"))
	}
	cookies := recorder.Result().Cookies()
	if !hasClearedAuthCookie(cookies, "sy_sso_token", "") {
		t.Fatalf("expected logout to clear host-only sso cookie, got %#v", cookies)
	}
	if !hasClearedAuthCookie(cookies, "sy_sso_token", "sy.soyoung.com") {
		t.Fatalf("expected logout to clear parent-domain sso cookie, got %#v", cookies)
	}
}

func TestExplicitChannelSnapshotViewRecordsAudit(t *testing.T) {
	appStore := NewMemoryStore()
	spaceRepo := storespace.NewMemoryStore()
	spaceService := storespace.NewService(spaceRepo)
	_, err := spaceService.CreateStore(context.Background(), storespace.CreateStoreInput{
		City:          "北京",
		Name:          "北京截图审计测试店",
		ExternalOrgID: "10001",
		Recorders:     []storespace.RecorderInput{{DeviceCode: "NVR-1"}},
	})
	if err != nil {
		t.Fatalf("create store: %v", err)
	}
	if _, err := spaceRepo.UpsertRecorderChannel(context.Background(), 1, storespace.ChannelInput{ChannelNo: 1, IsActive: true}); err != nil {
		t.Fatalf("add channel: %v", err)
	}

	handler := NewHandlerWithServices(appStore, designplan.NewService(designplan.NewMemoryStore()), spaceService)
	request := httptest.NewRequest(http.MethodPost, "/api/store-space/stores/1/channels/1/snapshot/view", nil)
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	if response.Code != http.StatusNoContent {
		t.Fatalf("status = %d body = %s", response.Code, response.Body.String())
	}
	page, err := appStore.ListAuditLogs(context.Background(), AuditLogFilter{
		StartAt:  time.Unix(0, 0),
		EndAt:    time.Now().Add(time.Hour),
		PageSize: 100,
	})
	if err != nil {
		t.Fatalf("list audit logs: %v", err)
	}
	if len(page.Items) != 1 {
		t.Fatalf("audit logs = %#v, want one explicit view event", page.Items)
	}
	event := page.Items[0]
	if event.Action != "snapshot.view" || event.EntityType != "channel" || event.EntityID == nil || *event.EntityID != 1 || event.ExternalOrgID != "10001" || event.Result != "success" {
		t.Fatalf("event = %#v", event)
	}
}

func TestAuthLogoutPostKeepsJSONResponse(t *testing.T) {
	request := httptest.NewRequest(http.MethodPost, "/api/auth/logout", nil)
	recorder := httptest.NewRecorder()

	NewHandler().ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, recorder.Code)
	}
	var response map[string]bool
	if err := json.NewDecoder(recorder.Body).Decode(&response); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if !response["ok"] {
		t.Fatalf("unexpected logout response: %#v", response)
	}
}

func hasClearedAuthCookie(cookies []*http.Cookie, name string, domain string) bool {
	for _, cookie := range cookies {
		if cookie.Name == name && cookie.Domain == domain && cookie.Path == "/" && cookie.MaxAge == -1 {
			return true
		}
	}
	return false
}

type failingStore struct{}

func (failingStore) Name() string {
	return "failing"
}

func (failingStore) Ping(ctx context.Context) error {
	return errors.New("ping failed")
}

func (failingStore) ListTasks(ctx context.Context) ([]Task, error) {
	return nil, errors.New("list failed")
}

func (failingStore) GetAIProvider(ctx context.Context) (string, error) {
	return "", errors.New("settings failed")
}

func (failingStore) SetAIProvider(ctx context.Context, provider string) error {
	return errors.New("settings failed")
}

func (failingStore) GetAuthUserByEmail(ctx context.Context, email string) (AuthUserRecord, error) {
	return AuthUserRecord{}, errors.New("auth user failed")
}

func (failingStore) UpdateAuthUserProfile(ctx context.Context, patch AuthUserPatch) (AuthUserRecord, error) {
	return AuthUserRecord{}, errors.New("auth user failed")
}

func (failingStore) ListAuthUsers(ctx context.Context) ([]AuthUserRecord, error) {
	return nil, errors.New("auth user failed")
}

func (failingStore) CreateAuthUser(ctx context.Context, input AuthUserMutation) (AuthUserRecord, error) {
	return AuthUserRecord{}, errors.New("auth user failed")
}

func (failingStore) UpdateAuthUser(ctx context.Context, id int64, input AuthUserMutation) (AuthUserRecord, error) {
	return AuthUserRecord{}, errors.New("auth user failed")
}

func (failingStore) ListMonitorStoreScopeCandidates(ctx context.Context) ([]AuthUserResourceScope, error) {
	return nil, errors.New("auth user failed")
}

func (failingStore) GetUserMonitorStoreScopes(ctx context.Context, userID int64) ([]AuthUserResourceScope, error) {
	return nil, errors.New("auth user failed")
}

func (failingStore) CanUserViewMonitorStore(ctx context.Context, user AuthUserRecord, externalOrgID string) (bool, error) {
	return false, errors.New("auth user failed")
}

func newTestRSAKey(t *testing.T) *rsa.PrivateKey {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate rsa key: %v", err)
	}
	return key
}

func publicKeyPEM(t *testing.T, publicKey *rsa.PublicKey) string {
	t.Helper()
	der, err := x509.MarshalPKIXPublicKey(publicKey)
	if err != nil {
		t.Fatalf("marshal public key: %v", err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))
}

func signAPISIXSSOToken(t *testing.T, privateKey *rsa.PrivateKey, claims map[string]any) string {
	t.Helper()
	headerJSON, err := json.Marshal(map[string]string{"alg": "RS256", "typ": "JWT"})
	if err != nil {
		t.Fatalf("marshal jwt header: %v", err)
	}
	claimsJSON, err := json.Marshal(claims)
	if err != nil {
		t.Fatalf("marshal jwt claims: %v", err)
	}
	signingInput := base64.RawURLEncoding.EncodeToString(headerJSON) + "." + base64.RawURLEncoding.EncodeToString(claimsJSON)
	digest := sha256.Sum256([]byte(signingInput))
	signature, err := rsa.SignPKCS1v15(rand.Reader, privateKey, crypto.SHA256, digest[:])
	if err != nil {
		t.Fatalf("sign jwt: %v", err)
	}
	return signingInput + "." + base64.RawURLEncoding.EncodeToString(signature)
}

func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

type fakeAppResourceRepository struct {
	records []resourceview.StoreRecords
	byID    map[int64]resourceview.StoreRecords
}

func (r fakeAppResourceRepository) ListStores(ctx context.Context, filters resourceview.StoreFilters) ([]resourceview.StoreRecords, error) {
	return r.records, nil
}

func (r fakeAppResourceRepository) ListNVRMonitorStores(ctx context.Context) ([]resourceview.StoreRecords, error) {
	return r.ListStores(ctx, resourceview.StoreFilters{})
}

func (r fakeAppResourceRepository) GetStoreRecords(ctx context.Context, tenantID int64) (resourceview.StoreRecords, error) {
	record, ok := r.byID[tenantID]
	if !ok {
		return resourceview.StoreRecords{}, resourceview.ErrNotFound
	}
	return record, nil
}

func (r fakeAppResourceRepository) GetNVRMonitorStoreRecords(ctx context.Context, tenantID int64) (resourceview.StoreRecords, error) {
	return r.GetStoreRecords(ctx, tenantID)
}

func authUsersContain(users []AuthUserRecord, email string, role string) bool {
	for _, user := range users {
		if user.Email == email && user.Role == role {
			return true
		}
	}
	return false
}

func setOSSSmokeRunnerForTest(runner ossSmokeRunner) func() {
	previous := currentOSSSmokeRunner
	currentOSSSmokeRunner = runner
	return func() {
		currentOSSSmokeRunner = previous
	}
}

func setAssetMigrationRunnerForTest(runner assetMigrationRunner) func() {
	previous := currentAssetMigrationRunner
	currentAssetMigrationRunner = runner
	return func() {
		currentAssetMigrationRunner = previous
	}
}

func setAssetStateBackfillRunnerForTest(runner assetStateBackfillRunner) func() {
	previous := currentAssetStateBackfillRunner
	currentAssetStateBackfillRunner = runner
	return func() {
		currentAssetStateBackfillRunner = previous
	}
}

func setStageASourceSampleRunnerForTest(runner stageASourceSampleRunner) func() {
	previous := currentStageASourceSampleRunner
	currentStageASourceSampleRunner = runner
	return func() {
		currentStageASourceSampleRunner = previous
	}
}

func setStageATargetSampleRunnerForTest(runner stageATargetSampleRunner) func() {
	previous := currentStageATargetSampleRunner
	currentStageATargetSampleRunner = runner
	return func() {
		currentStageATargetSampleRunner = previous
	}
}

func setMySQLCanaryImportRunnerForTest(runner mysqlCanaryImportRunner) func() {
	previous := currentMySQLCanaryImportRunner
	currentMySQLCanaryImportRunner = runner
	return func() {
		currentMySQLCanaryImportRunner = previous
	}
}

func setMySQLCanaryValidateRunnerForTest(runner mysqlCanaryValidateRunner) func() {
	previous := currentMySQLCanaryValidateRunner
	currentMySQLCanaryValidateRunner = runner
	return func() {
		currentMySQLCanaryValidateRunner = previous
	}
}

func setMySQLAssetInventoryRunnerForTest(runner mysqlAssetInventoryRunner) func() {
	previous := currentMySQLAssetInventoryRunner
	currentMySQLAssetInventoryRunner = runner
	return func() {
		currentMySQLAssetInventoryRunner = previous
	}
}

type recordingSQLDriver struct {
	driverName       string
	mu               sync.Mutex
	execCalls        []recordingSQLCall
	execRowsAffected int64
	execErr          error
	queryExists      bool
}

type recordingSQLCall struct {
	query string
	args  []driver.NamedValue
}

func newRecordingSQLDriver(t *testing.T) *recordingSQLDriver {
	t.Helper()
	driver := &recordingSQLDriver{
		driverName:       "recording-sql-" + strings.ReplaceAll(t.Name(), "/", "-"),
		execRowsAffected: 1,
		queryExists:      true,
	}
	sql.Register(driver.driverName, driver)
	return driver
}

func (d *recordingSQLDriver) Open(name string) (driver.Conn, error) {
	return &recordingSQLConn{driver: d}, nil
}

func (d *recordingSQLDriver) record(query string, args []driver.NamedValue) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.execCalls = append(d.execCalls, recordingSQLCall{
		query: strings.Join(strings.Fields(query), " "),
		args:  append([]driver.NamedValue(nil), args...),
	})
}

func (d *recordingSQLDriver) setExecError(err error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.execErr = err
}

func (d *recordingSQLDriver) setExecRowsAffected(rows int64) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.execRowsAffected = rows
}

func (d *recordingSQLDriver) setQueryExists(exists bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.queryExists = exists
}

func (d *recordingSQLDriver) queries() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	queries := make([]string, 0, len(d.execCalls))
	for _, call := range d.execCalls {
		queries = append(queries, call.query)
	}
	return queries
}

func (d *recordingSQLDriver) calls() []recordingSQLCall {
	d.mu.Lock()
	defer d.mu.Unlock()
	calls := make([]recordingSQLCall, len(d.execCalls))
	for index, call := range d.execCalls {
		calls[index] = recordingSQLCall{
			query: call.query,
			args:  append([]driver.NamedValue(nil), call.args...),
		}
	}
	return calls
}

type recordingSQLConn struct {
	driver *recordingSQLDriver
}

func (c *recordingSQLConn) Prepare(query string) (driver.Stmt, error) {
	return nil, errors.New("prepare not implemented")
}

func (c *recordingSQLConn) Close() error {
	return nil
}

func (c *recordingSQLConn) Begin() (driver.Tx, error) {
	return recordingSQLTx{driver: c.driver}, nil
}

func (c *recordingSQLConn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	return recordingSQLTx{driver: c.driver}, nil
}

func (c *recordingSQLConn) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	return c.driver.exec(query, args)
}

func (d *recordingSQLDriver) exec(query string, args []driver.NamedValue) (driver.Result, error) {
	d.mu.Lock()
	execErr := d.execErr
	rowsAffected := d.execRowsAffected
	d.mu.Unlock()
	if execErr != nil {
		return nil, execErr
	}
	d.record(query, args)
	return driver.RowsAffected(rowsAffected), nil
}

func (c *recordingSQLConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	return c.driver.query(query, args)
}

func (d *recordingSQLDriver) query(query string, args []driver.NamedValue) (driver.Rows, error) {
	d.mu.Lock()
	queryExists := d.queryExists
	d.mu.Unlock()
	d.record(query, args)
	return &recordingSQLRows{hasRow: queryExists}, nil
}

type recordingSQLRows struct {
	hasRow bool
	done   bool
}

func (r *recordingSQLRows) Columns() []string {
	return []string{"exists"}
}

func (r *recordingSQLRows) Close() error {
	return nil
}

func (r *recordingSQLRows) Next(dest []driver.Value) error {
	if r.done || !r.hasRow {
		return io.EOF
	}
	r.done = true
	dest[0] = int64(1)
	return nil
}

type recordingSQLTx struct {
	driver *recordingSQLDriver
}

func (recordingSQLTx) Commit() error {
	return nil
}

func (recordingSQLTx) Rollback() error {
	return nil
}

func (tx recordingSQLTx) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	return tx.driver.exec(query, args)
}

func (tx recordingSQLTx) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	return tx.driver.query(query, args)
}
