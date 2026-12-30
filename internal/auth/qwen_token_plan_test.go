package auth

import "testing"

func TestQwenTokenPlanPrefersPerPlanKey(t *testing.T) {
	cases := []struct {
		provider, planVar, sharedVar string
	}{
		{"qwen-token-plan", "QWEN_TOKEN_PLAN_TEAM_API_KEY", "QWEN_TOKEN_PLAN_API_KEY"},
		{"qwen-token-plan-cn", "QWEN_TOKEN_PLAN_TEAM_CN_API_KEY", "QWEN_TOKEN_PLAN_CN_API_KEY"},
		{"qwen-token-plan-individual", "QWEN_TOKEN_PLAN_INDIVIDUAL_API_KEY", "QWEN_TOKEN_PLAN_API_KEY"},
		{"qwen-token-plan-individual-cn", "QWEN_TOKEN_PLAN_INDIVIDUAL_CN_API_KEY", "QWEN_TOKEN_PLAN_CN_API_KEY"},
	}
	for _, tc := range cases {
		t.Run(tc.provider, func(t *testing.T) {
			clearQwenTokenPlanEnv(t)
			t.Setenv(tc.planVar, "plan")
			t.Setenv(tc.sharedVar, "shared")
			chk := CheckAuth(Open(t.TempDir()), tc.provider)
			if chk == nil || chk.Source != tc.planVar {
				t.Fatalf("both keys: %+v", chk)
			}
			t.Setenv(tc.planVar, "")
			chk = CheckAuth(Open(t.TempDir()), tc.provider)
			if chk == nil || chk.Source != tc.sharedVar {
				t.Fatalf("shared fallback: %+v", chk)
			}
		})
	}
}

func TestQwenTokenPlanKeysStayOnTheirPlan(t *testing.T) {
	clearQwenTokenPlanEnv(t)
	t.Setenv("QWEN_TOKEN_PLAN_INDIVIDUAL_API_KEY", "individual")
	s := Open(t.TempDir())
	if chk := CheckAuth(s, "qwen-token-plan"); chk != nil {
		t.Fatalf("team accepted individual key: %+v", chk)
	}
	if chk := CheckAuth(s, "qwen-token-plan-individual"); chk == nil || chk.Source != "QWEN_TOKEN_PLAN_INDIVIDUAL_API_KEY" {
		t.Fatalf("individual = %+v", chk)
	}

	clearQwenTokenPlanEnv(t)
	t.Setenv("QWEN_TOKEN_PLAN_TEAM_CN_API_KEY", "team-cn")
	s = Open(t.TempDir())
	if chk := CheckAuth(s, "qwen-token-plan-individual-cn"); chk != nil {
		t.Fatalf("individual-cn accepted team-cn key: %+v", chk)
	}
	if chk := CheckAuth(s, "qwen-token-plan"); chk != nil {
		t.Fatalf("international team accepted china key: %+v", chk)
	}
}

func clearQwenTokenPlanEnv(t *testing.T) {
	t.Helper()
	for _, name := range []string{
		"QWEN_TOKEN_PLAN_API_KEY",
		"QWEN_TOKEN_PLAN_CN_API_KEY",
		"QWEN_TOKEN_PLAN_TEAM_API_KEY",
		"QWEN_TOKEN_PLAN_TEAM_CN_API_KEY",
		"QWEN_TOKEN_PLAN_INDIVIDUAL_API_KEY",
		"QWEN_TOKEN_PLAN_INDIVIDUAL_CN_API_KEY",
	} {
		t.Setenv(name, "")
	}
}
