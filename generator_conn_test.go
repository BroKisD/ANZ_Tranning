package main

import (
	"strings"
	"testing"
	"time"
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

func TestGeneratorKind_CloudRunJob(t *testing.T) {
	e := map[string]string{
		"GENERATOR": "cloudrun-job", "GENERATE_JOB_NAME": "projects/p/locations/r/jobs/j", "GENERATE_BUCKET": "b",
	}
	for _, templateMode := range []bool{false, true} {
		// No Anthropic/Claude variables: in template mode the credential lives in the job.
		if k, err := generatorKind(env(e), templateMode); err != nil || k != "cloudrun-job" {
			t.Errorf("templateMode=%v: %q, %v", templateMode, k, err)
		}
	}
}

func TestGeneratorKind_CloudRunJobNeedsJobAndBucket(t *testing.T) {
	for _, c := range []struct {
		name string
		e    map[string]string
		want string
	}{
		{"no job", map[string]string{"GENERATOR": "cloudrun-job", "GENERATE_BUCKET": "b"}, "GENERATE_JOB_NAME"},
		{"blank job", map[string]string{"GENERATOR": "cloudrun-job", "GENERATE_JOB_NAME": "  ", "GENERATE_BUCKET": "b"}, "GENERATE_JOB_NAME"},
		{"no bucket", map[string]string{"GENERATOR": "cloudrun-job", "GENERATE_JOB_NAME": "j"}, "GENERATE_BUCKET"},
		{"blank bucket", map[string]string{"GENERATOR": "cloudrun-job", "GENERATE_JOB_NAME": "j", "GENERATE_BUCKET": " \t"}, "GENERATE_BUCKET"},
	} {
		_, err := generatorKind(env(c.e), true)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: want an error naming %s, got %v", c.name, c.want, err)
		}
	}
}

func TestGeneratorKind_RejectsUnknownValues(t *testing.T) {
	_, err := generatorKind(env(map[string]string{"GENERATOR": "clude"}), true)
	if err == nil || !strings.Contains(err.Error(), "clude") {
		t.Fatalf("want an error naming the bad value, got %v", err)
	}
}

func TestParseJobTimeout(t *testing.T) {
	if d, err := parseJobTimeout(" "); err != nil || d != 0 {
		t.Fatalf("unset: %v, %v", d, err)
	}
	if d, err := parseJobTimeout("23m"); err != nil || d != 23*time.Minute {
		t.Fatalf("23m: %v, %v", d, err)
	}
	for _, s := range []string{"0", "-5m", "24m", "2h", "abc"} {
		if _, err := parseJobTimeout(s); err == nil || !strings.Contains(err.Error(), "GENERATE_JOB_TIMEOUT") {
			t.Errorf("%q: want an error naming GENERATE_JOB_TIMEOUT, got %v", s, err)
		}
	}
}

func TestGeneratorKind_CloudRunJobNameShape(t *testing.T) {
	for _, name := range []string{"j", "projects/p/jobs/j", "projects/p/locations/r/jobs/", "x/p/locations/r/jobs/j"} {
		e := map[string]string{"GENERATOR": "cloudrun-job", "GENERATE_JOB_NAME": name, "GENERATE_BUCKET": "b"}
		if _, err := generatorKind(env(e), true); err == nil || !strings.Contains(err.Error(), "GENERATE_JOB_NAME") {
			t.Errorf("%q: want an error naming GENERATE_JOB_NAME, got %v", name, err)
		}
	}
}
