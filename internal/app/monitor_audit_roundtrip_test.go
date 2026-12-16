package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/shalei-pm/erzhuang-project/internal/designplan"
	"github.com/shalei-pm/erzhuang-project/internal/nvrmonitor"
	"github.com/shalei-pm/erzhuang-project/internal/resourceview"
	"github.com/shalei-pm/erzhuang-project/internal/storespace"
)

type auditRoundTripStream struct{}

func (auditRoundTripStream) CreateStreamURL(context.Context, int64, nvrmonitor.StreamSessionRequest) (string, error) {
	return "wss://stream.invalid/test", nil
}

// Exercise both sides of the HTTP boundary: a session response alone does not
// establish that the event is visible to an administrator in the same date range.
func TestMonitorAuditRoundTrip(t *testing.T) {
	const email = "audit-roundtrip@example.invalid"
	const camera = "/api/h5/nvr-monitor/orgs/10001/cameras/111/"
	store := NewMemoryStore()
	if err := store.setAuthUserForTest(AuthUserRecord{ID: 102, Email: email, Role: RoleAdmin, Enabled: true, DisplayName: "测试管理员"}); err != nil {
		t.Fatal(err)
	}
	key := newTestRSAKey(t)
	t.Setenv("SSO_ENABLED", "true")
	t.Setenv("SSO_JWT_PUBLIC_KEY", publicKeyPEM(t, &key.PublicKey))
	repo := monitorScreenshotRepository{records: resourceview.StoreRecords{
		Tenant:  resourceview.BusinessTenant{ID: 10001, Name: "测试门店"},
		Devices: []resourceview.BusinessDevice{{ID: 111, TenantID: 10001, Name: "测试走廊", Category: "camera", Provider: "HikVisionNvrChannel", Status: 1}},
	}}
	handler := NewHandlerWithServicesAndH5MonitorAndResourceViewAndNVR(
		store,
		designplan.NewService(designplan.NewMemoryStore()),
		storespace.NewService(storespace.NewMemoryStore()),
		nil, nil, nil,
		nvrmonitor.NewService(repo, auditRoundTripStream{}), MonitorPlaybackModeNVR,
	)
	login := httptest.NewRequest(http.MethodGet, "/_/auth/callback", nil)
	addAuditLogTestSSOCookie(t, login, key, email)
	cookie := loginTestSession(t, handler, login)
	do := func(t *testing.T, method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		addAuditLogTestSSOCookie(t, req, key, email)
		req.AddCookie(cookie)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s %s: %d", method, path, rec.Code)
		}
		return rec
	}
	zone, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	date := func() string { return time.Now().In(zone).Format(time.DateOnly) }
	for _, tc := range []struct{ endpoint, body, action string }{
		{"stream-session", `{"mode":"live"}`, "monitor.live_view"},
		{"stream-session", `{"mode":"playback","start_time":100,"end_time":200}`, "monitor.playback_view"},
		{"screenshot-metadata", "", "monitor.screenshot"},
	} {
		t.Run(tc.action, func(t *testing.T) {
			start := date()
			do(t, http.MethodPost, camera+tc.endpoint, tc.body)
			result := do(t, http.MethodGet, "/api/admin/audit-logs?start_time="+start+"&end_time="+date()+"&user_id=102&action="+tc.action, "")
			var page auditLogListResponse
			if err := json.NewDecoder(result.Body).Decode(&page); err != nil {
				t.Fatal(err)
			}
			if page.Total != 1 || len(page.Items) != 1 {
				t.Fatalf("expected one event, got %+v", page)
			}
			item := page.Items[0]
			if item.Action != tc.action || item.Result != "success" || item.ExternalOrgID != "10001" || item.EntityID == nil || *item.EntityID != 111 || item.UserEmail != email {
				t.Fatalf("unexpected audit event: %+v", item)
			}
		})
	}
}
