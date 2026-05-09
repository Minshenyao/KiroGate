package credential

import (
	"testing"
	"time"
)

func TestCanonicalAuthMethod(t *testing.T) {
	cases := map[string]string{
		"social":     "social",
		"Social":     "social",
		"idc":        "idc",
		"IdC":        "idc",
		"builder-id": "idc",
		"iam":        "idc",
		"api_key":    "api_key",
		"apikey":     "api_key",
		"APIKEY":     "api_key",
		"":           "",
		"  social ":  "social",
	}
	for in, want := range cases {
		if got := canonicalAuthMethod(in); got != want {
			t.Errorf("canonicalAuthMethod(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCredentialIsAPIKeyCredential(t *testing.T) {
	cases := []struct {
		name string
		c    Credential
		want bool
	}{
		{"by kiroApiKey", Credential{KiroAPIKey: "ksk_x"}, true},
		{"by authMethod", Credential{AuthMethod: "api_key"}, true},
		{"by authMethod alt", Credential{AuthMethod: "apikey"}, true},
		{"social", Credential{AuthMethod: "social"}, false},
		{"idc", Credential{AuthMethod: "idc"}, false},
		{"empty", Credential{}, false},
		{"kiroApiKey whitespace", Credential{KiroAPIKey: "   "}, false},
	}
	for _, tc := range cases {
		if got := tc.c.IsAPIKeyCredential(); got != tc.want {
			t.Errorf("%s: IsAPIKeyCredential() = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestCredentialSupportsOpus(t *testing.T) {
	cases := []struct {
		title string
		want  bool
	}{
		{"", true},
		{"Pro", true},
		{"FREE_TIER", false},
		{"free trial", false},
		{"Some FREE Plan", false},
	}
	for _, tc := range cases {
		c := Credential{SubscriptionTitle: tc.title}
		if got := c.SupportsOpus(); got != tc.want {
			t.Errorf("SupportsOpus(title=%q) = %v, want %v", tc.title, got, tc.want)
		}
	}
}

func TestTokenExpiringSoon(t *testing.T) {
	now := time.Now().UTC()
	cases := []struct {
		name    string
		expires string
		want    bool
	}{
		{"empty", "", true},
		{"invalid", "not-a-time", true},
		{"expired", now.Add(-time.Hour).Format(time.RFC3339), true},
		{"within 10 min", now.Add(5 * time.Minute).Format(time.RFC3339), true},
		{"beyond 10 min", now.Add(30 * time.Minute).Format(time.RFC3339), false},
	}
	for _, tc := range cases {
		if got := tokenExpiringSoon(tc.expires); got != tc.want {
			t.Errorf("%s: tokenExpiringSoon(%q) = %v, want %v", tc.name, tc.expires, got, tc.want)
		}
	}
}

func TestNormalizeCredentialsSortAndAssignID(t *testing.T) {
	creds := []Credential{
		{Priority: 2, AuthMethod: "SOCIAL"},                  // 原 i=0 → ID=1
		{ID: 5, Priority: 0, AuthMethod: "builder-id"},       // ID=5
		{Priority: 0, AuthMethod: "apikey", KiroAPIKey: "k"}, // 原 i=2 → ID=3
	}
	normalizeCredentials(creds)

	// 期望排序后：(Priority 0 ID 3 api_key) → (Priority 0 ID 5 idc) → (Priority 2 ID 1 social)
	if creds[0].ID != 3 || creds[0].AuthMethod != "api_key" {
		t.Errorf("第一个应为 ID=3 api_key，实际: %+v", creds[0])
	}
	if creds[1].ID != 5 || creds[1].AuthMethod != "idc" {
		t.Errorf("第二个应为 ID=5 idc，实际: %+v", creds[1])
	}
	if creds[2].AuthMethod != "social" {
		t.Errorf("第三个应为 social，实际: %+v", creds[2])
	}
	for i := 0; i+1 < len(creds); i++ {
		if creds[i].Priority > creds[i+1].Priority {
			t.Errorf("排序错误：%d=%d > %d=%d", i, creds[i].Priority, i+1, creds[i+1].Priority)
		}
	}
}

func TestKeepAlivePollDelay(t *testing.T) {
	if got := keepAlivePollDelay(0); got != keepAliveMaxPollDelay {
		t.Fatalf("keepAlivePollDelay(0) = %v, want %v", got, keepAliveMaxPollDelay)
	}
	if got := keepAlivePollDelay(1); got != keepAliveMaxPollDelay {
		t.Fatalf("keepAlivePollDelay(1) = %v, want %v", got, keepAliveMaxPollDelay)
	}
	if got := keepAlivePollDelay(20); got != 2*time.Minute+45*time.Second {
		t.Fatalf("keepAlivePollDelay(20) = %v, want 2m45s", got)
	}
	if got := keepAlivePollDelay(200); got != keepAliveMinPollDelay {
		t.Fatalf("keepAlivePollDelay(200) = %v, want %v", got, keepAliveMinPollDelay)
	}
}

func TestScheduleKeepAliveLocked(t *testing.T) {
	now := time.Now().UTC()
	tm := &TokenManager{
		creds: []Credential{
			{
				ID:           1,
				AuthMethod:   "social",
				RefreshToken: "rt-1",
				AccessToken:  "at-1",
				ExpiresAt:    now.Add(60 * time.Minute).Format(time.RFC3339),
			},
			{
				ID:           2,
				AuthMethod:   "social",
				RefreshToken: "rt-2",
			},
			{
				ID:         3,
				AuthMethod: "api_key",
				KiroAPIKey: "ksk_x",
			},
		},
		states: make([]credentialRuntimeState, 3),
	}

	tm.scheduleKeepAliveLocked(0, now)
	dueKnown := tm.states[0].KeepAliveDueAt
	if dueKnown.Before(now.Add(35*time.Minute)) || dueKnown.After(now.Add(55*time.Minute)) {
		t.Fatalf("已知到期时间的 OAuth 凭据保活时间超出预期: got %v", dueKnown.Sub(now))
	}

	tm.scheduleKeepAliveLocked(1, now)
	dueUnknown := tm.states[1].KeepAliveDueAt
	if dueUnknown.Before(now.Add(5*time.Minute)) || dueUnknown.After(now.Add(15*time.Minute)) {
		t.Fatalf("未知到期时间的 OAuth 凭据保活时间超出预期: got %v", dueUnknown.Sub(now))
	}

	tm.scheduleKeepAliveLocked(2, now)
	if !tm.states[2].KeepAliveDueAt.IsZero() {
		t.Fatalf("API Key 凭据不应进入保活调度: %v", tm.states[2].KeepAliveDueAt)
	}
}

func TestPickKeepAliveCandidateLocked(t *testing.T) {
	now := time.Now().UTC()
	tm := &TokenManager{
		creds: []Credential{
			{ID: 1, AuthMethod: "social", RefreshToken: "rt-1", AccessToken: "at-1"},
			{ID: 2, AuthMethod: "social", RefreshToken: "rt-2", AccessToken: "at-2"},
		},
		states: []credentialRuntimeState{
			{
				KeepAliveDueAt: now.Add(-2 * time.Minute),
				LastUsedAt:     now.Add(-1 * time.Minute),
			},
			{
				KeepAliveDueAt: now.Add(-1 * time.Minute),
			},
		},
	}

	if got := tm.pickKeepAliveCandidateLocked(now); got != 2 {
		t.Fatalf("应跳过近期活跃账号并选中 #2，实际为 #%d", got)
	}

	tm.states[0].LastUsedAt = now.Add(-20 * time.Minute)
	if got := tm.pickKeepAliveCandidateLocked(now); got != 1 {
		t.Fatalf("应优先选中更早到期的 #1，实际为 #%d", got)
	}
}

func TestPurgeSuspended(t *testing.T) {
	tm := &TokenManager{
		creds: []Credential{
			{ID: 1, Email: "active@example.com"},
			{ID: 2, Email: "suspended@example.com"},
			{ID: 3, Email: "disabled@example.com", Disabled: true},
		},
		states: []credentialRuntimeState{
			{},
			{Suspended: true},
			{DisabledReason: "too_many_failures"},
		},
	}

	removed := tm.PurgeSuspended()
	if len(removed) != 1 || removed[0] != 2 {
		t.Fatalf("PurgeSuspended() = %v, want [2]", removed)
	}
	if len(tm.creds) != 2 {
		t.Fatalf("purge 后凭据数量 = %d, want 2", len(tm.creds))
	}
	if tm.creds[0].ID != 1 || tm.creds[1].ID != 3 {
		t.Fatalf("purge 后剩余凭据顺序异常: %+v", tm.creds)
	}
}

func TestPurgeInvalid(t *testing.T) {
	tm := &TokenManager{
		creds: []Credential{
			{ID: 1, Email: "active@example.com"},
			{ID: 2, Email: "manual@example.com", Disabled: true, DisabledReason: "manual"},
			{ID: 3, Email: "too-many@example.com", Disabled: true, DisabledReason: "too_many_failures"},
			{ID: 4, Email: "invalid-grant@example.com", Disabled: true},
			{ID: 5, Email: "suspended@example.com"},
		},
		states: []credentialRuntimeState{
			{},
			{DisabledReason: "manual"},
			{},
			{DisabledReason: "invalid_grant"},
			{Suspended: true},
		},
	}

	removed := tm.PurgeInvalid()
	if len(removed) != 2 || removed[0] != 3 || removed[1] != 4 {
		t.Fatalf("PurgeInvalid() = %v, want [3 4]", removed)
	}
	if len(tm.creds) != 3 {
		t.Fatalf("purge 后凭据数量 = %d, want 3", len(tm.creds))
	}
	if tm.creds[0].ID != 1 || tm.creds[1].ID != 2 || tm.creds[2].ID != 5 {
		t.Fatalf("purge 后剩余凭据顺序异常: %+v", tm.creds)
	}
}

func TestMarkSuspendedCheckedByID(t *testing.T) {
	tm := &TokenManager{
		creds: []Credential{{ID: 1}},
		states: []credentialRuntimeState{
			{Suspended: true},
		},
	}

	if !tm.MarkSuspendedCheckedByID(1) {
		t.Fatalf("MarkSuspendedCheckedByID() = false, want true")
	}
	if tm.states[0].SuspendedCheckedAt.IsZero() {
		t.Fatalf("SuspendedCheckedAt 未记录")
	}
	if tm.MarkSuspendedCheckedByID(999) {
		t.Fatalf("不存在的凭据不应返回 true")
	}
}

func TestMarkSuspendedSchedulesRecoveryCheck(t *testing.T) {
	tm := &TokenManager{
		config: Config{},
		creds:  []Credential{{ID: 1}},
		states: []credentialRuntimeState{{}},
	}

	before := time.Now()
	tm.MarkSuspended(0, "TEMPORARILY_SUSPENDED")
	after := time.Now()

	st := tm.states[0]
	if !st.Suspended {
		t.Fatalf("凭据应被标记为 suspended")
	}
	if st.SuspendedBackoff != 5*time.Minute {
		t.Fatalf("SuspendedBackoff = %v, want 5m", st.SuspendedBackoff)
	}
	if st.SuspendedCheckDueAt.Before(before.Add(5*time.Minute)) || st.SuspendedCheckDueAt.After(after.Add(5*time.Minute)) {
		t.Fatalf("SuspendedCheckDueAt = %v, want around now+5m", st.SuspendedCheckDueAt)
	}
}

func TestDueSuspendedCredentialIDsAndBackoff(t *testing.T) {
	now := time.Now()
	tm := &TokenManager{
		config: Config{},
		creds: []Credential{
			{ID: 1},
			{ID: 2},
		},
		states: []credentialRuntimeState{
			{Suspended: true, SuspendedCheckDueAt: now.Add(-time.Minute), SuspendedBackoff: 5 * time.Minute},
			{Suspended: true, SuspendedCheckDueAt: now.Add(4 * time.Minute), SuspendedBackoff: 5 * time.Minute},
		},
	}

	ids := tm.DueSuspendedCredentialIDs(now)
	if len(ids) != 1 || ids[0] != 1 {
		t.Fatalf("DueSuspendedCredentialIDs() = %v, want [1]", ids)
	}

	before := time.Now()
	if !tm.DeferSuspendedRecoveryByID(1) {
		t.Fatalf("DeferSuspendedRecoveryByID() = false, want true")
	}
	after := time.Now()

	st := tm.states[0]
	if st.SuspendedBackoff != 10*time.Minute {
		t.Fatalf("SuspendedBackoff = %v, want 10m", st.SuspendedBackoff)
	}
	if st.SuspendedCheckDueAt.Before(before.Add(10*time.Minute)) || st.SuspendedCheckDueAt.After(after.Add(10*time.Minute)) {
		t.Fatalf("SuspendedCheckDueAt = %v, want around now+10m", st.SuspendedCheckDueAt)
	}
}

func TestSortCredentialsPreservesRuntimeStates(t *testing.T) {
	tm := &TokenManager{
		creds: []Credential{
			{ID: 1, Priority: 10},
			{ID: 2, Priority: 0},
		},
		states: []credentialRuntimeState{
			{SuccessCount: 11},
			{SuccessCount: 22},
		},
	}

	tm.sortCredentialsLocked()

	if tm.creds[0].ID != 2 || tm.states[0].SuccessCount != 22 {
		t.Fatalf("排序后 #2 的状态未跟随凭据: creds=%+v states=%+v", tm.creds, tm.states)
	}
	if tm.creds[1].ID != 1 || tm.states[1].SuccessCount != 11 {
		t.Fatalf("排序后 #1 的状态未跟随凭据: creds=%+v states=%+v", tm.creds, tm.states)
	}
}
