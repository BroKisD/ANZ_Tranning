package main

import (
	"fmt"
	"regexp"
	"strings"
	"time"
)

// maxJobTimeout keeps the job timeout under the activity's 25 minute limit,
// which also has to cover polling, download and unpack.
const maxJobTimeout = 24 * time.Minute

var jobNameRE = regexp.MustCompile(`^projects/[^/\s]+/locations/[^/\s]+/jobs/[^/\s]+$`)

// parseJobTimeout parses GENERATE_JOB_TIMEOUT. Empty means unset (0: the
// generator's default applies); otherwise it must be > 0 and < 24m.
func parseJobTimeout(s string) (time.Duration, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, nil
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		return 0, fmt.Errorf("GENERATE_JOB_TIMEOUT: %w", err)
	}
	if d <= 0 || d >= maxJobTimeout {
		return 0, fmt.Errorf("GENERATE_JOB_TIMEOUT: %s must be > 0 and < %s", d, maxJobTimeout)
	}
	return d, nil
}

// generatorKind picks how code is generated: "claude" (the real CLI) or "demo" (clone a
// template repo) or "cloudrun-job". templateMode is deploy or demo mode, where the user's own GCP
// integration, and so the user's own API key, is not used.
//
//	GENERATOR unset   demo in template mode, claude otherwise (the original behaviour)
//	GENERATOR=claude  real generation, also in template mode; that mode then needs a
//	                  platform credential (CLAUDE_CODE_OAUTH_TOKEN or ANTHROPIC_API_KEY)
//	GENERATOR=demo    the template clone
//	GENERATOR=cloudrun-job  generation runs in a Cloud Run Job (see docs/cloud-run-job.md);
//	                  needs GENERATE_JOB_NAME and GENERATE_BUCKET, works in template mode too,
//	                  and needs no Anthropic credential on this process (the job holds it)
func generatorKind(getenv func(string) string, templateMode bool) (string, error) {
	switch v := strings.TrimSpace(getenv("GENERATOR")); v {
	case "":
		if templateMode {
			return "demo", nil
		}
		return "claude", nil
	case "demo":
		return "demo", nil
	case "claude":
		if templateMode && getenv("CLAUDE_CODE_OAUTH_TOKEN") == "" && getenv("ANTHROPIC_API_KEY") == "" {
			return "", fmt.Errorf("GENERATOR=claude in deploy/demo mode needs CLAUDE_CODE_OAUTH_TOKEN or ANTHROPIC_API_KEY")
		}
		return "claude", nil
	case "cloudrun-job":
		// The platform credential, if any, lives in the job's own env, so none is needed here.
		for _, name := range []string{"GENERATE_JOB_NAME", "GENERATE_BUCKET"} {
			if strings.TrimSpace(getenv(name)) == "" {
				return "", fmt.Errorf("GENERATOR=cloudrun-job needs %s", name)
			}
		}
		if !jobNameRE.MatchString(strings.TrimSpace(getenv("GENERATE_JOB_NAME"))) {
			return "", fmt.Errorf("GENERATE_JOB_NAME must look like projects/<project>/locations/<region>/jobs/<job>")
		}
		return "cloudrun-job", nil
	default:
		return "", fmt.Errorf("GENERATOR=%q is not valid (use claude, demo or cloudrun-job)", v)
	}
}
