package sentryclient

import (
	"context"
	"encoding/json"
	"net/url"
	"os/exec"
	"strings"
	"time"
)

var sentryCLIBinary = "sentry"

const sentryCLITimeout = 10 * time.Second

// TokenFromCLI returns the token of the Sentry CLI (https://cli.sentry.dev/)
// login, or "" if the CLI is not installed, not logged in, or logged in to a
// different host than baseUrl.
func TokenFromCLI(ctx context.Context, baseUrl string) string {
	bin, err := exec.LookPath(sentryCLIBinary)
	if err != nil {
		return ""
	}

	ctx, cancel := context.WithTimeout(ctx, sentryCLITimeout)
	defer cancel()

	out, err := exec.CommandContext(ctx, bin, "auth", "status", "--json", "--fields", "authenticated,host").Output()
	if err != nil {
		return ""
	}

	var status struct {
		Authenticated bool   `json:"authenticated"`
		Host          string `json:"host"`
	}
	if err := json.Unmarshal(out, &status); err != nil || !status.Authenticated {
		return ""
	}

	if !sentryCLIHostMatches(status.Host, baseUrl) {
		return ""
	}

	out, err = exec.CommandContext(ctx, bin, "auth", "token").Output()
	if err != nil {
		return ""
	}

	return strings.TrimSpace(string(out))
}

func sentryCLIHostMatches(cliHost, baseUrl string) bool {
	cli, err := url.Parse(cliHost)
	if err != nil || cli.Hostname() == "" {
		return false
	}
	base, err := url.Parse(baseUrl)
	if err != nil || base.Hostname() == "" {
		return false
	}

	if !strings.EqualFold(cli.Scheme, base.Scheme) || effectivePort(cli) != effectivePort(base) {
		return false
	}

	cliName := strings.ToLower(cli.Hostname())
	baseName := strings.ToLower(base.Hostname())
	if cliName == baseName {
		return true
	}

	return cliName == "sentry.io" && strings.HasSuffix(baseName, ".sentry.io")
}

func effectivePort(u *url.URL) string {
	if p := u.Port(); p != "" {
		return p
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
		return "443"
	case "http":
		return "80"
	}
	return ""
}
