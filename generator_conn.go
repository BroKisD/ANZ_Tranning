package main

import (
	"fmt"
	"strings"
)

// generatorKind picks how code is generated: "claude" (the real CLI) or "demo" (clone a
// template repo). templateMode is deploy or demo mode, where the user's own GCP
// integration, and so the user's own API key, is not used.
//
//	GENERATOR unset   demo in template mode, claude otherwise (the original behaviour)
//	GENERATOR=claude  real generation, also in template mode; that mode then needs a
//	                  platform credential (CLAUDE_CODE_OAUTH_TOKEN or ANTHROPIC_API_KEY)
//	GENERATOR=demo    the template clone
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
	default:
		return "", fmt.Errorf("GENERATOR=%q is not valid (use claude or demo)", v)
	}
}
