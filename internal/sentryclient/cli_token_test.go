package sentryclient

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func installFakeSentryCLI(t *testing.T, status string, token string) {
	t.Helper()

	if runtime.GOOS == "windows" {
		t.Skip("fake CLI is a shell script")
	}

	dir := t.TempDir()
	script := "#!/bin/sh\n" +
		"if [ \"$2\" = status ]; then printf '%s' '" + status + "'; exit 0; fi\n" +
		"if [ \"$2\" = token ]; then printf '%s\\n' '" + token + "'; exit 0; fi\n" +
		"exit 1\n"
	if err := os.WriteFile(filepath.Join(dir, sentryCLIBinary), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
}

func TestTokenFromCLI(t *testing.T) {
	cases := []struct {
		name    string
		status  string
		baseUrl string
		want    string
	}{
		{"sentry.io", `{"authenticated":true,"host":"https://sentry.io"}`, "https://sentry.io/api/", "cli-token"},
		{"regional host", `{"authenticated":true,"host":"https://sentry.io"}`, "https://us.sentry.io/api/", "cli-token"},
		{"self-hosted", `{"authenticated":true,"host":"https://sentry.example.com"}`, "https://sentry.example.com/api/", "cli-token"},
		{"host mismatch", `{"authenticated":true,"host":"https://sentry.io"}`, "https://sentry.example.com/api/", ""},
		{"http base_url", `{"authenticated":true,"host":"https://sentry.io"}`, "http://sentry.io/api/", ""},
		{"http regional base_url", `{"authenticated":true,"host":"https://sentry.io"}`, "http://us.sentry.io/api/", ""},
		{"explicit default port", `{"authenticated":true,"host":"https://sentry.io"}`, "https://sentry.io:443/api/", "cli-token"},
		{"regional port mismatch", `{"authenticated":true,"host":"https://sentry.io"}`, "https://us.sentry.io:8443/api/", ""},
		{"http self-hosted", `{"authenticated":true,"host":"http://sentry.internal:9000"}`, "http://sentry.internal:9000/api/", "cli-token"},
		{"suffix spoof", `{"authenticated":true,"host":"https://sentry.io"}`, "https://evilsentry.io/api/", ""},
		{"port mismatch", `{"authenticated":true,"host":"https://sentry.example.com:9000"}`, "https://sentry.example.com/api/", ""},
		{"not authenticated", `{"authenticated":false,"host":"https://sentry.io"}`, "https://sentry.io/api/", ""},
		{"invalid json", `not json`, "https://sentry.io/api/", ""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			installFakeSentryCLI(t, tc.status, "cli-token")

			if got := TokenFromCLI(context.Background(), tc.baseUrl); got != tc.want {
				t.Errorf("TokenFromCLI() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestTokenFromCLI_notInstalled(t *testing.T) {
	t.Setenv("PATH", t.TempDir())

	if got := TokenFromCLI(context.Background(), "https://sentry.io/api/"); got != "" {
		t.Errorf("TokenFromCLI() = %q, want empty", got)
	}
}
