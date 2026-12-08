package main

import (
	"strings"
	"testing"
)

func TestGeneratorKind_UnsetKeepsToday(t *testing.T) {
	if k, err := generatorKind(env(nil), true); err != nil || k != "demo" {
		t.Fatalf("template mode, unset: %q, %v", k, err)
	}
	if k, err := generatorKind(env(nil), false); err != nil || k != "claude" {
		t.Fatalf("normal mode, unset: %q, %v", k, err)
	}
}

func TestGeneratorKind_ClaudeInTemplateModeNeedsACredential(t *testing.T) {
	for name, e := range map[string]map[string]string{
		"oauth token": {"GENERATOR": "claude", "CLAUDE_CODE_OAUTH_TOKEN": "tok"},
		"api key":     {"GENERATOR": "claude", "ANTHROPIC_API_KEY": "sk"},
	} {
		if k, err := generatorKind(env(e), true); err != nil || k != "claude" {
			t.Errorf("%s: %q, %v", name, k, err)
		}
	}
	if _, err := generatorKind(env(map[string]string{"GENERATOR": "claude"}), true); err == nil {
		t.Fatal("deploy/demo mode skips per-user keys, so a platform credential is required")
	}
}

func TestGeneratorKind_ClaudeInNormalModeNeedsNoPlatformCredential(t *testing.T) {
	if k, err := generatorKind(env(map[string]string{"GENERATOR": "claude"}), false); err != nil || k != "claude" {
		t.Fatalf("%q, %v", k, err)
	}
}

func TestGeneratorKind_RejectsUnknownValues(t *testing.T) {
	_, err := generatorKind(env(map[string]string{"GENERATOR": "clude"}), true)
	if err == nil || !strings.Contains(err.Error(), "clude") {
		t.Fatalf("want an error naming the bad value, got %v", err)
	}
}
