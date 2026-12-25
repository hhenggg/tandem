package config

import (
	"math"
	"strconv"
	"strings"
	"testing"
)

func TestLoadRollback(t *testing.T) {
	t.Setenv("TANDEM_TEST_RATE", "2.5")
	t.Setenv("TANDEM_TEST_AUTO", "false")
	t.Setenv("TANDEM_TEST_EMPTY", "")
	allSet := Rollback{FailErrorRate: 1, InstantErrorRate: 100, MaxLatencyIncrease: 2, FailedChecks: 4, MinRequests: 1}
	someSet := defaultRollback
	someSet.FailErrorRate, someSet.MinRequests = 2.5, 50
	filled := defaultRollback
	filled.Auto, filled.FailErrorRate = false, 2.5

	tests := []struct {
		name  string
		extra string
		want  Rollback
	}{
		{"left out", "", defaultRollback},
		{"empty", "rollback:", defaultRollback},
		{"empty block", "rollback: {}", defaultRollback},
		{"all set", "rollback: {auto: false, fail_error_rate: 1%, instant_error_rate: 100%, max_latency_increase: 2x, failed_checks: 4, min_requests: 1}", allSet},
		{"some set", "rollback: {fail_error_rate: 2.5%, min_requests: 50, failed_checks: }", someSet},
		{"placeholders", `rollback: {auto: "${TANDEM_TEST_AUTO}", fail_error_rate: "${TANDEM_TEST_RATE}%", failed_checks: "3"}`, filled},
		{"empty placeholder", `rollback: {auto: "${TANDEM_TEST_EMPTY}", min_requests: "${TANDEM_TEST_EMPTY}"}`, defaultRollback},
		{"quoted true", `rollback: {auto: "true"}`, defaultRollback},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Load(writeCompose(t, top+"  "+tt.extra))
			if err != nil {
				t.Fatal(err)
			}
			if got.Rollback != tt.want {
				t.Errorf("got %+v, want %+v", got.Rollback, tt.want)
			}
		})
	}
}

// loadProblems returns Load's error without the "problems in <path>:" line.
func loadProblems(t *testing.T, content string) string {
	t.Helper()
	path := writeCompose(t, content)
	_, err := Load(path)
	if err == nil {
		return ""
	}
	return strings.TrimPrefix(err.Error(), "problems in "+path+":\n")
}

func TestLoadRollbackBadValues(t *testing.T) {
	const percent = "a percentage above 0% and up to 100%, such as "
	const whole = "a whole number, 1 or more"
	tests := []struct {
		setting string
		want    string
		values  []string
	}{
		{"auto", "true or false", []string{"yes", "on", "True", "1", "[true]"}},
		{"fail_error_rate", percent + "5%", []string{"5", "0.05", "5 %", "inf%", "1e3%", "-5%", ".5%", "0%", "100.1%", "5x", strings.Repeat("9", 400) + "%"}},
		{"instant_error_rate", percent + "10%", []string{"20"}},
		{"max_latency_increase", "above 1x, such as 1.5x", []string{"1x", "0.5x", "2", "1.5X", "2%", "{a: b}"}},
		{"failed_checks", whole, []string{"0", "-1", "1.5", "three"}},
		{"min_requests", whole, []string{"0", "99999999999999999999"}},
	}
	for _, tt := range tests {
		for _, value := range tt.values {
			t.Run(tt.setting+" "+value, func(t *testing.T) {
				got := loadProblems(t, top+"  rollback:\n    "+tt.setting+": "+value)
				want := "line 5: rollback." + tt.setting + " must be " + tt.want
				if got != want {
					t.Errorf("got error %q, want %q", got, want)
				}
			})
		}
	}
}

func TestLoadRollbackErrors(t *testing.T) {
	t.Setenv("TANDEM_TEST_SECRET", "hunter2")
	const notBlock = "line 4: rollback must be a block of settings, such as auto: false"
	const instant = "rollback.instant_error_rate must be higher than rollback.fail_error_rate (defaults: 10% and 5%)"
	const short = "bake is too short for rollback.failed_checks, with one check every 30s (default bake: 5m)"
	tests := []struct {
		name    string
		extra   string // starts on line 4
		wantErr string
	}{
		{"text", "rollback: hunter2", notBlock},
		{"list", "rollback: [a]", notBlock},
		{"unknown settings", "rollback:\n    speed: 1\n    fail_rate: 5%", "line 6: unknown setting \"fail_rate\" in rollback\nline 5: unknown setting \"speed\" in rollback"},
		{"duplicate setting", "rollback:\n    auto: true\n    auto: false", `line 6: mapping key "auto" already defined at line 5`},
		{"unset placeholder", "rollback: {auto: $TANDEM_TEST_NONE}", "line 4: rollback.auto uses ${TANDEM_TEST_NONE}, but TANDEM_TEST_NONE is not set"},
		{"bad placeholder value", "rollback: {auto: $TANDEM_TEST_SECRET}", "line 4: rollback.auto must be true or false"},
		{"instant equal", "rollback:\n    fail_error_rate: 5%\n    instant_error_rate: 5%", "line 6: " + instant},
		{"instant lower", "rollback:\n    instant_error_rate: 4%", "line 5: " + instant},
		{"only fail", "rollback:\n    fail_error_rate: 15%", "line 5: " + instant},
		{"bake 1m", "bake: 1m", "line 4: " + short},
		{"bake 1m30s", "bake: 1m30s", ""},
		{"two checks", "bake: 1m\n  rollback: {failed_checks: 2}", ""},
		{"auto off", "bake: 1m\n  rollback: {auto: false}", ""},
		{"no watching", "bake: 0s", ""},
		{"no bake", "rollback:\n    failed_checks: 20", "line 5: " + short},
		{"huge failed_checks", "rollback: {failed_checks: " + strconv.Itoa(math.MaxInt) + "}", "line 4: " + short},
		{"bad bake", "bake: -1m", "line 4: bake must not be negative"},
		{"several", "bake: 1m\n  rollback:\n    min_requests: 0\n    auto: yes\n    extra: 1", `line 8: unknown setting "extra" in rollback
line 7: rollback.auto must be true or false
line 6: rollback.min_requests must be a whole number, 1 or more`},
		{"both comparisons", "bake: 1m\n  rollback: {fail_error_rate: 50%}", "line 5: " + instant + "\nline 4: " + short},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := loadProblems(t, top+"  "+tt.extra); got != tt.wantErr {
				t.Errorf("got error %q, want %q", got, tt.wantErr)
			}
		})
	}
}
