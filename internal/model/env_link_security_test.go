package model

import (
	"testing"
	"time"
)

func TestApplyLinkSecurityEnvDefaults(t *testing.T) {
	var c LinkSecurityConfig
	ApplyLinkSecurityEnv(&c)
	if c != DefaultLinkSecurityConfig() {
		t.Fatalf("expected the recommended defaults when no environment variables are set: %+v", c)
	}
	if !c.HideLinkCodeForNonMember || !c.MinimalPrivateForNonMember || c.TTL != 7*24*time.Hour ||
		c.RefreshBefore != 3*24*time.Hour || c.PreviewMissLimit != 30 || c.PreviewMissWindow != time.Minute {
		t.Fatalf("defaults do not match: %+v", c)
	}
}

func TestApplyLinkSecurityEnvOverrideOff(t *testing.T) {
	t.Setenv(EnvLinkHideCodeNonMember, "false")
	t.Setenv(EnvLinkMinimalPrivate, "false")
	t.Setenv(EnvLinkTTL, "0")
	t.Setenv(EnvLinkPreviewMissLimit, "0")
	var c LinkSecurityConfig
	ApplyLinkSecurityEnv(&c)
	if c.HideLinkCodeForNonMember || c.MinimalPrivateForNonMember || c.TTL != 0 || c.PreviewMissLimit != 0 {
		t.Fatalf("turning everything off should take effect: %+v", c)
	}
}

func TestApplyLinkSecurityEnvFloorAndNormalize(t *testing.T) {
	t.Setenv(EnvLinkTTL, "48h")
	t.Setenv(EnvLinkRefreshBefore, "72h")
	t.Setenv(EnvLinkLegacyFloor, "2026-12-03T00:00:00+09:00")
	var c LinkSecurityConfig
	ApplyLinkSecurityEnv(&c)
	if c.RefreshBefore != 24*time.Hour {
		t.Fatalf("when RefreshBefore>=TTL it should take TTL/2, got %s", c.RefreshBefore)
	}
	if want := time.Date(2026, 12, 2, 15, 0, 0, 0, time.UTC); !c.LegacyFloor.Equal(want) {
		t.Fatalf("LegacyFloor = %v", c.LegacyFloor)
	}
}

func TestApplyLinkSecurityEnvInvalidPanics(t *testing.T) {
	for name, kv := range map[string][2]string{
		"bool":     {EnvLinkHideCodeNonMember, "yes-please"},
		"duration": {EnvLinkTTL, "7days"},
		"limit":    {EnvLinkPreviewMissLimit, "-1"},
		"floor":    {EnvLinkLegacyFloor, "2026-12-03"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv(kv[0], kv[1])
			defer func() {
				if recover() == nil {
					t.Fatalf("%s=%q should fail startup", kv[0], kv[1])
				}
			}()
			var c LinkSecurityConfig
			ApplyLinkSecurityEnv(&c)
		})
	}
}

func TestApplyLinkSecurityEnvPreviewSource(t *testing.T) {
	var c LinkSecurityConfig
	ApplyLinkSecurityEnv(&c)
	if c.PreviewSourceHeader != "" || c.PreviewMissDelay != 500*time.Millisecond || c.PreviewMaxDelayed != 64 {
		t.Fatalf("by default no header is trusted, slow-down 500ms: %+v", c)
	}
	t.Setenv(EnvLinkPreviewSourceHeader, " X-Mosavi-Client-IP ")
	t.Setenv(EnvLinkPreviewMissDelay, "0")
	t.Setenv(EnvLinkPreviewMaxDelayed, "8")
	ApplyLinkSecurityEnv(&c)
	if c.PreviewSourceHeader != "X-Mosavi-Client-IP" || c.PreviewMissDelay != 0 || c.PreviewMaxDelayed != 8 {
		t.Fatalf("override did not take effect: %+v", c)
	}
}
