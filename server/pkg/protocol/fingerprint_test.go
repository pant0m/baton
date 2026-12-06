package protocol

import "testing"

func TestFailureFingerprintIgnoresTimestampsDurationsAndPaths(t *testing.T) {
	first := []VerificationCheckResult{{
		Name:     "unit",
		ExitCode: 1,
		OutputSnippet: "2026-12-06T10:15:30.123Z --- FAIL: TestParse (0.12s)\n" +
			"    /Users/alice/work/repo/parse_test.go:42: want 3, got 2\n" +
			"FAIL\tbaton/parse\t1.204s\n" +
			"[10:15:31] finished in 1.2 seconds, 340ms in setup",
	}}
	second := []VerificationCheckResult{{
		Name:     "unit",
		ExitCode: 1,
		OutputSnippet: "2026-12-07 08:01:02 --- FAIL: TestParse (3.40s)\n" +
			"    /home/bob/checkout/repo/parse_test.go:42: want 3, got 2\n" +
			"FAIL\tbaton/parse\t0.502s\n" +
			"[08:01:03] finished in 0.4 seconds, 12ms in setup",
	}}
	if a, b := FailureFingerprint(first, ""), FailureFingerprint(second, ""); a != b {
		t.Fatalf("fingerprints differ for the same failure: %q vs %q", a, b)
	}
}

func TestFailureFingerprintDistinguishesChecksAndOutput(t *testing.T) {
	base := []VerificationCheckResult{{Name: "unit", ExitCode: 1, OutputSnippet: "want 3, got 2"}}
	cases := map[string][]VerificationCheckResult{
		"other check":  {{Name: "lint", ExitCode: 1, OutputSnippet: "want 3, got 2"}},
		"other output": {{Name: "unit", ExitCode: 1, OutputSnippet: "want 3, got 4"}},
		"extra check":  {base[0], {Name: "lint", ExitCode: 1, OutputSnippet: "unused import"}},
	}
	want := FailureFingerprint(base, "")
	for name, results := range cases {
		if got := FailureFingerprint(results, ""); got == want {
			t.Errorf("%s: fingerprint should differ", name)
		}
	}
}

func TestFailureFingerprintOrderAndPassedChecks(t *testing.T) {
	a := []VerificationCheckResult{
		{Name: "unit", OutputSnippet: "boom"},
		{Name: "lint", OutputSnippet: "unused"},
		{Name: "build", Passed: true, OutputSnippet: "ok at 10:00:00"},
	}
	b := []VerificationCheckResult{
		{Name: "lint", OutputSnippet: "unused"},
		{Name: "unit", OutputSnippet: "boom"},
	}
	if FailureFingerprint(a, "") != FailureFingerprint(b, "") {
		t.Fatal("check order and passed checks must not change the fingerprint")
	}
}

func TestFailureFingerprintFallsBackToFailureCode(t *testing.T) {
	if got := FailureFingerprint(nil, "run_budget_exceeded"); got != "code:run_budget_exceeded" {
		t.Fatalf("got %q", got)
	}
	if FailureFingerprint(nil, "") != "" {
		t.Fatal("no failing checks and no code should give an empty fingerprint")
	}
	if FailureFingerprint([]VerificationCheckResult{{Name: "unit", Passed: true}}, "auth_failed") != "code:auth_failed" {
		t.Fatal("passed checks alone should fall back to the failure code")
	}
}
